package engine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitefiles"
)

var viaChrome = By{Author: "Bob", Source: Source{Kind: SourceBrowser, ID: "p1", Name: "Chrome"}}

func (ts *testSite) makePlan(e Edit) StoredPlan {
	ts.t.Helper()
	plan, err := ts.MakePlan(ts.t.Context(), e, ProposeOptions{By: viaChrome})
	if err != nil {
		ts.t.Fatal(err)
	}
	return plan
}

func (ts *testSite) carryOut(id string) Saved {
	ts.t.Helper()
	saved, err := ts.CarryOut(ts.t.Context(), id, CarryOutRequest{By: viaChrome, Reason: "because"})
	if err != nil {
		ts.t.Fatal(err)
	}
	return saved
}

// TestPlansAreCarriedOutAndUndone does each term case for real.
func TestPlansAreCarriedOutAndUndone(t *testing.T) {
	for _, tt := range termCases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ts := openWithHugo(t, termSite)
			plan := ts.makePlan(tt.edit(ts))
			ts.wantOnly(termSite, nil)
			again, err := ts.PlanByID(t.Context(), plan.ID)
			if err != nil {
				t.Fatal(err)
			}
			samePlan(t, again, plan)
			saved := ts.carryOut(plan.ID)
			ts.wantAlike(with(tt.files))
			done, err := ts.PlanByID(t.Context(), plan.ID)
			if err != nil || done.Change != saved.ID || len(done.Files) != len(plan.Files) || ts.text(`SELECT count(*) FROM plan_files`) != "0" {
				t.Errorf("afterwards the plan is %+v, %v", done, err)
			}
			history, total, err := ts.HistoryPart(t.Context(), 10, 0)
			if err != nil || total != 1 || history[0].By != viaChrome || history[0].Message != plan.Summary || history[0].Reason != "because" || len(history[0].Files) != len(plan.Files) {
				t.Errorf("history: %+v, %v", history, err)
			}
			_, err = ts.Undo(t.Context(), saved.ID, UndoRequest{By: viaChrome})
			if err != nil {
				t.Fatal(err)
			}
			ts.wantOnly(termSite, nil)
		})
	}
}

func samePlan(t *testing.T, got, want StoredPlan) {
	t.Helper()
	describe := func(p StoredPlan) string {
		var out strings.Builder
		for _, f := range p.Files {
			out.WriteString(string(f.Path) + " " + f.Action + " ")
			for _, k := range f.Keys {
				out.WriteString(k.Key + string(k.Before) + string(k.After))
			}
		}
		return out.String()
	}
	if got.ID != want.ID || got.Kind != want.Kind || got.Summary != want.Summary || !got.Created.Equal(want.Created) || !got.Expires.Equal(want.Expires) ||
		describe(got) != describe(want) || !slices.Equal(got.Redirects, want.Redirects) || !slices.Equal(got.Warnings, want.Warnings) || got.Change != 0 {
		t.Errorf("got  %+v\nwant %+v", got.Proposal, want.Proposal)
	}
}

func rename(ts *testSite) Edit { return RenameTerm{Term: ts.term("en", "tags", "ajax"), Name: "XHR"} }

func TestPlanIsRefusedOnceTheSiteChanged(t *testing.T) {
	for name, change := range map[string]func(ts *testSite){
		"a page of the plan":   func(ts *testSite) { ts.write("content/a.md", termSite["content/a.md"]+"More.\n") },
		"another page":         func(ts *testSite) { ts.write("content/c.md", termSite["content/c.md"]+"More.\n") },
		"a new page":           func(ts *testSite) { ts.write("content/new.md", "---\ntags: [ajax]\n---\n") },
		"the config":           func(ts *testSite) { ts.write("hugo.yaml", termSite["hugo.yaml"]+"title: New\n") },
		"the settings":         func(ts *testSite) { ts.write(".javert/config.yaml", "ignore: [content/c.md]\n") },
		"an edit in the table": func(ts *testSite) { ts.exec(setField, "content/c.md", "weight", "1") },
		"a label":              func(ts *testSite) { ts.exec(`UPDATE terms SET label = 'Other' WHERE slug = 'news'`) },
		"another save":         func(ts *testSite) { ts.mustSave(setField, "content/c.md", "weight", "1") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ts := openWithHugo(t, termSite)
			plan := ts.makePlan(rename(ts))
			change(ts)
			now := ts.tree()
			_, err := ts.CarryOut(t.Context(), plan.ID, CarryOutRequest{By: viaChrome})
			if !errors.Is(err, ErrStale) {
				t.Errorf("error = %v", err)
			}
			ts.wantOnly(now, nil)
		})
	}
}

