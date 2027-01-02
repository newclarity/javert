package localapi

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/newclarity/javert/internal/owner"
	"github.com/newclarity/javert/internal/testgit"
)

// stagingSite is a service with one site, which has an empty staging repository.
type stagingSite struct {
	*paired
	dir, host string
	repo      testgit.Repo
	// says is what the system says about who is at the keyboard, and asked what
	// the user was asked.
	says  error
	asked []string
}

func newStagingSite(t *testing.T) *stagingSite {
	t.Helper()
	return newStagingSiteWith(t, nil)
}

func newStagingSiteWith(t *testing.T, more map[string]string) (s *stagingSite) {
	t.Helper()
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	s = &stagingSite{}
	service := startWith(t, Args{Folder: newTestFolder(t), NoLiveCheck: true})
	service.confirm = func(_ context.Context, reason string) error {
		s.asked = append(s.asked, reason)
		return s.says
	}
	files := map[string]string{
		"hugo.yaml":           "baseURL: https://ice.test/\n",
		"layouts/all.html":    "<!doctype html><title>{{ .Title }}</title>{{ .Title }}",
		"content/a.md":        "---\ntitle: A\n---\n",
		"content/draft.md":    "---\ntitle: Draft\ndraft: true\n---\n",
		"content/later.md":    "---\ntitle: Later\ndate: 2099-01-02\n---\n",
		".javert/config.yaml": "# Ours\npublish_grace: 2h\n",
	}
	maps.Copy(files, more)
	s.dir = service.addSite("ice", files)
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(service.logged)
		}
	})
	s.repo, _ = online(t, s.dir)
	s.paired = service.pair(service.newCode(), extension)
	s.host = s.bare()
	s.waitFor("ice", ready)
	return s
}

func (s *stagingSite) bare() (host string) {
	host = filepath.Join(s.t.TempDir(), "staging.git")
	s.repo.Git("init", "-q", "--bare", "-b", "main", host)
	return host
}

func (s *stagingSite) get() reply {
	s.t.Helper()
	return s.do("GET", "/sites/ice/staging")
}

func (s *stagingSite) put(url, repository string) reply {
	s.t.Helper()
	body, err := json.Marshal(map[string]string{"url": url, "repository": repository})
	if err != nil {
		s.t.Fatal(err)
	}
	return s.with("PUT", "/sites/ice/staging", string(body), "If-Match", s.get().Header.Get("ETag"))
}

func (s *stagingSite) settings() string {
	s.t.Helper()
	data, err := os.ReadFile(filepath.Join(s.dir, ".javert/config.yaml"))
	if err != nil {
		s.t.Fatal(err)
	}
	return string(data)
}

func TestStaging(t *testing.T) {
	s := newStagingSite(t)
	r := s.get()
	if r.json["ready"] != false || fmt.Sprint(r.json["missing"]) != "[url repository]" || r.json["confirmed"] != false || r.json["last_publication"] != nil ||
		!strings.Contains(r.text, `{"id":2,"path":"content/draft.md","title":"Draft","reason":"draft"}`) || !strings.Contains(r.text, `"path":"content/later.md","title":"Later","reason":"future"`) ||
		strings.Contains(r.text, "content/a.md") {
		t.Errorf("before: %s", r.text)
	}
	s.want(s.with("PUT", "/sites/ice/staging", `{"url": "https://s.ice.test", "repository": "/x"}`), 428, CodeVersionMissing)
	s.want(s.with("PUT", "/sites/ice/staging", `{"url": "https://s.ice.test", "repository": "/x"}`, "If-Match", `"old"`), 412, CodeFileChanged)
	for _, bad := range [][3]string{
		{"http://s.ice.test", s.host, CodeBadRequest}, {"https://s.ice.test/a/", s.host, CodeBadRequest}, {"https://s.ice.test", "ext::sh -c id", CodeBadRequest},
		{"https://s.ice.test", "-x", CodeBadRequest}, {"https://s.ice.test", "/" + strings.Repeat("a", 400), CodeBadRequest}, {"", "", CodeBadRequest},
		{"https://ice.test", s.host, CodeStagingURLLive}, {"https://s.ice.test", s.repo.Git("remote", "get-url", "origin"), CodeStagingRepositoryUsed},
	} {
		if r := s.put(bad[0], bad[1]); r.code() != bad[2] {
			t.Errorf("%q: %s", bad, r.text)
		}
	}
	if len(s.asked) > 0 {
		t.Errorf("the user was asked %q", s.asked)
	}

	for says, code := range map[error]string{owner.ErrNotConfirmed: CodeNotConfirmed, owner.ErrCannotAsk: CodeCannotConfirm} {
		s.says = says
		s.want(s.put("https://s.ice.test", s.host), 403, code)
	}
	if got := s.settings(); got != "# Ours\npublish_grace: 2h\n" {
		t.Errorf("saved all the same: %s", got)
	}
	s.says, s.asked = nil, nil
	r = s.put(" https://S.ice.test", s.host)
	if r.StatusCode != 200 || r.json["ready"] != true || r.json["confirmed"] != true || r.json["url"] != "https://s.ice.test/" || r.json["repository"] != s.host {
		t.Errorf("%d %s", r.StatusCode, r.text)
	}
	if len(s.asked) != 1 || !strings.Contains(s.asked[0], s.host) || !strings.Contains(s.asked[0], "ice") {
		t.Errorf("the user was asked %q", s.asked)
	}
	if got := s.settings(); !strings.HasPrefix(got, "# Ours\npublish_grace: 2h\n") || !strings.Contains(got, s.host) {
		t.Errorf("saved as %s", got)
	}
	// Another address of the site needs no question.
	s.put("https://t.ice.test", s.host)
	if len(s.asked) != 1 || !strings.Contains(s.settings(), "https://t.ice.test/") {
		t.Errorf("asked %q; %s", s.asked, s.settings())
	}

	s.want(s.with("POST", "/sites/ice/staging", `{"pages": ["content/a.md"]}`), 400, CodeBadRequest)
	r = s.published(s.with("POST", "/sites/ice/staging", `{"pages": ["content/draft.md"]}`))
	if r.json["state"] != "done" || r.json["target"] != "staging" || r.json["url"] != "https://t.ice.test/" || r.json["pushed"] != true {
		t.Errorf("%s", r.text)
	}
	if message, _ := r.json["message"].(string); strings.Contains(message, "`") {
		t.Errorf("a browser cannot run a command: %s", message)
	}
	files := s.repo.Git("--git-dir="+s.host, "ls-tree", "-r", "--name-only", "main")
	if !strings.Contains(files, "draft/index.html") || strings.Contains(files, "later/") {
		t.Errorf("pushed %s", files)
	}
	last, _ := s.get().json["last_publication"].(map[string]any)
	if last["id"] != r.json["id"] || last["state"] != "done" || last["finished"] == nil {
		t.Errorf("the last one: %v", last)
	}
	r = s.do("POST", "/sites/ice/check-staging")
	if steps, _ := r.json["steps"].([]any); len(steps) != 4 || !strings.Contains(r.text, `{"step":"repository","result":"ok"`) || !strings.Contains(r.text, `{"step":"url","result":"unknown"`) {
		t.Errorf("%s", r.text)
	}
}

