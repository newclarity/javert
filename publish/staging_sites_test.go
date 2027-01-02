package publish

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/internal/testsites"
	"github.com/newclarity/javert/sitefiles"
)

// TestSitesStaging makes the staging site of a copy of each real site, and looks
// at every page of it.
func TestSitesStaging(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	for i, site := range testsites.All(t) {
		t.Run(fmt.Sprintf("site-%d", i+1), func(t *testing.T) {
			repo, dir, host := copyOf(t, site)
			staging := filepath.Join(t.TempDir(), "staging.git")
			repo.Git("init", "-q", "--bare", "-b", "main", staging)
			d := NewDesk(Site{Dir: dt.DirPath(dir), Work: dt.DirPath(filepath.Join(t.TempDir(), "work")),
				Settings: func(context.Context) (engine.Settings, error) {
					return engine.Settings{Staging: engine.StagingSettings{URL: "https://staging.example.test/", Repository: staging}}, nil
				},
				Staging: func() (dt.DirPath, error) { return dt.DirPath(filepath.Join(t.TempDir(), "staging")), nil },
				Tools:   dt.DirPath(t.TempDir()),
				Changed: func(context.Context) (map[sitefiles.Path]sitefiles.Content, error) { return nil, nil },
				Alone:   func(_ context.Context, do func() error) error { return do() },
			}, slog.New(slog.NewTextHandler(t.Output(), nil)))
			defer d.Close()
			// The real program is not fetched in a test.
			d.search, _ = standIn(t, `mkdir "$2/pagefind" && echo x > "$2/pagefind/pagefind.js"`)
			before := repo.Git("--git-dir="+host, "for-each-ref")
			started := time.Now()
			p, err := d.StartStaging(nil)
			if err != nil {
				t.Fatal(err)
			}
			d.Wait()
			p, _ = d.Find(p.ID)
			if p.State != Done || p.Pushed == nil || !*p.Pushed {
				t.Fatalf("%s %s %s", p.State, p.Reason, p.Message)
			}
			if repo.Git("--git-dir="+host, "for-each-ref") != before || repo.Git("status", "--porcelain") != "" {
				t.Error("the site's own repositories changed")
			}
			files := strings.Split(repo.Git("--git-dir="+staging, "ls-tree", "-r", "--name-only", "main"), "\n")
			pages, marked := 0, map[string]bool{}
			for _, name := range strings.Split(repo.Git("--git-dir="+staging, "grep", "-l", "-F", noindexTag, "main", "--", "*.html"), "\n") {
				marked[strings.TrimPrefix(name, "main:")] = true
			}
			banners := strings.Count(repo.Git("--git-dir="+staging, "grep", "-l", "-F", `<div id="javert-staging"`, "main", "--", "*.html"), "\n") + 1
			for _, name := range files {
				if strings.HasSuffix(name, ".html") {
					pages++
					if !marked[name] && !strings.HasPrefix(repo.Git("--git-dir="+staging, "show", "main:"+name), "<?xml") {
						t.Errorf("%s can be listed by search engines", name)
					}
				}
				if isSitemap(filepath.Base(name)) {
					t.Errorf("%s is there", name)
				}
			}
			if got := repo.Git("--git-dir="+staging, "show", "main:CNAME"); got != "staging.example.test" {
				t.Errorf("CNAME is %q", got)
			}
			t.Logf("%d files, %d of them HTML, %d with a banner, in %v", len(files), pages, banners, time.Since(started).Round(time.Millisecond))
		})
	}
}
