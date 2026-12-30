package engine

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/internal/testsites"
	"github.com/newclarity/javert/siteurls/localhugo"
)

// bulkEdits are changes to every page at once. Each may change only the lines
// it is about.
var bulkEdits = []struct {
	name, query string
	// key is the front matter key whose lines may change, or "" for the body.
	key string
}{
	{"titles", `UPDATE fields SET value = json_quote((value ->> '$') || ' (edited)') WHERE key = 'title' AND json_type(value) = 'text'`, "title"},
	{"archived", `UPDATE pages SET archived = 1 - archived`, "archived"},
	{"new field", `INSERT INTO fields (page_id, key, value) SELECT id, 'javert_test', '["a",{"b":1}]' FROM pages`, "javert_test"},
	{"most used term", `UPDATE page_terms SET label = 'Renamed term' WHERE term_id = (SELECT term_id FROM page_terms GROUP BY term_id ORDER BY count(*) DESC, term_id LIMIT 1)`, "*terms"},
	{"text", `UPDATE pages SET body = body || char(10) || 'Edited.' || char(10)`, ""},
}

// TestSites runs on a copy of every real site there is; see testsites.txt.
func TestSites(t *testing.T) {
	for _, site := range testsites.All(t) {
		t.Run(site.Name, func(t *testing.T) {
			t.Parallel()
			ts := &testSite{t: t, dir: site.Copy(t), db: dt.Filepath(filepath.Join(t.TempDir(), "site.db"))}
			original := ts.tree()
			start := time.Now()
			ts.open()
			t.Logf("loaded %s pages, %s terms and %s problems in %v", ts.text(`SELECT count(*) FROM pages`),
				ts.text(`SELECT count(*) FROM terms`), ts.text(`SELECT count(*) FROM problems`), time.Since(start).Round(time.Millisecond))
			if ts.text(`SELECT count(*) FROM problems`) != "0" || ts.text(`SELECT warnings FROM site`) != "[]" {
				t.Errorf("problems: %s, warnings: %s", ts.text(`SELECT group_concat(path || ': ' || message) FROM problems`), ts.text(`SELECT warnings FROM site`))
			}
			t.Run("agrees with Hugo", func(t *testing.T) { agreesWithHugo(t, ts) })
			t.Run("addresses of terms", func(t *testing.T) { addressesOfTerms(t, ts, original) })
			t.Run("save without edits", func(t *testing.T) {
				saved := ts.mustSave("")
				if saved.ID != 0 {
					t.Errorf("saved %+v", saved.Plan.Changes)
				}
				ts.wantOnly(original, nil)
			})
			t.Run("one small edit", func(t *testing.T) { oneEdit(t, ts, original) })
			for _, edit := range bulkEdits {
				t.Run("edit of every page: "+edit.name, func(t *testing.T) {
					start := time.Now()
					saved := ts.mustSave(edit.query)
					t.Logf("changed %d files in %v", len(saved.Plan.Changes), time.Since(start).Round(time.Millisecond))
					checkLines(t, ts, original, saved, edit.key)
					if saved.ID == 0 {
						return
					}
					_, err := ts.Undo(t.Context(), saved.ID, UndoRequest{By: ann})
					if err != nil {
						t.Fatal(err)
					}
					ts.wantOnly(original, nil)
				})
			}
			t.Run("failure partway", func(t *testing.T) { failsPartway(t, ts, original) })
			t.Run("file edited after load", func(t *testing.T) { editedAfterLoad(t, ts, original) })
			t.Run("rebuilt database", func(t *testing.T) {
				ts.db = dt.Filepath(filepath.Join(t.TempDir(), "again.db"))
				before := ts.revision()
				ts.open()
				if ts.revision() != before {
					t.Error("the site loads differently")
				}
			})
		})
	}
}

// aPage returns a page that has a title.
func aPage(ts *testSite) string {
	return ts.text(`SELECT path FROM v_pages WHERE title IS NOT NULL ORDER BY kind = 'page' DESC, path LIMIT 1`)
}

func oneEdit(t *testing.T, ts *testSite, original map[string]string) {
	page := aPage(ts)
	saved := ts.mustSave(setField, page, "title", `"A \"new\" title: yes"`)
	if len(saved.Plan.Changes) != 1 || string(saved.Plan.Changes[0].Path) != page {
		t.Errorf("changed %+v", saved.Plan.Changes)
	}
	checkLines(t, ts, original, saved, "title")
	_, err := ts.Undo(t.Context(), saved.ID, UndoRequest{By: ann})
	if err != nil {
		t.Fatal(err)
	}
	ts.wantOnly(original, nil)
}

