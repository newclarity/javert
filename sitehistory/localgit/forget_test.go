package localgit

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/internal/testgit"
)

const (
	private = "Something nobody may read."
	odd     = "ü \"q\"\t.png"
)

// objects returns the content of everything that a repository has, whether or
// not a branch leads to it.
func objects(r testgit.Repo) string {
	return r.Git("cat-file", "--batch-all-objects", "--batch", "--unordered")
}

func files(t *testing.T, dir string) (found map[string]string) {
	t.Helper()
	found = map[string]string{}
	err := filepath.WalkDir(dir, func(name string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			if e != nil && e.Name() == ".git" {
				return fs.SkipDir
			}
			return err
		}
		data, err := os.ReadFile(name)
		found[strings.TrimPrefix(name, dir)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// TestForget removes a page from a history with everything that makes one
// complicated, and then does what the user is told to do.
func TestForget(t *testing.T) {
	bare := testgit.NewBare(t)
	r := testgit.New(t, t.TempDir())
	r.Write("site/first.md", "First.")
	r.Commit(9 * time.Hour)
	first := r.Git("rev-parse", "HEAD")
	r.Git("tag", "before")
	r.Write("site/old name.md", long+private)
	r.Commit(8 * time.Hour)
	r.Write("site/page/x.txt", private)
	r.Git("mv", "site/old name.md", "site/page/index.md")
	r.Write("site/page/"+odd, "\x00"+private)
	r.Commit(7 * time.Hour)
	r.Git("tag", "-a", "-m", "D site/first.md\nM 100644 x site/first.md", "with")
	r.Git("checkout", "-q", "-b", "my-work", "HEAD~1")
	r.Write("site/other.md", "Other.")
	r.Commit(6 * time.Hour)
	r.Git("checkout", "-q", "main")
	r.Git("rm", "-q", "site/page/x.txt")
	r.Git("commit", "-q", "-m", "Remove one\n\nD site/first.md\ndata 5\n")
	r.Git("merge", "-q", "--no-edit", "my-work")
	r.Git("remote", "add", "hub", bare.Dir)
	r.Git("push", "-q", "hub", "main", "my-work", "--tags")
	messages := r.Git("log", "--branches", "--format=%an %ad %cd %B")

	// The page was deleted, another file is edited, and one is staged.
	err := os.RemoveAll(filepath.Join(r.Dir, "site/page"))
	if err != nil {
		t.Fatal(err)
	}
	r.Write("site/first.md", "First, edited.")
	r.Write("site/staged.md", "Staged.")
	r.Git("add", "site/staged.md")
	before := files(t, r.Dir)

	s := Source{Dir: dt.DirPath(filepath.Join(r.Dir, "site"))}
	traces, err := s.Trace(t.Context(), "page/index.md", true)
	want := []string{"site/old name.md", "site/page/index.md", "site/page/x.txt", "site/page/" + odd}
	if err != nil || !slices.Equal(traces.Files, want) || len(traces.StillUsed) != 0 {
		t.Fatalf("%q, %v", traces, err)
	}
	f, err := s.Forget(t.Context(), traces.Files)
	if err != nil {
		t.Fatal(err)
	}
	if got := files(t, r.Dir); len(got) != len(before) || got["/site/first.md"] != "First, edited." {
		t.Errorf("the working folder has %v", got)
	}
	if got := r.Git("status", "--short"); got != "M site/first.md\nA  site/staged.md" {
		t.Errorf("status: %q", got)
	}
	if got := r.Git("log", "--branches", "--format=%an %ad %cd %B"); got != messages {
		t.Errorf("the commits are\n%s\nand were\n%s", got, messages)
	}
	if r.Git("rev-parse", "before") != first {
		t.Error("a commit from before the page has another name")
	}
	if got := r.Git("ls-tree", "-r", "--name-only", "HEAD"); got != "site/first.md\nsite/other.md" {
		t.Errorf("the last commit has %q", got)
	}
	if !slices.Equal(f.Refs, []string{"refs/heads/main", "refs/heads/my-work", "refs/tags/with"}) {
		t.Errorf("refs: %q", f.Refs)
	}
	if len(f.Remaining) != 0 {
		t.Errorf("remaining: %q", f.Remaining)
	}
	// Nothing was sent.
	if !strings.Contains(objects(bare), private) || !strings.Contains(objects(r), private) {
		t.Error("Forget did more than it may")
	}
	for _, command := range slices.Concat(f.Push, f.CleanUp) {
		cmd := exec.Command("sh", "-c", command)
		cmd.Dir = r.Dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v: %s", command, err, out)
		}
	}
	bare.Git("gc", "-q", "--prune=now")
	if strings.Contains(objects(r), private) || strings.Contains(objects(bare), private) {
		t.Error("the text is still in a repository")
	}
	r.Git("fsck", "--strict")
	if bare.Git("rev-parse", "main") != r.Git("rev-parse", "main") {
		t.Error("the server has another history")
	}
}

func TestTraceStopsAtOtherPages(t *testing.T) {
	r := testgit.New(t, t.TempDir())
	r.Write("a.md", long)
	r.Commit(9 * time.Hour)
	r.Git("mv", "a.md", "b.md")
	r.Commit(8 * time.Hour)
	r.Write("a.md", "Another page.")
	r.Write("dir/index.md", "Folder.")
	r.Write("dir/index.fr.md", "Dossier.")
	r.Commit(7 * time.Hour)
	s := Source{Dir: dt.DirPath(r.Dir)}
	traces, err := s.Trace(t.Context(), "b.md", false)
	if err != nil || !slices.Equal(traces.Files, []string{"b.md"}) || !slices.Equal(traces.StillUsed, []string{"a.md"}) {
		t.Errorf("%q, %v", traces, err)
	}
	traces, err = s.Trace(t.Context(), "dir/index.fr.md", false)
	if err != nil || !slices.Equal(traces.Files, []string{"dir/index.fr.md"}) {
		t.Errorf("one language: %q, %v", traces, err)
	}
}

func TestTraceRefuses(t *testing.T) {
	r := testgit.New(t, t.TempDir())
	r.Write("a.md", "one")
	r.Commit(9 * time.Hour)
	r.Commit(8 * time.Hour)
	check := func(name, dir string) {
		_, err := Source{Dir: dt.DirPath(dir)}.Trace(t.Context(), "a.md", false)
		if !errors.Is(err, ErrCannotRewrite) {
			t.Errorf("%s: %v", name, err)
		}
	}
	check("shallow", testgit.Clone(t, "file://"+r.Dir, "--depth", "1").Dir)
	other := filepath.Join(t.TempDir(), "other")
	r.Git("worktree", "add", "-q", "-b", "other", other)
	check("worktrees", r.Dir)
	r.Git("worktree", "remove", other)
	r.Git("checkout", "-q", "--detach")
	check("no branch", r.Dir)
}

func TestForgetTellsWhatRemains(t *testing.T) {
	r := testgit.New(t, t.TempDir())
	r.Write("a.md", private)
	r.Write("b.md", "stays")
	r.Commit(9 * time.Hour)
	r.Git("update-ref", "refs/remotes/hub/main", "HEAD")
	r.Git("update-ref", "refs/remotes/hub/theirs", "HEAD")
	r.Write("b.md", "stashed")
	r.Git("stash", "-q")
	f, err := Source{Dir: dt.DirPath(r.Dir)}.Forget(t.Context(), []string{"a.md"})
	if err != nil || !slices.Equal(f.Remaining, []string{"refs/remotes/hub/main", "refs/remotes/hub/theirs", "refs/stash"}) {
		t.Errorf("%+v, %v", f, err)
	}
}

func TestQuoteAll(t *testing.T) {
	got := quoteAll([]string{"plain-1.0/x", "it's; rm -rf ~", "$(x)", "ü"})
	if got != `plain-1.0/x 'it'\''s; rm -rf ~' '$(x)' 'ü'` {
		t.Error(got)
	}
}
