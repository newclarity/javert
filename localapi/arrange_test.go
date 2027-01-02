package localapi

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// listed returns the sites in order; archived ones are in brackets.
func (p *paired) listed() (names string) {
	p.t.Helper()
	for _, item := range p.do("GET", "/sites").items() {
		name := item.(object)["name"].(string)
		if item.(object)["archived"].(bool) {
			name = "[" + name + "]"
		}
		names += " " + name
	}
	return strings.TrimSpace(names)
}

func TestArrangeSites(t *testing.T) {
	folder := newTestFolder(t)
	s := startService(t, folder)
	for _, name := range []string{"c", "a", "b"} {
		s.addSite(name, map[string]string{"hugo.yaml": "title: Site " + name + "\n", "content/one.md": "---\ntitle: One\n---\n"})
	}
	p := s.pair(s.newCode(), extension)
	for _, name := range []string{"a", "b", "c"} {
		p.waitFor(name, ready)
	}
	for _, step := range []struct {
		site, body string
		status     int
		want       string
	}{
		{"b", `{"before":"c"}`, 200, "b c a"},
		{"b", `{"before":null}`, 200, "c a b"},
		{"a", `{"before":"a"}`, 200, "c a b"},
		{"a", `{}`, 200, "c a b"},
		{"c", `{"archived":true}`, 200, "[c] a b"},
		{"b", `{"archived":true,"before":"a"}`, 200, "[c] [b] a"},
		{"b", `{"archived":false}`, 200, "[c] b a"},
		{"b", `{"before":"none"}`, 400, "[c] b a"},
		{"b", `{"before":""}`, 400, "[c] b a"},
		{"b", `{"folder":"/"}`, 400, "[c] b a"},
		{"b", `{"name":"x"}`, 400, "[c] b a"},
		{"none", `{"archived":true}`, 404, "[c] b a"},
	} {
		r := p.with("PATCH", "/sites/"+step.site, step.body)
		if got := p.listed(); r.StatusCode != step.status || got != step.want {
			t.Errorf("%s %s: %d, %s, want %s", step.site, step.body, r.StatusCode, got, step.want)
		}
	}
	s.addSite("0", map[string]string{"hugo.yaml": "title: New\n"})
	if got := p.listed(); got != "[c] b a 0" {
		t.Errorf("a new site is not the last: %s", got)
	}
	if r := p.do("GET", "/sites/c"); !ready(r) {
		t.Errorf("archiving a site that is in use closed it: %s", r.text)
	}
	s.stop()

	// An archived site costs nothing until someone opens it.
	s = startService(t, folder)
	p = s.pair(s.newCode(), extension)
	item := func(query string) object {
		items := p.do("GET", "/sites"+query).items()
		return items[slices.IndexFunc(items, func(i any) bool { return i.(object)["name"] == "c" })].(object)
	}
	p.waitFor("a", ready)
	c := item("?thumbnails=true")
	if c["state"] != "asleep" || c["title"] != "Site c" || c["thumbnail"].(object)["state"] != "unavailable" {
		t.Errorf("the archived site after a restart: %v", c)
	}
	p.want(p.do("GET", "/sites/c/thumbnail"), 404, CodeNotFound)
	p.want(p.with("PATCH", "/sites/c", `{"before":null}`), 200, "")
	time.Sleep(200 * time.Millisecond)
	if c = item(""); c["state"] != "asleep" || strings.Contains(s.logged.String(), "site=c") {
		t.Errorf("looking at it opened it: %v", c)
	}
	p.waitFor("c", ready)
	if c = item(""); c["archived"] != true || c["pages"] != 1.0 {
		t.Errorf("the archived site once it is open: %v", c)
	}
	s.stop()

	// Making it active loads it.
	s = startService(t, folder)
	p = s.pair(s.newCode(), extension)
	p.want(p.with("PATCH", "/sites/c", `{"archived":false}`), 200, "")
	for end := time.Now().Add(20 * time.Second); item("")["state"] != "ready"; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("it is not loaded: %v", item(""))
		}
	}
}

func TestDisplay(t *testing.T) {
	folder := newTestFolder(t)
	s := startService(t, folder)
	p := s.pair(s.newCode(), extension)
	shows := func(r reply, view string, active, archived bool) {
		t.Helper()
		if r.StatusCode != 200 || r.json["sites_view"] != view || r.json["active_open"] != active || r.json["archived_open"] != archived {
			t.Errorf("got %d %s", r.StatusCode, r.text)
		}
	}
	shows(p.do("GET", "/display"), "list", true, false)
	shows(p.with("PATCH", "/display", `{"sites_view":"cards"}`), "cards", true, false)
	shows(p.with("PATCH", "/display", `{"archived_open":true}`), "cards", true, true)
	p.want(p.with("PATCH", "/display", `{"sites_view":"heap"}`), 400, CodeBadRequest)
	p.want(p.with("PATCH", "/display", `{"other":1}`), 400, CodeBadRequest)
	s.stop()
	s = startService(t, folder)
	p = s.pair(s.newCode(), extension)
	shows(p.do("GET", "/display"), "cards", true, true)
	info, err := os.Stat(filepath.Join(string(folder.Dir()), string(displayFile)))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file: %v, %v", info, err)
	}
}

func TestPostsAndPages(t *testing.T) {
	s := startService(t, newTestFolder(t))
	s.addSite("ice", map[string]string{
		"hugo.yaml":               "title: Ice\n",
		"content/about.md":        "---\ntitle: About\n---\n",
		"content/pages/one.md":    "---\ntitle: One\n---\n",
		"content/pages/old.md":    "---\ntitle: Old\narchived: true\n---\n",
		"content/pages/book.md":   "---\ntitle: Book\ntype: books\n---\n",
		"content/news/two.md":     "---\ntitle: Two\n---\n",
		"content/news/three.md":   "---\ntitle: Three\ntype: page\n---\n",
		"content/pages/_index.md": "---\ntitle: All\n---\n",
	})
	p := s.pair(s.newCode(), extension)
	p.waitFor("ice", ready)
	item := p.do("GET", "/sites").items()[0].(object)
	if item["posts"] != 2.0 || item["pages"] != 3.0 {
		t.Errorf("counted %v", item)
	}
	for query, want := range map[string]string{"true": "Book Two", "false": "About One Three"} {
		titles := ""
		for _, page := range p.do("GET", "/sites/ice/pages?kind=page&archived=false&sort=title&is_post="+query).items() {
			titles += " " + page.(object)["title"].(string)
		}
		if strings.TrimSpace(titles) != want {
			t.Errorf("is_post=%s: %s, want %s", query, titles, want)
		}
	}
	for path, want := range map[string]int{"content/news/two.md": 1, "content/news/tw": 0} {
		if got := p.do("GET", "/sites/ice/pages?path="+path).items(); len(got) != want {
			t.Errorf("path=%s: %v", path, got)
		}
	}
}
