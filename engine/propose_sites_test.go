package engine

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/internal/testsites"
	"github.com/newclarity/javert/siteurls/localhugo"
)

// TestProposeOnSites renames the most used term of a copy of every real site.
func TestProposeOnSites(t *testing.T) {
	for _, site := range testsites.All(t) {
		t.Run(site.Name, func(t *testing.T) {
			t.Parallel()
			ts := &testSite{t: t, dir: site.Copy(t), db: dt.Filepath(filepath.Join(t.TempDir(), "site.db"))}
			original := ts.tree()
			ts.open()
			if ts.text(`SELECT count(*) FROM terms`) == "0" {
				t.Skip("the site has no terms")
			}
			ts.urls = localhugo.Source{Dir: dt.DirPath(ts.dir)}
			err := ts.LoadURLs(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var id int64
			var address string
			err = ts.DB().QueryRowContext(t.Context(), `SELECT id, url FROM v_terms WHERE url IS NOT NULL ORDER BY pages DESC, id LIMIT 1`).Scan(&id, &address)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			p, err := ts.Propose(t.Context(), RenameTerm{Term: id, Name: "Renamed by a Test"}, ProposeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%d files, %d redirects, warnings %q, in %v", len(p.Files), len(p.Redirects), p.codes(), time.Since(start).Round(time.Millisecond))
			ts.wantOnly(original, nil)
			if len(p.Redirects) == 0 || p.Redirects[0].From != address {
				t.Errorf("redirects are %+v", p.Redirects)
			}
			ts.make(p)
			ts.reload()
			err = ts.LoadURLs(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if got := ts.text(`SELECT url || ' ' || name FROM v_terms WHERE slug = 'renamed-by-a-test'`); got != p.Redirects[0].To+" Renamed by a Test" {
				t.Errorf("the term is %s, want %s", got, p.Redirects[0].To)
			}
		})
	}
}