// TestPlanCountsAgain: a site that is as it was when the plan was made.
func TestPlanCountsAgain(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	plan := ts.makePlan(rename(ts))
	ts.write("content/c.md", "changed")
	ts.write("content/c.md", termSite["content/c.md"])
	ts.reload()
	ts.carryOut(plan.ID)
}

func TestCarryingOutTwiceIsOnce(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	plan := ts.makePlan(rename(ts))
	first := ts.carryOut(plan.ID)
	ts.write("content/c.md", termSite["content/c.md"]+"By hand.\n")
	now := ts.tree()
	if second := ts.carryOut(plan.ID); second.ID != first.ID {
		t.Errorf("changes %d and %d", first.ID, second.ID)
	}
	// The plan is long gone, but the history has the change.
	ts.exec(`DELETE FROM plans`)
	if third := ts.carryOut(plan.ID); third.ID != first.ID {
		t.Errorf("changes %d and %d", first.ID, third.ID)
	}
	ts.wantOnly(now, nil)
	if ts.text(`SELECT count(*) FROM changes`) != "1" {
		t.Error("it was done twice")
	}
}

func TestCrashWhileCarryingOut(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	plan := ts.makePlan(rename(ts))
	forced := errors.New("forced")
	store := ts.store
	// The files are saved, and then the program ends.
	ts.store = &failingStore{Store: store, after: forced}
	_, err := ts.CarryOut(t.Context(), plan.ID, CarryOutRequest{By: viaChrome})
	if !errors.Is(err, forced) {
		t.Fatalf("error = %v", err)
	}
	ts.open()
	saved := ts.carryOut(plan.ID)
	if saved.ID == 0 || ts.text(`SELECT count(*) || (SELECT batch FROM changes) FROM changes`) != "1"+plan.ID {
		t.Errorf("saved %+v", saved)
	}
	if !strings.Contains(ts.read("content/a.md"), "xhr") {
		t.Error("the files were not saved")
	}
}

func TestPlansExpire(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	first := ts.makePlan(rename(ts))
	ts.exec(`UPDATE plans SET expires_at = '2020-01-01T00:00:00Z'`)
	_, err := ts.PlanByID(t.Context(), first.ID)
	if !errors.Is(err, ErrNoPlan) {
		t.Errorf("reading: %v", err)
	}
	_, err = ts.CarryOut(t.Context(), first.ID, CarryOutRequest{By: viaChrome})
	if !errors.Is(err, ErrNoPlan) {
		t.Errorf("carrying out: %v", err)
	}
	ts.makePlan(rename(ts))
	if got := ts.text(`SELECT count(*) || ' ' || (SELECT count(DISTINCT plan_id) FROM plan_files) FROM plans`); got != "1 1" {
		t.Errorf("plans and those with files: %s", got)
	}
	ts.exec(`WITH RECURSIVE n (i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 30)
		INSERT INTO plans (id, kind, summary, created_at, expires_at, made_from) SELECT 'p' || i, '', '', '', '9999', '' FROM n`)
	last := ts.makePlan(rename(ts))
	if got := ts.text(`SELECT count(*) || ' ' || max(id = ?) FROM plans`, last.ID); got != "20 1" {
		t.Errorf("plans, and the last one: %s", got)
	}
}

