package engine

import (
	"database/sql"
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/mikeschinkel/go-dt"
)

// schema2 is schema.sql as it was in version 2, the oldest that can be
// upgraded.
//
//go:embed testdata/schema2.sql
var schema2 string

// asVersion2 replaces the site's database with one of version 2 that holds
// the same.
func (ts *testSite) asVersion2() {
	ts.t.Helper()
	old := dt.Filepath(filepath.Join(ts.t.TempDir(), "old.db"))
	db, err := sql.Open("sqlite", string(old))
	if err != nil {
		ts.t.Fatal(err)
	}
	// ATTACH counts for one connection only.
	db.SetMaxOpenConns(1)
	exec := func(query string, args ...any) {
		ts.t.Helper()
		_, err := db.ExecContext(ts.t.Context(), query, args...)
		if err != nil {
			ts.t.Fatalf("%s: %v", query, err)
		}
	}
	list := func(query string, args ...any) (names []string) {
		ts.t.Helper()
		err := eachRow(ts.t.Context(), db, query, func(scan scanFunc) error {
			var name string
			err := scan(&name)
			names = append(names, name)
			return err
		}, args...)
		if err != nil {
			ts.t.Fatal(err)
		}
		return names
	}
	exec(schema2)
	exec(`ATTACH ? AS now`, string(ts.db))
	tables := list(`SELECT name FROM main.sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name = 'site', rowid`)
	for _, table := range tables {
		columns := strings.Join(list(`SELECT name FROM pragma_table_info(?, 'main')`, table), ", ")
		exec(`INSERT INTO main.` + table + ` (` + columns + `) SELECT ` + columns + ` FROM now.` + table)
	}
	exec(`DETACH now`)
	exec(`PRAGMA user_version = 2`)
	err = db.Close()
	if err != nil {
		ts.t.Fatal(err)
	}
	ts.db = old
}

// structure lists every table's columns and foreign keys, and everything else
// in the schema, without comments and spacing.
func (ts *testSite) structure() (lines []string) {
	ts.t.Helper()
	lines = ts.rows(`SELECT m.name || ': ' || concat_ws(' ', c.name, c.type, c."notnull", c.dflt_value, c.pk) FROM sqlite_master m JOIN pragma_table_info(m.name) c WHERE m.type = 'table'`)
	lines = append(lines, ts.rows(`SELECT m.name || ' -> ' || concat_ws(' ', f."from", f."table", f."to", f.on_delete) FROM sqlite_master m JOIN pragma_foreign_key_list(m.name) f WHERE m.type = 'table'`)...)
	lines = append(lines, ts.rows(`SELECT m.name || ' index ' || concat_ws(' ', i."unique", i.origin, (SELECT group_concat(name) FROM pragma_index_info(i.name))) FROM sqlite_master m JOIN pragma_index_list(m.name) i WHERE m.type = 'table'`)...)
	return append(lines, ts.rows(`SELECT name || ': ' || sql FROM sqlite_master WHERE type <> 'table' AND sql IS NOT NULL`)...)
}

