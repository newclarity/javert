package localapi

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/newclarity/javert/thumbnail"
)

func TestThumbnails(t *testing.T) {
	s := startService(t, newTestFolder(t))
	dir := s.addSite("ice", map[string]string{
		"hugo.yaml":            "baseURL: https://ice.test/\ntitle: Ice\n",
		"layouts/all.html":     "{{ .Title }}",
		"content/about.md":     "---\ntitle: About\n---\n",
		"content/news/one.md":  "---\ntitle: One\n---\n",
		"content/news/two.md":  "---\ntitle: Two\n---\n",
		"content/news/old.md":  "---\ntitle: Old\narchived: true\n---\n",
		"content/news/_bad.md": "---\ntitle: [\n---\n",
	})
	p := s.pair(s.newCode(), extension)
	p.waitFor("ice", ready)
	item := func(query string) object {
		r := p.do("GET", "/sites"+query)
		p.want(r, 200, "")
		return r.json["items"].([]any)[0].(object)
	}
	plain := item("")
	if plain["posts"] != 2.0 || plain["pages"] != 1.0 || plain["problems"] != 1.0 || plain["thumbnail"] != nil {
		t.Errorf("without pictures: %v", plain)
	}
	p.want(p.do("GET", "/sites?thumbnails=maybe"), 400, CodeBadRequest)
	p.want(p.do("GET", "/sites/ice/thumbnail"), 404, CodeNotFound)
	p.want(p.do("GET", "/sites/none/thumbnail"), 404, CodeNotFound)

	_, err := exec.LookPath("hugo")
	if err != nil || thumbnail.FindBrowser() == "" {
		t.Skip("Hugo or a Chromium browser is not installed")
	}
	// Hugo makes nothing of a site with such a file.
	err = os.WriteFile(filepath.Join(dir, "content/news/_bad.md"), []byte("---\ntitle: Good\n---\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	var picture object
	for end := time.Now().Add(time.Minute); picture["state"] != "ready"; time.Sleep(50 * time.Millisecond) {
		picture = item("?thumbnails=true")["thumbnail"].(object)
		if picture["state"] == "unavailable" || time.Now().After(end) {
			t.Fatalf("no picture: %v\n%s", picture, p.logged)
		}
	}
	r := p.do("GET", "/sites/ice/thumbnail")
	p.want(r, 200, "")
	if http.DetectContentType([]byte(r.text)) != "image/png" || r.Header.Get("Content-Type") != "image/png" || r.Header.Get("ETag") != `"`+picture["version"].(string)+`"` {
		t.Errorf("the picture: %v", r.Header)
	}
}
