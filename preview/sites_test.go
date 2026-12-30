package preview

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/internal/testsites"
	"github.com/newclarity/javert/siteurls"
	"github.com/newclarity/javert/siteurls/localhugo"
)

// listing returns every folder and file, with what tells two versions apart.
func listing(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(dir, func(name string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			found[name] = "folder"
			return err
		}
		data, err := os.ReadFile(name)
		found[name] = fmt.Sprintf("%x", sha256.Sum256(data))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// TestSitesPreview previews up to ten pages of each real site at a time, and
// says how long that takes.
func TestSitesPreview(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	for i, site := range testsites.All(t) {
		// The sites come one after another, for the times.
		t.Run(fmt.Sprintf("site-%d", i+1), func(t *testing.T) {
			previewSite(t, site.Copy(t))
		})
	}
}

func previewSite(t *testing.T, dir string) {
	source := localhugo.Source{Dir: dt.DirPath(dir)}
	before := listing(t, dir)
	pages, err := source.Pages(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pages = slices.DeleteFunc(pages, func(p siteurls.Page) bool {
		return p.MadeFrom != siteurls.FromFile || p.File == "" || p.URL == "" || p.Unbuilt == siteurls.LinkOnly || p.Kind != "page" && p.Kind != "home"
	})
	// Regular pages first.
	slices.SortStableFunc(pages, func(a, b siteurls.Page) int { return strings.Compare(b.Kind, a.Kind) })
	texts := map[int64][]byte{}
	s := NewSite(Args{Hugo: localhugo.Preview{Source: source, Work: dt.DirPath(filepath.Join(t.TempDir(), "work"))}, Logger: slog.New(slog.DiscardHandler)})
	ts := &testSite{Site: s, t: t, dir: dir}
	defer ts.close()
	put := func(id int64, mark string) {
		t.Helper()
		_, err := s.Put(id, pages[id-1].File, append(slices.Clone(texts[id]), "\n\n"+mark+"\n"...))
		if err != nil {
			t.Fatal(err)
		}
	}
	check := func(id int64, mark string) {
		t.Helper()
		for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			status, _ := s.Status(id)
			if status.Failure != nil {
				t.Fatalf("a page failed: %s", localhugo.Message(status.Failure))
			}
			if status.UpToDate() {
				if !strings.HasSuffix(status.URL, pages[id-1].URL) {
					t.Errorf("the preview of a page has another path")
				}
				// The layout of a home page need not show the page's text.
				text := ts.get(status.URL)
				if !strings.Contains(text, mark) && (pages[id-1].Kind == "page" || !strings.Contains(text, "<html")) {
					t.Errorf("page %d of kind %s does not show its text", id, pages[id-1].Kind)
				}
				return
			}
		}
		t.Fatal("waited too long")
	}
	for i, page := range pages[:min(10, len(pages))] {
		texts[int64(i+1)], err = os.ReadFile(filepath.Join(dir, page.File))
		if err != nil {
			t.Fatal(err)
		}
	}
	open := 0
	for _, n := range []int{1, 2, 5, 10} {
		if n > len(texts) {
			break
		}
		started := time.Now()
		for id := open + 1; id <= n; id++ {
			put(int64(id), "first draft")
		}
		for ; open < n; open++ {
			check(int64(open+1), "first draft")
		}
		opened := time.Since(started)
		var took []int
		for i := range 3 {
			// Not in step with Hugo, which looks for changes twice a second.
			time.Sleep(time.Duration(150*i) * time.Millisecond)
			started = time.Now()
			mark := fmt.Sprintf("draft %d of %d", i, n)
			put(int64(i%n+1), mark)
			check(int64(i%n+1), mark)
			took = append(took, int(time.Since(started).Milliseconds()))
		}
		t.Logf("%d open: opened in %d ms, refreshed in %v ms", n, opened.Milliseconds(), took)
	}
	after := listing(t, dir)
	if !maps.Equal(before, after) {
		for name := range after {
			if before[name] != after[name] {
				t.Errorf("the site has a new or changed %s", filepath.Base(name))
			}
		}
	}
}
