package engine

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitefiles/localdir"
)

// oddSite is unlike the usual blog on purpose: no posts, other taxonomies,
// another content folder, two languages and all the front matter formats.
var oddSite = map[string]string{
	"config/_default/hugo.yaml":       "baseURL: https://odd.test/\ntitle: Odd\ncontentDir: texts\n",
	"config/_default/taxonomies.yaml": "flavour: flavours\nmood: moods\n",
	"config/_default/languages.yaml":  "en: {weight: 1}\nfr: {weight: 2}\n",
	"texts/_index.md":                 "---\ntitle: Home\n---\n",
	"texts/ice/cream.md":              "---\ntitle: Cream # sweet\nflavours: [Dark Chocolate, mint]\nempty:\nrating: 5\n---\nText.\n",
	"texts/ice/cream.fr.md":           "+++\ntitle = 'Crème'\nflavours = ['mint']\n+++\nTexte.\n",
	"texts/ice/sorbet/index.md":       "{\n  \"title\": \"Sorbet\",\n  \"flavours\": \"mint\",\n  \"moods\": [\"Happy\"]\n}\nCold.\n",
	"texts/ice/sorbet/recipe.md":      "---\ntitle: Recipe\n---\n",
	"texts/flavours/mint/_index.md":   "---\ntitle: Fresh Mint\n---\n",
	"texts/about/index.md":            "---\ntitle: About\n---\n",
	"texts/plain.md":                  "No front matter.\n",
	"texts/broken.md":                 "---\ntitle: [\n---\n",
	"data/menu.yaml":                  "# prices\ncream: 3\n",
	".javert/config.yaml":             "data_files: [data/*.yaml]\nignore: [texts/hidden/**]\n",
	"texts/hidden/secret.md":          "---\ntitle: Hidden\n---\n",
	"static/picture.bin":              "\x00\x01",
}

const cream = "texts/ice/cream.md"

type testSite struct {
	*Site
	t   *testing.T
	dir string
	db  dt.Filepath
}

func newTestSite(t *testing.T, files map[string]string) *testSite {
	t.Helper()
	ts := &testSite{t: t, dir: t.TempDir(), db: dt.Filepath(filepath.Join(t.TempDir(), "site.db"))}
	for name, text := range files {
		ts.write(name, text)
	}
	ts.open()
	return ts
}

// open opens the site; calling it again acts like a program that restarts.
func (ts *testSite) open() {
	ts.t.Helper()
	store, err := localdir.Open(dt.DirPath(ts.dir))
	if err != nil {
		ts.t.Fatal(err)
	}
	ts.Site, err = Open(ts.t.Context(), Options{Store: store, Database: ts.db})
	if err != nil {
		ts.t.Fatal(err)
	}
	site := ts.Site
	ts.t.Cleanup(func() {
		err := errors.Join(site.Close(), store.Close())
		if err != nil {
			ts.t.Error(err)
		}
	})
}

func (ts *testSite) write(name, text string) {
	ts.t.Helper()
	name = filepath.Join(ts.dir, name)
	err := os.MkdirAll(filepath.Dir(name), 0o755)
	if err != nil {
		ts.t.Fatal(err)
	}
	err = os.WriteFile(name, []byte(text), 0o644)
	if err != nil {
		ts.t.Fatal(err)
	}
}

func (ts *testSite) read(name string) string {
	ts.t.Helper()
	data, err := os.ReadFile(filepath.Join(ts.dir, name))
	if err != nil {
		ts.t.Fatal(err)
	}
	return string(data)
}

// tree returns every file of the site.
func (ts *testSite) tree() map[string]string {
	ts.t.Helper()
	return readTree(ts.t, ts.dir)
}

func readTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(name string, e fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case e.IsDir() && (name == filepath.Join(dir, localdir.StateDir) || e.Name() == ".git"):
			return fs.SkipDir
		case !e.Type().IsRegular():
			return nil
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, name)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// wantOnly checks that the site differs from before in just these files.
func (ts *testSite) wantOnly(before map[string]string, changed map[string]string) {
	ts.t.Helper()
	want := maps.Clone(before)
	maps.Copy(want, changed)
	got := ts.tree()
	for _, name := range slices.Sorted(maps.Keys(want)) {
		if got[name] != want[name] {
			ts.t.Errorf("%s:\ngot:\n%s\nwant:\n%s", name, got[name], want[name])
		}
	}
	for name := range got {
		_, wanted := want[name]
		if !wanted {
			ts.t.Errorf("new file %s", name)
		}
	}
}

func (ts *testSite) exec(query string, args ...any) {
	ts.t.Helper()
	_, err := ts.DB().ExecContext(ts.t.Context(), query, args...)
	if err != nil {
		ts.t.Fatal(err)
	}
}

func (ts *testSite) text(query string, args ...any) string {
	ts.t.Helper()
	var text string
	err := ts.DB().QueryRowContext(ts.t.Context(), query, args...).Scan(&text)
	if err != nil {
		ts.t.Fatalf("%s: %v", query, err)
	}
	return text
}

func (ts *testSite) revision() Revision {
	ts.t.Helper()
	r, err := ts.Revision(ts.t.Context())
	if err != nil {
		ts.t.Fatal(err)
	}
	return r
}

// save saves the edits made by query, or those already in the database.
func (ts *testSite) save(query string, args ...any) (Saved, error) {
	ts.t.Helper()
	r := Request{By: ann, Message: "test", Base: Base{Revision: ts.revision()}}
	if query != "" {
		r.Edit = func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, query, args...)
			return err
		}
	}
	return ts.Save(ts.t.Context(), r)
}

func (ts *testSite) mustSave(query string, args ...any) Saved {
	ts.t.Helper()
	saved, err := ts.save(query, args...)
	if err != nil {
		ts.t.Fatal(err)
	}
	return saved
}

const setField = `INSERT INTO fields (page_id, key, value) VALUES ((SELECT id FROM pages WHERE path = ?), ?, ?)
	ON CONFLICT (page_id, key) DO UPDATE SET value = excluded.value`

func TestLoadReadsTheSitesOwnSetup(t *testing.T) {
	ts := newTestSite(t, oddSite)
	for _, tt := range []struct{ query, want string }{
		{`SELECT group_concat(name, ' ') FROM (SELECT language || ':' || name AS name FROM taxonomies ORDER BY 1)`, "en:flavours en:moods fr:flavours fr:moods"},
		{`SELECT count(*) FROM pages`, "8"},
		{`SELECT group_concat(path || '=' || kind || ',' || language || ',' || section || ',' || slug, ' ') FROM (SELECT * FROM pages ORDER BY path)`,
			"texts/_index.md=home,en,, texts/about/index.md=page,en,,about texts/flavours/mint/_index.md=term,en,flavours,mint " +
				"texts/ice/cream.fr.md=page,fr,ice,cream texts/ice/cream.md=page,en,ice,cream " +
				"texts/ice/sorbet/index.md=page,en,ice,sorbet texts/ice/sorbet/recipe.md=resource,en,ice,recipe texts/plain.md=page,en,,plain"},
		{`SELECT group_concat(language || name || pages) FROM (SELECT * FROM v_terms WHERE slug = 'mint' ORDER BY language)`, "enFresh Mint2,frmint1"},
		{`SELECT name FROM v_terms WHERE slug = 'dark-chocolate'`, "Dark Chocolate"},
		{`SELECT group_concat(path) FROM problems`, "texts/broken.md"},
		{`SELECT group_concat(path) FROM data_files`, "data/menu.yaml"},
		{`SELECT title || base_url FROM site`, "Oddhttps://odd.test/"},
	} {
		got := ts.text(tt.query)
		if got != tt.want {
			t.Errorf("%s\n got %s\nwant %s", tt.query, got, tt.want)
		}
	}
}

