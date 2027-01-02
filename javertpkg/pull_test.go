package javertpkg

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/newclarity/javert/internal/testgit"
)

func TestPullCommand(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	newHome(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	repo, host := testgit.New(t, t.TempDir()), testgit.NewBare(t)
	repo.Write("hugo.yaml", "baseURL: https://ice.test/\n")
	repo.Write("layouts/all.html", "{{ .Title }}")
	repo.Write("content/a.md", "---\ntitle: A\n---\n")
	repo.Write(".gitignore", "/.javert/work/\n")
	repo.Commit(time.Hour)
	repo.Git("remote", "add", "origin", host.Dir)
	repo.Git("push", "-q", "-u", "origin", "main")
	c := newConsole(t, repo, repo.Dir)
	elsewhere := func(name, text string) string {
		e := testgit.Clone(t, host.Dir)
		e.Write(name, text)
		e.Commit(time.Minute)
		e.Git("push", "-q", host.Dir, "HEAD:main")
		return e.Git("rev-parse", "HEAD")
	}
	at := func() string { return repo.Git("rev-parse", "HEAD") }

	c.ok("has everything", "", "pull")
	to := elsewhere("content/a.md", "---\ntitle: Theirs\n---\n")
	c.refused("", "no\n", "pull")
	if at() == to {
		t.Error("pulled without a yes")
	}
	text := c.ok("Pulled: main is at", "yes\n", "pull")
	if at() != to || !strings.Contains(text, "They change 1 file:\n  content/a.md") || !strings.Contains(text, "Ann Author: Commit") {
		t.Errorf("at %s, %s", at(), text)
	}

	to = elsewhere("content/b.md", "---\ntitle: B\n---\n")
	c.refused("", "no\n", "publish")
	if at() == to {
		t.Error("publishing pulled without a yes")
	}
	c.ok("There is nothing to publish", "yes\n", "publish")
	if at() != to {
		t.Error("publishing did not pull")
	}

	elsewhere("content/b.md", "---\ntitle: Theirs\n---\n")
	repo.Write("content/b.md", "---\ntitle: Mine\n---\n")
	c.refused("in the way, such as content/b.md", "yes\n", "pull")
}
