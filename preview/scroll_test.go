package preview

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const tag = `<script src="/_javert/scroll.js" nonce="N"></script>`

func TestScriptGoesInEveryKindOfPage(t *testing.T) {
	for given, want := range map[string]string{
		`<!doctype html><html><head><meta charset=utf-8></head><body>x</body></html>`:   `<!doctype html><html><head>` + tag + `<meta charset=utf-8></head><body>x</body></html>`,
		`<!DOCTYPE html><HTML lang="en"><HEAD prefix="og: x"><title>t</title><header>h`: `<!DOCTYPE html><HTML lang="en"><HEAD prefix="og: x">` + tag + `<title>t</title><header>h`,
		`<!doctype html><html lang=en><body><header>x</header>`:                         `<!doctype html><html lang=en>` + tag + `<body><header>x</header>`,
		"<!-- made by x -->\n<!doctype html>\n<title>t</title>":                         "<!-- made by x -->\n<!doctype html>\n" + tag + "<title>t</title>",
		`just text`: tag + `just text`,
		``:          tag,
	} {
		if got := string(addScript([]byte(given), tag)); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

func TestPolicyAllowsOneMoreScript(t *testing.T) {
	const url = "http://localhost:1/_javert/scroll.js"
	for given, want := range map[string]string{
		"img-src 'self'":                              "img-src 'self'",
		"default-src 'self'; img-src *":               "default-src 'self'; img-src *; script-src-elem 'self' " + url,
		"default-src 'none'":                          "default-src 'none'; script-src-elem " + url,
		"script-src 'self' 'unsafe-inline'":           "script-src 'self' 'unsafe-inline' " + url,
		"default-src *; script-src 'none'":            "default-src *; script-src " + url,
		"script-src 'nonce-a' 'strict-dynamic'":       "script-src 'nonce-a' 'strict-dynamic' 'nonce-N'",
		"script-src 'self'; script-src-elem 'self' x": "script-src 'self'; script-src-elem 'self' x " + url,
		"default-src 'self', script-src 'none'":       "default-src 'self'; script-src-elem 'self' " + url + ", script-src " + url,
	} {
		if got := allowScript(given, url, "N"); got != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
}

func TestOnlyPagesGetTheScript(t *testing.T) {
	ts := newTestSite(t, 0, map[string]string{
		"layouts/all.html":  "<!doctype html><html><head><title>x</title></head><body>{{ .Title }}|{{ .Content }}",
		"static/some.json":  `{"html": "<head>"}`,
		"static/part.html":  "<p>part</p>",
		"static/plain.txt":  "<head>",
		"static/tiny.svg":   "<svg xmlns='http://www.w3.org/2000/svg'></svg>",
		"static/bytes.html": strings.Repeat("ab", 5000),
	})
	ts.put("a", "a1")
	base, _, _ := strings.Cut(ts.wait("a").URL, "/sub/")
	ask := func(path string, headers ...string) (*http.Response, string) {
		t.Helper()
		r := httptest.NewRequest("GET", base+path, nil)
		for i := 0; i < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}
		w := httptest.NewRecorder()
		ts.ServeHTTP(w, r)
		return w.Result(), w.Body.String()
	}
	for path, want := range map[string]bool{"/sub/a/": true, "/sub/part.html": true, "/sub/bytes.html": true,
		"/sub/some.json": false, "/sub/plain.txt": false, "/sub/tiny.svg": false} {
		r, text := ask(path, "Accept-Encoding", "gzip", "Range", "bytes=0-10")
		if r.StatusCode != http.StatusOK || strings.Contains(text, scrollPath) != want {
			t.Errorf("%s: %s, %.200s", path, r.Status, text)
		}
		if r.Header.Get("Content-Length") != "" && r.ContentLength != int64(len(text)) {
			t.Errorf("%s: the length is %d, not %d", path, len(text), r.ContentLength)
		}
	}
	if _, text := ask("/sub/part.html", "Sec-Fetch-Dest", "empty"); text != "<p>part</p>" {
		t.Errorf("a piece of HTML that a script asks for: %s", text)
	}
	if r, text := ask(scrollPath); r.Header.Get("Content-Type") != "text/javascript; charset=utf-8" || text != string(scrollScript) {
		t.Errorf("the script: %v", r.Header)
	}
	if r, _ := ask("/sub/nothing/"); r.StatusCode != http.StatusNotFound {
		t.Errorf("no such page: %s", r.Status)
	}
	// Nothing of it is in the site.
	for name, text := range listing(t, ts.dir) {
		if strings.Contains(name, "_javert") || strings.Contains(text, "_javert") {
			t.Errorf("the site has %s", name)
		}
	}
}
