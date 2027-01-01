// Package sitecheck finds what is wrong with a site that Hugo has built. It
// looks only at files, and compares two builds, so that a change can be told
// from what was there before. It knows nothing about any one site.
package sitecheck

import (
	"bufio"
	"bytes"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"
)

// Build is a site as Hugo has built it.
type Build struct {
	// Public is the folder with it, and Base the site's base URL.
	Public, Base string
	// Files has the content file of a page, by the page's URL, as a path that
	// starts at the host.
	Files map[string]string
	// Mentions are the texts that a broken template leaves behind and that the
	// site's own content has too, so that they mean nothing in a page.
	Mentions []string
}

// page is what the checks need from one page of HTML.
type page struct {
	url  string
	refs []string
	// forward is set if the page only leads to another one, and to is where.
	forward bool
	to      string
	// broken are the texts of a broken template in it.
	broken []string
	// description, canonical and noindex are for search engines.
	description, canonical string
	noindex                bool
	// undescribed counts the images without an alt attribute. An empty one says
	// that an image is only decoration.
	undescribed int
}

// Site is a build that was read.
type Site struct {
	Build
	host string
	// base is the path of the base URL, with a slash at the end.
	base  string
	pages []*page
	// files has every file, by its path from Public with slashes.
	files     map[string]bool
	redirects []redirect
}

// Open reads a build.
func Open(b Build) (s *Site, err error) {
	var u *url.URL

	s = &Site{Build: b, base: "/", files: map[string]bool{}}
	u, err = url.Parse(b.Base)
	if err != nil {
		goto end
	}
	s.host = strings.ToLower(u.Host)
	if strings.Trim(u.Path, "/") != "" {
		s.base = "/" + strings.Trim(u.Path, "/") + "/"
	}
	err = filepath.WalkDir(b.Public, func(name string, e fs.DirEntry, err error) error {
		var rel string
		var data []byte

		if err != nil || !e.Type().IsRegular() {
			return err
		}
		rel, err = filepath.Rel(b.Public, name)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		s.files[rel] = true
		if isPage(rel) {
			data, err = os.ReadFile(name)
			if err == nil {
				s.pages = append(s.pages, readPage(s.urlOf(rel), data))
			}
		}
		return err
	})
	if err != nil {
		goto end
	}
	s.redirects, err = readRedirects(filepath.Join(b.Public, redirectsFile))
end:
	if err != nil {
		err = NewErr(ErrReading, "folder", b.Public, err)
	}
	return s, err
}

func isPage(file string) bool {
	return slices.Contains([]string{".html", ".htm"}, strings.ToLower(path.Ext(file)))
}

// urlOf returns the path that a file is at on the host.
func (s *Site) urlOf(file string) string {
	if path.Base(file) == "index.html" {
		file = strings.TrimSuffix(file, "index.html")
	}
	return s.base + file
}

// has reports whether there is something at a path on the site's host, as the
// usual hosts of static sites serve it. inside is false if the path is not in
// the folder of this site, and then nothing is known about it.
func (s *Site) has(at string) (found, inside bool) {
	var rel string

	if at+"/" == s.base {
		at = s.base
	}
	rel, inside = strings.CutPrefix(at, s.base)
	if !inside {
		goto end
	}
	rel = strings.TrimPrefix(path.Clean("/"+rel), "/")
	found = s.files[path.Join(rel, "index.html")] || !strings.HasSuffix(at, "/") && (s.files[rel] || s.files[rel+".html"]) || s.redirected(at)
end:
	return found, inside
}

// Has reports whether there is something at a path on the site's host. A
// redirect counts.
func (s *Site) Has(at string) bool {
	found, _ := s.has(at)
	return found
}

// The texts that a template leaves in a page when it goes wrong.
const (
	// unsafe replaces a URL or a style that a template may not make.
	unsafe  = "ZgotmplZ"
	noValue = "<no value>"
)

// Broken are the texts to look for in the site's own content; see Mentions.
var Broken = []string{noValue, unsafe}

// linkAttributes are those with a URL, by element. The empty name is for any.
var linkAttributes = map[string][]string{
	"a": {"href"}, "area": {"href"}, "link": {"href"}, "img": {"src", "srcset"}, "source": {"src", "srcset"}, "script": {"src"},
	"iframe": {"src"}, "video": {"src", "poster"}, "audio": {"src"}, "track": {"src"}, "embed": {"src"}, "object": {"data"}, "input": {"src"},
}

// quoting are the elements whose text shows code. What is in it is meant.
var quoting = []string{"code", "pre", "samp", "kbd", "textarea", "script", "template"}

// hints are links that a browser does not follow as pages or files.
var hints = []string{"preconnect", "dns-prefetch"}

func readPage(at string, data []byte) (p *page) {
	var depth int

	p = &page{url: at}
	z := html.NewTokenizer(bufio.NewReader(bytes.NewReader(data)))
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			// The end, or as far as it can be read. Browsers are as lenient.
			break
		}
		t := z.Token()
		quotes := slices.Contains(quoting, t.Data)
		switch kind {
		case html.StartTagToken, html.SelfClosingTagToken:
			if quotes && kind == html.StartTagToken {
				depth++
			}
			p.element(t)
		case html.EndTagToken:
			if quotes && depth > 0 {
				depth--
			}
		case html.TextToken:
			if depth == 0 {
				p.look(t.Data, noValue)
			}
		}
	}
	return p
}

func (p *page) look(text, sign string) {
	if strings.Contains(text, sign) && !slices.Contains(p.broken, sign) {
		p.broken = append(p.broken, sign)
	}
}

