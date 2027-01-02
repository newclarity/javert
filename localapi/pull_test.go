package localapi

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/newclarity/javert/internal/testgit"
)

func TestPull(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	s := startService(t, newTestFolder(t))
	dir := s.addSite("ice", iceSite)
	repo, host := online(t, dir)
	p := s.pair(s.newCode(), extension)
	p.waitFor("ice", ready)
	elsewhere := func(name, text string) string {
		e := testgit.Clone(t, host)
		e.Write(name, text)
		e.Commit(time.Minute)
		e.Git("push", "-q", host, "HEAD:main")
		return e.Git("rev-parse", "HEAD")
	}
	pull := func(to any) reply { return p.with("POST", "/sites/ice/pull", fmt.Sprintf(`{"to": %q}`, to)) }

	if r := p.do("POST", "/sites/ice/check-remote"); r.json["state"] != "up_to_date" {
		t.Errorf("%s", r.text)
	}
	to := elsewhere("content/new.md", "---\ntitle: From Elsewhere\n---\n")
	r := p.do("POST", "/sites/ice/check-remote")
	if r.json["state"] != "behind" || r.json["to"] != to || fmt.Sprint(r.json["files"]) != "[content/new.md]" || r.json["files_total"] != 1.0 {
		t.Errorf("%s", r.text)
	}
	p.want(p.with("POST", "/sites/ice/pull", `{}`), 400, CodeBadRequest)
	p.want(pull("old"), 409, CodeRemoteChanged)
	r = pull(to)
	if r.StatusCode != 200 || r.json["commit"] != to || repo.Git("rev-parse", "HEAD") != to {
		t.Errorf("%s", r.text)
	}
	if r = p.do("GET", "/sites/ice/pages?q=Elsewhere"); len(r.items()) != 1 {
		t.Errorf("the site was not loaded: %s", r.text)
	}

	// Publishing says what is missing.
	to = elsewhere("content/new.md", "---\ntitle: Theirs\n---\n")
	r = p.publish(`{}`)
	if newer, _ := r.json["newer"].(map[string]any); r.json["reason"] != "behind" || newer["to"] != to {
		t.Errorf("%s", r.text)
	}
	repo.Write("content/new.md", "---\ntitle: Mine\n---\n")
	r = pull(to)
	p.want(r, 409, CodeLocalChanges)
	if !strings.Contains(r.text, `"in_the_way":["content/new.md"]`) {
		t.Errorf("%s", r.text)
	}
	repo.Commit(time.Minute)
	p.want(pull(to), 409, CodeDiverged)
	repo.Git("remote", "remove", "origin")
	p.want(pull(to), 409, CodeNotPulled)
	if r = p.do("POST", "/sites/ice/check-remote"); r.json["state"] != "unknown" {
		t.Errorf("%s", r.text)
	}
}
