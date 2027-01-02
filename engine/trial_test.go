package engine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitecheck"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls"
)

// fakeTrial finds what it is told to, and keeps the edits it was given.
type fakeTrial struct {
	edits []sitefiles.Edit
	runs  int
	find  func() ([]sitecheck.Problem, error)
}

func (f *fakeTrial) Problems(_ context.Context, edits []sitefiles.Edit, _, _ []siteurls.Page) (problems []sitecheck.Problem, err error) {
	f.edits = edits
	f.runs++
	if f.find != nil {
		problems, err = f.find()
	}
	return problems, err
}

// madeSite has pages that an adapter makes, one for each folder of a term.
var madeSite = map[string]string{
	"hugo.yaml":                    "baseURL: https://made.test/\ndisableKinds: [rss]\ntaxonomies: {tag: tags, topic: topics}\n",
	"layouts/all.html":             "x",
	"content/a.md":                 "---\ntitle: A\ntags: [Old]\n---\n",
	"content/b.md":                 "---\ntitle: B\ntags: [Other]\n---\n",
	"content/all/_content.gotmpl":  `{{ range $t := slice "tags" "topics" }}{{ $dir := printf "content/%s" $t }}{{ if fileExists $dir }}{{ range os.ReadDir $dir }}{{ if and .IsDir (fileExists (printf "%s/%s/_index.md" $dir .Name)) }}{{ $.AddPage (dict "path" (printf "%s/%s" $t .Name) "title" .Name) }}{{ end }}{{ end }}{{ end }}{{ end }}`,
	"content/tags/old/_index.md":   "---\ntitle: Old\n---\n",
	"content/tags/other/_index.md": "---\ntitle: Other\n---\n",
}

func TestGeneratedPagesThatGoAway(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		edit func(ts *testSite) Edit
		want Redirect
	}{
		"rename": {func(ts *testSite) Edit { return RenameTerm{Term: ts.term("en", "tags", "old"), Name: "Brand New"} },
			Redirect{From: "/all/tags/old/", To: "/all/tags/brand-new/"}},
		"merge": {func(ts *testSite) Edit {
			return MergeTerms{Terms: []int64{ts.term("en", "tags", "old")}, Into: ts.term("en", "tags", "other")}
		}, Redirect{From: "/all/tags/old/", To: "/all/tags/other/"}},
		"move": {func(ts *testSite) Edit {
			return MoveTerms{Language: "en", From: "tags", To: "topics", Terms: []int64{ts.term("en", "tags", "old")}}
		}, Redirect{From: "/all/tags/old/", To: "/all/topics/old/"}},
		"remove": {func(ts *testSite) Edit { return RemoveTerm{Term: ts.term("en", "tags", "old")} }, Redirect{From: "/all/tags/old/"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ts := openWithHugo(t, madeSite)
			p, err := ts.Propose(t.Context(), tt.edit(ts), ProposeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			warned := slices.Contains(p.Warnings, Warning{Code: WarnAddressGone, Message: "Nothing will be at /all/tags/old/."})
			if slices.Contains(p.Redirects, tt.want) != (tt.want.To != "") || warned != (tt.want.To == "") {
				t.Errorf("redirects are %+v, and warnings %+v", p.Redirects, p.Warnings)
			}
			ts.wantOnly(madeSite, nil)
		})
	}
}

func TestTrialOfAPlan(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, madeSite)
	trial := &fakeTrial{find: func() ([]sitecheck.Problem, error) {
		return []sitecheck.Problem{
			{Check: sitecheck.LostURLs, URL: "/all/tags/old/"}, {Check: sitecheck.LostURLs, URL: "/made by a template/"},
			{Check: sitecheck.Links, Path: "content/b.md", URL: "/b/", Message: "It links."}, {Check: sitecheck.Feeds, URL: "/x.xml", Message: "Bad."},
			{Check: sitecheck.Failed, Message: "no name"},
		}, nil
	}}
	ts.trial = trial
	rename := RenameTerm{Term: ts.term("en", "tags", "old"), Name: "New"}
	plan, err := ts.MakePlan(t.Context(), rename, ProposeOptions{By: bob})
	if err != nil {
		t.Fatal(err)
	}
	want := []Warning{
		{Code: WarnAddressGone, Message: "Nothing will be at /all/tags/old/."},
		{Code: WarnAddressGone, Message: "Nothing will be at /made by a template/."},
		{Code: WarnLinksLeft, Message: "It links.", Path: "content/b.md"},
		{Code: WarnSiteProblem, Message: "/x.xml: Bad."},
		{Code: WarnBuildFails, Message: "Hugo could not build the site any more: no name"},
	}
	if !slices.Equal(plan.Warnings, want) {
		t.Errorf("warnings are %+v", plan.Warnings)
	}
	kept, err := ts.PlanByID(t.Context(), plan.ID)
	if err != nil || !slices.Equal(kept.Warnings, want) {
		t.Errorf("the plan is kept with %+v, %v", kept.Warnings, err)
	}
	// The trial has the redirect too.
	if !slices.ContainsFunc(trial.edits, func(e sitefiles.Edit) bool {
		return e.Path == "content/tags/new/_index.md" && strings.Contains(string(e.After.Data), "/tags/old/")
	}) {
		t.Errorf("the edits are %+v", trial.edits)
	}

	trial.find = func() ([]sitecheck.Problem, error) { return nil, errors.New("no") }
	plan, err = ts.MakePlan(t.Context(), rename, ProposeOptions{By: bob})
	if err != nil || !slices.Contains(plan.codes(), WarnNotTried) {
		t.Errorf("without a trial: %+v, %v", plan.Warnings, err)
	}

	// The site changes while it is built.
	trial.find = func() ([]sitecheck.Problem, error) {
		ts.write("content/c.md", "---\ntitle: C\n---\n")
		return nil, nil
	}
	_, err = ts.MakePlan(t.Context(), rename, ProposeOptions{By: bob})
	if !errors.Is(err, ErrStale) {
		t.Errorf("a change meanwhile: %v", err)
	}
}

func TestWhenATrialIsMade(t *testing.T) {
	t.Parallel()
	trial := &fakeTrial{}
	ts := openWithHugo(t, madeSite)
	ts.trial = trial
	a := []int64{ts.page("content/a.md")}
	old := ts.term("en", "tags", "old")
	for _, tt := range []struct {
		name string
		edit Edit
		runs int
	}{
		{"rename", RenameTerm{Term: old, Name: "New"}, 1},
		{"the same address", RenameTerm{Term: old, Name: "OLD"}, 1},
		{"a new tag", EditPages{Pages: a, AddTerms: map[string][]string{"tags": {"More"}}}, 0},
		{"an address goes away", EditPages{Pages: a, Unset: []string{"title"}, Set: map[string]frontmatter.Value{"slug": `"z"`}}, 1},
	} {
		trial.runs = 0
		_, err := ts.Propose(t.Context(), tt.edit, ProposeOptions{By: bob})
		if err != nil || trial.runs != tt.runs {
			t.Errorf("%s: %d trials, want %d; %v", tt.name, trial.runs, tt.runs, err)
		}
	}
	ts.write(".javert/config.yaml", "trial_build: false\n")
	trial.runs = 0
	_, err := ts.Propose(t.Context(), RenameTerm{Term: old, Name: "New"}, ProposeOptions{By: bob})
	if err != nil || trial.runs != 0 {
		t.Errorf("turned off: %d trials, %v", trial.runs, err)
	}
}