func TestSaveWithoutEditsChangesNothing(t *testing.T) {
	ts := newTestSite(t, oddSite)
	saved := ts.mustSave("")
	if saved.ID != 0 || !saved.Plan.Empty() {
		t.Errorf("saved %+v", saved.Plan)
	}
	ts.wantOnly(oddSite, nil)
}

func TestSaveChangesOnlyWhatWasEdited(t *testing.T) {
	tests := []struct {
		name  string
		query string
		args  []any
		want  map[string]string
	}{
		{"title", setField, []any{cream, "title", `"Ice Cream"`},
			map[string]string{cream: "---\ntitle: Ice Cream # sweet\nflavours: [Dark Chocolate, mint]\nempty:\nrating: 5\n---\nText.\n"}},
		{"body", `UPDATE pages SET body = 'New.' WHERE path = ?`, []any{"texts/plain.md"},
			map[string]string{"texts/plain.md": "New."}},
		{"term removed", `DELETE FROM page_terms WHERE label = 'Dark Chocolate'`, nil,
			map[string]string{cream: "---\ntitle: Cream # sweet\nflavours: [mint]\nempty:\nrating: 5\n---\nText.\n"}},
		{"term rewritten on every page, in every format", `UPDATE page_terms SET label = 'Mint' WHERE label = 'mint'`, nil,
			map[string]string{
				cream:                       "---\ntitle: Cream # sweet\nflavours: [Dark Chocolate, Mint]\nempty:\nrating: 5\n---\nText.\n",
				"texts/ice/cream.fr.md":     "+++\ntitle = 'Crème'\nflavours = ['Mint']\n+++\nTexte.\n",
				"texts/ice/sorbet/index.md": "{\n  \"title\": \"Sorbet\",\n  \"flavours\": \"Mint\",\n  \"moods\": [\"Happy\"]\n}\nCold.\n",
			}},
		{"new term", `INSERT INTO terms (language, taxonomy, slug, label) VALUES ('en', 'moods', 'calm', 'Calm');
			INSERT INTO page_terms (page_id, term_id) SELECT p.id, t.id FROM pages p, terms t WHERE p.path = 'texts/ice/cream.md' AND t.slug = 'calm'`, nil,
			map[string]string{cream: "---\ntitle: Cream # sweet\nflavours: [Dark Chocolate, mint]\nempty:\nrating: 5\nmoods:\n  - Calm\n---\nText.\n"}},
		{"data file", `UPDATE data_files SET content = 'x: 1' || char(10)`, nil,
			map[string]string{"data/menu.yaml": "x: 1\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ts := newTestSite(t, oddSite)
			saved := ts.mustSave(tt.query, tt.args...)
			if saved.ID == 0 || len(saved.Plan.Changes) != len(tt.want) {
				t.Errorf("saved %+v", saved)
			}
			ts.wantOnly(oddSite, tt.want)
			// The database holds what was saved.
			plan, err := ts.Plan(t.Context())
			if err != nil || !plan.Empty() {
				t.Errorf("after the save: %+v, %v", plan, err)
			}
			_, err = ts.Undo(t.Context(), saved.ID, UndoRequest{By: bob})
			if err != nil {
				t.Fatal(err)
			}
			ts.wantOnly(oddSite, nil)
		})
	}
}