func TestUndoIsShownFirst(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, with(map[string]string{"content/tags/plain-tag/run.sh": "#!/bin/sh\n"}))
	before := ts.tree()
	script := filepath.Join(ts.dir, "content/tags/plain-tag/run.sh")
	err := os.Chmod(script, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	saved := ts.carryOut(ts.makePlan(RenameTerm{Term: ts.term("en", "tags", "plain-tag"), Name: "Other"}).ID)
	info, err := os.Stat(filepath.Join(ts.dir, "content/tags/other/run.sh"))
	if err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("the moved file: %v, %v", info, err)
	}
	plan := ts.makePlan(UndoChange{Change: saved.ID})
	var actions []string
	for _, f := range plan.Files {
		actions = append(actions, f.Action+" "+string(f.Path))
	}
	want := []string{"changed content/b.md", "deleted content/tags/other/_index.md", "deleted content/tags/other/run.sh",
		"created content/tags/plain-tag/_index.md", "created content/tags/plain-tag/run.sh"}
	if !slices.Equal(actions, want) || !strings.HasPrefix(plan.Summary, "Undo: Rename") {
		t.Errorf("%s: %q", plan.Summary, actions)
	}
	undone := ts.carryOut(plan.ID)
	ts.wantOnly(before, nil)
	info, err = os.Stat(script)
	if err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("the permissions are %v, %v", info.Mode(), err)
	}
	history, err := ts.History(t.Context())
	if err != nil || history[0].ID != undone.ID || history[0].Undoes != saved.ID || !history[1].Undone {
		t.Errorf("history: %+v, %v", history, err)
	}
	_, err = ts.MakePlan(t.Context(), UndoChange{Change: saved.ID}, ProposeOptions{By: viaChrome})
	if !errors.Is(err, ErrAlreadyUndone) {
		t.Errorf("again: %v", err)
	}
	_, err = ts.MakePlan(t.Context(), UndoChange{Change: 99}, ProposeOptions{By: viaChrome})
	if !errors.Is(err, ErrNoChange) {
		t.Errorf("no such change: %v", err)
	}
}

func TestPlannedUndoConflicts(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	saved := ts.carryOut(ts.makePlan(RenameTerm{Term: ts.term("en", "tags", "ajax"), Name: "XHR"}).ID)
	ts.write("content/tags/xhr/_index.md", "---\ntitle: Mine\n---\n")
	_, err := ts.MakePlan(t.Context(), UndoChange{Change: saved.ID}, ProposeOptions{By: viaChrome})
	if !errors.Is(err, ErrConflict) {
		t.Errorf("error = %v", err)
	}
}

