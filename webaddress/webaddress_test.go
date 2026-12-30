package webaddress

import (
	"slices"
	"testing"
)

func TestFind(t *testing.T) {
	plain := Site{BaseURL: "https://made.test/", LiveURLs: []string{"https://www.made.test", "https://pages.test/made/"}, PagerPath: "page"}
	below := Site{BaseURL: "https://made.test/sub/", LiveURLs: []string{"https://www.made.test/"}, PagerPath: "seite"}
	for _, test := range []struct {
		name    string
		site    Site
		address string
		// first is the likeliest path, and also another that must be there.
		first, also string
	}{
		{"as it is", plain, "https://made.test/news/one/", "/news/one/", ""},
		{"the home page", plain, "https://made.test", "/", ""},
		{"with a query and a fragment", plain, "https://made.test/news/one/?utm=1&url=/x/#part", "/news/one/", ""},
		{"without the last slash", plain, "https://made.test/news/one", "/news/one", "/news/one/"},
		{"with the file's name", plain, "https://made.test/news/one/index.html", "/news/one/index.html", "/news/one/"},
		{"the home page's file", plain, "https://made.test/index.html", "/index.html", "/"},
		{"another scheme", plain, "http://made.test/a/", "/a/", ""},
		{"the usual port", plain, "https://made.test:443/a/", "/a/", ""},
		{"capitals", plain, "https://MADE.test/News/One/", "/News/One/", "/news/one/"},
		{"another host", plain, "https://www.made.test/a/", "/a/", ""},
		{"a host with a folder", plain, "https://pages.test/made/a/", "/a/", ""},
		{"that folder itself", plain, "https://pages.test/made", "/", ""},
		{"a preview", plain, "http://localhost:51234/a/", "/a/", ""},
		{"a preview by number", plain, "http://127.0.0.1:1313/a/", "/a/", ""},
		{"escaped as a browser does", plain, "https://made.test/gr%C3%B6%C3%9Fe-1/", "/gr%C3%B6%C3%9Fe-1/", ""},
		{"escaped in lowercase", plain, "https://made.test/gr%c3%b6%c3%9fe-1/", "/gr%C3%B6%C3%9Fe-1/", ""},
		{"not escaped", plain, "https://made.test/größe-1/", "/gr%C3%B6%C3%9Fe-1/", ""},
		{"two slashes", plain, "https://made.test//news//one/", "/news/one/", ""},
		{"a base with a folder", below, "https://made.test/sub/a/", "/sub/a/", ""},
		{"elsewhere without it", below, "https://www.made.test/a/", "/sub/a/", ""},
		{"a preview keeps it", below, "http://localhost:1313/sub/a/", "/sub/a/", ""},
	} {
		p, ok := test.site.Find(test.address)
		if !ok || p.Paths[0] != test.first || test.also != "" && !slices.Contains(p.Paths, test.also) || p.IsFile || p.ListPaths != nil {
			t.Errorf("%s: %s gives %+v, %v", test.name, test.address, p, ok)
		}
	}
	for _, address := range []string{"", "/news/", "https://other.test/", "https://made.test.evil.test/", "https://made.test:8443/", "https://pages.test/other/",
		"https://pages.test/madex/", "ftp://made.test/", "file:///made.test/", "chrome://made.test/", "https://user@evil.test/made.test/", "https://%zz/"} {
		p, ok := plain.Find(address)
		if ok {
			t.Errorf("%s is on the site: %+v", address, p)
		}
	}
	if _, ok := below.Find("https://made.test/a/"); ok {
		t.Error("what is beside the base URL's folder is on the site")
	}
	if _, ok := (Site{}).Find("https://made.test/"); ok {
		t.Error("a site without a base URL has an address")
	}
}

func TestFindListsAndFiles(t *testing.T) {
	site := Site{BaseURL: "https://made.test/", PagerPath: "page"}
	for address, list := range map[string]string{
		"https://made.test/news/page/2/":           "/news/",
		"https://made.test/page/12":                "/",
		"https://made.test/news/page/2/index.html": "/news/",
	} {
		p, ok := site.Find(address)
		if !ok || len(p.ListPaths) == 0 || p.ListPaths[0] != list {
			t.Errorf("%s gives %+v, %v", address, p, ok)
		}
	}
	for _, address := range []string{"https://made.test/news/page/", "https://made.test/news/page/two/", "https://made.test/homepage/2/"} {
		p, _ := site.Find(address)
		if p.ListPaths != nil {
			t.Errorf("%s gives %+v", address, p)
		}
	}
	for address, isFile := range map[string]bool{
		"https://made.test/index.xml": true, "https://made.test/sitemap.xml": true, "https://made.test/a/b.PNG": true,
		"https://made.test/a.html": false, "https://made.test/a/": false,
	} {
		p, _ := site.Find(address)
		if p.IsFile != isFile {
			t.Errorf("%s: a file is %v", address, p.IsFile)
		}
	}
}
