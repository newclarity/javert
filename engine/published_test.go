package engine

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/internal/testgit"
	"github.com/newclarity/javert/internal/testsites"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitehistory/localgit"
)

// newGitSite makes a site whose Git history is read.
func newGitSite(t *testing.T, files map[string]string) (ts *testSite, r testgit.Repo) {
	t.Helper()
	ts = newTestSite(t, files)
	ts.history = localgit.Source{Dir: dt.DirPath(ts.dir)}
	return ts, testgit.New(t, ts.dir)
}

// wantPublished checks one page, both ways of asking. hours is how long ago
// it was published.
func (ts *testSite) wantPublished(file sitefiles.Path, state PublishState, hours int, exact bool) {
	ts.t.Helper()
	one, err := ts.Published(ts.t.Context(), file)
	if err != nil {
		ts.t.Fatal(err)
	}
	all, err := ts.AllPublished(ts.t.Context())
	if err != nil {
		ts.t.Fatal(err)
	}
	got, listed := all.Pages[file]
	if got != one && (listed || one.State == PublishedOnce) {
		ts.t.Errorf("%s: %+v alone, %+v with all", file, one, got)
	}
	ago := 0
	if !one.First.IsZero() {
		ago = int(time.Since(one.First).Round(time.Hour).Hours())
	}
	if one.State != state || ago != hours || one.Exact != exact || (one.Reason == "") != (exact || state == NeverPublished) {
		ts.t.Errorf("%s: got %+v, %d hours ago; want %s, %d, %v", file, one, ago, state, hours, exact)
	}
}

func TestPublished(t *testing.T) {
	const draft, live, broken = "---\ntitle: A\ndraft: true\n---\n", "---\ntitle: A\n---\n", "---\ntitle: [\n---\n"
	ts, r := newGitSite(t, map[string]string{
		"hugo.yaml":            "title: Site\n",
		"content/live.md":      live,
		"content/draft.md":     draft,
		"content/later.md":     draft,
		"content/gone.md":      live + "Quite another text, so that Git sees no rename.\n",
		"content/withdrawn.md": live + "Withdrawn.\n",
		"content/broken.md":    broken,
		"content/false.md":     "---\nDraft: false\n---\n",
		"content/text.md":      "Only text.\n",
	})
	r.Commit(50 * time.Hour)
	r.Write("content/later.md", live)
	r.Write("content/withdrawn.md", draft+"Withdrawn.\n")
	r.Git("rm", "-q", "content/gone.md")
	r.Commit(3 * time.Hour)
	r.Write("content/new.md", live)
	err := ts.Load(t.Context(), Refuse)
	if err != nil {
		t.Fatal(err)
	}
	ts.wantPublished("content/live.md", PublishedOnce, 50, true)
	ts.wantPublished("content/draft.md", NeverPublished, 0, false)
	ts.wantPublished("content/later.md", PublishedOnce, 3, true)
	ts.wantPublished("content/gone.md", PublishedOnce, 50, true)
	ts.wantPublished("content/withdrawn.md", PublishedOnce, 50, true)
	ts.wantPublished("content/broken.md", PublishUnknown, 0, false)
	ts.wantPublished("content/false.md", PublishedOnce, 50, true)
	ts.wantPublished("content/text.md", PublishedOnce, 50, true)
	// Not committed, and Javert has nothing about it either.
	ts.wantPublished("content/new.md", NeverPublished, 0, false)
	ts.wantPublished("content/nowhere.md", NeverPublished, 0, false)

	// Javert's own history counts as well.
	ts.mustSave(setField, "content/draft.md", "draft", "false")
	ts.mustSave(setField, "content/draft.md", "draft", "true")
	ts.exec(`UPDATE changes SET saved_at = ?`, time.Now().Add(-7*time.Hour).UTC().Format(time.RFC3339Nano))
	ts.wantPublished("content/draft.md", PublishedOnce, 7, true)
}

