package sitecheck

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html/charset"
)

// The checks. A program can rely on the names.
const (
	Links    = "links"
	LostURLs = "lost_urls"
	Future   = "future"
	Feeds    = "feeds"
	Template = "template"
	// Redirects is about old addresses that lead to nothing, or in a circle.
	Redirects = "redirects"
	// Failed means that Hugo could not build the site at all.
	Failed = "failed"
)

// Problem is something wrong with a site.
type Problem struct {
	// ID is the same whenever the same thing is wrong.
	ID    string
	Check string
	// Path is a content file to look at, and URL the page or file, both "" if
	// there is none.
	Path, URL string
	// Message says what is wrong, for the user.
	Message string
	// New is true if the change causes it, and Serious if the user should agree
	// to it before that is published.
	New, Serious bool
}

// NewProblem returns a problem with an id for the thing that is wrong.
func NewProblem(check, thing string) Problem {
	sum := sha256.Sum256([]byte(check + "\n" + thing))
	return Problem{ID: hex.EncodeToString(sum[:8]), Check: check}
}

// Compare returns what is wrong with a site. before is the site as it is
// online, or nil if that is unknown, and then nothing counts as new.
func Compare(before, now *Site) (problems []Problem) {
	return slices.Concat(links(before, now), lost(before, now), feeds(before, now), broken(before, now), redirects(before, now), advise(before, now))
}

// Sort puts new problems first, and among them the serious ones.
func Sort(problems []Problem) {
	slices.SortStableFunc(problems, func(a, b Problem) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.Check, b.Check), cmp.Compare(a.URL, b.URL),
			cmp.Compare(a.Path, b.Path), cmp.Compare(a.Message, b.Message))
	})
}

func rank(p Problem) int {
	switch {
	case p.New && p.Serious:
		return 0
	case p.New:
		return 1
	}
	return 2
}

// deadLinks returns the pages that link to each address with nothing at it.
func (s *Site) deadLinks() (dead map[string][]string) {
	dead = map[string][]string{}
	for _, p := range s.pages {
		if p.forward {
			continue
		}
		for _, ref := range p.refs {
			at, ok := s.target(p.url, ref)
			if !ok || strings.Contains(at, unsafe) {
				continue
			}
			found, inside := s.has(at)
			if inside && !found && !slices.Contains(dead[at], p.url) {
				dead[at] = append(dead[at], p.url)
			}
		}
	}
	return dead
}

// links finds links to nothing. All links to one address are one problem.
func links(old, now *Site) (problems []Problem) {
	var before map[string][]string

	if old != nil {
		before = old.deadLinks()
	}
	for at, from := range now.deadLinks() {
		added := slices.DeleteFunc(slices.Clone(from), func(page string) bool { return old == nil || slices.Contains(before[at], page) })
		report := func(pages []string, isNew bool) {
			if len(pages) == 0 {
				return
			}
			p := NewProblem(Links, at)
			p.New, p.Serious = isNew, isNew
			now.at(&p, pages)
			p.Message = "It links to " + at + ", and nothing is there" + others(len(pages)-1) + "."
			problems = append(problems, p)
		}
		report(added, true)
		report(slices.DeleteFunc(slices.Clone(from), func(page string) bool { return slices.Contains(added, page) }), false)
	}
	return problems
}

func others(n int) (text string) {
	switch {
	case n == 1:
		text = ". One other page does too"
	case n > 1:
		text = fmt.Sprintf(". %d other pages do too", n)
	}
	return text
}

// at names one of the pages with a problem, if possible one with a file.
func (s *Site) at(p *Problem, pages []string) {
	slices.Sort(pages)
	p.URL = pages[0]
	for _, url := range pages {
		if s.Files[url] != "" {
			p.URL, p.Path = url, s.Files[url]
			break
		}
	}
}

// pager matches the later pages of a list, which come and go. fingerprint
// matches the names that Hugo gives a file by its content.
var (
	pager       = regexp.MustCompile(`/page/\d+/$`)
	fingerprint = regexp.MustCompile(`[0-9a-f]{16,}|_hu_?[0-9a-f]+`)
)