func (p *page) element(t html.Token) {
	attribute := func(name string) (value string) {
		for _, a := range t.Attr {
			if a.Key == name {
				value = a.Val
			}
		}
		return value
	}
	for _, a := range t.Attr {
		if a.Key == "href" || a.Key == "src" || a.Key == "srcset" || a.Key == "style" || a.Key == "action" {
			p.look(a.Val, unsafe)
		}
		p.look(a.Val, noValue)
	}
	switch t.Data {
	case "meta":
		p.meta(attribute)
	case "img":
		decoration := slices.Contains([]string{"presentation", "none"}, attribute("role")) || attribute("aria-hidden") == "true"
		if !decoration && !slices.ContainsFunc(t.Attr, func(a html.Attribute) bool { return a.Key == "alt" }) {
			p.undescribed++
		}
	case "link":
		if strings.EqualFold(attribute("rel"), "canonical") {
			p.canonical = attribute("href")
		}
	}
	if t.Data == "link" && slices.ContainsFunc(strings.Fields(attribute("rel")), func(rel string) bool { return slices.Contains(hints, strings.ToLower(rel)) }) {
		return
	}
	for _, name := range linkAttributes[t.Data] {
		value := attribute(name)
		switch {
		case value == "":
		case name == "srcset":
			p.refs = append(p.refs, sources(value)...)
		default:
			p.refs = append(p.refs, value)
		}
	}
}

func (p *page) meta(attribute func(name string) string) {
	content := attribute("content")
	switch {
	case strings.EqualFold(attribute("http-equiv"), "refresh"):
		p.forward = true
		_, p.to, _ = strings.Cut(content, "=")
	case strings.EqualFold(attribute("name"), "description"):
		p.description = strings.Join(strings.Fields(content), " ")
	case strings.EqualFold(attribute("name"), "robots"):
		p.noindex = p.noindex || strings.Contains(strings.ToLower(content), "noindex")
	}
}

// sources returns the URLs in a srcset. A URL can have commas, but not at its
// end.
func sources(set string) (urls []string) {
	for set = strings.TrimLeft(set, " \t\n\r\f,"); set != ""; set = strings.TrimLeft(set, " \t\n\r\f,") {
		end := strings.IndexAny(set, " \t\n\r\f")
		if end < 0 {
			end = len(set)
		}
		source := set[:end]
		set = set[end:]
		if trimmed := strings.TrimRight(source, ","); trimmed != source {
			source = trimmed
		} else {
			_, set, _ = strings.Cut(set, ",")
		}
		if !strings.HasPrefix(source, "data:") {
			urls = append(urls, source)
		}
	}
	return urls
}

// target returns the path on the site's host that a link in a page leads to.
// ok is false if it leads elsewhere.
func (s *Site) target(from, link string) (at string, ok bool) {
	var to *url.URL

	page := &url.URL{Scheme: "https", Host: s.host, Path: from}
	link = strings.TrimSpace(link)
	u, err := url.Parse(link)
	if err != nil {
		goto end
	}
	to = page.ResolveReference(u)
	ok = (to.Scheme == "https" || to.Scheme == "http") && strings.EqualFold(to.Host, s.host) && u.Opaque == ""
	// A link to a place in the same page needs no file.
	ok = ok && (u.Path != "" || u.Host != "")
	at = to.Path
	if at == "" {
		at = "/"
	}
end:
	return at, ok
}

// External returns the links to other sites, without the part after #, and the
// pages that have each, in order.
func (s *Site) External() (links map[string][]string) {
	links = map[string][]string{}
	for _, p := range s.pages {
		for _, ref := range p.refs {
			from := &url.URL{Scheme: "https", Host: s.host, Path: p.url}
			u, err := url.Parse(strings.TrimSpace(ref))
			if err != nil {
				continue
			}
			to := from.ResolveReference(u)
			// A name or password in a link is not for Javert to use.
			if to.Scheme != "https" && to.Scheme != "http" || to.Host == "" || strings.EqualFold(to.Host, s.host) || to.User != nil {
				continue
			}
			to.Fragment, to.RawFragment = "", ""
			at := to.String()
			if !slices.Contains(links[at], p.url) {
				links[at] = append(links[at], p.url)
			}
		}
	}
	for _, pages := range links {
		slices.Sort(pages)
	}
	return links
}

// redirect is a rule that the host applies.
type redirect struct {
	from *regexp.Regexp
	// start and to are as they are written. to is "" if it depends on the
	// address.
	start, to string
}

// redirectsFile is where several hosts of static sites look for rules.
const redirectsFile = "_redirects"

// readRedirects reads the old addresses in a file of rules. Conditions such as
// a country are left out of account, as the address then works for some.
func readRedirects(file string) (rules []redirect, err error) {
	var data []byte

	data, err = os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
		goto end
	}
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		if len(fields) < 2 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		from := fields[0]
		u, parseErr := url.Parse(from)
		if parseErr == nil && u.Host != "" {
			from = u.Path
		}
		plain, parseErr := url.PathUnescape(from)
		if parseErr == nil {
			from = plain
		}
		pattern := regexp.QuoteMeta(strings.TrimSuffix(from, "/"))
		pattern = strings.ReplaceAll(pattern, `\*`, `.*`)
		pattern = placeholder.ReplaceAllString(pattern, `[^/]+`)
		rule := redirect{from: regexp.MustCompile(`^` + pattern + `/?$`), start: from, to: fields[1]}
		if strings.Contains(from+rule.to, "*") || strings.Contains(from, "/:") || strings.Contains(rule.to, "/:") {
			rule.to = ""
		}
		rules = append(rules, rule)
	}
end:
	return rules, err
}

var placeholder = regexp.MustCompile(`:[A-Za-z]\w*`)

func (s *Site) redirected(at string) bool {
	return slices.ContainsFunc(s.redirects, func(r redirect) bool { return r.from.MatchString(at) })
}
