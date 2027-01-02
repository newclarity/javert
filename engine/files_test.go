package engine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/newclarity/javert/sitefiles"
)

const (
	liveText  = "---\ntitle: A\n---\nText.\n"
	draftText = "---\ntitle: A\ndraft: true\n---\nText.\n"
	picture   = "\x89PNG\r\n\x00\xff\xfe"
)

// removal returns the edits that delete files.
func (ts *testSite) removal(names ...sitefiles.Path) (edits []sitefiles.Edit) {
	ts.t.Helper()
	for _, name := range names {
		edits = append(edits, sitefiles.Edit{Path: name, Before: sitefiles.FileContent([]byte(ts.read(string(name))))})
	}
	return edits
}

func (ts *testSite) mode(name string) fs.FileMode {
	ts.t.Helper()
	info, err := os.Stat(filepath.Join(ts.dir, name))
	if err != nil {
		ts.t.Fatal(err)
	}
	return info.Mode().Perm()
}

// TestDeletedFolderComesBack deletes a page with everything in its folder.
func TestDeletedFolderComesBack(t *testing.T) {
	files := map[string]string{
		"hugo.yaml":                    "",
		"content/ice/cone/index.md":    draftText,
		"content/ice/cone/picture.png": picture,
		"content/ice/cone/a/empty.txt": "",
		"content/ice/cone/run.sh":      "#!/bin/sh\n",
		"content/ice/cone/private.txt": "private",
		"content/ice/cone/recipe.md":   liveText,
		"content/ice/other.md":         liveText,
	}
	ts, r := newGitSite(t, files)
	r.Commit(100 * time.Hour)
	modes := map[string]fs.FileMode{"content/ice/cone/run.sh": 0o755, "content/ice/cone/private.txt": 0o600, "content/ice/cone/picture.png": 0o644}
	for name, mode := range modes {
		err := os.Chmod(filepath.Join(ts.dir, name), mode)
		if err != nil {
			t.Fatal(err)
		}
	}
	before := ts.tree()
	id := ts.text(`SELECT id FROM pages WHERE path = 'content/ice/cone/index.md'`)
	saved, err := ts.Save(t.Context(), Request{By: bob, Message: "Delete", Reason: "Too cold", Base: Base{Revision: ts.revision()},
		Files: ts.removal("content/ice/cone/index.md", "content/ice/cone/picture.png", "content/ice/cone/a/empty.txt",
			"content/ice/cone/run.sh", "content/ice/cone/private.txt", "content/ice/cone/recipe.md")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = os.Stat(filepath.Join(ts.dir, "content/ice/cone"))
	if !errors.Is(err, fs.ErrNotExist) || ts.text(`SELECT count(*) FROM pages`) != "1" {
		t.Errorf("the folder is still there: %v", err)
	}
	history, err := ts.History(t.Context())
	if err != nil || history[0].By != bob || history[0].Reason != "Too cold" || len(history[0].Files) != 6 {
		t.Errorf("%+v, %v", history, err)
	}
	// A page made meanwhile must not get the id.
	ts.write("content/ice/new.md", liveText)
	_, err = ts.Undo(t.Context(), saved.ID, UndoRequest{By: ann})
	if err != nil {
		t.Fatal(err)
	}
	ts.wantOnly(before, map[string]string{"content/ice/new.md": liveText})
	for name, mode := range modes {
		if got := ts.mode(name); got != mode {
			t.Errorf("%s has the mode %v, not %v", name, got, mode)
		}
	}
	if again := ts.text(`SELECT id FROM pages WHERE path = 'content/ice/cone/index.md'`); again != id {
		t.Errorf("the page has the id %s, not %s", again, id)
	}
}

func TestFilesInASave(t *testing.T) {
	ts, _ := newGitSite(t, oddSite)
	version, err := ts.FileVersion(t.Context(), cream)
	if err != nil {
		t.Fatal(err)
	}
	base := Base{Files: map[sitefiles.Path]sitefiles.Version{cream: version}}
	made := sitefiles.Edit{Path: "texts/ice/new.md", After: sitefiles.FileContent([]byte(draftText))}
	saved, err := ts.Save(t.Context(), Request{By: ann, Message: "New", Base: base, Files: []sitefiles.Edit{made}})
	if err != nil {
		t.Fatal(err)
	}
	if ts.text(`SELECT title FROM v_pages WHERE path = 'texts/ice/new.md'`) != "A" {
		t.Error("the new page is not loaded")
	}
	ts.write("texts/ice/there.md", "Mine.\n")
	for name, tt := range map[string]struct {
		edit sitefiles.Edit
		want error
	}{
		"file in the way":      {sitefiles.Edit{Path: "texts/ice/there.md", After: made.After}, ErrConflict},
		"file changed since":   {sitefiles.Edit{Path: "texts/ice/there.md", Before: made.After}, ErrConflict},
		"path out of the site": {sitefiles.Edit{Path: "../x.md", After: made.After}, sitefiles.ErrInvalidPath},
	} {
		_, err = ts.Save(t.Context(), Request{By: ann, Base: base, Files: []sitefiles.Edit{tt.edit}})
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err = ts.Undo(t.Context(), saved.ID, UndoRequest{By: ann})
	if err != nil {
		t.Fatal(err)
	}
	ts.wantOnly(oddSite, map[string]string{"texts/ice/there.md": "Mine.\n"})

	// An exact base sees what changed on disk; another one merges it.
	ts.write(cream, strings.Replace(oddSite[cream], "rating: 5", "rating: 6", 1))
	base.Exact = true
	r := Request{By: ann, Base: base, Files: []sitefiles.Edit{made}}
	_, err = ts.Save(t.Context(), r)
	if !errors.Is(err, ErrStale) {
		t.Errorf("exact: %v", err)
	}
	r.Base.Exact = false
	_, err = ts.Save(t.Context(), r)
	if err != nil {
		t.Errorf("not exact: %v", err)
	}
}

// refusals returns the reason for each page that a save may not take down.
func refusals(t *testing.T, err error) (reasons map[sitefiles.Path]error) {
	t.Helper()
	reasons = map[sitefiles.Path]error{}
	var refused *RefusedError
	if errors.As(err, &refused) {
		for _, r := range refused.Refusals {
			reasons[r.Path] = r.Err
		}
		return reasons
	}
	if err != nil {
		t.Errorf("unexpected: %v", err)
	}
	return reasons
}

// TestTakeDowns tries every way to take down pages against the rules.
func TestTakeDowns(t *testing.T) {
	text := func(title, extra string) string {
		return "---\ntitle: " + title + "\n" + extra + "---\nAbout " + title + ".\n"
	}
	files := map[string]string{
		"hugo.yaml":                       "taxonomies: {flavour: flavours}\n",
		"content/_index.md":               text("Home", ""),
		"content/old.md":                  text("Old", ""),
		"content/withdrawn.md":            text("Withdrawn", ""),
		"content/draft.md":                text("Draft", "draft: true\n"),
		"content/flavours/_index.md":      text("Flavours", ""),
		"content/flavours/mint/_index.md": text("Mint", ""),
		"content/ice/deep/_index.md":      text("Deep", ""),
		"content/ice/cone/index.md":       text("Cone", ""),
		"content/ice/cone/recipe.md":      text("Recipe", ""),
		"content/ice/cone/demo.html":      "<p>Demo</p>",
	}
	setup := func(t *testing.T, settings string) (ts *testSite) {
		ts, r := newGitSite(t, files)
		r.Commit(5 * time.Hour)
		r.Write("content/withdrawn.md", text("Withdrawn", "draft: true\n"))
		r.Write("content/recent.md", text("Recent", ""))
		r.Commit(3 * time.Hour)
		if settings != "" {
			r.Write(".javert/config.yaml", settings)
		}
		err := ts.Load(t.Context(), Refuse)
		if err != nil {
			t.Fatal(err)
		}
		return ts
	}
	was := ErrWasPublished
	const makeDrafts = `INSERT INTO fields (page_id, key, value) SELECT id, 'draft', 'true' FROM pages WHERE true
		ON CONFLICT (page_id, key) DO UPDATE SET value = excluded.value`
	all := []sitefiles.Path{"content/_index.md", "content/old.md", "content/withdrawn.md", "content/draft.md", "content/recent.md",
		"content/flavours/_index.md", "content/flavours/mint/_index.md", "content/ice/deep/_index.md",
		"content/ice/cone/index.md", "content/ice/cone/recipe.md", "content/ice/cone/demo.html"}
	deleted := map[sitefiles.Path]error{"content/old.md": was, "content/withdrawn.md": was, "content/ice/deep/_index.md": was, "content/ice/cone/index.md": was}
	drafted := map[sitefiles.Path]error{"content/_index.md": was, "content/old.md": was, "content/flavours/_index.md": was,
		"content/flavours/mint/_index.md": was, "content/ice/deep/_index.md": was, "content/ice/cone/index.md": was}
	check := func(t *testing.T, err error, want map[sitefiles.Path]error) {
		t.Helper()
		got := refusals(t, err)
		if len(got) != len(want) {
			t.Errorf("got %v, want %v", got, want)
		}
		for path, reason := range want {
			if !errors.Is(got[path], reason) {
				t.Errorf("%s: got %v, want %v", path, got[path], reason)
			}
		}
	}
	t.Run("deleting everything", func(t *testing.T) {
		ts := setup(t, "")
		before := ts.tree()
		edits := ts.removal(all...)
		check(t, ts.CheckTakeDowns(t.Context(), edits, bob, "", nil), deleted)
		_, err := ts.Save(t.Context(), Request{By: bob, Base: Base{Revision: ts.revision()}, Files: edits})
		check(t, err, deleted)
		ts.wantOnly(before, nil)
	})
	t.Run("making everything a draft with SQL", func(t *testing.T) {
		ts := setup(t, "")
		before := ts.tree()
		_, err := ts.save(makeDrafts)
		check(t, err, drafted)
		ts.wantOnly(before, nil)
		// The same as edits that are in the database already.
		ts.exec(makeDrafts)
		_, err = ts.save("")
		check(t, err, drafted)
		ts.wantOnly(before, nil)
	})
	t.Run("values that Hugo may take for a draft", func(t *testing.T) {
		ts := setup(t, "")
		old := map[sitefiles.Path]error{"content/old.md": was}
		for value, want := range map[string]map[sitefiles.Path]error{`"true"`: old, `1`: old, `"yes"`: old, `null`: old, `false`: nil} {
			_, err := ts.save(setField, "content/old.md", "Draft", value)
			check(t, err, want)
		}
	})
	t.Run("the site's own grace period", func(t *testing.T) {
		ts := setup(t, "publish_grace: 6h\n")
		check(t, ts.CheckTakeDowns(t.Context(), ts.removal(all...), bob, "", nil), nil)
		ts = setup(t, "publish_grace: 0s\n")
		check(t, ts.CheckTakeDowns(t.Context(), ts.removal("content/recent.md"), bob, "", nil), map[sitefiles.Path]error{"content/recent.md": was})
		ts.write(".javert/config.yaml", "publish_grace: -1h\n")
		err := ts.CheckTakeDowns(t.Context(), ts.removal("content/recent.md"), bob, "", nil)
		if !errors.Is(err, ErrInvalidSettings) {
			t.Errorf("got %v", err)
		}
	})
	t.Run("override", func(t *testing.T) {
		ts := setup(t, "")
		edits := ts.removal("content/old.md", "content/ice/deep/_index.md")
		o := &Override{Pages: []sitefiles.Path{"content/old.md"}}
		check(t, ts.CheckTakeDowns(t.Context(), edits, ann, "Why", o), map[sitefiles.Path]error{"content/ice/deep/_index.md": was})
		check(t, ts.CheckTakeDowns(t.Context(), edits[:1], ann, "Why", o), nil)
		check(t, ts.CheckTakeDowns(t.Context(), edits[:1], ann, " ", o), map[sitefiles.Path]error{"content/old.md": ErrOverrideRefused})
		check(t, ts.CheckTakeDowns(t.Context(), edits[:1], bob, "Why", o), map[sitefiles.Path]error{"content/old.md": ErrOverrideRefused})
	})
	t.Run("without Git", func(t *testing.T) {
		ts := setup(t, "")
		ts.history = nil
		unknown := ErrPublicationUnknown
		check(t, ts.CheckTakeDowns(t.Context(), ts.removal("content/draft.md", "content/recent.md", "content/flavours/_index.md"), bob, "", nil),
			map[sitefiles.Path]error{"content/draft.md": unknown, "content/recent.md": unknown})
	})
	t.Run("undo", func(t *testing.T) {
		ts := setup(t, "")
		saved := ts.mustSave(setField, "content/draft.md", "draft", "false")
		_, err := ts.Undo(t.Context(), saved.ID, UndoRequest{By: bob})
		if err != nil {
			t.Fatalf("just published: %v", err)
		}
		again := ts.mustSave(setField, "content/draft.md", "draft", "false")
		ts.exec(`UPDATE changes SET saved_at = ?`, time.Now().Add(-9*time.Hour).UTC().Format(time.RFC3339Nano))
		_, err = ts.Undo(t.Context(), again.ID, UndoRequest{By: bob})
		check(t, err, map[sitefiles.Path]error{"content/draft.md": was})
		_, err = ts.Undo(t.Context(), again.ID, UndoRequest{By: ann, Reason: "Why", Override: &Override{Pages: []sitefiles.Path{"content/draft.md"}}})
		if err != nil {
			t.Error(err)
		}
	})
	t.Run("a commit from the future", func(t *testing.T) {
		ts, r := newGitSite(t, map[string]string{"hugo.yaml": "", "content/a.md": liveText})
		r.Commit(-48 * time.Hour)
		check(t, ts.CheckTakeDowns(t.Context(), ts.removal("content/a.md"), bob, "", nil), map[sitefiles.Path]error{"content/a.md": ErrPublicationUnknown})
	})
}

// TestErase looks for the text of an erased page in every byte that Javert
// keeps.
func TestErase(t *testing.T) {
	const secret, other = "NobodyMayReadThis", "EverybodyMayReadThat"
	ts, r := newGitSite(t, map[string]string{
		"hugo.yaml":                "",
		"content/gone/index.md":    "---\ntitle: Title " + secret + "\n---\nText " + secret + "\n",
		"content/gone/picture.png": "\x00" + secret,
		"content/stays.md":         "---\ntitle: Stays\n---\n" + other + "\n",
	})
	r.Commit(time.Hour)
	ts.mustSave(setField, "content/gone/index.md", "summary", `"More `+secret+`"`)
	kept := ts.mustSave(setField, "content/stays.md", "summary", `"`+other+`"`)
	saved, err := ts.Save(t.Context(), Request{By: ann, Message: "Delete", Reason: "The law", Base: Base{Revision: ts.revision()},
		Files: ts.removal("content/gone/index.md", "content/gone/picture.png")})
	if err != nil {
		t.Fatal(err)
	}
	ts.exec(`INSERT INTO plans (id, kind, summary, created_at, expires_at, made_from) VALUES ('p', 'x', 'x', 'x', 'x', 'x')`)
	ts.exec(`INSERT INTO plan_files (plan_id, path, before) VALUES ('p', 'content/gone/index.md', ?)`, secret)
	raw := func() (text string) {
		names, err := filepath.Glob(string(ts.db) + "*")
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			text += string(data)
		}
		state, err := fs.Glob(os.DirFS(ts.dir), ".javert/work/*")
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range append(state, ".javert/config.yaml") {
			data, err := os.ReadFile(filepath.Join(ts.dir, name))
			if err == nil {
				text += string(data)
			}
		}
		return text
	}
	if !strings.Contains(raw(), secret) {
		t.Fatal("this test looks in the wrong place")
	}
	// As a save that stopped before it began would leave it.
	ts.write(".javert/work/scratch", secret)
	ts.write(".javert/work/staged/0", secret)
	err = ts.Erase(t.Context(), func(file sitefiles.Path) bool { return strings.HasPrefix(string(file), "content/gone/") })
	if err != nil {
		t.Fatal(err)
	}
	if text := raw(); strings.Contains(text, secret) || !strings.Contains(text, other) {
		t.Error("the text of the page is still there, or that of another is not")
	}
	history, err := ts.History(t.Context())
	if err != nil || len(history) != 3 || !history[0].Erased || history[0].Reason != "The law" || history[1].Erased || !history[2].Erased || len(history[0].Files) != 2 {
		t.Errorf("%+v, %v", history, err)
	}
	_, err = ts.Undo(t.Context(), saved.ID, UndoRequest{By: ann})
	if !errors.Is(err, ErrErased) {
		t.Errorf("undoing it: %v", err)
	}
	_, err = ts.Undo(t.Context(), kept.ID, UndoRequest{By: ann})
	if err != nil {
		t.Errorf("undoing another change: %v", err)
	}
	// That it was live is still known without Git.
	ts.history = nil
	ts.wantPublished("content/gone/index.md", PublishedOnce, 0, false)
}
