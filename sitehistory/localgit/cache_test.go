package localgit

import (
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/internal/testgit"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitehistory"
)

// TestCache changes the repository in every way that has to be noticed.
func TestCache(t *testing.T) {
	r := testgit.New(t, t.TempDir())
	s := Source{Dir: dt.DirPath(r.Dir), Cache: &Cache{}}
	count := func(want int, when string) {
		t.Helper()
		n := 0
		_, err := s.Versions(t.Context(), func(sitefiles.Path) bool { return true }, func(sitehistory.Version) error {
			n++
			return nil
		})
		if err != nil || n != want {
			t.Errorf("%s: %d versions, %v; want %d", when, n, err, want)
		}
	}
	count(0, "without commits")
	r.Write("a.md", "one")
	r.Commit(9 * time.Hour)
	count(1, "one commit")
	count(1, "again")
	r.Git("checkout", "-q", "--detach")
	r.Write("a.md", "two")
	r.Commit(8 * time.Hour)
	count(2, "on no branch")
	r.Git("checkout", "-q", "main")
	count(1, "back on the branch")
	r.Git("checkout", "-q", "-b", "other")
	r.Write("a.md", "three")
	r.Commit(7 * time.Hour)
	r.Git("checkout", "-q", "main")
	count(2, "another branch")
	r.Git("branch", "-q", "-D", "other")
	count(1, "without the branch")
}