func TestEmptyValuesSurviveASave(t *testing.T) {
	page := "---\ntitle: A\nempty:\nblank: \"\"\nnothing: []\ntilde: ~\ntags:\ncategories: []\n---\n"
	ts := newTestSite(t, map[string]string{"hugo.toml": "", "content/a.md": page})
	ts.mustSave(setField, "content/a.md", "title", `"B"`)
	want := strings.Replace(page, "title: A", "title: B", 1)
	if got := ts.read("content/a.md"); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestArchived(t *testing.T) {
	for _, tt := range []struct {
		name, fm     string
		loaded, save int
		want         string
	}{
		{"absent stays absent", "url: /x/\n", 0, 0, "url: /x/\n"},
		{"absent to archived", "url: /x/\n", 0, 1, "archived: true\nurl: /x/\n"},
		{"true stays", "archived: true\nurl: /x/\n", 1, 1, "archived: true\nurl: /x/\n"},
		{"true to current", "archived: true\nurl: /x/\n", 1, 0, "url: /x/\n"},
		{"false stays", "archived: false\n", 0, 0, "archived: false\n"},
		{"false to archived", "archived: false # note\n", 0, 1, "archived: true # note\n"},
		{"True keeps its spelling", "archived: True\n", 1, 1, "archived: True\n"},
		{"True to current", "archived: True\n", 1, 0, ""},
		{"quoted is not archived, and stays", "archived: \"true\"\n", 0, 0, "archived: \"true\"\n"},
		{"empty stays", "archived:\n", 0, 0, "archived:\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			page := func(fm string) string { return "---\ntitle: One\n" + fm + "---\nbody\n" }
			files := map[string]string{"hugo.toml": "", "content/one.md": page(tt.fm), "content/two.md": page("archived: true\ntags: [b, a] # odd   spacing\n")}
			ts := newTestSite(t, files)
			var loaded int
			err := ts.DB().QueryRow(`SELECT archived FROM v_pages WHERE slug = 'one'`).Scan(&loaded)
			if err != nil || loaded != tt.loaded {
				t.Fatalf("loaded archived = %d, %v; want %d", loaded, err, tt.loaded)
			}
			saved := ts.mustSave(`UPDATE pages SET archived = ? WHERE slug = 'one'`, tt.save)
			if (saved.ID == 0) != (tt.fm == tt.want) {
				t.Errorf("saved %+v", saved.Plan)
			}
			ts.wantOnly(files, map[string]string{"content/one.md": page(tt.want)})
		})
	}
}

func TestArchivedMergesAndConflicts(t *testing.T) {
	files := map[string]string{"hugo.toml": "",
		"content/hand.md": "---\ntitle: H\n---\n", "content/both.md": "---\narchived: false\n---\n"}
	ts := newTestSite(t, files)
	ts.write("content/hand.md", "---\ntitle: H\narchived: true\n---\n")
	ts.write("content/both.md", "---\n---\n")
	now := ts.tree()
	plan, err := ts.Plan(t.Context())
	if err != nil || !plan.Empty() {
		t.Errorf("edits made only in the files must stay: %+v, %v", plan, err)
	}
	saved, err := ts.save(`UPDATE pages SET archived = 1 WHERE slug = 'both'`)
	if !errors.Is(err, ErrConflict) || len(saved.Plan.Conflicts) != 1 || saved.Plan.Conflicts[0].Key != "archived" {
		t.Errorf("saved %+v, error %v", saved.Plan, err)
	}
	ts.wantOnly(now, nil)
}

