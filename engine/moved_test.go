package engine

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/newclarity/javert/sitefiles"
)

// feedSite has feeds in two languages, below a folder, and an adapter that
// makes a page for each tag.
var feedSite = map[string]string{
	"hugo.yaml": "baseURL: https://feeds.test/sub/\ntaxonomies: {tag: tags, topic: topics}\n" +
		"languages: {en: {weight: 1}, pt-br: {weight: 2}}\n",
	"layouts/all.html":                "{{ .Kind }} {{ .Title }}{{ range site.Sections }} {{ .Path }}{{ end }}",
	"content/a.md":                    "---\ntitle: A\ndate: 2026-01-01\ntags: [Old Café, Other]\n---\n",
	"content/a.pt-br.md":              "---\ntitle: A\ndate: 2026-01-01\ntags: [Old Café]\n---\n",
	"content/b.md":                    "---\ntitle: B\ndate: 2026-01-02\ntags: [Other]\n---\n",
	"content/all/_content.gotmpl":     `{{ range (slice "old-café" "brand-new" "newest" "other") }}{{ if fileExists (printf "content/tags/%s/_index.md" .) }}{{ $.AddPage (dict "path" . "title" .) }}{{ end }}{{ end }}`,
	"content/tags/old-café/_index.md": "---\ntitle: Old Café\n---\n",
	"content/tags/other/_index.md":    "---\ntitle: Other\n---\n",
}

// build returns what Hugo publishes, by address below the site's folder.
func (ts *testSite) build() (public map[string]string) {
	ts.t.Helper()
	dir := ts.t.TempDir()
	cmd := exec.Command("hugo", "--destination", dir, "--noBuildLock", "--panicOnWarning")
	cmd.Dir = ts.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		ts.t.Fatalf("%v: %s", err, out)
	}
	return readTree(ts.t, dir)
}

// edit makes an edit, and returns its id in the history.
func (ts *testSite) edit(e Edit, redirects ...Redirect) (id int64) {
	ts.t.Helper()
	plan, err := ts.MakePlan(ts.t.Context(), e, ProposeOptions{By: bob})
	if err != nil {
		ts.t.Fatal(err)
	}
	for _, r := range redirects {
		if !slices.Contains(plan.Redirects, r) {
			ts.t.Errorf("no redirect %v in %v; warnings %v", r, plan.Redirects, plan.Warnings)
		}
	}
	return ts.carryOut(plan.ID).ID
}

// wantFeed checks that an old address has the very feed of the new one.
func wantFeed(t *testing.T, public map[string]string, old, now string) {
	t.Helper()
	feed := public[now]
	if !strings.Contains(feed, "<rss") || public[old] != feed {
		t.Errorf("%s has %q, and %s %q", old, public[old], now, feed)
	}
}

func wantLead(t *testing.T, public map[string]string, old, to string) {
	t.Helper()
	if !strings.Contains(public[old], "url="+to+"\"") {
		t.Errorf("%s does not lead to %s: %q", old, to, public[old])
	}
}

