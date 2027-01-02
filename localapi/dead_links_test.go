package localapi

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestDeadLinks(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	askLocal = true
	defer func() { askLocal = false }()
	hold := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-hold
		if strings.HasPrefix(r.URL.Path, "/gone") {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	s := startService(t, newTestFolder(t))
	s.addSite("ice", map[string]string{
		"hugo.yaml":           "baseURL: https://ice.test/\n",
		".javert/config.yaml": "external_links: daily\n",
		"layouts/all.html":    "{{ .Content }}",
		"content/a.md":        "---\ntitle: Links\n---\n[a](" + server.URL + "/gone1) [b](" + server.URL + "/gone2) [c](" + server.URL + "/fine)\n",
	})
	p := s.pair(s.newCode(), extension)
	p.waitFor("ice", ready)
	for range 2 {
		r := p.do("POST", "/sites/ice/check-links")
		p.want(r, 202, "")
		if r.json["state"] != "running" || r.json["finished"] != nil {
			t.Errorf("%s", r.text)
		}
	}
	close(hold)
	r := p.do("GET", "/sites/ice/dead-links")
	for end := time.Now().Add(30 * time.Second); r.json["state"] == "running" && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		r = p.do("GET", "/sites/ice/dead-links")
	}
	if r.json["state"] != "done" || r.json["total"] != 2.0 || r.json["links_total"] != 3.0 || r.json["links_checked"] != 3.0 || r.json["finished"] == nil {
		t.Fatalf("%s", r.text)
	}
	r = p.do("GET", "/sites/ice/dead-links?limit=1&offset=1")
	item := r.items()[0].(object)
	page := item["pages"].([]any)[0].(object)
	if len(r.items()) != 1 || item["url"] != server.URL+"/gone2" || item["reason"] != "404 Not Found" || item["pages_total"] != 1.0 ||
		page["path"] != "content/a.md" || page["url"] != "/a/" || page["title"] != "Links" || page["id"] != 1.0 {
		t.Errorf("%s", r.text)
	}
	if r = p.do("GET", "/sites/ice/dead-links?offset=9"); len(r.items()) != 0 || r.json["total"] != 2.0 {
		t.Errorf("%s", r.text)
	}
	p.want(p.do("GET", "/sites/ice/dead-links?limit=0"), 400, CodeBadRequest)
	p.want(p.do("POST", "/sites/none/check-links"), 404, CodeNotFound)
}