func TestDatabaseEdits(t *testing.T) {
	const addTerm = `INSERT INTO terms (language, taxonomy, slug, label) VALUES ('en', 'tags', 'brand-new', 'Brand New');
		INSERT INTO page_terms (page_id, term_id) SELECT p.id, t.id FROM pages p, terms t WHERE p.path = 'content/c.md' AND t.slug = 'brand-new'`
	for _, tt := range []struct {
		name, sql string
		files     map[string]string
		codes     []string
	}{
		{"fields and text", `UPDATE pages SET body = 'New.' || char(10) WHERE path = 'content/a.md'; UPDATE pages SET archived = 1 WHERE path = 'content/c.md'`, map[string]string{
			"content/a.md": strings.Replace(termSite["content/a.md"], "Text.", "New.", 1),
			"content/c.md": strings.Replace(termSite["content/c.md"], "title: C\n", "title: C\narchived: true\n", 1)}, nil},
		{"a new term", addTerm, map[string]string{
			"content/c.md":                     strings.Replace(termSite["content/c.md"], "topics: [News]\n", "topics: [News]\ntags: [Brand New]\n", 1),
			"content/tags/brand-new/_index.md": "---\ntitle: Brand New\n---\n"}, nil},
		{"another label", `UPDATE terms SET label = 'What now?' WHERE slug = 'ajax' AND language = 'en'`, termCases[0].files, nil},
		{"another label with the same slug", `UPDATE terms SET label = 'PLAIN tag' WHERE slug = 'plain-tag'`, map[string]string{
			"content/tags/plain-tag/_index.md": "---\ntitle: PLAIN tag\n---\n"}, nil},
		{"the label of another term", `UPDATE terms SET label = 'c' WHERE slug = 'c#' AND language = 'en'`, map[string]string{
			"content/a.md":             "---\ntitle: A\ntags: [C, 'What?', ajax, Café]\n---\nText.\n",
			"content/b.md":             "---\ntitle: B\ntags: [C, ajax, plain-tag]\n---\n",
			"content/tags/c/_index.md": "---\ntitle: C\n---\n"}, nil},
		{"a label and a field of the same page", `UPDATE terms SET label = 'What now?' WHERE slug = 'ajax' AND language = 'en';
			UPDATE fields SET value = '"AA"' WHERE key = 'title' AND page_id = (SELECT id FROM pages WHERE path = 'content/a.md')`, map[string]string{
			"content/a.md":                     strings.Replace(termCases[0].files["content/a.md"], "title: A", "title: AA", 1),
			"content/b.md":                     termCases[0].files["content/b.md"],
			"content/tags/ajax/_index.md":      gone,
			"content/tags/what-now?/_index.md": termCases[0].files["content/tags/what-now?/_index.md"]}, nil},
		{"a merge by hand", `UPDATE OR IGNORE page_terms SET label = NULL, term_id = (SELECT id FROM terms WHERE slug = 'plain-tag') WHERE term_id = (SELECT id FROM terms WHERE slug = 'what?')`, map[string]string{
			"content/a.md": "---\ntitle: A\ntags: [C, 'C#', plain-tag, ajax, Café]\n---\nText.\n"}, []string{WarnAddressGone}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ts := openWithHugo(t, termSite)
			ts.exec(tt.sql)
			plan := ts.makePlan(DatabaseEdits{})
			ts.wantCodes(plan.Proposal, tt.codes...)
			saved := ts.carryOut(plan.ID)
			ts.wantAlike(with(tt.files))
			_, err := ts.Undo(t.Context(), saved.ID, UndoRequest{By: viaChrome})
			if err != nil {
				t.Fatal(err)
			}
			ts.wantOnly(termSite, nil)
		})
	}
}

func TestChangedLabelsAreNotLost(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	ts.exec(`UPDATE terms SET label = 'Other' WHERE slug = 'news' AND taxonomy = 'topics'`)
	err := ts.Load(t.Context(), Refuse)
	if !errors.Is(err, ErrUnsavedEdits) {
		t.Errorf("loading: %v", err)
	}
	_, err = ts.save("")
	if !errors.Is(err, ErrNeedsPlan) {
		t.Errorf("saving: %v", err)
	}
	_, err = ts.MakePlan(t.Context(), rename(ts), ProposeOptions{By: viaChrome})
	if !errors.Is(err, ErrUnsavedEdits) {
		t.Errorf("planning something else: %v", err)
	}
	ts.exec(`UPDATE terms SET label = 'News' WHERE slug = 'old-stuff'`)
	_, err = ts.MakePlan(t.Context(), DatabaseEdits{}, ProposeOptions{By: viaChrome})
	if err != nil {
		t.Errorf("two labels: %v", err)
	}
	ts.exec(`UPDATE terms SET label = 'Old Stuff' WHERE slug = 'news' AND taxonomy = 'categories'`)
	_, err = ts.MakePlan(t.Context(), DatabaseEdits{}, ProposeOptions{By: viaChrome})
	if !errors.Is(err, ErrInvalidEdit) {
		t.Errorf("two names swapped: %v", err)
	}
	ts.reloadDiscarding()
	_, err = ts.MakePlan(t.Context(), DatabaseEdits{}, ProposeOptions{By: viaChrome})
	if !errors.Is(err, ErrNothingToChange) {
		t.Errorf("no edits: %v", err)
	}
}

func (ts *testSite) reloadDiscarding() {
	ts.t.Helper()
	err := ts.Load(ts.t.Context(), Discard)
	if err != nil {
		ts.t.Fatal(err)
	}
}

