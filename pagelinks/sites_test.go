package pagelinks

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/newclarity/javert/internal/testsites"
)

// aLink matches the inline links to a path of two folders.
var aLink = regexp.MustCompile(`\]\((/[\w-]+/[\w-]+/)[)#?]`)

// TestSites moves every address of two folders that the pages of the real
// sites link to, one at a time, and checks that nothing else changes.
func TestSites(t *testing.T) {
	for _, site := range testsites.All(t) {
		t.Run(site.Name, func(t *testing.T) {
			t.Parallel()
			site.Need(t)
			pages, addresses := map[string]string{}, map[string]bool{}
			dir := os.DirFS(site.Dir)
			err := fs.WalkDir(dir, "content", func(name string, e fs.DirEntry, err error) error {
				if err != nil || e.IsDir() || MarkupOf(name) != Markdown {
					return err
				}
				data, err := fs.ReadFile(dir, name)
				pages[name] = string(data)
				for _, m := range aLink.FindAllStringSubmatch(string(data), -1) {
					addresses[m[1]] = true
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			changed, unsure := 0, 0
			for address := range addresses {
				const moved = "/moved-by-the-test/"
				r := NewRewriter("https://site.test/", "/", []Move{{From: address, To: moved}})
				links := 0
				for name, body := range pages {
					got := r.Rewrite(body, Markdown)
					links += got.Changed
					unsure += len(got.Unsure)
					back := strings.ReplaceAll(got.Text, strings.TrimSuffix(moved, "/"), strings.TrimSuffix(address, "/"))
					if back != body {
						t.Errorf("%s: more than links to %s changed", name, address)
					}
				}
				changed += links
			}
			t.Logf("%d pages, %d addresses, %d links changed, unsure %d times", len(pages), len(addresses), changed, unsure)
		})
	}
}