func TestUpgradeFromVersion2(t *testing.T) {
	ts := newTestSite(t, oddSite)
	saved := ts.mustSave(setField, cream, "rating", "1")
	want := ts.structure()
	const ids = `SELECT (SELECT group_concat(id || path) FROM (SELECT * FROM pages ORDER BY id)) || (SELECT group_concat(id || language || slug) FROM (SELECT * FROM terms ORDER BY id))`
	wantIDs := ts.text(ids)
	ts.asVersion2()
	ts.open()
	if got := ts.text(`SELECT user_version FROM pragma_user_version`); got != strconv.Itoa(schemaVersion) {
		t.Errorf("the version is %s", got)
	}
	if got := ts.structure(); !slices.Equal(got, want) {
		t.Errorf("the upgrade makes another schema than schema.sql\ngot:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got := ts.text(ids); got != wantIDs {
		t.Errorf("the ids are %s, want %s", got, wantIDs)
	}
	if ts.text(`SELECT count(*) FROM page_ids`) != ts.text(`SELECT count(*) FROM pages`) || ts.text(`SELECT count(*) FROM term_ids`) != ts.text(`SELECT count(*) FROM terms`) {
		t.Error("the ids were not kept")
	}
	history, err := ts.History(t.Context())
	if err != nil || len(history) != 1 || history[0].ID != saved.ID || history[0].By.Author != "Ann" {
		t.Fatalf("history = %+v, %v", history, err)
	}
	_, err = ts.Undo(t.Context(), saved.ID, UndoRequest{By: bob})
	if err != nil {
		t.Fatal(err)
	}
	ts.wantOnly(oddSite, nil)
}

func TestUpgradeKeepsUnsavedEdits(t *testing.T) {
	ts := newTestSite(t, oddSite)
	ts.exec(setField, cream, "rating", "1")
	ts.asVersion2()
	ts.open()
	plan, err := ts.Plan(t.Context())
	if err != nil || len(plan.Changes) != 1 || string(plan.Changes[0].Path) != cream {
		t.Errorf("plan = %+v, %v", plan, err)
	}
}

// TestFailedUpgradeChangesNothing makes a step of the upgrade fail.
func TestFailedUpgradeChangesNothing(t *testing.T) {
	ts := newTestSite(t, oddSite)
	ts.mustSave(setField, cream, "rating", "1")
	ts.asVersion2()
	db, err := sql.Open("sqlite", string(ts.db))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		err := db.Close()
		if err != nil {
			t.Error(err)
		}
	}()
	_, err = db.ExecContext(t.Context(), `CREATE TABLE plan_files (x)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Open(t.Context(), Options{Store: ts.store, Database: ts.db})
	if !errors.Is(err, ErrUpgrading) {
		t.Errorf("error = %v", err)
	}
	var got string
	err = db.QueryRowContext(t.Context(), `SELECT user_version || (SELECT count(*) FROM changes) || (SELECT count(*) FROM sqlite_master WHERE name = 'page_ids') FROM pragma_user_version`).Scan(&got)
	if err != nil || got != "210" {
		t.Errorf("the database has changed: %s, %v", got, err)
	}
}

func TestIDsAreNeverUsedAgain(t *testing.T) {
	const newest = "texts/newest.md"
	ts := newTestSite(t, oddSite)
	load := func() {
		t.Helper()
		err := ts.Load(t.Context(), Refuse)
		if err != nil {
			t.Fatal(err)
		}
	}
	page := func(file string) string { return ts.text(`SELECT id FROM pages WHERE path = ?`, file) }
	term := func(slug string) string { return ts.text(`SELECT id FROM terms WHERE slug = ?`, slug) }
	remove := func(file string) {
		t.Helper()
		err := os.Remove(filepath.Join(ts.dir, file))
		if err != nil {
			t.Fatal(err)
		}
	}
	const text = "---\nflavours: [zest]\n---\n"
	ts.write(newest, text)
	load()
	wantPage, wantTerm := page(newest), term("zest")

	// Without its file, the page and the term are gone, and new ones come.
	remove(newest)
	ts.write("texts/other.md", "---\nflavours: [other]\n---\n")
	load()
	if page("texts/other.md") == wantPage || term("other") == wantTerm {
		t.Error("an id was used again")
	}
	// Back again, they have the ids they had.
	ts.write(newest, text)
	load()
	if page(newest) != wantPage || term("zest") != wantTerm {
		t.Errorf("the ids are %s and %s, want %s and %s", page(newest), term("zest"), wantPage, wantTerm)
	}

	// A term added with SQL may not keep an id that was another's.
	remove(newest)
	remove("texts/other.md")
	load()
	other := ts.text(`SELECT id FROM term_ids WHERE slug = 'other'`)
	ts.exec(`INSERT INTO terms (id, language, taxonomy, slug, label) VALUES (?, 'en', 'flavours', 'added', 'Added')`, other)
	ts.mustSave(`INSERT INTO page_terms (page_id, term_id) VALUES ((SELECT id FROM pages WHERE path = 'texts/plain.md'), ?)`, other)
	if got := term("added"); got == other || got == wantTerm {
		t.Errorf("the new term has the id %s", got)
	}
}