// TestOnlyPagesArePublished: the repository has other files with the names of
// content files.
func TestOnlyPagesArePublished(t *testing.T) {
	const page = "---\ntitle: A\n---\n"
	ts, r := newGitSite(t, map[string]string{
		"hugo.yaml":        "contentDir: posts\n",
		"README.md":        "Read me.\n",
		"layouts/all.html": "x",
		"posts/a.md":       page,
		"posts/gone.md":    page + "Another text.\n",
		"posts/b.html":     page,
	})
	r.Commit(50 * time.Hour)
	r.Git("rm", "-q", "posts/gone.md", "README.md")
	r.Commit(3 * time.Hour)
	err := ts.Load(t.Context(), Refuse)
	if err != nil {
		t.Fatal(err)
	}
	all, err := ts.AllPublished(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := slices.Sorted(maps.Keys(all.Pages))
	if want := []sitefiles.Path{"posts/a.md", "posts/b.html", "posts/gone.md"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPublishedUnknown(t *testing.T) {
	const draft, live = "---\ntitle: A\ndraft: true\n---\n", "---\ntitle: B\n---\n"
	ts := newTestSite(t, map[string]string{"hugo.yaml": "", "content/a.md": draft, "content/b.md": live})
	check := func(name string) {
		ts.wantPublished("content/a.md", PublishUnknown, 0, false)
		all, err := ts.AllPublished(t.Context())
		if err != nil || all.Incomplete == "" {
			t.Errorf("%s: %+v, %v", name, all, err)
		}
	}
	check("no source")
	ts.history = localgit.Source{Dir: dt.DirPath(ts.dir)}
	check("no repository")
	// Javert's own history still has an answer, though not an exact one.
	ts.mustSave(setField, "content/b.md", "title", `"C"`)
	ts.wantPublished("content/b.md", PublishedOnce, 0, false)

	// In a repository without commits nothing was ever published.
	testgit.New(t, ts.dir)
	ts.wantPublished("content/a.md", NeverPublished, 0, false)
	ts.wantPublished("content/b.md", PublishedOnce, 0, true)
}

// TestSitesPublished compares the answers for every page of the real sites
// with a much simpler way to find out.
func TestSitesPublished(t *testing.T) {
	for _, site := range testsites.All(t) {
		t.Run(site.Name, func(t *testing.T) {
			t.Parallel()
			site.Need(t)
			root := gitRoot(t, site.Dir)
			top := testgit.Clone(t, root)
			rel, err := filepath.Rel(root, site.Dir)
			if err != nil {
				t.Fatal(err)
			}
			ts := &testSite{t: t, dir: filepath.Join(top.Dir, rel), db: dt.Filepath(filepath.Join(t.TempDir(), "site.db"))}
			ts.open()
			ts.history = localgit.Source{Dir: dt.DirPath(ts.dir)}
			start := time.Now()
			all, err := ts.AllPublished(t.Context())
			if err != nil || all.Incomplete != "" {
				t.Fatalf("%v, incomplete: %s", err, all.Incomplete)
			}
			took := time.Since(start)
			counts := map[PublishState]int{}
			for _, p := range all.Pages {
				counts[p.State]++
			}
			t.Logf("%v in %v", counts, took.Round(time.Millisecond))
			err = eachRow(t.Context(), ts.DB(), `SELECT path, draft FROM v_pages`, func(scan scanFunc) error {
				var file sitefiles.Path
				var draft bool
				err := scan(&file, &draft)
				p := all.Pages[file]
				// The clone holds what is committed, so a live page was published.
				if !draft && (p.State != PublishedOnce || !p.Exact || p.First.After(time.Now())) {
					t.Errorf("%s is live, but %+v", file, p)
				}
				if p.State == PublishUnknown {
					t.Errorf("%s: %+v", file, p)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// gitRoot returns the folder of the site's own repository.
func gitRoot(t *testing.T, dir string) string {
	t.Helper()
	fetched := filepath.Join(testsites.Repo(t), ".work", "test-sites")
	for ; dir != fetched; dir = filepath.Dir(dir) {
		_, err := os.Stat(filepath.Join(dir, ".git"))
		if err == nil {
			return dir
		}
	}
	t.Skip("the site is a plain folder, without a Git repository")
	return ""
}
