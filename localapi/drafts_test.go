package localapi

import (
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// draft sends a request about the draft of a page of the site "ice".
func (p *paired) draft(method string, page int, body string) reply {
	p.t.Helper()
	return p.send(method, "/api/v1/sites/ice/pages/"+strconv.Itoa(page)+"/draft", body, "Authorization", "Bearer "+p.token, "Origin", p.origin)
}

// settled waits until the last draft is shown or has failed.
func (p *paired) settled(page int) (r reply) {
	p.t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		r = p.draft("GET", page, "")
		if r.json["up_to_date"] == true || r.json["error_revision"] == r.json["revision"] {
			return r
		}
	}
	p.t.Fatalf("waited too long; the last reply was %s\n%s", r.text, p.logged)
	return r
}

func browse(t *testing.T, url any) string {
	t.Helper()
	text, _ := url.(string)
	r, err := http.Get(text)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	// The previews' address adds a script to each page.
	_, page, _ := strings.Cut(string(data), "</script>")
	return strings.TrimSpace(page)
}

func TestDrafts(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	const file = "content/ice/cream.md"
	s := startService(t, newTestFolder(t))
	dir := s.addSite("ice", map[string]string{
		"hugo.yaml":        "baseURL: https://ice.test/sub/\ntaxonomies: {flavour: flavours}\n",
		"layouts/all.html": "{{ .Title }}|{{ .Content | plainify | strings.TrimSpace }}|{{ range .GetTerms \"flavours\" }}{{ .Title }} {{ end }}",
		file:               "---\ntitle: Cream\nflavours: [Mint]\n---\nText.\n",
	})
	before, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		t.Fatal(err)
	}
	p := s.pair(s.newCode(), extension)
	p.waitFor("ice", ready)
	p.want(p.draft("GET", 1, ""), 404, CodeNotFound)
	p.want(p.draft("DELETE", 1, ""), 404, CodeNotFound)
	p.want(p.draft("PUT", 99, "{}"), 404, CodeNotFound)
	p.want(p.draft("PUT", 1, `{"title": "x"}`), 400, CodeBadRequest)
	p.want(p.draft("PUT", 1, `{"fields": {"flavours": ["x"]}}`), 400, CodeBadRequest)
	p.want(p.draft("PUT", 1, `{"terms": {"nothing": ["x"]}}`), 400, CodeBadRequest)
	p.want(p.draft("PUT", 1, `{"body": "`+strings.Repeat("x", maxPageBody)+`"}`), 413, CodeTooLarge)

	started := time.Now()
	r := p.draft("PUT", 1, `{"fields": {"title": "Ice Cream"}, "terms": {"flavours": ["Lime"]}, "body": "Cold.\n"}`)
	p.want(r, 202, "")
	if took := time.Since(started); took > 200*time.Millisecond {
		t.Errorf("PUT took %v", took)
	}
	if r.json["url"] != nil || r.json["shown_revision"] != nil || r.json["error"] != nil || r.json["up_to_date"] != false {
		t.Errorf("at first: %s", r.text)
	}
	r = p.settled(1)
	url := r.json["url"]
	if text, _ := url.(string); !strings.HasPrefix(text, "http://localhost:") || !strings.HasSuffix(text, "/sub/ice/cream/") {
		t.Errorf("url is %v", url)
	}
	if got := browse(t, url); got != "Ice Cream|Cold.|Lime" {
		t.Errorf("the preview is %s", got)
	}
	good := r.json["shown_revision"]

	// Each draft replaces the one before.
	p.want(p.draft("PUT", 1, `{"body": "a\n\n{{< cone >}}\n"}`), 202, "")
	r = p.settled(1)
	message, _ := r.json["error"].(string)
	if r.json["shown_revision"] != good || r.json["url"] != url || !strings.Contains(message, `"content/ice/cream.md:7:1"`) || strings.Contains(message, "/var/") {
		t.Errorf("with an error: %s", r.text)
	}
	if got := browse(t, url); got != "Ice Cream|Cold.|Lime" {
		t.Errorf("the last good preview is %s", got)
	}
	p.want(p.draft("PUT", 1, `{}`), 202, "")
	r = p.settled(1)
	if got := browse(t, url); got != "Cream|Text.|Mint" || r.json["error"] != nil {
		t.Errorf("as it is: %s, %s", got, r.text)
	}

	after, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil || string(after) != string(before) {
		t.Errorf("the file has changed: %s, %v", after, err)
	}
	for _, name := range []string{"resources", "public", ".hugo_build.lock"} {
		_, err = os.Stat(filepath.Join(dir, name))
		if err == nil {
			t.Errorf("Hugo left %s in the site", name)
		}
	}
	p.want(p.draft("DELETE", 1, ""), 204, "")
	p.want(p.draft("GET", 1, ""), 404, CodeNotFound)

	// Nothing is left of an open draft when the service stops.
	p.want(p.draft("PUT", 1, `{}`), 202, "")
	r = p.settled(1)
	s.stop()
	text, _ := r.json["url"].(string)
	_, err = http.Get(text)
	if err == nil {
		t.Error("the preview is still there after the service stopped")
	}
}
