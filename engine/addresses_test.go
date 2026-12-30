package engine

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls"
	"github.com/newclarity/javert/siteurls/localhugo"
)

const movingConfig = `baseURL: https://x.test/sub/
defaultContentLanguage: en
taxonomies: {tag: tags}
languages:
  en: {weight: 1}
  de: {weight: 2}
permalinks:
  page:
    dated: /dated/:year/:slug/
    titled: /titled/:title/
`

var movingSite = map[string]string{
	"hugo.yaml":                "disableKinds: [rss]\n" + movingConfig,
	"content/old.md":           "---\ntitle: Old\ntags: [x]\n---\n[Other](/sub/other/)\n",
	"content/old.de.md":        "---\ntitle: Alt\n---\n",
	"content/other.md":         "---\ntitle: Other\naliases: [/claimed/, near]\n---\nSee [old](/sub/old/).\n",
	"content/draft.md":         "---\ntitle: Draft\ndraft: true\n---\n",
	"content/dated/a.md":       "---\ntitle: A\ndate: 2020-01-02\n---\n",
	"content/titled/b.md":      "---\ntitle: Bee\n---\n",
	"content/sec/_index.md":    "---\ntitle: Section\n---\n",
	"content/sec/one.md":       "---\ntitle: One\n---\n",
	"content/sec/two.md":       "---\ntitle: Two\naliases: [/sec/one-was/]\n---\n",
	"content/tags/x/_index.md": "---\ntitle: X\n---\n",
}

