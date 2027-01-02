package javertpkg

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/newclarity/javert/internal/testgit"
	"github.com/newclarity/javert/javertpkg/javert"
)

func TestBackupCommands(t *testing.T) {
	newHome(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	// Nobody is asked who can read a repository.
	t.Setenv(javert.LiveCheckEnv, "off")
	repo, host := testgit.New(t, t.TempDir()), testgit.NewBare(t)
	repo.Write("hugo.yaml", "baseURL: https://ice.test/\n")
	repo.Write("content/a.md", "---\ntitle: A\ndate: 2020-01-02\n---\n")
	repo.Write(".gitignore", "/.javert/work/\n")
	repo.Commit(time.Hour)
	c := newConsole(t, repo, repo.Dir)
	c.refused("no remote", "", "backup", "now")
	repo.Git("remote", "add", "origin", host.Dir)
	repo.Git("push", "-q", "-u", "origin", "main")
	c.ok("nothing to back up", "", "backup", "now")

	repo.Write(".gitignore", "/.javert/\n")
	repo.Write(".javert/config.yaml", "publish_grace: 1m\n")
	for _, command := range []string{"now", "list"} {
		c.ok("Left out: .javert/config.yaml, because Git ignores it. If a .gitignore file has the line /.javert/, change that to /.javert/work/.", "", "backup", command)
	}
	err := os.Remove(filepath.Join(repo.Dir, ".javert/config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	repo.Write(".gitignore", "/.javert/work/\n")

	repo.Write("content/a.md", "---\ntitle: Backed Up\ndate: 2020-01-02\n---\n")
	repo.Write("content/secret.md", "---\ntitle: Secret\ndraft: true\n---\nThe secret text.\n")
	c.ok("Backed up.", "", "backup", "now")
	text := c.ok("2 files", "", "backup", "list", "--others")
	id := regexp.MustCompile(`(?m)^[0-9a-f]{10}`).FindString(text)
	repo.Write("content/a.md", "---\ntitle: Later\ndate: 2020-01-02\n---\n")
	text = c.ok("change      content/a.md", "", "backup", "show", id)
	if !strings.Contains(text, "not change  content/secret.md") {
		t.Errorf("%s", text)
	}
	text = c.ok("title: Backed Up", "", "backup", "show", id, "--file", "content/a.md")
	if !strings.Contains(text, "title: Later") {
		t.Errorf("%s", text)
	}
	c.refused("", "no\n", "backup", "restore", id, "--file", "content/a.md")
	c.refused("no such backup", "", "backup", "restore", id, "--file", "content/none.md", "--yes")
	c.ok("Restored (change 1)", "yes\n", "backup", "restore", id, "--file", "content/a.md")
	data, err := os.ReadFile(filepath.Join(repo.Dir, "content/a.md"))
	if err != nil || !strings.Contains(string(data), "Backed Up") {
		t.Errorf("%s, %v", data, err)
	}
	c.ok("just like that already", "", "backup", "restore", id, "--file", "content/a.md")
	c.ok("still works", "", "backup", "off")
	c.ok("Automatic backups are off", "", "backup", "list")
	repo.Write("content/a.md", "---\ntitle: While It Was Off\ndate: 2020-01-02\n---\n")
	c.ok("Backed up.", "", "backup", "on")

	c.isOwner = true
	c.ok("Removed the page from the backups", "erase\n", "page", "delete", "content/secret.md", "--yes", "--erase-copy", "--reason", "It has to go")
	refs := strings.Fields(repo.Git("--git-dir="+host.Dir, "for-each-ref", "--format=%(refname)", "refs/javert"))
	if len(refs) != 1 || strings.Contains(repo.Git("--git-dir="+host.Dir, "log", "-p", refs[0]), "secret text") {
		t.Errorf("%q still have it", refs)
	}

	// Others may be able to read the next one.
	repo.Git("remote", "set-url", "origin", "https://git.test/ann/site.git")
	repo.Write("content/b.md", "B")
	c.refused("We recommend a private repository", "no\n", "backup", "now")
	c.ok("before you agree", "", "backup", "list")
}