// checkLines checks that only the files saved differ from the original, and
// in them only the lines of key.
func checkLines(t *testing.T, ts *testSite, original map[string]string, saved Saved, key string) {
	t.Helper()
	keys := []string{key}
	if key == "*terms" {
		keys = strings.Split(ts.text(`SELECT group_concat(name) FROM taxonomies`), ",")
	}
	now := ts.tree()
	for _, change := range saved.Plan.Changes {
		file := string(change.Path)
		if key == "" {
			if now[file] != original[file]+"\nEdited.\n" {
				t.Errorf("%s: more than the text changed", file)
			}
		}
		if key != "" && withoutKeys(now[file], keys) != withoutKeys(original[file], keys) {
			t.Errorf("%s: more than %s changed:\n%s", file, key, now[file])
		}
		if now[file] == original[file] {
			t.Errorf("%s did not change", file)
		}
		now[file] = original[file]
	}
	if !maps.Equal(now, original) {
		t.Error("a file changed that was not in the plan")
	}
}

// withoutKeys drops the YAML lines of some top-level keys. It is deliberately
// not the engine's own code.
func withoutKeys(text string, keys []string) string {
	var out strings.Builder
	inside, fences := false, 0
	for line := range strings.Lines(text) {
		if strings.TrimSpace(line) == "---" {
			fences++
		}
		name, _, _ := strings.Cut(line, ":")
		switch {
		case fences != 1:
			inside = false
		case line[0] != ' ' && line[0] != '-':
			inside = slices.Contains(keys, name)
		}
		if !inside {
			out.WriteString(line)
		}
	}
	return out.String()
}

// failsPartway makes the folder of the last page to be saved read-only, so
// that the save fails after it has replaced other files.
func failsPartway(t *testing.T, ts *testSite, original map[string]string) {
	last := ts.text(`SELECT path FROM pages ORDER BY path DESC LIMIT 1`)
	dir := filepath.Join(ts.dir, filepath.Dir(last))
	err := os.Chmod(dir, 0o555)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ts.save(`UPDATE pages SET body = body || 'x'`)
	chmodErr := os.Chmod(dir, 0o755)
	if !errors.Is(err, ErrSaving) || !errors.Is(err, os.ErrPermission) {
		t.Errorf("error = %v", err)
	}
	if chmodErr != nil {
		t.Fatal(chmodErr)
	}
	ts.wantOnly(original, nil)
	plan, err := ts.Plan(t.Context())
	if err != nil || !plan.Empty() {
		t.Errorf("after the failure: %+v, %v", plan, err)
	}
}

func editedAfterLoad(t *testing.T, ts *testSite, original map[string]string) {
	page := aPage(ts)
	byHand := strings.Replace(original[page], "---\n", "---\nby_hand: true\n", 1) + "By hand.\n"
	ts.write(page, byHand)
	_, err := ts.save(`UPDATE pages SET body = body || 'x' WHERE path = ?`, page)
	if !errors.Is(err, ErrConflict) {
		t.Errorf("both changed the text: %v", err)
	}
	ts.wantOnly(original, map[string]string{page: byHand})
	saved := ts.mustSave(setField, page, "javert_test", "1")
	got := ts.read(page)
	if withoutKeys(got, []string{"javert_test"}) != byHand || !strings.Contains(got, "\njavert_test: 1\n") {
		t.Errorf("merged into:\n%s", got)
	}
	_, err = ts.Undo(t.Context(), saved.ID, UndoRequest{By: ann})
	if err != nil {
		t.Fatal(err)
	}
	ts.wantOnly(original, map[string]string{page: byHand})
	ts.write(page, original[page])
	err = ts.Load(t.Context(), Refuse)
	if err != nil {
		t.Fatal(err)
	}
}

