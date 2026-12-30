package sitecheck

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func build(t *testing.T, base string, files map[string]string, mentions ...string) *Site {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		name = filepath.Join(dir, name)
		err := os.MkdirAll(filepath.Dir(name), 0o755)
		if err == nil {
			err = os.WriteFile(name, []byte(text), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(Build{Public: dir, Base: base, Files: map[string]string{"/a/": "content/a.md", "/sub/a/": "content/a.md"}, Mentions: mentions})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func lines(problems []Problem) (lines []string) {
	Sort(problems)
	for _, p := range problems {
		mark := "old"
		if p.New {
			mark = "new"
		}
		if p.Serious {
			mark += "!"
		}
		lines = append(lines, strings.TrimSpace(fmt.Sprintf("%s %s %s %s", mark, p.Check, p.URL, p.Message)))
	}
	return lines
}

func check(t *testing.T, what string, got []Problem, want ...string) {
	t.Helper()
	if text := lines(got); !slices.Equal(text, want) {
		t.Errorf("%s:\n%s\nwant:\n%s", what, strings.Join(text, "\n"), strings.Join(want, "\n"))
	}
}

func TestLinks(t *testing.T) {
	good := map[string]string{
		"index.html": "home", "b/index.html": "b", "c.html": "c", "img/a b.png": "x", "img/é.png": "x", "style.css": "x", "_redirects": "# rules\n/old/* /b/ 301\n/item/:id /b/\nhttps://x.test/whole /b/\n",
	}
	for link, dead := range map[string]string{
		`<a href="/b/">`: "", `<a href="/b">`: "", `<a href="../b/#part">`: "", `<a href="#part">`: "", `<a href="?q=1">`: "", `<a href="/c">`: "", `<a href="/c.html">`: "",
		`<a href="https://x.test/b/">`: "", `<a href="//X.test/">`: "", `<a href="https://x.test">`: "", `<a href="https://other.test/none/">`: "", `<a href="mailto:a@x.test">`: "",
		`<a href="tel:1">`: "", `<a href="javascript:void(0)">`: "", `<a href="data:text/plain,x">`: "", `<img src="/img/a%20b.png">`: "", `<img src="/img/%C3%A9.png">`: "",
		`<img src=/img/a%20b.png srcset="/img/a%20b.png 1x, /img/%C3%A9.png 2x">`: "", `<img srcset="data:image/png;base64,AA, /b/ 2x">`: "",
		`<a href="/old/thing">`: "", `<a href="/item/7">`: "", `<a href="/whole/">`: "", `<link rel="preconnect" href="/none/">`: "",
		`<pre>&lt;a href="/none/"&gt;</pre>`: "", `<script>var a = '<a href="/none/">'</script>`: "", `<!-- <a href="/none/"> -->`: "",
		`<a href="/none/">`: "/none/", `<a href="none">`: "/a/none", `<a href="/b/none.png">`: "/b/none.png", `<img src="/style">`: "/style",
		`<img srcset="/img/a%20b.png 1x, /img/no.png 2x">`: "/img/no.png", `<video poster="/no.jpg">`: "/no.jpg", `<a href=" /none/ ">`: "/none/",
		`<a href="/item/7/8">`: "/item/7/8", `<a href="/c/">`: "",
	} {
		files := maps.Clone(good)
		files["a/index.html"] = "<!doctype html><title>A</title>" + link
		now := build(t, "https://x.test/", files)
		if link == `<a href="/c/">` {
			// Hosts differ in what they do with a slash after a file's name.
			dead = "/c/"
		}
		want := []string{}
		if dead != "" {
			want = []string{"old links /a/ It links to " + dead + ", and nothing is there."}
		}
		check(t, link, links(nil, now), want...)
	}
	// The site is in a folder of its host, and others have the rest.
	now := build(t, "https://x.test/sub/", map[string]string{"a/index.html": `<a href="/elsewhere/"><a href="/sub"><a href="/sub/none/">`, "index.html": ""})
	check(t, "in a folder", links(nil, now), "old links /sub/a/ It links to /sub/none/, and nothing is there.")
}

func TestNewAndOldLinks(t *testing.T) {
	dead := `<a href="/none/">`
	before := build(t, "https://x.test/", map[string]string{"a/index.html": dead, "b/index.html": "", "c/index.html": "", "gone/index.html": ""})
	now := build(t, "https://x.test/", map[string]string{"a/index.html": dead + `<a href="/gone/">`, "b/index.html": dead + `<a href="/gone/">`, "c/index.html": dead,
		"old/index.html": `<meta http-equiv="refresh" content="0; url=/none/"><link rel=canonical href="/none/">`})
	problems := links(before, now)
	check(t, "links", problems,
		"new! links /a/ It links to /gone/, and nothing is there. One other page does too.",
		"new! links /b/ It links to /none/, and nothing is there. One other page does too.",
		"old links /a/ It links to /none/, and nothing is there.")
	if problems[0].Path != "content/a.md" || problems[0].ID == problems[1].ID || problems[1].ID != problems[2].ID || len(problems[0].ID) != 16 {
		t.Errorf("%+v", problems)
	}
	if again := links(before, now); lines(again)[0] != lines(problems)[0] || again[0].ID != problems[0].ID {
		t.Error("the id is not the same the next time")
	}
	check(t, "nothing changed", Compare(now, now), "old links /a/ It links to /gone/, and nothing is there. One other page does too.",
		"old links /a/ It links to /none/, and nothing is there. 2 other pages do too.")
}

func TestLostURLs(t *testing.T) {
	before := build(t, "https://x.test/", map[string]string{"a/index.html": "", "b/index.html": "", "c.html": "", "d/index.html": "", "e/index.html": "", "tags/x/page/2/index.html": "",
		"picture.png": "", "css/site.0123456789abcdef0123.css": "", "p_hu_12ab.png": "", "index.xml": "<rss/>", "_redirects": ""})
	now := build(t, "https://x.test/", map[string]string{"b.html": "", "c/index.html": "", "_redirects": "/d /b 301\n",
		"e/index.html": `<meta http-equiv="refresh" content="0; url=/b/">`, "index.xml": "<rss/>"})
	check(t, "lost", lost(before, now), "new! lost_urls /a/ This page is online now, and would be gone, without a redirect that Javert can see.",
		"new! lost_urls /b/ This page is online now, and would be gone, without a redirect that Javert can see.",
		"new! lost_urls /c.html This page is online now, and would be gone, without a redirect that Javert can see.", "new lost_urls /picture.png This file is online now, and would be gone.")
	check(t, "no live version", lost(nil, now))
}

func TestFeeds(t *testing.T) {
	const rss = "<?xml version=\"1.0\" encoding=\"utf-8\"?><rss><channel><title>x</title></channel></rss>"
	before := build(t, "https://x.test/", map[string]string{"index.xml": rss, "sitemap.xml": "<urlset></urlset>", "posts/index.xml": rss, "posts/index.html": "", "bad.xml": "<feed>",
		"other.xml": "<thing>", "tags/index.xml": rss, "tags/index.html": ""})
	now := build(t, "https://x.test/", map[string]string{"index.xml": strings.Replace(rss, "x</title>", "a & b</title>", 1), "bad.xml": "<feed>", "other.xml": "<thing><",
		"tags/index.html": "", "empty.xml": "", "latin.xml": "<?xml version=\"1.0\" encoding=\"iso-8859-1\"?><rss>\xe9</rss>"})
	got := lines(feeds(before, now))
	for i := range got {
		got[i], _, _ = strings.Cut(got[i], ": ")
	}
	want := []string{"new! feeds /empty.xml This feed or sitemap cannot be read", "new! feeds /index.xml This feed or sitemap cannot be read",
		"new! feeds /sitemap.xml This feed or sitemap is online now, and would be gone.", "new! feeds /tags/index.xml This feed or sitemap is online now, and would be gone.",
		"old feeds /bad.xml This feed or sitemap cannot be read"}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestTemplates(t *testing.T) {
	for text, want := range map[string][]string{
		"<p>&lt;no value&gt; comments</p>": {noValue}, "<p><no value></p>": nil, `<img alt="&lt;no value&gt;">`: {noValue}, `<a href="#ZgotmplZ">`: {unsafe},
		`<p style="color: ZgotmplZ">`: {unsafe}, "<p>What is ZgotmplZ?</p>": nil, "<code>&lt;no value&gt;</code>": nil, "<pre><code>a</code> &lt;no value&gt;</pre>": nil,
		"<pre>x</pre>&lt;no value&gt;": {noValue}, "<script>'<no value>'</script>": nil, "<title>&lt;no value&gt;</title>": {noValue}, "no value": nil,
	} {
		if got := readPage("/", []byte(text)).broken; !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", text, got, want)
		}
	}
	pages := map[string]string{"a/index.html": "&lt;no value&gt;", "b/index.html": `&lt;no value&gt;<a href="#ZgotmplZ">`}
	before := build(t, "https://x.test/", map[string]string{"b/index.html": "&lt;no value&gt;", "a/index.html": ""})
	check(t, "templates", broken(before, build(t, "https://x.test/", pages)), "new! template /a/ A template left <no value> in this page.",
		"new! template /b/ A template left ZgotmplZ in this page.", "old template /b/ A template left <no value> in this page.")
	// A post about templates is on this site, and lists quote it.
	check(t, "a site about templates", broken(before, build(t, "https://x.test/", pages, noValue, unsafe)), "new! template /b/ A template left ZgotmplZ in this page.")
}
