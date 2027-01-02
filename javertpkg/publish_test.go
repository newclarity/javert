package javertpkg

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/internal/testgit"
)

func TestPublishCommand(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	newHome(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	host := filepath.Join(t.TempDir(), "host.git")
	repo := testgit.New(t, t.TempDir())
	repo.Write("hugo.yaml", "baseURL: https://ice.test/\n")
	repo.Write("layouts/all.html", "x")
	repo.Write("content/a.md", "x\n")
	repo.Write(".gitignore", "/.javert/work/\n")
	repo.Commit(time.Hour)
	want(t, false, "", "publish", "--site", "ice.test")
	want(t, true, "Added ice.test", "site", "add", repo.Dir)
	want(t, false, "has no remote to push to", "publish", "--site", "ice.test")
	repo.Git("init", "-q", "--bare", "-b", "main", host)
	repo.Git("remote", "add", "origin", host)
	repo.Git("push", "-q", "-u", "origin", "main")
	want(t, true, "There is nothing to publish", "publish", "--site", "ice.test")

	repo.Git("checkout", "-q", "-b", "dev")
	repo.Git("rm", "-q", "content/a.md")
	repo.Git("commit", "-q", "-m", "Remove a page")
	head, online := repo.Git("rev-parse", "HEAD"), func() string { return repo.Git("--git-dir="+host, "rev-parse", "main") }
	answer := func(text string) (code int, out string) {
		var o output
		code = Run(context.Background(), []string{"publish", "--site", "ice.test"}, dt.NewStdIO(&o, &o, strings.NewReader(text)))
		return code, o.String()
	}
	for _, text := range []string{"", "no\n", "y\n"} {
		code, out := answer(text)
		if code == 0 || !strings.Contains(out, "content/a.md (deleted) /a/") || !strings.Contains(out, "Ann Author: Remove a page") ||
			!strings.Contains(out, "This publishes from your branch dev to main.") ||
			!strings.Contains(out, "Nothing was committed or published yet") || online() == head {
			t.Errorf("answer %q: exit %d, %s", text, code, out)
		}
	}
	code, out := answer("yes\n")
	if code != 0 || !strings.Contains(out, "Published from dev to main on origin. The host is now building the site.") || online() != head {
		t.Errorf("exit %d, %s", code, out)
	}
}
