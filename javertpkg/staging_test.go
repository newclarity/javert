package javertpkg

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/newclarity/javert/internal/testgit"
	"github.com/newclarity/javert/javertpkg/javert"
)

func TestStagingCommands(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	newHome(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	// No site is asked for.
	t.Setenv(javert.LiveCheckEnv, "off")
	repo := testgit.New(t, t.TempDir())
	repo.Write("hugo.yaml", "baseURL: https://ice.test/\n")
	repo.Write("layouts/all.html", "<!doctype html><title>x</title>{{ .Title }}")
	repo.Write("content/a.md", "---\ntitle: A\n---\n")
	repo.Write("content/draft.md", "---\ntitle: Draft\ndraft: true\n---\n")
	repo.Write(".gitignore", "/.javert/work/\n")
	repo.Commit(time.Hour)
	host := filepath.Join(t.TempDir(), "staging.git")
	repo.Git("init", "-q", "--bare", "-b", "main", host)
	c := newConsole(t, repo, repo.Dir)

	c.ok("Make a new repository without any files", "", "staging", "show")
	c.refused("has no url and no repository", "", "staging", "publish")
	c.refused("links that start at the top", "", "staging", "set", "--url", "https://ice.test/staging", "--repository", host)
	c.refused("where the live site is", "", "staging", "set", "--url", "https://ice.test", "--repository", host)
	c.refused("", "", "staging", "set", "--url", "https://staging.ice.test", "--repository", host)
	if _, err = os.Stat(filepath.Join(repo.Dir, ".javert/config.yaml")); err == nil || c.asked != 1 {
		t.Errorf("saved without a yes, after %d questions", c.asked)
	}
	c.isOwner = true
	c.ok("Saved in .javert/config.yaml", "", "staging", "set", "--url", "https://staging.ice.test", "--repository", host)
	c.ok("like that already", "", "staging", "set", "--url", "https://staging.ice.test")
	text := c.ok("empty and ready", "", "staging", "show")
	if !strings.Contains(text, "draft   content/draft.md") || strings.Contains(text, "content/a.md") {
		t.Errorf("%s", text)
	}

	big := filepath.Join(t.TempDir(), "big")
	c.ok(big, "", "staging", "folder", big)
	c.refused("only a draft", "", "staging", "publish", "--include", "content/a.md")
	c.ok("`javert staging show` says how", "", "staging", "publish", "--include", "content/draft.md")
	if got := repo.Git("--git-dir="+host, "show", "main:draft/index.html"); !strings.Contains(got, "Staging site for ice.test") {
		t.Errorf("%s", got)
	}
	if _, err = os.Stat(filepath.Join(big, "site", "pages.git")); err != nil {
		t.Error(err)
	}
	c.ok("state", "", "staging", "folder", "--usual")
	if c.asked != 2 {
		t.Errorf("asked %d times", c.asked)
	}
}