func TestTheDatabaseRefusesEditsItCannotSave(t *testing.T) {
	ts := newTestSite(t, oddSite)
	for _, query := range []string{
		`UPDATE pages SET archived = 2`,
		`UPDATE pages SET archived = 'true'`,
		`UPDATE pages SET archived = NULL`,
		`UPDATE pages SET path = 'x'`,
		`DELETE FROM pages`,
		`DELETE FROM terms`,
		`UPDATE fields SET value = 'not json'`,
		`INSERT INTO fields (page_id, key, value) SELECT id, 'Flavours', '["x"]' FROM pages`,
		`INSERT INTO fields (page_id, key, value) SELECT id, 'archived', 'true' FROM pages`,
		`INSERT INTO terms (language, taxonomy, slug) VALUES ('en', 'nope', 'x')`,
		`INSERT INTO terms (language, taxonomy, slug) VALUES ('nope', 'moods', 'x')`,
		`INSERT INTO terms (language, taxonomy, slug) VALUES ('en', 'moods', 'Not A Slug')`,
		`INSERT INTO terms (taxonomy, slug) VALUES ('moods', 'x')`,
		`INSERT INTO terms (language, taxonomy, slug, url) VALUES ('en', 'moods', 'x', '/moods/x/')`,
		`UPDATE terms SET url = '/x/'`,
		`UPDATE terms SET language = 'fr' WHERE slug = 'happy'`,
		`UPDATE page_terms SET term_id = (SELECT id FROM terms WHERE slug = 'mint' AND language = 'fr') WHERE label = 'Dark Chocolate'`,
		`INSERT INTO page_terms (page_id, term_id) SELECT p.id, t.id FROM pages p, terms t WHERE p.path = 'texts/plain.md' AND t.language = 'fr'`,
	} {
		_, err := ts.DB().Exec(query)
		if err == nil {
			t.Errorf("accepted: %s", query)
		}
	}
}

func TestFileEditedAfterLoad(t *testing.T) {
	const edited = "---\ntitle: Cream # sweet\nflavours: [vanilla, mint]\nempty:\nrating: 4\n---\nBy hand.\n"
	tests := []struct {
		name  string
		query string
		args  []any
		// want is the file after the save, or "" for a conflict on key.
		want, key string
	}{
		{"another key merges", setField, []any{cream, "title", `"Ice"`},
			"---\ntitle: Ice # sweet\nflavours: [vanilla, mint]\nempty:\nrating: 4\n---\nBy hand.\n", ""},
		{"a list merges item by item", `INSERT INTO terms (language, taxonomy, slug, label) VALUES ('en', 'flavours', 'lime', 'Lime');
			INSERT INTO page_terms (page_id, term_id) SELECT p.id, t.id FROM pages p, terms t WHERE p.path = 'texts/ice/cream.md' AND t.slug = 'lime';
			DELETE FROM page_terms WHERE label = 'mint' AND page_id = (SELECT id FROM pages WHERE path = 'texts/ice/cream.md')`, nil,
			"---\ntitle: Cream # sweet\nflavours: [vanilla, Lime]\nempty:\nrating: 4\n---\nBy hand.\n", ""},
		{"the same edit on both sides is no conflict", setField, []any{cream, "rating", "4"}, edited, ""},
		{"the same key conflicts", setField, []any{cream, "rating", "3"}, "", "rating"},
		{"the text conflicts", `UPDATE pages SET body = 'Mine.' WHERE path = ?`, []any{cream}, "", BodyKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ts := newTestSite(t, oddSite)
			ts.write(cream, edited)
			now := ts.tree()
			saved, err := ts.save(tt.query, tt.args...)
			if tt.want != "" {
				if err != nil {
					t.Fatal(err)
				}
				ts.wantOnly(now, map[string]string{cream: tt.want})
				return
			}
			if !errors.Is(err, ErrConflict) || len(saved.Plan.Conflicts) != 1 || saved.Plan.Conflicts[0].Key != tt.key {
				t.Fatalf("saved %+v, error %v", saved.Plan, err)
			}
			ts.wantOnly(now, nil)
			if ts.text(`SELECT count(*) FROM changes`) != "0" {
				t.Error("the history has a change that was not saved")
			}
		})
	}
}

func TestFileDeletedOrBrokenAfterLoadConflicts(t *testing.T) {
	ts := newTestSite(t, oddSite)
	err := os.Remove(filepath.Join(ts.dir, cream))
	if err != nil {
		t.Fatal(err)
	}
	_, err = ts.save(setField, cream, "title", `"X"`)
	if !errors.Is(err, ErrConflict) {
		t.Errorf("deleted: %v", err)
	}
	ts.write(cream, "---\ntitle: [\n---\n")
	_, err = ts.save(setField, cream, "title", `"X"`)
	if !errors.Is(err, ErrConflict) {
		t.Errorf("broken: %v", err)
	}
}

