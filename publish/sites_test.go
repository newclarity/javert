package publish

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/internal/testgit"
	"github.com/newclarity/javert/internal/testsites"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls"
	"github.com/newclarity/javert/siteurls/localhugo"
)

// copyOf returns a copy of a real site, in a repository whose only remote is a
// temporary one, and the site's folder in it.
func copyOf(t *testing.T, site testsites.Site) (repo testgit.Repo, dir, host string) {
	t.Helper()
	site.Need(t)
	root := site.Dir
	for !isRepo(root) && root != testsites.Repo(t) {
		root = filepath.Dir(root)
	}
	switch root {
	case testsites.Repo(t):
		dir = site.Copy(t)
		repo = testgit.New(t, dir)
		repo.Commit(time.Hour)
	default:
		repo = testgit.Clone(t, root)
		rel, err := filepath.Rel(root, site.Dir)
		if err != nil {
			t.Fatal(err)
		}
		dir = filepath.Join(repo.Dir, rel)
	}
	host = filepath.Join(t.TempDir(), "host.git")
	repo.Git("init", "-q", "--bare", host)
	repo.Git("remote", "add", "test", host)
	// Nothing here may reach the real site.
	if got := strings.Fields(repo.Git("remote", "-v")); len(got) != 6 || got[1] != host || got[4] != host {
		t.Fatalf("the copy has other remotes: %q", got)
	}
	branch := repo.Git("branch", "--show-current")
	repo.Git("push", "-q", "-u", "test", branch)
	if branch != "main" {
		repo.Git("push", "-q", "test", "HEAD:main")
	}
	repo.Git("--git-dir="+host, "symbolic-ref", "HEAD", "refs/heads/"+branch)
	return repo, dir, host
}

func isRepo(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// TestSitesPublish publishes a copy of each real site to a temporary
// repository, and then to a folder with a command of the site's own.
func TestSitesPublish(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	for i, site := range testsites.All(t) {
		t.Run(fmt.Sprintf("site-%d", i+1), func(t *testing.T) {
			publishSite(t, site)
		})
	}
}

func publishSite(t *testing.T, site testsites.Site) {
	repo, dir, host := copyOf(t, site)
	pages, err := localhugo.Source{Dir: dt.DirPath(dir)}.Pages(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var page siteurls.Page
	for _, p := range pages {
		if p.MadeFrom == siteurls.FromFile && p.File != "" && p.Unbuilt == siteurls.Built && (page.File == "" || p.Kind == "page" && page.Kind != "page") {
			page = p
		}
	}
	file := filepath.Join(dir, filepath.FromSlash(page.File))
	original, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	changed := map[sitefiles.Path]sitefiles.Content{}
	edit := func(text string) {
		t.Helper()
		data := append(original[:len(original):len(original)], "\n\n"+text+"\n"...)
		err := os.WriteFile(file, data, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		changed[sitefiles.Path(page.File)] = sitefiles.FileContent(data)
	}
	settings := engine.PublishSettings{}
	d := NewDesk(Site{Dir: dt.DirPath(dir), Work: dt.DirPath(filepath.Join(t.TempDir(), "work")),
		Settings:  func(context.Context) (engine.Settings, error) { return engine.Settings{Publish: settings}, nil },
		Changed:   func(context.Context) (map[sitefiles.Path]sitefiles.Content, error) { return changed, nil },
		Published: func(context.Context) (engine.Publications, error) { return engine.Publications{}, nil },
		Alone:     func(_ context.Context, do func() error) error { return do() },
	}, slog.New(slog.DiscardHandler))
	defer d.Close()
	publish := func() (p Publication) {
		t.Helper()
		p, err := d.Start(t.Context(), Confirmation{})
		if err != nil {
			t.Fatal(err)
		}
		d.Wait()
		p, _ = d.Find(p.ID)
		if p.State != Done || p.Pushed == nil || !*p.Pushed || p.Branch != "main" || len(p.LeftOut) > 0 {
			t.Fatalf("%s %s %s, branch %q, left out %d", p.State, p.Reason, p.Message, p.Branch, len(p.LeftOut))
		}
		return p
	}

	edit("Published by a test.")
	started := time.Now()
	p := publish()
	pushed := time.Since(started)
	prefix := repo.Git("-C", dir, "rev-parse", "--show-prefix")
	if got := repo.Git("--git-dir="+host, "show", "main:"+prefix+page.File); !strings.HasSuffix(got, "Published by a test.") {
		t.Error("the change did not arrive")
	}
	if n := strings.Count(repo.Git("show", "--name-only", "--format=", p.Commit)+"\n", "\n"); n != 1 {
		t.Errorf("%d files were committed", n)
	}

	target := t.TempDir()
	settings = engine.PublishSettings{Check: "test -s \"$JAVERT_PUBLIC/index.html\"", Deploy: "cp -R \"$JAVERT_PUBLIC/.\" '" + target + "' && git push -q test HEAD:main"}
	edit("Published by a command.")
	started = time.Now()
	publish()
	name := filepath.Join(target, filepath.FromSlash(strings.TrimPrefix(page.URL, page.Home)), "index.html")
	text, err := os.ReadFile(name)
	if err != nil || page.Kind == "page" && !strings.Contains(string(text), "Published by a command.") {
		t.Errorf("the page is not in the test folder: %v", err)
	}
	counts := map[string]int{}
	d.mu.Lock()
	for _, e := range d.list {
		counts[e.ID] = e.ProblemCount
		for _, p := range e.Problems {
			counts[p.Check]++
		}
	}
	d.mu.Unlock()
	t.Logf("problems that were there before, for both: %v", counts)
	t.Logf("%d pages: published in %v, and by a command in %v", len(pages), pushed.Round(time.Millisecond), time.Since(started).Round(time.Millisecond))
	if left := repo.Git("status", "--porcelain"); left != "" {
		t.Errorf("left in the site: %s", left)
	}
}