// agreesWithHugo compares the engine's idea of the site with Hugo's own.
func agreesWithHugo(t *testing.T, ts *testSite) {
	hugo, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	run := func(args ...string) string {
		cmd := exec.Command(hugo, args...)
		cmd.Dir = ts.dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("hugo %q: %v", args, err)
		}
		return string(out)
	}
	var config struct{ Taxonomies map[string]string }
	err = json.Unmarshal([]byte(run("config", "--format", "json")), &config)
	if err != nil {
		t.Fatal(err)
	}
	taxonomies := strings.Join(slices.Sorted(maps.Values(config.Taxonomies)), ",")
	if got := ts.text(`SELECT coalesce(group_concat(name), '') FROM (SELECT name FROM taxonomies ORDER BY name)`); got != taxonomies {
		t.Errorf("taxonomies are %s, but Hugo has %s", got, taxonomies)
	}
	rows, err := csv.NewReader(strings.NewReader(run("list", "all"))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	pathCol, kindCol, sectionCol := slices.Index(rows[0], "path"), slices.Index(rows[0], "kind"), slices.Index(rows[0], "section")
	for _, row := range rows[1:] {
		// Hugo also lists pages that a content adapter makes.
		if isContentPath(row[pathCol]) {
			want[row[pathCol]] = row[kindCol] + "," + row[sectionCol]
		}
	}
	got := map[string]string{}
	err = eachRow(t.Context(), ts.DB(), `SELECT path, kind || ',' || section FROM pages WHERE kind <> 'resource'`, func(scan scanFunc) error {
		var file, text string
		err := scan(&file, &text)
		got[file] = text
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range slices.Sorted(maps.Keys(want)) {
		if got[file] != want[file] {
			t.Errorf("%s is %q, but Hugo has %q", file, got[file], want[file])
		}
		delete(got, file)
	}
	for file := range got {
		t.Errorf("Hugo has no page for %s", file)
	}
}

// addressesOfTerms checks that Hugo gives every term in use an address, and
// that a full build publishes a page there.
func addressesOfTerms(t *testing.T, ts *testSite, original map[string]string) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	start := time.Now()
	ts.urls = localhugo.Source{Dir: dt.DirPath(ts.dir)}
	err = ts.LoadURLs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("asked Hugo in %v; %s terms share an address, and the slug is not the end of the address of %s", time.Since(start).Round(time.Millisecond),
		ts.text(`SELECT count(*) FROM v_terms WHERE same_url > 0`), ts.text(`SELECT count(*) FROM terms WHERE url NOT LIKE '%/' || slug || '/'`))
	ts.wantOnly(original, nil)
	unknown := ts.rows(`SELECT taxonomy || '/' || slug FROM v_terms WHERE url IS NULL AND pages > 0`)
	if len(unknown) > 0 {
		t.Errorf("no address for %q", unknown)
	}
	t.Logf("pages: %s", strings.Join(ts.rows(`SELECT made_from || ' ' || kind || ' ' || count(*) FROM hugo_pages GROUP BY made_from, kind`), ", "))
	if lost := ts.rows(`SELECT file FROM hugo_pages WHERE file IS NOT NULL AND page_id IS NULL`); len(lost) > 0 {
		t.Errorf("Hugo has pages of files that are not loaded: %d, such as %s", len(lost), lost[0])
	}
	if lost := ts.rows(`SELECT path FROM pages WHERE kind <> 'resource' AND id NOT IN (SELECT page_id FROM hugo_pages WHERE page_id IS NOT NULL)`); len(lost) > 0 {
		t.Errorf("no page in Hugo for %d files, such as %s", len(lost), lost[0])
	}
	base, err := url.Parse(ts.text(`SELECT base_url FROM site`))
	if err != nil {
		t.Fatal(err)
	}
	public := t.TempDir()
	cmd := exec.Command("hugo", "--destination", public, "--buildDrafts", "--buildExpired", "--buildFuture", "--quiet")
	cmd.Dir = copyOf(t, ts)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, address := range ts.rows(`SELECT DISTINCT url FROM hugo_pages WHERE url IS NOT NULL AND unbuilt <> 'link'`) {
		file, err := url.PathUnescape(strings.TrimPrefix(address, strings.TrimSuffix(base.Path, "/")))
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(file, "/") {
			file += "index.html"
		}
		_, err = os.Stat(filepath.Join(public, file))
		if err != nil {
			t.Error(err)
		}
	}
}

// copyOf returns a copy of the site for a full build, which writes to it.
func copyOf(t *testing.T, ts *testSite) (dir string) {
	t.Helper()
	dir = t.TempDir()
	err := os.CopyFS(dir, os.DirFS(ts.dir))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func isContentPath(file string) bool {
	return hugoconf.IsContent(file)
}