func TestDatabaseEditsWhenFilesChanged(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	ts.exec(setField, "content/a.md", "weight", "1")
	ts.write("content/a.md", termSite["content/a.md"]+"By hand.\n")
	plan := ts.makePlan(DatabaseEdits{})
	ts.wantCodes(plan.Proposal, WarnFilesChanged)
	ts.carryOut(plan.ID)
	if got := ts.read("content/a.md"); !strings.HasSuffix(got, "weight: 1\n---\nText.\nBy hand.\n") {
		t.Errorf("the page is\n%s", got)
	}
	ts.exec(`UPDATE pages SET body = 'x' WHERE path = 'content/a.md'`)
	ts.write("content/a.md", "---\n---\ny")
	_, err := ts.MakePlan(t.Context(), DatabaseEdits{}, ProposeOptions{By: viaChrome})
	if !errors.Is(err, ErrConflict) {
		t.Errorf("a conflict: %v", err)
	}
}

// TestPlansThatTakePagesDown: nobody can tell whether these pages were ever
// published, so they have to stay.
func TestPlansThatTakePagesDown(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	pages := []int64{ts.page("content/a.md"), ts.page("content/c.md")}
	draft := EditPages{Pages: pages, Set: map[string]frontmatter.Value{"draft": "true"}}
	wantRefused := func(err error, files ...sitefiles.Path) {
		t.Helper()
		var refused *RefusedError
		if !errors.As(err, &refused) || len(refused.Refusals) != len(files) {
			t.Fatalf("error = %v", err)
		}
		for i, r := range refused.Refusals {
			if r.Path != files[i] {
				t.Errorf("refused %s, want %s", r.Path, files[i])
			}
		}
	}
	_, err := ts.MakePlan(t.Context(), draft, ProposeOptions{By: viaChrome})
	wantRefused(err, "content/a.md", "content/c.md")
	if ts.text(`SELECT count(*) FROM plans`) != "0" {
		t.Error("the plan was kept")
	}
	ts.exec(setField, "content/c.md", "draft", "true")
	_, err = ts.MakePlan(t.Context(), DatabaseEdits{}, ProposeOptions{By: viaChrome})
	wantRefused(err, "content/c.md")
	ts.reloadDiscarding()

	// The owner may, on the command line, and must say so both times.
	owner := By{Author: "Ann", Source: Source{Kind: SourceCommandLine}}
	override := &Override{Pages: []sitefiles.Path{"content/a.md", "content/c.md"}}
	plan, err := ts.MakePlan(t.Context(), draft, ProposeOptions{By: owner, Reason: "wrong", Override: override})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ts.CarryOut(t.Context(), plan.ID, CarryOutRequest{By: viaChrome})
	wantRefused(err, "content/a.md", "content/c.md")
	ts.wantOnly(termSite, nil)
	_, err = ts.CarryOut(t.Context(), plan.ID, CarryOutRequest{By: owner, Reason: "wrong", Override: override})
	if err != nil {
		t.Error(err)
	}
}

func TestHistoryInParts(t *testing.T) {
	t.Parallel()
	ts := newTestSite(t, oddSite)
	for _, rating := range []string{"1", "2", "3", "4"} {
		ts.mustSave(setField, cream, "rating", rating)
	}
	_, err := ts.Undo(t.Context(), 2, UndoRequest{By: viaChrome})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("error = %v", err)
	}
	_, err = ts.Undo(t.Context(), 4, UndoRequest{By: viaChrome})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		limit, offset int
		want          []int64
	}{{2, 0, []int64{5, 4}}, {2, 1, []int64{4, 3}}, {2, 4, []int64{1}}, {2, 5, nil}, {2, 50, nil}, {50, 0, []int64{5, 4, 3, 2, 1}}} {
		changes, total, err := ts.HistoryPart(t.Context(), tt.limit, tt.offset)
		if err != nil || total != 5 {
			t.Fatalf("total %d, %v", total, err)
		}
		var ids []int64
		for _, c := range changes {
			ids = append(ids, c.ID)
			if !slices.Equal(c.Files, []sitefiles.Path{cream}) || c.Undone != (c.ID == 4) || (c.Undoes == 4) != (c.ID == 5) {
				t.Errorf("change %+v", c)
			}
		}
		if !slices.Equal(ids, tt.want) {
			t.Errorf("%d from %d: %d, want %d", tt.limit, tt.offset, ids, tt.want)
		}
	}
}