func TestFeedsStayAtTheOldAddress(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, feedSite)
	start := ts.tree()
	before := ts.build()
	first := ts.edit(RenameTerm{Term: ts.term("en", "tags", "old-café"), Name: "Brand New"},
		Redirect{From: "/sub/tags/old-caf%C3%A9/index.xml", To: "/sub/tags/brand-new/index.xml"},
		Redirect{From: "/sub/all/old-caf%C3%A9/", To: "/sub/all/brand-new/"})
	public := ts.build()
	wantFeed(t, public, "tags/old-café/index.xml", "tags/brand-new/index.xml")
	wantLead(t, public, "all/old-café/index.html", "https://feeds.test/sub/all/brand-new/")
	for name := range public {
		if strings.Contains(name, movedName) || strings.HasSuffix(name, "sitemap.xml") && strings.Contains(public[name], "moved") {
			t.Errorf("the site has %s", name)
		}
	}
	if public["index.html"] != before["index.html"] {
		t.Errorf("the home page is %q, and was %q", public["index.html"], before["index.html"])
	}

	portuguese := ts.edit(RenameTerm{Term: ts.term("pt-br", "tags", "old-café"), Name: "Novo"})
	wantFeed(t, ts.build(), "pt-br/tags/old-café/index.xml", "pt-br/tags/novo/index.xml")

	// The oldest address leads straight to the newest.
	second := ts.edit(RenameTerm{Term: ts.term("en", "tags", "brand-new"), Name: "Newest"})
	public = ts.build()
	wantFeed(t, public, "tags/old-café/index.xml", "tags/newest/index.xml")
	wantFeed(t, public, "tags/brand-new/index.xml", "tags/newest/index.xml")
	wantFeed(t, public, "pt-br/tags/old-café/index.xml", "pt-br/tags/novo/index.xml")
	wantLead(t, public, "all/old-café/index.html", "https://feeds.test/sub/all/newest/")
	wantLead(t, public, "all/brand-new/index.html", "https://feeds.test/sub/all/newest/")

	// Each undo takes back its own entries only, in any order.
	undo := func(id int64) {
		t.Helper()
		_, err := ts.Undo(t.Context(), id, UndoRequest{By: bob})
		if err != nil {
			t.Fatal(err)
		}
	}
	undo(second)
	public = ts.build()
	wantFeed(t, public, "tags/old-café/index.xml", "tags/brand-new/index.xml")
	undo(first)
	public = ts.build()
	wantFeed(t, public, "pt-br/tags/old-café/index.xml", "pt-br/tags/novo/index.xml")
	if ts.tree()["layouts/javert-moved.html"] != "" {
		t.Error("the layout for pages stays, with only a feed in the list")
	}
	undo(portuguese)
	if !maps.Equal(ts.tree(), start) {
		t.Errorf("after all undos there is %v", slices.Sorted(maps.Keys(ts.tree())))
	}
}

func TestFeedsOfOtherEdits(t *testing.T) {
	t.Parallel()
	moved := Redirect{From: "/sub/tags/old-caf%C3%A9/index.xml", To: "/sub/tags/other/index.xml"}
	gone := Warning{Code: WarnAddressGone, Message: "Nothing will be at /sub/tags/old-caf%C3%A9/index.xml, which is a feed."}
	for name, tt := range map[string]struct {
		edit func(old, other int64) Edit
		opts ProposeOptions
		want Redirect
		warn bool
	}{
		"merge":          {edit: func(old, other int64) Edit { return MergeTerms{Terms: []int64{old}, Into: other} }, want: moved},
		"remove":         {edit: func(old, _ int64) Edit { return RemoveTerm{Term: old} }, warn: true},
		"remove, for it": {edit: func(old, other int64) Edit { return RemoveTerm{Term: old, RedirectTo: other} }, want: moved},
		"move": {edit: func(old, _ int64) Edit {
			return MoveTerms{Language: "en", From: "tags", To: "topics", Terms: []int64{old}}
		}, want: Redirect{From: moved.From, To: "/sub/topics/old-caf%C3%A9/index.xml"}},
		"split": {edit: func(old, _ int64) Edit { return SplitTerm{Term: old, Into: []string{"Brand New", "Newest"}} },
			want: Redirect{From: moved.From, To: "/sub/tags/brand-new/index.xml"}},
		"no redirects": {edit: func(old, _ int64) Edit { return RenameTerm{Term: old, Name: "X"} }, opts: ProposeOptions{NoRedirects: true}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ts := openWithHugo(t, feedSite)
			p, err := ts.Propose(t.Context(), tt.edit(ts.term("en", "tags", "old-café"), ts.term("en", "tags", "other")), tt.opts)
			if err != nil {
				t.Fatal(err)
			}
			if slices.Contains(p.Warnings, gone) != tt.warn {
				t.Errorf("warnings are %v", p.Warnings)
			}
			if tt.want != (Redirect{}) && !slices.Contains(p.Redirects, tt.want) || tt.want == (Redirect{}) && slices.ContainsFunc(p.edits, func(e sitefiles.Edit) bool { return strings.Contains(string(e.Path), movedName) }) {
				t.Errorf("redirects are %v", p.Redirects)
			}
			ts.make(p)
			public := ts.build()
			if tt.want != (Redirect{}) {
				wantFeed(t, public, "tags/old-café/index.xml", strings.TrimPrefix(strings.ReplaceAll(tt.want.To, "%C3%A9", "é"), "/sub/"))
			}
		})
	}
}