func TestSaveChecksAuthorAndVersion(t *testing.T) {
	ts := newTestSite(t, oddSite)
	edit := func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, setField, cream, "rating", "1")
		return err
	}
	started := ts.revision()
	creamVersion, err := ts.FileVersion(t.Context(), cream)
	if err != nil {
		t.Fatal(err)
	}
	ts.mustSave(setField, "texts/_index.md", "title", `"Start"`)
	now := ts.tree()
	for _, tt := range []struct {
		name string
		r    Request
		want error
	}{
		{"no author", Request{By: By{Author: " "}, Base: Base{Revision: ts.revision()}, Edit: edit}, ErrNoAuthor},
		{"no version", Request{By: ann, Edit: edit}, ErrNoBase},
		{"old version of the site", Request{By: ann, Base: Base{Revision: started}, Edit: edit}, ErrStale},
		{"old version of the file", Request{By: ann, Base: Base{Files: map[sitefiles.Path]sitefiles.Version{cream: "old"}}, Edit: edit}, ErrStale},
		{"version of another file", Request{By: ann, Base: Base{Files: map[sitefiles.Path]sitefiles.Version{"none.md": ""}}, Edit: edit}, ErrUnlistedFile},
	} {
		_, err = ts.Save(t.Context(), tt.r)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: %v", tt.name, err)
		}
		ts.wantOnly(now, nil)
	}
	_, err = ts.Save(t.Context(), Request{By: ann, Base: Base{Files: map[sitefiles.Path]sitefiles.Version{cream: creamVersion}}, Edit: edit})
	if err != nil {
		t.Errorf("a save of another file got in the way: %v", err)
	}
	if got := ts.text(`SELECT group_concat(author || ':' || message) FROM changes`); got != "Ann:test,Ann:" {
		t.Errorf("history = %q", got)
	}
}

func TestTheSameEditAlreadyInTheFile(t *testing.T) {
	ts := newTestSite(t, oddSite)
	ts.write(cream, strings.Replace(ts.read(cream), "rating: 5", "rating: 6", 1))
	saved := ts.mustSave(setField, cream, "rating", "6")
	if saved.ID != 0 {
		t.Errorf("saved %+v", saved.Plan)
	}
	// The database must have noticed, or this would look like a conflict.
	ts.write(cream, strings.Replace(ts.read(cream), "rating: 6", "rating: 7", 1))
	err := ts.Load(t.Context(), Refuse)
	if err != nil {
		t.Error(err)
	}
}

func TestEditsMadeWithAnotherProgram(t *testing.T) {
	ts := newTestSite(t, oddSite)
	ts.exec(setField, cream, "rating", "1")
	err := ts.Load(t.Context(), Refuse)
	if !errors.Is(err, ErrUnsavedEdits) {
		t.Errorf("Load: %v", err)
	}
	_, err = ts.save(setField, cream, "title", `"X"`)
	if !errors.Is(err, ErrUnsavedEdits) {
		t.Errorf("Save with an edit of its own: %v", err)
	}
	ts.mustSave("")
	if !strings.Contains(ts.read(cream), "rating: 1\n") {
		t.Error(ts.read(cream))
	}
	ts.exec(setField, cream, "rating", "2")
	err = ts.Load(t.Context(), Discard)
	if err != nil || ts.text(`SELECT value FROM fields WHERE key = 'rating'`) != "1" {
		t.Errorf("Discard: %v", err)
	}
}