// lost finds addresses that are online and would have nothing at them.
func lost(old, now *Site) (problems []Problem) {
	if old == nil {
		return nil
	}
	for file := range old.files {
		at := old.urlOf(file)
		found, inside := now.has(at)
		switch {
		case found, !inside, pager.MatchString(at), fingerprint.MatchString(path.Base(file)), path.Base(file) == redirectsFile,
			strings.HasSuffix(file, ".xml"):
			// Feeds have a check of their own.
			continue
		}
		p := NewProblem(LostURLs, at)
		p.URL, p.Path, p.New, p.Serious = at, old.Files[at], true, isPage(file)
		p.Message = "This file is online now, and would be gone."
		if isPage(file) {
			p.Message = "This page is online now, and would be gone, without a redirect that Javert can see."
		}
		problems = append(problems, p)
	}
	return problems
}

// roots are the elements that a feed or a sitemap starts with.
var roots = []string{"rss", "feed", "RDF", "urlset", "sitemapindex"}

// feedAt reports whether a file is a feed or a sitemap, and what is wrong with
// it.
func (s *Site) feedAt(file string) (isFeed bool, wrong error) {
	var root string

	data, err := os.ReadFile(filepath.Join(s.Public, filepath.FromSlash(file)))
	if err != nil {
		return true, err
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = charset.NewReaderLabel
	for {
		t, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			wrong = err
			break
		}
		start, isStart := t.(xml.StartElement)
		if isStart && root == "" {
			root = start.Name.Local
		}
	}
	if root == "" && wrong == nil {
		wrong = errors.New("it is empty")
	}
	// Without a root it cannot be told what the file was to be.
	isFeed = slices.Contains(roots, root) || root == ""
	return isFeed, wrong
}

func feeds(old, now *Site) (problems []Problem) {
	var before = map[string]error{}

	if old != nil {
		for file := range old.files {
			if strings.HasSuffix(file, ".xml") {
				isFeed, wrong := old.feedAt(file)
				if isFeed {
					before[file] = wrong
				}
			}
		}
	}
	add := func(file, message string, isNew bool) {
		p := NewProblem(Feeds, now.urlOf(file))
		p.URL, p.Message, p.New, p.Serious = now.urlOf(file), message, isNew, isNew
		problems = append(problems, p)
	}
	for file := range now.files {
		if !strings.HasSuffix(file, ".xml") {
			continue
		}
		isFeed, wrong := now.feedAt(file)
		was, existed := before[file]
		if isFeed && wrong != nil {
			add(file, "This feed or sitemap cannot be read: "+wrong.Error()+".", old != nil && (!existed || was == nil))
		}
	}
	for file, wrong := range before {
		found, _ := now.has(now.urlOf(file))
		if wrong == nil && !found && !gone(now, file) {
			add(file, "This feed or sitemap is online now, and would be gone.", true)
		}
	}
	return problems
}

// gone reports whether a feed went away together with the page that it is of,
// which is a problem of its own already.
func gone(now *Site, file string) bool {
	dir := path.Dir(file)
	return dir != "." && !now.files[path.Join(dir, "index.html")]
}

// broken finds pages in which a template left something behind.
func broken(old, now *Site) (problems []Problem) {
	before := map[string]bool{}
	signs := func(s *Site) (found map[string][]string) {
		found = map[string][]string{}
		for _, p := range s.pages {
			for _, sign := range p.broken {
				// A page can be about templates. In a URL the sign is never meant.
				if sign == noValue && slices.Contains(s.Mentions, sign) {
					continue
				}
				found[sign] = append(found[sign], p.url)
			}
		}
		return found
	}
	if old != nil {
		for sign, pages := range signs(old) {
			for _, url := range pages {
				before[sign+url] = true
			}
		}
	}
	for sign, pages := range signs(now) {
		for _, isNew := range []bool{true, false} {
			some := slices.DeleteFunc(slices.Clone(pages), func(url string) bool { return (old != nil && !before[sign+url]) != isNew })
			if len(some) == 0 {
				continue
			}
			p := NewProblem(Template, sign)
			p.New, p.Serious = isNew, isNew
			now.at(&p, some)
			p.Message = "A template left " + sign + " in this page" + others(len(some)-1) + "."
			problems = append(problems, p)
		}
	}
	return problems
}