// TestStagingRepositoryIsConfirmed tries the ways around the question: the
// settings can change without PUT.
func TestStagingRepositoryIsConfirmed(t *testing.T) {
	s := newStagingSite(t)
	first := s.put("https://s.ice.test", s.host)
	if first.StatusCode != 200 {
		t.Fatal(first.text)
	}
	second := s.bare()
	s.put("https://s.ice.test", second)
	s.asked, s.says = nil, owner.ErrNotConfirmed
	empty := func(host string) {
		t.Helper()
		if got := s.repo.Git("--git-dir="+host, "for-each-ref"); got != "" {
			t.Errorf("pushed without a yes: %s", got)
		}
	}

	// Undo brings the first one back.
	changes := s.do("GET", "/sites/ice/changes").items()
	plan := s.with("POST", "/sites/ice/plans", fmt.Sprintf(`{"kind": "undo", "change": %s}`, idOf(t, changes[0])))
	s.with("POST", "/sites/ice/changes", fmt.Sprintf(`{"plan": %q}`, plan.json["id"]))
	if !strings.Contains(s.settings(), s.host) {
		t.Fatalf("not undone: %s, %s", plan.text, s.settings())
	}
	if r := s.get(); r.json["confirmed"] != false || r.json["ready"] != true {
		t.Errorf("after undo: %s", r.text)
	}
	s.want(s.with("POST", "/sites/ice/staging", `{}`), 403, CodeNotConfirmed)
	if r := s.do("POST", "/sites/ice/check-staging"); !strings.Contains(r.text, "confirmed on this computer") {
		t.Errorf("the repository was asked: %s", r.text)
	}
	empty(s.host)

	// So does an editor, or a file from elsewhere.
	err := os.WriteFile(filepath.Join(s.dir, ".javert/config.yaml"), []byte("staging: {url: https://s.ice.test, repository: "+s.bare()+"}\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	s.want(s.with("POST", "/sites/ice/staging", `{}`), 403, CodeNotConfirmed)
	empty(s.host)
	empty(second)
	if len(s.asked) != 2 {
		t.Errorf("asked %q", s.asked)
	}
	s.says = nil
	if r := s.published(s.with("POST", "/sites/ice/staging", `{}`)); r.json["state"] != "done" {
		t.Errorf("after a yes: %s", r.text)
	}
}

// TestOpeningWritesNothing opens a site with settings, such as a fresh clone.
func TestOpeningWritesNothing(t *testing.T) {
	s := newStagingSite(t)
	if got := s.repo.Git("status", "--porcelain", "--ignored"); got != "" {
		t.Errorf("a site that was only opened has\n%s", got)
	}
}

// TestSettingsInGit follows the site's settings from a save to the repository,
// where an earlier Javert hid them from Git.
func TestSettingsInGit(t *testing.T) {
	const settings = ".javert/config.yaml"
	s := newStagingSiteWith(t, map[string]string{".javert/.gitignore": "*\n", ".javert/lock": ""})
	if got := s.repo.Git("ls-files", ".javert"); got != "" {
		t.Fatalf("committed already: %s", got)
	}
	if r := s.put("https://s.ice.test", s.host); r.StatusCode != 200 {
		t.Fatalf("%d %s", r.StatusCode, r.text)
	}
	// Looking at an undo has Hugo read the site with the edit in it.
	change := s.do("GET", "/sites/ice/changes").items()[0].(map[string]any)["id"]
	plan := s.with("POST", "/sites/ice/plans", fmt.Sprintf(`{"kind": "undo", "change": %v}`, change))
	if plan.StatusCode >= 300 || !strings.Contains(plan.text, `"warnings":[]`) {
		t.Errorf("%d %s", plan.StatusCode, plan.text)
	}
	r := s.published(s.with("POST", "/sites/ice/publications", "{}"))
	if r.json["state"] != "done" {
		t.Errorf("%s", r.text)
	}
	if got := s.repo.Git("ls-tree", "-r", "--name-only", "origin/main", ".javert"); got != settings {
		t.Errorf("published in .javert: %q", got)
	}
	if got := s.repo.Git("show", "origin/main:"+settings); !strings.Contains(got, s.host) {
		t.Errorf("published as %s", got)
	}
}
