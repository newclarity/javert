package sitecheck

import (
	"encoding/xml"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// The checks that only give advice.
const (
	Sitemap      = "sitemap"
	Images       = "images"
	LargeImages  = "large_images"
	Descriptions = "descriptions"
	// Hugo is for Hugo's own warnings.
	Hugo = "hugo"
)

// largeImage is more than a page should make a reader wait for.
const largeImage = 1 << 20

var imageExts = []string{".jpg", ".jpeg", ".png", ".gif", ".webp", ".avif", ".bmp", ".tif", ".tiff"}

// advise finds what could be better. None of it is serious.
func advise(old, now *Site) (problems []Problem) {
	before := map[string]bool{}
	if old != nil {
		for _, p := range old.advice() {
			before[p.ID] = true
		}
	}
	problems = now.advice()
	for i := range problems {
		problems[i].New = old != nil && !before[problems[i].ID]
	}
	return problems
}

func (s *Site) advice() []Problem {
	return slices.Concat(s.sitemapAdvice(), s.imageAdvice(), s.descriptionAdvice())
}

// about returns a problem of the page or file at a URL.
func (s *Site) about(check, url, message string) (p Problem) {
	p = NewProblem(check, url+"\n"+message)
	p.URL, p.Path, p.Message = url, s.Files[url], message
	return p
}

// indexed reports whether search engines should have a page.
func (p *page) indexed() bool { return !p.forward && !p.noindex }

func (s *Site) sitemapAdvice() (problems []Problem) {
	var maps, listed int
	var left []Problem

	pages := map[string]*page{}
	for _, p := range s.pages {
		pages[p.url] = p
	}
	for file := range s.files {
		if !strings.HasSuffix(file, ".xml") {
			continue
		}
		locs, isMap := s.locations(file)
		if !isMap {
			continue
		}
		maps++
		for _, loc := range locs {
			at, ok := s.target(s.base, loc)
			if !ok {
				problems = append(problems, s.about(Sitemap, s.urlOf(file), "The sitemap lists "+loc+", which is not on this site."))
				continue
			}
			found, inside := s.has(at)
			p := pages[at]
			if p != nil {
				listed++
			}
			switch {
			case inside && !found:
				problems = append(problems, s.about(Sitemap, at, "The sitemap lists this address, and nothing is there."))
			case p == nil:
			case p.forward:
				problems = append(problems, s.about(Sitemap, at, "The sitemap lists this page, which only leads to another one."))
			case p.noindex:
				left = append(left, s.about(Sitemap, at, "The sitemap lists this page, which tells search engines to leave it out."))
			case p.canonical != "":
				to, isHere := s.target(at, p.canonical)
				if !isHere || to != at {
					problems = append(problems, s.about(Sitemap, at, "The sitemap lists this page, which names "+p.canonical+" as the real one."))
				}
			}
		}
	}
	if len(left) < listed {
		// Otherwise the whole site is to stay out of search engines.
		problems = append(problems, left...)
	}
	if maps > 0 && s.files[robotsFile] {
		data, err := os.ReadFile(filepath.Join(s.Public, robotsFile))
		if err == nil && !strings.Contains(strings.ToLower(string(data)), "sitemap:") {
			problems = append(problems, s.about(Sitemap, s.urlOf(robotsFile), "This file does not say where the sitemap is."))
		}
	}
	return problems
}

const robotsFile = "robots.txt"

// locations returns the pages that a sitemap lists.
func (s *Site) locations(file string) (locs []string, isMap bool) {
	var m struct {
		XMLName xml.Name
		URLs    []struct {
			Loc string `xml:"loc"`
		} `xml:"url"`
	}
	data, err := os.ReadFile(filepath.Join(s.Public, filepath.FromSlash(file)))
	if err != nil || xml.Unmarshal(data, &m) != nil || m.XMLName.Local != "urlset" {
		// One that cannot be read is the feeds check's affair.
		return nil, false
	}
	for _, u := range m.URLs {
		locs = append(locs, strings.TrimSpace(u.Loc))
	}
	return locs, true
}

func (s *Site) imageAdvice() (problems []Problem) {
	for _, p := range s.pages {
		switch {
		case p.undescribed == 1:
			problems = append(problems, s.about(Images, p.url, "An image in this page has no description (alt text)."))
		case p.undescribed > 1:
			problems = append(problems, s.about(Images, p.url, fmt.Sprintf("%d images in this page have no description (alt text).", p.undescribed)))
		}
	}
	for file := range s.files {
		if !slices.Contains(imageExts, strings.ToLower(path.Ext(file))) {
			continue
		}
		info, err := os.Stat(filepath.Join(s.Public, filepath.FromSlash(file)))
		if err == nil && info.Size() > largeImage {
			problems = append(problems, s.about(LargeImages, s.urlOf(file), fmt.Sprintf("This image is %.1f MB, which is slow to load.", float64(info.Size())/(1<<20))))
		}
	}
	return problems
}

// descriptionAdvice looks only at pages with a content file, since the user
// can give those a description.
func (s *Site) descriptionAdvice() (problems []Problem) {
	same := map[string][]string{}
	for _, p := range s.pages {
		if !p.indexed() || s.Files[p.url] == "" {
			continue
		}
		if p.description == "" {
			problems = append(problems, s.about(Descriptions, p.url, "This page has no description for search engines."))
			continue
		}
		same[p.description] = append(same[p.description], p.url)
	}
	for description, pages := range same {
		if len(pages) < 2 {
			continue
		}
		p := NewProblem(Descriptions, description)
		s.at(&p, pages)
		p.Message = fmt.Sprintf("%d pages have the same description for search engines as this one.", len(pages)-1)
		if len(pages) == 2 {
			p.Message = "Another page has the same description for search engines as this one."
		}
		problems = append(problems, p)
	}
	return problems
}