func TestFeedGoesThereAndBack(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, feedSite)
	ts.edit(RenameTerm{Term: ts.term("en", "tags", "other"), Name: "Newest"})
	ts.edit(RenameTerm{Term: ts.term("en", "tags", "newest"), Name: "Other"})
	public := ts.build()
	wantFeed(t, public, "tags/newest/index.xml", "tags/other/index.xml")
	if list := ts.tree()["data/"+movedList]; strings.Contains(list, "from: /tags/other") || strings.Contains(list, "from: /all/other") {
		t.Errorf("the list has an address that is in use: %s", list)
	}
}

// TestFeedOfARemovedTerm: older addresses of it go away too, and the user is
// told.
func TestFeedOfARemovedTerm(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, feedSite)
	ts.edit(RenameTerm{Term: ts.term("en", "tags", "other"), Name: "Newest"})
	p := ts.propose(RemoveTerm{Term: ts.term("en", "tags", "newest")}, ProposeOptions{})
	for _, want := range []string{"Nothing will be at /sub/tags/other/index.xml, as /sub/tags/newest/index.xml goes away.",
		"Nothing will be at /sub/all/other/, as /sub/all/newest/ goes away."} {
		if !slices.Contains(p.Warnings, Warning{Code: WarnAddressGone, Message: want}) {
			t.Errorf("warnings are %v", p.Warnings)
		}
	}
	if list := ts.tree()["data/"+movedList]; list != "" {
		t.Errorf("the list is %s", list)
	}
}

// TestFeedLayouts checks that the old feed is made with the layout that Hugo
// takes for the new one.
func TestFeedLayouts(t *testing.T) {
	t.Parallel()
	// In the order in which Hugo prefers them.
	names := []string{"tags/term.xml", "tags/term.rss.xml", "tags/list.rss.xml", "term.rss.xml", "_default/list.rss.xml", "tags/rss.xml", "rss.xml"}
	files := maps.Clone(feedSite)
	for _, name := range names {
		files["layouts/"+name] = "<rss>" + name + " {{ .Title }}</rss>"
	}
	for i := range names {
		t.Run(names[i], func(t *testing.T) {
			t.Parallel()
			mine := maps.Clone(files)
			for _, better := range names[:i] {
				delete(mine, "layouts/"+better)
			}
			ts := openWithHugo(t, mine)
			ts.edit(RenameTerm{Term: ts.term("en", "tags", "other"), Name: "Newest"})
			public := ts.build()
			wantFeed(t, public, "tags/other/index.xml", "tags/newest/index.xml")
			if !strings.Contains(public["tags/newest/index.xml"], names[i]) {
				t.Errorf("the feed is %q", public["tags/newest/index.xml"])
			}
		})
	}
}

// TestMovedFilesOfTheSite: nothing is written over the site's own files.
func TestMovedFilesOfTheSite(t *testing.T) {
	t.Parallel()
	files := maps.Clone(feedSite)
	files["layouts/javert-moved.rss.xml"] = "mine"
	ts := openWithHugo(t, files)
	p := ts.propose(RenameTerm{Term: ts.term("en", "tags", "other"), Name: "Newest"}, ProposeOptions{})
	if slices.ContainsFunc(p.edits, func(e sitefiles.Edit) bool { return strings.Contains(string(e.Path), "moved") }) || !slices.Contains(p.codes(), WarnAddressGone) {
		t.Errorf("edits are %v, and warnings %v", p.edits, p.Warnings)
	}
}

func TestMovedListThatIsBroken(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, feedSite)
	ts.edit(RenameTerm{Term: ts.term("en", "tags", "other"), Name: "Newest"})
	err := os.WriteFile(filepath.Join(ts.dir, "data", movedList), []byte("# Javert wrote this file\nfrom: x\n"), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ts.Propose(t.Context(), RenameTerm{Term: ts.term("en", "tags", "newest"), Name: "More"}, ProposeOptions{})
	if err == nil {
		t.Error("no error")
	}
}