func TestLoadKeepsIDsAndHistory(t *testing.T) {
	ts := newTestSite(t, oddSite)
	const ids = `SELECT (SELECT group_concat(id || path) FROM (SELECT * FROM pages WHERE path <> 'texts/a.md' ORDER BY path)) || (SELECT group_concat(id || slug) FROM (SELECT * FROM terms WHERE slug <> 'aaa' ORDER BY id))`
	want := ts.text(ids)
	ts.write("texts/a.md", "---\nflavours: [aaa, mint]\n---\n")
	ts.mustSave(setField, cream, "rating", "1")
	if got := ts.text(ids); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if ts.text(`SELECT count(*) FROM pages WHERE path = 'texts/a.md'`) != "1" {
		t.Error("the new file was not loaded")
	}
	history, err := ts.History(t.Context())
	if err != nil || len(history) != 1 || history[0].By.Author != "Ann" || !slices.Equal(history[0].Files, []sitefiles.Path{cream}) {
		t.Errorf("history = %+v, %v", history, err)
	}
}

func TestUndo(t *testing.T) {
	ts := newTestSite(t, oddSite)
	first := ts.mustSave(setField, cream, "rating", "1")
	second := ts.mustSave(setField, cream, "title", `"T"`)
	ts.write(cream, ts.read(cream)+"More.\n")

	// The first change can be undone while later edits stay.
	undo, err := ts.Undo(t.Context(), first.ID, UndoRequest{By: bob})
	if err != nil {
		t.Fatal(err)
	}
	ts.wantOnly(oddSite, map[string]string{cream: "---\ntitle: T # sweet\nflavours: [Dark Chocolate, mint]\nempty:\nrating: 5\n---\nText.\nMore.\n"})
	_, err = ts.Undo(t.Context(), first.ID, UndoRequest{By: bob})
	if !errors.Is(err, ErrAlreadyUndone) {
		t.Errorf("undone twice: %v", err)
	}
	history, err := ts.History(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 3 || !history[2].Undone || history[1].Undone || history[0].Undoes != first.ID || history[0].By.Author != "Bob" {
		t.Errorf("history = %+v", history)
	}
	// Undoing the undo brings the change back, and then it can be undone again.
	_, err = ts.Undo(t.Context(), undo.ID, UndoRequest{By: bob})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ts.read(cream), "rating: 1\n") {
		t.Error(ts.read(cream))
	}
	_, err = ts.Undo(t.Context(), first.ID, UndoRequest{By: bob})
	if err != nil {
		t.Fatal(err)
	}
	// Something edited since is a conflict.
	ts.write(cream, strings.Replace(ts.read(cream), "title: T", "title: By hand", 1))
	now := ts.tree()
	_, err = ts.Undo(t.Context(), second.ID, UndoRequest{By: bob})
	if !errors.Is(err, ErrConflict) {
		t.Errorf("error = %v", err)
	}
	ts.wantOnly(now, nil)
	_, err = ts.Undo(t.Context(), 99, UndoRequest{By: bob})
	if !errors.Is(err, ErrNoChange) {
		t.Errorf("error = %v", err)
	}
}

// failingStore fails, or acts like a program that dies, around a save.
type failingStore struct {
	sitefiles.Store
	before, after error
}

func (s *failingStore) Apply(ctx context.Context, batch sitefiles.Batch) error {
	if s.before != nil {
		return s.before
	}
	return errors.Join(s.Store.Apply(ctx, batch), s.after)
}

var errForced = errors.New("forced failure")

func TestFailedSaveLeavesFilesAndDatabase(t *testing.T) {
	ts := newTestSite(t, oddSite)
	ts.store = &failingStore{Store: ts.store, before: errForced}
	_, err := ts.save(setField, cream, "rating", "1")
	if !errors.Is(err, errForced) || !errors.Is(err, ErrSaving) {
		t.Fatalf("error = %v", err)
	}
	ts.wantOnly(oddSite, nil)
	plan, err := ts.Plan(t.Context())
	if err != nil || !plan.Empty() || ts.text(`SELECT count(*) FROM changes`) != "0" {
		t.Errorf("the database kept the edit: %+v, %v", plan, err)
	}
}

