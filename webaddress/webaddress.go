// Package webaddress reads the address that a browser shows, and tells where
// on a site it leads. It knows the site's hosts and how Hugo writes URLs, but
// not which pages there are.
package webaddress

import (
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
)

const (
	localName = "localhost"
	indexName = "index.html"
)

// pageSuffixes are the ends of names under which Hugo writes a page. Anything
// else with a dot is a feed, an image, the sitemap and so on.
var pageSuffixes = []string{"", ".html", ".htm"}

// Site is what has to be known about a site to read its addresses.
type Site struct {
	// BaseURL is Hugo's.
	BaseURL string
	// LiveURLs are others where the site is, too.
	LiveURLs []string
	// PagerPath is the part of an address before the number of a list's later
	// parts, as in /news/page/2/.
	PagerPath string
}

// Place is where on a site an address leads.
type Place struct {
	// Paths are the ways in which Hugo may write the page's URL, the likeliest
	// first.
	Paths []string
	// ListPaths are the same for the list that the address is a later part of,
	// if it looks like one.
	ListPaths []string
	// IsFile reports whether the name is that of something other than a page.
	IsFile bool
}

// Find returns where an address leads. ok is false if it is not on the site.
// An address on this computer may be a preview, and counts as any site's.
func (s Site) Find(address string) (p Place, ok bool) {
	var where string
	var number *regexp.Regexp
	var match []string

	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		goto end
	}
	where, ok = s.onSite(u)
	if !ok {
		goto end
	}
	p.IsFile = !slices.Contains(pageSuffixes, strings.ToLower(path.Ext(where)))
	p.Paths = spellings(where)
	number = regexp.MustCompile(`^(.*/)` + regexp.QuoteMeta(s.PagerPath) + `/[0-9]+(/|/index\.html)?$`)
	match = number.FindStringSubmatch(where)
	if s.PagerPath != "" && match != nil {
		p.ListPaths = spellings(match[1])
	}
end:
	return p, ok
}

// onSite returns the path that Hugo gives the page: below the folder of the
// base URL, wherever the site is that the address is on.
func (s Site) onSite(u *url.URL) (where string, ok bool) {
	var home, base *url.URL
	var below string
	var err error

	where = cleaned(u.Path)
	if isLocal(u) {
		ok = true
		goto end
	}
	base, err = url.Parse(s.BaseURL)
	if err != nil {
		base = &url.URL{}
	}
	for _, live := range append([]string{s.BaseURL}, s.LiveURLs...) {
		home, err = url.Parse(live)
		if err != nil || home.Host == "" || !sameHost(home, u) {
			continue
		}
		below, ok = strings.CutPrefix(where, folder(home.Path))
		if !ok && where+"/" == folder(home.Path) {
			below, ok = "", true
		}
		if ok {
			where = folder(base.Path) + below
			break
		}
	}
end:
	return where, ok
}

// cleaned removes what a path says twice, but keeps a slash at the end.
func cleaned(name string) (clean string) {
	clean = path.Clean("/" + name)
	if strings.HasSuffix(name, "/") && clean != "/" {
		clean += "/"
	}
	return clean
}

// folder returns a path with a slash at both ends.
func folder(name string) (dir string) {
	dir = cleaned(name)
	if !strings.HasSuffix(dir, "/") {
		dir += "/"
	}
	return dir
}

func isLocal(u *url.URL) (local bool) {
	name := strings.ToLower(u.Hostname())
	local = name == localName
	if !local {
		addr, err := netip.ParseAddr(name)
		local = err == nil && addr.IsLoopback()
	}
	return local
}

// sameHost compares host and port. The scheme does not matter, as many sites
// answer to both.
func sameHost(a, b *url.URL) bool {
	return strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

func port(u *url.URL) (number string) {
	number = u.Port()
	if u.Scheme == "http" && number == "80" || u.Scheme == "https" && number == "443" {
		number = ""
	}
	return number
}

// spellings returns the ways to write a path, escaped as Hugo does: with a
// slash at the end or without, and with the name of the file in the folder or
// without.
func spellings(where string) (paths []string) {
	add := func(name string) {
		escaped := (&url.URL{Path: name}).EscapedPath()
		if !slices.Contains(paths, escaped) {
			paths = append(paths, escaped)
		}
	}
	add(where)
	short, isIndex := strings.CutSuffix(where, "/"+indexName)
	if isIndex {
		add(short + "/")
		add(short)
	}
	short, isFolder := strings.CutSuffix(where, "/")
	switch {
	case isFolder && short != "":
		add(short)
		add(short + ".html")
	case !isFolder:
		add(where + "/")
	}
	// Hugo writes most paths in lowercase, and some hosts take either.
	lower := strings.ToLower(where)
	if lower != where {
		paths = append(paths, spellings(lower)...)
	}
	return paths
}
