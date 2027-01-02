package localapi

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/newclarity/javert/internal/testgit"
)

// online gives a site's folder a repository, and a bare one that stands for
// its host.
func online(t *testing.T, dir string) (repo testgit.Repo, host string) {
	t.Helper()
	host = filepath.Join(t.TempDir(), "host.git")
	repo = testgit.New(t, dir)
	repo.Write(".gitignore", "/.javert/work/\n")
	repo.Commit(time.Hour)
	repo.Git("init", "-q", "--bare", "-b", "main", host)
	repo.Git("remote", "add", "origin", host)
	repo.Git("push", "-q", "-u", "origin", "main")
	return repo, host
}

func (p *paired) publish(body string) reply {
	p.t.Helper()
	return p.with("POST", "/sites/ice/publications", body)
}

// published waits for the end of a publication.
func (p *paired) published(r reply) reply {
	p.t.Helper()
	id, _ := r.json["id"].(string)
	for end := time.Now().Add(time.Minute); r.json["state"] == "running" && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		r = p.do("GET", "/sites/ice/publications/"+id)
	}
	return r
}

func TestPublications(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	// The user's own settings could sign commits, or run hooks.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	s := startService(t, newTestFolder(t))
	dir := s.addSite("ice", map[string]string{
		"hugo.yaml":          "baseURL: https://ice.test/\n",
		"layouts/all.html":   "{{ .Title }}",
		"content/cream.md":   "---\ntitle: Cream\n---\n",
		"content/sorbet.md":  "---\ntitle: Sorbet\n---\n",
		"content/by-hand.md": "---\ntitle: By Hand\n---\n",
	})
	repo, host := online(t, dir)
	p := s.pair(s.newCode(), extension)
	p.waitFor("ice", ready)
	p.want(p.do("GET", "/sites/ice/publications/none"), 404, CodeNotFound)
	p.want(p.publish(`{"yes": true}`), 400, CodeBadRequest)

	list := p.do("GET", "/sites/ice/pages?q=cream").items()
	path := "/sites/ice/pages/" + idOf(t, list[0])
	page := p.do("GET", path)
	page = p.with("PATCH", path, `{"fields": {"title": "Ice Cream"}}`, "If-Match", page.Header.Get("ETag"))
	p.want(page, 200, "")
	r := p.publish("{}")
	p.want(r, 202, "")
	r = p.published(r)
	if r.json["state"] != "done" || r.json["pushed"] != true || r.json["live"] != false || r.json["branch"] != "main" || r.json["reason"] != nil {
		t.Errorf("%s", r.text)
	}
	if got := repo.Git("--git-dir="+host, "show", "main:content/cream.md"); !strings.Contains(got, "Ice Cream") {
		t.Errorf("online: %s", got)
	}

	// A page is made a draft, and the user has a commit of their own.
	repo.Write("content/by-hand.md", "---\ntitle: By Hand 2\n---\n")
	repo.Git("commit", "-q", "-m", "Mine", "content/by-hand.md")
	page = p.with("PATCH", path, `{"fields": {"draft": true}}`, "If-Match", page.Header.Get("ETag"))
	p.want(page, 200, "")
	r = p.publish("{}")
	p.want(r, 409, CodeNeedsConfirmation)
	details := r.json["details"].(object)
	pages, commits := details["pages"].([]any), details["commits"].([]any)
	if len(pages) != 1 || len(commits) != 1 || details["incomplete"] != nil {
		t.Fatalf("%s", r.text)
	}
	lost, mine := pages[0].(object), commits[0].(object)
	if lost["path"] != "content/cream.md" || lost["url"] != "/cream/" || lost["title"] != "Ice Cream" || lost["reason"] != "draft" || lost["published"] != "yes" ||
		mine["subject"] != "Mine" || mine["author"] != "Ann Author" {
		t.Errorf("%s", r.text)
	}
	agreed, err := json.Marshal(object{"confirm_removed": []any{lost["path"]}, "confirm_commits": []any{mine["id"]}})
	if err != nil {
		t.Fatal(err)
	}
	r = p.published(p.publish(string(agreed)))
	if r.json["state"] != "done" || r.json["pushed"] != true {
		t.Errorf("%s", r.text)
	}

	// A build that fails.
	repo.Write("hugo.yaml", "baseURL: https://ice.test/\ntitle: [\n")
	repo.Git("commit", "-q", "-m", "Break it", "hugo.yaml")
	r = p.publish("{}")
	p.want(r, 202, "")
	if output, _ := r.json["output"].(string); r.json["state"] != "failed" || r.json["reason"] != "build_failed" || !strings.Contains(output, "hugo.yaml:2") || strings.Contains(output, os.TempDir()) {
		t.Errorf("%s", r.text)
	}
}

func idOf(t *testing.T, item any) string {
	t.Helper()
	data, err := json.Marshal(item.(object)["id"])
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestNoLookAtTheLiveSite publishes with and without NoLiveCheck. The site's
// address is one that no name server knows, and the first look comes only after
// the test.
func TestNoLookAtTheLiveSite(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for off, want := range map[bool]string{true: "none", false: "waiting"} {
		s := startWith(t, Args{Folder: newTestFolder(t), NoLiveCheck: off})
		online(t, s.addSite("ice", map[string]string{"hugo.yaml": "baseURL: https://ice.test/\n", "layouts/all.html": "{{ .Content }}", "content/a.md": "---\ntitle: A\n---\n"}))
		p := s.pair(s.newCode(), extension)
		p.waitFor("ice", ready)
		page := p.do("GET", "/sites/ice/pages/1")
		p.want(p.with("PATCH", "/sites/ice/pages/1", `{"body": "A text that was not there before.\n"}`, "If-Match", page.Header.Get("ETag")), 200, "")
		r := p.published(p.publish("{}"))
		if r.json["state"] != "done" || r.json["pushed"] != true || r.json["live_check"] != want || r.json["live"] != false {
			t.Errorf("NoLiveCheck %v: %s", off, r.text)
		}
		// The GUI tells by the step that there was nothing to publish.
		if r.json["step"] != "push" {
			t.Errorf("after a push: %s", r.text)
		}
		r = p.published(p.publish("{}"))
		if r.json["state"] != "done" || r.json["step"] != "build" || r.json["live_check"] != "none" {
			t.Errorf("nothing to publish: %s", r.text)
		}
		s.stop()
	}
}