// TestCrashBetweenFilesAndDatabase stops after the files are saved and before
// the database knows.
func TestCrashBetweenFilesAndDatabase(t *testing.T) {
	ts := newTestSite(t, oddSite)
	ts.store = &failingStore{Store: ts.store, after: errForced}
	_, err := ts.save(setField, cream, "rating", "1")
	if !errors.Is(err, errForced) {
		t.Fatalf("error = %v", err)
	}
	ts.open()
	history, err := ts.History(t.Context())
	if err != nil || len(history) != 1 || history[0].By.Author != "Ann" {
		t.Fatalf("history = %+v, %v", history, err)
	}
	if ts.text(`SELECT value FROM fields WHERE key = 'rating'`) != "1" {
		t.Error("the database was not brought up to date")
	}
	_, err = ts.Undo(t.Context(), history[0].ID, UndoRequest{By: ann})
	if err != nil {
		t.Fatal(err)
	}
	ts.wantOnly(oddSite, nil)
}

func TestDatabaseCanBeDeleted(t *testing.T) {
	ts := newTestSite(t, oddSite)
	const dump = `SELECT group_concat(path || archived || body) || (SELECT group_concat(key || value) FROM fields) FROM pages`
	want := ts.text(dump)
	ts.db = dt.Filepath(filepath.Join(t.TempDir(), "other name?.db"))
	ts.open()
	if got := ts.text(dump); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	ts.exec(`PRAGMA user_version = 99`)
	_, err := Open(t.Context(), Options{Store: ts.store, Database: ts.db})
	if !errors.Is(err, ErrOtherSchema) {
		t.Errorf("error = %v", err)
	}
}

// TestTwoProgramsSaveAtOnce has two programs, with a database each, save to
// the same folder. Every save must succeed whole or change nothing.
func TestTwoProgramsSaveAtOnce(t *testing.T) {
	a := newTestSite(t, oddSite)
	b := &testSite{t: t, dir: a.dir, db: dt.Filepath(filepath.Join(t.TempDir(), "b.db"))}
	b.open()
	c := &testSite{t: t, dir: a.dir, db: a.db}
	c.open()
	done := make(chan int)
	for _, ts := range []*testSite{a, b, c} {
		go func() {
			saves := 0
			for range 15 {
				revision, err := ts.Revision(context.Background())
				if err != nil {
					t.Error(err)
				}
				saved, err := ts.Save(context.Background(), Request{By: ann, Base: Base{Revision: revision}, Edit: func(ctx context.Context, tx *sql.Tx) error {
					_, err := tx.ExecContext(ctx, `UPDATE fields SET value = value + 1 WHERE key = 'rating';
						UPDATE pages SET body = 'Rated ' || (SELECT value FROM fields WHERE key = 'rating') WHERE slug = 'plain'`)
					return err
				}})
				switch {
				case err == nil && saved.ID == 0:
					// Another program had just made the same edit.
				case err == nil:
					saves++
				case errors.Is(err, ErrStale), errors.Is(err, ErrConflict), errors.Is(err, sitefiles.ErrFileChanged):
					err = ts.Load(context.Background(), Discard)
					if err != nil {
						t.Error(err)
					}
				default:
					t.Error(err)
				}
			}
			done <- saves
		}()
	}
	saves := <-done + <-done + <-done
	_, rating, _ := strings.Cut(a.read(cream), "rating: ")
	rating, _, _ = strings.Cut(rating, "\n")
	if a.read("texts/plain.md") != "Rated "+rating {
		t.Errorf("half a save: %q but %q", rating, a.read("texts/plain.md"))
	}
	if saves == 0 || rating != strconv.Itoa(5+saves) {
		t.Errorf("%d saves, but the rating is %s", saves, rating)
	}
}

var (
	ann = By{Author: "Ann", Source: Source{Kind: SourceCommandLine}}
	bob = By{Author: "Bob", Source: Source{Kind: SourceBrowser, ID: "p1", Name: "Bob's browser"}}
)
