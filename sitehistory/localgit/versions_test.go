package localgit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/internal/testgit"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitehistory"
)

func isMD(file sitefiles.Path) bool { return strings.HasSuffix(string(file), ".md") }

// versions returns each version as "path=content@hours ago", sorted and once.
func versions(t *testing.T, dir string) (found []string, coverage sitehistory.Coverage, err error) {
	t.Helper()
	coverage, err = Source{Dir: dt.DirPath(dir)}.Versions(t.Context(), isMD, func(v sitehistory.Version) error {
		found = append(found, fmt.Sprintf("%s=%s@%.0f", v.Path, v.Data, time.Since(v.Time).Hours()))
		return nil
	})
	slices.Sort(found)
	return slices.Compact(found), coverage, err
}

func wantVersions(t *testing.T, dir string, missing string, want ...string) {
	t.Helper()
	got, coverage, err := versions(t, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if (missing == "") != (coverage.Missing == "") || !strings.Contains(coverage.Missing, missing) {
		t.Errorf("missing: %q, want %q", coverage.Missing, missing)
	}
}

const long = "one\ntwo\nthree\nfour\nfive\nsix\nseven\n"

func TestVersions(t *testing.T) {
	r := testgit.New(t, t.TempDir())
	wantVersions(t, r.Dir, "")
	r.Write("site/a.md", long)
	r.Write("site/ü \"q\".md", "odd name")
	r.Write("site/other.txt", "not wanted")
	r.Write("outside.md", "not in the site")
	r.Commit(9 * time.Hour)
	r.Git("mv", "site/a.md", "site/b.md")
	r.Commit(8 * time.Hour)
	r.Write("site/b.md", long+"more")
	r.Git("mv", "site/b.md", "site/c.md")
	r.Git("rm", "-q", "site/ü \"q\".md")
	r.Commit(7 * time.Hour)
	site := filepath.Join(r.Dir, "site")
	history := []string{
		"a.md=" + long + "@9",
		"b.md=" + long + "@8", "b.md=" + long + "@9",
		"c.md=" + long + "@8", "c.md=" + long + "@9", "c.md=" + long + "more@7",
		"ü \"q\".md=odd name@9",
	}
	wantVersions(t, site, "", history...)

	// A branch counts, and so does what is only made in a merge.
	r.Git("checkout", "-q", "-b", "other", "HEAD~1")
	r.Write("site/branch.md", "on a branch")
	r.Commit(6 * time.Hour)
	r.Git("checkout", "-q", "main")
	r.Git("merge", "-q", "--no-commit", "other")
	r.Write("site/merge.md", "in the merge")
	r.Commit(5 * time.Hour)
	history = append(history, "branch.md=on a branch@5", "branch.md=on a branch@6", "merge.md=in the merge@5")
	slices.Sort(history)
	wantVersions(t, site, "", history...)

	// The stash and the files that are not committed do not.
	r.Write("site/stashed.md", "stashed")
	r.Git("stash", "-q", "-u")
	r.Write("site/new.md", "new")
	wantVersions(t, site, "", history...)
}

func TestVersionsThatAreNotAllThere(t *testing.T) {
	r := testgit.New(t, t.TempDir())
	r.Write("a.md", "one")
	r.Commit(9 * time.Hour)
	r.Write("a.md", "two")
	r.Commit(8 * time.Hour)
	shallow := testgit.Clone(t, "file://"+r.Dir, "--depth", "1")
	wantVersions(t, shallow.Dir, "only the newest commits", "a.md=two@8")

	untracked := filepath.Join(r.Dir, "untracked")
	err := os.Mkdir(untracked, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	wantVersions(t, untracked, "does not track")
}

func TestVersionsInAnotherRepository(t *testing.T) {
	r := testgit.New(t, t.TempDir())
	inner := filepath.Join(r.Dir, "texts")
	err := os.Mkdir(inner, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	testgit.New(t, inner).Commit(time.Hour)
	r.Write("a.md", "one")
	r.Git("-c", "advice.addEmbeddedRepo=false", "add", "-A")
	r.CommitStaged(time.Hour)
	_, coverage, err := versions(t, r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if coverage.Gap("a.md") != "" || coverage.Gap("textsy/b.md") != "" || coverage.Gap("texts/b.md") == "" {
		t.Errorf("%+v", coverage)
	}
}

func TestVersionsUnknown(t *testing.T) {
	r := testgit.New(t, t.TempDir())
	r.Write("a.md", "one")
	r.Commit(time.Hour)
	blob := r.Git("rev-parse", "HEAD:a.md")
	err := os.Remove(filepath.Join(r.Dir, ".git", "objects", blob[:2], blob[2:]))
	if err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]Source{
		"no repository":   {Dir: dt.DirPath(t.TempDir())},
		"no Git":          {Dir: dt.DirPath(r.Dir), Git: "/nowhere/git"},
		"missing content": {Dir: dt.DirPath(r.Dir)},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := s.Versions(t.Context(), isMD, func(sitehistory.Version) error { return nil })
			if !errors.Is(err, sitehistory.ErrUnknown) {
				t.Errorf("got %v", err)
			}
		})
	}
}

// TestGitHookVariables makes sure that Git looks at the site and not at what
// a hook of another repository says.
func TestGitHookVariables(t *testing.T) {
	r := testgit.New(t, t.TempDir())
	r.Write("a.md", "one")
	r.Commit(time.Hour)
	t.Setenv("GIT_DIR", filepath.Join(t.TempDir(), "nowhere"))
	wantVersions(t, r.Dir, "", "a.md=one@1")
}