// newMovingSite has pages that were published nine hours ago, and
// content/recent.md, an hour ago. extra files replace those of the site.
func newMovingSite(t *testing.T, extra map[string]string) *testSite {
	t.Helper()
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	ts, r := newGitSite(t, movingSite)
	for name, text := range extra {
		r.Write(name, text)
	}
	r.Commit(9 * time.Hour)
	r.Write("content/recent.md", "---\ntitle: Recent\n---\n")
	r.Commit(time.Hour)
	ts.urls = localhugo.Source{Dir: dt.DirPath(ts.dir)}
	err = ts.Load(t.Context(), Refuse)
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

// set returns a request that sets front matter, given as page, key and JSON.
// "null" removes the key.
func (ts *testSite) set(values ...[3]string) Request {
	return Request{By: bob, Message: "Set", Base: Base{Revision: ts.revision()}, Edit: func(ctx context.Context, tx *sql.Tx) error {
		for _, v := range values {
			_, err := tx.ExecContext(ctx, `INSERT INTO fields (page_id, key, value) SELECT id, ?, ? FROM pages WHERE path = ?
				ON CONFLICT (page_id, key) DO UPDATE SET value = excluded.value`, v[1], v[2], v[0])
			if err != nil {
				return err
			}
		}
		return nil
	}}
}

func TestURLsThatChange(t *testing.T) {
	type values = [][3]string
	const old, other, recent = "content/old.md", "content/other.md", "content/recent.md"
	tomorrow := `"` + time.Now().Add(24*time.Hour).Format(time.RFC3339) + `"`
	for name, tt := range map[string]struct {
		extra map[string]string
		set   values
		// refused has the pages that must stay, with the reason and URLs.
		refused map[string]string
		// kept has the redirects if they are asked for. With none, the same
		// pages are refused then.
		kept map[string]string
		// keepErr is what asking for them gives instead.
		keepErr error
	}{
		"slug":             {set: values{{old, "slug", `"new"`}}, refused: map[string]string{old: "change /sub/old/ /sub/new/"}, kept: map[string]string{"/sub/old/": "/sub/new/"}},
		"url":              {set: values{{old, "url", `"/x/y/"`}}, refused: map[string]string{old: "change /sub/old/ /sub/x/y/"}, kept: map[string]string{"/sub/old/": "/sub/x/y/"}},
		"another language": {set: values{{"content/old.de.md", "slug", `"neu"`}}, refused: map[string]string{"content/old.de.md": "change /sub/de/old/ /sub/de/neu/"}, kept: map[string]string{"/sub/de/old/": "/sub/de/neu/"}},
		"date in the permalink": {set: values{{"content/dated/a.md", "date", `"2021-01-02"`}}, refused: map[string]string{"content/dated/a.md": "change /sub/dated/2020/a/ /sub/dated/2021/a/"},
			kept: map[string]string{"/sub/dated/2020/a/": "/sub/dated/2021/a/"}},
		"title in the permalink": {set: values{{"content/titled/b.md", "title", `"Wasp"`}}, refused: map[string]string{"content/titled/b.md": "change /sub/titled/bee/ /sub/titled/wasp/"},
			kept: map[string]string{"/sub/titled/bee/": "/sub/titled/wasp/"}},
		"date elsewhere":            {set: values{{old, "date", `"2021-01-02"`}}},
		"title elsewhere":           {set: values{{old, "title", `"New"`}}},
		"the same URL, in full":     {set: values{{old, "url", `"/old/"`}}},
		"recently published":        {set: values{{recent, "slug", `"new"`}}, kept: map[string]string{"/sub/recent/": "/sub/new/"}},
		"never published":           {set: values{{"content/draft.md", "slug", `"new"`}}},
		"with the alias by hand":    {set: values{{old, "slug", `"new"`}, {old, "aliases", `["/old/"]`}}, kept: map[string]string{"/sub/old/": "/sub/new/"}},
		"with a relative alias":     {set: values{{old, "slug", `"new"`}, {old, "aliases", `["old"]`}}, kept: map[string]string{"/sub/old/": "/sub/new/"}},
		"expired":                   {set: values{{old, "expiryDate", `"2020-01-01"`}}, refused: map[string]string{old: "published /sub/old/"}},
		"expires later":             {set: values{{old, "expiryDate", tomorrow}}},
		"publishDate in the future": {set: values{{old, "publishDate", tomorrow}}, refused: map[string]string{old: "published /sub/old/"}},
		"date in the future":        {set: values{{old, "date", tomorrow}}, refused: map[string]string{old: "published /sub/old/"}},
		"recent, and expired":       {set: values{{recent, "expiryDate", `"2020-01-01"`}}},
		"future pages are built":    {extra: map[string]string{"hugo.yaml": "buildFuture: true\n" + movingConfig}, set: values{{old, "date", tomorrow}}},
		"expired pages are built":   {extra: map[string]string{"hugo.yaml": "buildExpired: true\n" + movingConfig}, set: values{{old, "expiryDate", `"2020-01-01"`}}},
		"never rendered":            {set: values{{old, "build", `{"render": "never"}`}}, refused: map[string]string{old: "published /sub/old/"}},
		"cascade moves pages": {set: values{{"content/sec/_index.md", "cascade", `{"url": "/sec/x/:slug/"}`}},
			refused: map[string]string{"content/sec/_index.md": "change /sub/sec/ /sub/sec/x/section/", "content/sec/one.md": "change /sub/sec/one/ /sub/sec/x/one/", "content/sec/two.md": "change /sub/sec/two/ /sub/sec/x/two/"},
			kept:    map[string]string{"/sub/sec/": "/sub/sec/x/section/", "/sub/sec/one/": "/sub/sec/x/one/", "/sub/sec/two/": "/sub/sec/x/two/"}},
		"cascade makes drafts": {set: values{{"content/sec/_index.md", "cascade", `{"draft": true}`}},
			refused: map[string]string{"content/sec/_index.md": "published /sub/sec/", "content/sec/one.md": "published /sub/sec/one/", "content/sec/two.md": "published /sub/sec/two/"}},
		"cascade of the home page": {extra: map[string]string{"content/_index.md": "---\ntitle: Home\n---\n"},
			set:     values{{"content/_index.md", "cascade", `[{"target": {"path": "/sec/one"}, "expiryDate": "2020-01-01"}]`}},
			refused: map[string]string{"content/sec/one.md": "published /sub/sec/one/"}},
		"another page has the URL": {set: values{{old, "slug", `"other"`}}, refused: map[string]string{"": "taken /sub/other/ " + other}, keepErr: ErrURLTaken},
		"an alias has the URL":     {set: values{{old, "slug", `"claimed"`}}, refused: map[string]string{"": "taken /sub/claimed/ " + other}, keepErr: ErrURLTaken},
		"a relative alias has it":  {set: values{{old, "slug", `"near"`}}, refused: map[string]string{"": "taken /sub/near/ " + other}, keepErr: ErrURLTaken},
		"another page moves in": {set: values{{old, "slug", `"new"`}, {other, "slug", `"old"`}},
			refused: map[string]string{old: "change /sub/old/ /sub/new/", other: "change /sub/other/ /sub/old/"}, keepErr: ErrURLTaken},
		"back to an alias of its own": {extra: map[string]string{old: "---\ntitle: Old\naliases: [/was/, /older/]\n---\n"}, set: values{{old, "slug", `"was"`}},
			refused: map[string]string{old: "change /sub/old/ /sub/was/"}, kept: map[string]string{"/sub/old/": "/sub/was/"}},
		"text and tags": {set: values{{old, "description", `"x"`}, {old, "weight", "3"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ts := newMovingSite(t, tt.extra)
			before := ts.tree()
			got := map[string]string{}
			saved, err := ts.Save(t.Context(), ts.set(tt.set...))
			var refused *RefusedError
			switch {
			case errors.As(err, &refused):
				for _, r := range refused.Refusals {
					text := "?"
					switch {
					case errors.Is(r.Err, ErrURLChange):
						text = "change " + r.From + " " + r.To
					case errors.Is(r.Err, ErrWasPublished):
						text = "published " + r.From
					}
					got[string(r.Path)] = text
				}
			case errors.Is(err, ErrURLTaken):
				at, _ := ErrValue[string](err, "url")
				by, _ := ErrValue[string](err, "taken_by")
				got[""] = "taken " + at + " " + by
			case err != nil:
				t.Fatal(err)
			}
			if !maps.Equal(got, tt.refused) {
				t.Errorf("refused %v, want %v", got, tt.refused)
			}
			if err != nil {
				ts.wantOnly(before, nil)
			} else {
				_, err = ts.Undo(t.Context(), saved.ID, UndoRequest{By: bob})
				if err != nil {
					t.Errorf("undo at once: %v", err)
				}
				ts.wantOnly(before, nil)
			}

			r := ts.set(tt.set...)
			r.KeepURLs = true
			saved, err = ts.Save(t.Context(), r)
			if tt.keepErr != nil {
				if !errors.Is(err, tt.keepErr) {
					t.Errorf("with redirects: %v, want %v", err, tt.keepErr)
				}
				ts.wantOnly(before, nil)
				return
			}
			if tt.kept == nil && tt.refused != nil {
				if !errors.Is(err, ErrWasPublished) {
					t.Errorf("a redirect cannot help, but the error is %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			redirects := map[string]string{}
			for _, r := range saved.Redirects {
				redirects[r.From] = r.To
			}
			if !maps.Equal(redirects, tt.kept) {
				t.Errorf("redirects %v, want %v", redirects, tt.kept)
			}
			ts.wantRedirects(saved.Redirects)
		})
	}
}

// wantRedirects has Hugo build the site, and looks at each old URL.
func (ts *testSite) wantRedirects(redirects []Redirect) {
	ts.t.Helper()
	public := ts.t.TempDir()
	cmd := exec.Command("hugo", "--destination", public, "--noBuildLock", "--quiet")
	cmd.Dir = ts.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		ts.t.Fatalf("%v: %s", err, out)
	}
	tree := readTree(ts.t, public)
	for _, r := range redirects {
		file := strings.TrimPrefix(r.From, "/sub/") + "index.html"
		if !strings.Contains(tree[file], "url=https://x.test"+r.To) {
			ts.t.Errorf("%s does not lead to %s: %q", r.From, r.To, tree[file])
		}
	}
}

func TestOverrideAndUndoOfURLs(t *testing.T) {
	const old = "content/old.md"
	long := func(ts *testSite) { ts.exec(`UPDATE changes SET saved_at = '2020-01-01T00:00:00Z'`) }
	t.Run("override", func(t *testing.T) {
		t.Parallel()
		ts := newMovingSite(t, nil)
		r := ts.set([3]string{old, "slug", `"new"`})
		r.Override = &Override{Pages: []sitefiles.Path{old}}
		r.Reason = "Why"
		_, err := ts.Save(t.Context(), r)
		if !errors.Is(err, ErrOverrideRefused) {
			t.Errorf("from a browser: %v", err)
		}
		r.By = ann
		r.Base.Revision = ts.revision()
		saved, err := ts.Save(t.Context(), r)
		if err != nil || len(saved.Redirects) != 0 {
			t.Errorf("from the command line: %v, %v", saved.Redirects, err)
		}
	})
	t.Run("undo", func(t *testing.T) {
		t.Parallel()
		ts := newMovingSite(t, nil)
		before := ts.tree()
		r := ts.set([3]string{old, "slug", `"new"`})
		r.KeepURLs = true
		saved, err := ts.Save(t.Context(), r)
		if err != nil {
			t.Fatal(err)
		}
		moved := ts.tree()
		back, err := ts.Undo(t.Context(), saved.ID, UndoRequest{By: bob})
		if err != nil {
			t.Fatal(err)
		}
		ts.wantOnly(before, nil)
		_, err = ts.Undo(t.Context(), back.ID, UndoRequest{By: bob})
		if err != nil {
			t.Fatal(err)
		}
		ts.wantOnly(moved, nil)

		// Long after, the newer URL counts as much as the older one did.
		saved.ID = back.ID + 1
		long(ts)
		_, err = ts.Undo(t.Context(), back.ID+1, UndoRequest{By: bob})
		if !errors.Is(err, ErrURLChange) {
			t.Fatalf("undo long after: %v", err)
		}
		_, err = ts.MakePlan(t.Context(), UndoChange{Change: saved.ID}, ProposeOptions{By: bob})
		if !errors.Is(err, ErrURLChange) {
			t.Errorf("as a plan: %v", err)
		}
		ts.wantOnly(moved, nil)
		plan, err := ts.MakePlan(t.Context(), UndoChange{Change: saved.ID, KeepURLs: true}, ProposeOptions{By: bob})
		if err != nil || !slices.Equal(plan.Redirects, []Redirect{{From: "/sub/new/", To: "/sub/old/"}}) {
			t.Errorf("a plan with a redirect: %v, %v", plan.Proposal, err)
		}
		again, err := ts.Undo(t.Context(), saved.ID, UndoRequest{By: bob, KeepURLs: true})
		if err != nil {
			t.Fatal(err)
		}
		if got := ts.read(old); !strings.Contains(got, "aliases:\n  - /new/\n") || strings.Contains(got, "slug") {
			t.Errorf("undone with a redirect:\n%s", got)
		}
		ts.wantRedirects(again.Redirects)
	})
	t.Run("a version that is out of date comes first", func(t *testing.T) {
		t.Parallel()
		ts := newMovingSite(t, nil)
		r := ts.set([3]string{old, "slug", `"new"`})
		r.Base = Base{Files: map[sitefiles.Path]sitefiles.Version{old: "1"}, Exact: true}
		_, err := ts.Save(t.Context(), r)
		if !errors.Is(err, ErrStale) {
			t.Error(err)
		}
	})
	t.Run("preview", func(t *testing.T) {
		t.Parallel()
		ts := newMovingSite(t, nil)
		before, revision := ts.tree(), ts.revision()
		changes, err := ts.PreviewURLs(t.Context(), ts.set([3]string{old, "slug", `"new"`}, [3]string{"content/recent.md", "slug", `"newer"`}))
		if err != nil || len(changes) != 2 || changes[0].Err == nil || changes[1].Err != nil {
			t.Errorf("%+v, %v", changes, err)
		}
		ts.wantOnly(before, nil)
		plan, err := ts.Plan(t.Context())
		if err != nil || !plan.Empty() || ts.revision() != revision {
			t.Errorf("the preview left something in the database: %+v, %v", plan, err)
		}
	})
}

func TestURLsWhenHugoFails(t *testing.T) {
	ts := newMovingSite(t, nil)
	ts.urls = fakeSource(func() ([]siteurls.Page, error) { return nil, siteurls.ErrUnknown })
	for name, tt := range map[string]struct {
		r    Request
		want error
	}{
		"could move":         {ts.set([3]string{"content/old.md", "title", `"New"`}), ErrURLsUnknown},
		"a tag":              {ts.set([3]string{"content/old.md", "weight", "4"}), nil},
		"recently published": {ts.set([3]string{"content/recent.md", "slug", `"new"`}), nil},
	} {
		tt.r.Base = Base{Revision: ts.revision()}
		_, err := ts.Save(t.Context(), tt.r)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", name, err, tt.want)
		}
	}
	yesPlease := true
	_, err := ts.MakePlan(t.Context(), EditPages{Pages: []int64{ts.page("content/old.md")}, AddTerms: map[string][]string{"tags": {"x"}}, Archived: &yesPlease},
		ProposeOptions{By: bob, NoRedirects: true})
	if err != nil {
		t.Errorf("a plan that only sets archived: %v", err)
	}
}

// TestPlansWhenHugoFails checks that a plan needs Hugo only if it can move a
// page, or take away that of a term.
func TestPlansWhenHugoFails(t *testing.T) {
	ts := newMovingSite(t, nil)
	hugo := ts.urls
	failing := fakeSource(func() ([]siteurls.Page, error) { return nil, siteurls.ErrUnknown })
	yesPlease := true
	old := []int64{ts.page("content/old.md")}
	term := ts.term("en", "tags", "x")
	before := ts.tree()
	for name, tt := range map[string]struct {
		edit  EditPages
		needs bool
	}{
		"archived":     {EditPages{Pages: old, Archived: &yesPlease}, false},
		"adding a tag": {EditPages{Pages: old, AddTerms: map[string][]string{"tags": {"New Tag"}}}, false},
		"weight":       {EditPages{Pages: old, Set: map[string]frontmatter.Value{"weight": "4"}}, false},
		"slug":         {EditPages{Pages: old, Set: map[string]frontmatter.Value{"slug": `"new"`}}, true},
		"taking a tag": {EditPages{Pages: old, RemoveTerms: []int64{term}}, true},
	} {
		// It can also fail only once the edit is there.
		asked := 0
		later := fakeSource(func() ([]siteurls.Page, error) {
			asked++
			if asked > 1 {
				return nil, siteurls.ErrUnknown
			}
			return hugo.Pages(t.Context())
		})
		for when, source := range map[string]siteurls.Source{"at once": failing, "later": later} {
			ts.urls = source
			plan, err := ts.MakePlan(t.Context(), tt.edit, ProposeOptions{By: bob})
			if errors.Is(err, ErrURLsUnknown) != tt.needs || err != nil && !tt.needs {
				t.Errorf("%s, failing %s: %v", name, when, err)
			}
			if err == nil && len(plan.Files) == 0 {
				t.Errorf("%s, failing %s: nothing is planned", name, when)
			}
		}
	}
	ts.wantOnly(before, nil)
}

func TestPlansThatMovePages(t *testing.T) {
	ts := newMovingSite(t, nil)
	edit := EditPages{Pages: []int64{ts.page("content/old.md"), ts.page("content/sec/one.md")}}
	edit.Set = map[string]frontmatter.Value{"slug": `"same"`}
	_, err := ts.MakePlan(t.Context(), edit, ProposeOptions{By: bob, NoRedirects: true})
	if got := refusals(t, err); len(got) != 2 {
		t.Errorf("without redirects, refused: %v", got)
	}
	plan, err := ts.MakePlan(t.Context(), edit, ProposeOptions{By: bob})
	if err != nil {
		t.Fatal(err)
	}
	want := []Redirect{{From: "/sub/old/", To: "/sub/same/"}, {From: "/sub/sec/one/", To: "/sub/sec/same/"}}
	slices.SortFunc(plan.Redirects, func(a, b Redirect) int { return strings.Compare(a.From, b.From) })
	if !slices.Equal(plan.Redirects, want) {
		t.Errorf("redirects: %v", plan.Redirects)
	}
	i := slices.IndexFunc(plan.Warnings, func(w Warning) bool { return w.Code == WarnLinksLeft })
	if i < 0 || plan.Warnings[i].Path != "content/other.md" {
		t.Errorf("nothing says which page links to the old URL: %v", plan.Warnings)
	}
	text := ts.read("content/other.md")
	_, err = ts.CarryOut(t.Context(), plan.ID, CarryOutRequest{By: bob})
	if err != nil {
		t.Fatal(err)
	}
	if ts.read("content/other.md") != text {
		t.Error("a link was rewritten")
	}
	ts.wantRedirects(want)

	// Allowed when it was planned, but the grace period ends before it is
	// carried out.
	plan, err = ts.MakePlan(t.Context(), EditPages{Pages: []int64{ts.page("content/recent.md")}, Set: map[string]frontmatter.Value{"slug": `"late"`}}, ProposeOptions{By: bob, NoRedirects: true})
	if err != nil {
		t.Fatal(err)
	}
	ts.history = nil
	_, err = ts.CarryOut(t.Context(), plan.ID, CarryOutRequest{By: bob})
	if !errors.Is(err, ErrURLChange) {
		t.Errorf("carried out too late: %v", err)
	}
}

func TestMovedFile(t *testing.T) {
	ts := newMovingSite(t, nil)
	const old = "content/old.md"
	text := ts.read(old)
	move := func(to sitefiles.Path, after string, keep bool) error {
		_, err := ts.Save(t.Context(), Request{By: bob, Message: "Move", Base: Base{Revision: ts.revision()}, KeepURLs: keep, Files: []sitefiles.Edit{
			{Path: old, Before: sitefiles.FileContent([]byte(ts.read(old)))}, {Path: to, After: sitefiles.FileContent([]byte(after))}}})
		return err
	}
	if err := move("content/new.md", text, false); !errors.Is(err, ErrWasPublished) {
		t.Errorf("without a redirect: %v", err)
	}
	if err := move("content/new.md", text, true); err != nil {
		t.Fatal(err)
	}
	ts.wantRedirects([]Redirect{{From: "/sub/old/", To: "/sub/new/"}})

	ts = newMovingSite(t, nil)
	if err := move("content/sec/old.md", strings.Replace(text, "title: Old", "title: Old\nurl: /old/", 1), false); err != nil {
		t.Errorf("with the same URL: %v", err)
	}
}
