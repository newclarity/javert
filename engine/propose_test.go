package engine

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls"
)

// term returns the id of a term.
func (ts *testSite) term(language, taxonomy, slug string) (id int64) {
	ts.t.Helper()
	err := ts.DB().QueryRowContext(ts.t.Context(), `SELECT id FROM terms WHERE language = ? AND taxonomy = ? AND slug = ?`, language, taxonomy, slug).Scan(&id)
	if err != nil {
		ts.t.Fatalf("%s/%s in %s: %v", taxonomy, slug, language, err)
	}
	return id
}

// page returns the id of a page.
func (ts *testSite) page(file string) (id int64) {
	ts.t.Helper()
	err := ts.DB().QueryRowContext(ts.t.Context(), `SELECT id FROM pages WHERE path = ?`, file).Scan(&id)
	if err != nil {
		ts.t.Fatalf("%s: %v", file, err)
	}
	return id
}

// edit returns the edit that a term case describes.
func (c termCase) edit(ts *testSite) (e Edit) {
	var ids []int64
	for _, slug := range c.terms {
		ids = append(ids, ts.term(c.language, c.taxonomy, slug))
	}
	switch c.kind {
	case "rename_term":
		e = RenameTerm{Term: ids[0], Name: c.into[0]}
	case "merge_terms":
		e = MergeTerms{Terms: ids, Into: ts.term(c.language, c.taxonomy, c.into[0])}
	case "split_term":
		e = SplitTerm{Term: ids[0], Into: c.into}
	case "remove_term":
		e = RemoveTerm{Term: ids[0], RedirectTo: ts.term(c.language, c.taxonomy, c.into[0])}
	case "move_terms":
		e = MoveTerms{Language: c.language, From: c.taxonomy, To: c.into[0], Terms: ids}
	}
	return e
}

// make writes a proposal's files, without the engine's help.
func (ts *testSite) make(p *Proposal) {
	ts.t.Helper()
	for _, e := range p.edits {
		if e.After.Exists {
			ts.write(string(e.Path), string(e.After.Data))
			continue
		}
		err := os.Remove(filepath.Join(ts.dir, string(e.Path)))
		if err != nil {
			ts.t.Fatal(err)
		}
	}
}

// wantAlike checks that the site has just these files, with the same front
// matter and text. How a list is laid out does not matter.
func (ts *testSite) wantAlike(want map[string]string) {
	ts.t.Helper()
	meaning := func(name, text string) string {
		doc, err := frontmatter.Parse([]byte(text))
		if err != nil {
			ts.t.Fatalf("%s: %v", name, err)
		}
		var out strings.Builder
		for _, key := range doc.Keys() {
			out.WriteString(key + ": " + string(doc.Get(key).Canonical()) + "\n")
		}
		return out.String() + doc.Body()
	}
	got := ts.tree()
	for _, name := range slices.Sorted(maps.Keys(want)) {
		text, exists := got[name]
		if !exists {
			ts.t.Errorf("%s is missing", name)
			continue
		}
		if text != want[name] && (!isContent(sitefiles.Path(name)) || meaning(name, text) != meaning(name, want[name])) {
			ts.t.Errorf("%s:\ngot:\n%s\nwant:\n%s", name, text, want[name])
		}
	}
	for name := range got {
		_, wanted := want[name]
		if !wanted {
			ts.t.Errorf("%s should not be there", name)
		}
	}
}

func (p *Proposal) codes() (codes []string) {
	for _, w := range p.Warnings {
		codes = append(codes, w.Code)
	}
	return codes
}

func TestTermCases(t *testing.T) {
	for _, tt := range termCases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ts := openWithHugo(t, termSite)
			p, err := ts.Propose(t.Context(), tt.edit(ts), ProposeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			ts.wantOnly(termSite, nil)
			if p.Kind != tt.kind || p.Summary == "" {
				t.Errorf("kind %q, summary %q", p.Kind, p.Summary)
			}
			var listed []string
			for _, f := range p.Files {
				listed = append(listed, string(f.Path))
			}
			if want := slices.Sorted(maps.Keys(tt.files)); !slices.Equal(listed, want) {
				t.Errorf("files are %q, want %q", listed, want)
			}
			ts.make(p)
			want := maps.Clone(termSite)
			maps.Copy(want, tt.files)
			maps.DeleteFunc(want, func(_, text string) bool { return text == gone })
			ts.wantAlike(want)
			t.Logf("%s; %v; %+v", p.Summary, p.Redirects, p.Warnings)
		})
	}
}

// with returns the term site with some files changed or added.
func with(files map[string]string) map[string]string {
	all := maps.Clone(termSite)
	maps.Copy(all, files)
	maps.DeleteFunc(all, func(_, text string) bool { return text == gone })
	return all
}

// propose works out an edit that must succeed, and makes it.
func (ts *testSite) propose(e Edit, opts ProposeOptions) (p *Proposal) {
	ts.t.Helper()
	p, err := ts.Propose(ts.t.Context(), e, opts)
	if err != nil {
		ts.t.Fatal(err)
	}
	ts.make(p)
	return p
}

func (ts *testSite) wantCodes(p *Proposal, want ...string) {
	ts.t.Helper()
	if got := p.codes(); !slices.Equal(got, want) {
		ts.t.Errorf("warnings are %+v, want %q", p.Warnings, want)
	}
}

func TestLinksFollowTheAddress(t *testing.T) {
	t.Parallel()
	const text = "[a](/sub/tags/ajax/#x) `[b](/sub/tags/ajax/)` [c](https://terms.test/sub/tags/ajax) [d](/sub/de/tags/ajax/)\n"
	const now = "[a](/sub/tags/xhr/#x) `[b](/sub/tags/ajax/)` [c](https://terms.test/sub/tags/xhr) [d](/sub/de/tags/ajax/)\n"
	files := with(map[string]string{
		"content/links.de.md":         "---\ntitle: L\n---\n" + text,
		"content/unsure.md":           "---\ntitle: U\n---\n{{< ref \"/tags/ajax\" >}}\n",
		"layouts/shortcodes/ref.html": "x",
		"content/tags/ajax/_index.md": termSite["content/tags/ajax/_index.md"] + "[itself](/sub/tags/ajax/)\n",
	})
	for _, opts := range []ProposeOptions{{}, {NoRedirects: true}} {
		ts := openWithHugo(t, files)
		p := ts.propose(RenameTerm{Term: ts.term("en", "tags", "ajax"), Name: "XHR"}, opts)
		if got := ts.read("content/links.de.md"); got != "---\ntitle: L\n---\n"+now {
			t.Errorf("%+v: the page is\n%s", opts, got)
		}
		if got := ts.read("content/tags/xhr/_index.md"); !strings.HasSuffix(got, "[itself](/sub/tags/xhr/)\n") {
			t.Errorf("%+v: the term's page is\n%s", opts, got)
		}
		i := slices.IndexFunc(p.Files, func(f ProposedFile) bool { return f.Path == "content/links.de.md" })
		if i < 0 || !p.Files[i].TextChanged || len(p.Files[i].Keys) > 0 || p.Files[i].Page != ts.page("content/links.de.md") {
			t.Errorf("the page is described as %+v", p.Files)
		}
		want := []string{WarnLinksLeft}
		if opts.NoRedirects {
			want = []string{WarnAddressGone, WarnLinksLeft}
		}
		ts.wantCodes(p, want...)
		if p.Warnings[len(p.Warnings)-1].Path != "content/unsure.md" || (len(p.Redirects) == 0) != opts.NoRedirects {
			t.Errorf("%+v: %+v", opts, p)
		}
	}

	// After a removal they stay.
	ts := openWithHugo(t, files)
	p := ts.propose(RemoveTerm{Term: ts.term("en", "tags", "ajax")}, ProposeOptions{})
	if ts.read("content/links.de.md") != files["content/links.de.md"] || !slices.Contains(p.codes(), WarnLinksLeft) {
		t.Errorf("%+v", p.Warnings)
	}
}

func TestRemovalLeadsToTheTaxonomy(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	p := ts.propose(RemoveTerm{Term: ts.term("de", "tags", "ajax")}, ProposeOptions{})
	ts.wantAlike(with(map[string]string{
		"content/a.de.md":                "---\ntitle: A\ntags: ['C#']\n---\n",
		"content/tags/ajax/_index.de.md": gone,
		"content/tags/_index.de.md":      "---\ntitle: tags\naliases: [/tags/ajax/]\n---\n",
	}))
	if !slices.Equal(p.Redirects, []Redirect{{"/sub/de/tags/ajax/", "/sub/de/tags/"}}) {
		t.Errorf("redirects are %+v", p.Redirects)
	}
	pages := publish(t, ts.tree())
	if m := redirectPage.FindStringSubmatch(pages["/de/tags/ajax/"]); m == nil || m[1] != "/de/tags/" {
		t.Errorf("the address has %s", pages["/de/tags/ajax/"])
	}
	// A second one goes in the same page, along with older aliases.
	ts.reload()
	ts.propose(RemoveTerm{Term: ts.term("en", "tags", "ajax")}, ProposeOptions{})
	ts.reload()
	ts.propose(RemoveTerm{Term: ts.term("en", "tags", "what?")}, ProposeOptions{})
	if got := ts.read("content/tags/_index.md"); !strings.Contains(strings.Join(strings.Fields(got), " "), "aliases: - /tags/old-ajax/ - /tags/ajax/ - /tags/what/ ---") {
		t.Errorf("the taxonomy's page is\n%s", got)
	}
}

func (ts *testSite) reload() {
	ts.t.Helper()
	err := ts.Load(ts.t.Context(), Refuse)
	if err != nil {
		ts.t.Fatal(err)
	}
}

// TestNamesHugoIgnores: a folder that starts with a dot is not read, so .NET
// can have no page, and no alias.
func TestNamesHugoIgnores(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	rename := RenameTerm{Term: ts.term("en", "tags", "what?"), Name: ".NET"}
	_, err := ts.Propose(t.Context(), rename, ProposeOptions{})
	if !errors.Is(err, ErrNoRedirect) {
		t.Errorf("error = %v", err)
	}
	p := ts.propose(rename, ProposeOptions{NoRedirects: true})
	ts.wantCodes(p, WarnAddressGone, WarnNoTermPage)
	ts.wantAlike(with(map[string]string{"content/a.md": "---\ntitle: A\ntags: [C, 'C#', .NET, ajax, Café]\n---\nText.\n"}))

	// No address goes away here, so nothing needs a redirect.
	ts = openWithHugo(t, termSite)
	p = ts.propose(EditPages{Pages: []int64{ts.page("content/c.md")}, AddTerms: map[string][]string{"tags": {".NET", "New One"}}}, ProposeOptions{})
	ts.wantCodes(p, WarnNoTermPage)
	ts.wantAlike(with(map[string]string{
		"content/c.md":                   "---\ntitle: C\ncategories: [News, Old Stuff]\ntopics: [News]\ntags: [.NET, New One]\n---\n",
		"content/tags/new-one/_index.md": "---\ntitle: New One\n---\n",
	}))
}

func TestSharedAddressIsNotRedirected(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, with(map[string]string{"content/links.md": "[c](/sub/tags/c/)\n"}))
	p := ts.propose(RenameTerm{Term: ts.term("en", "tags", "c#"), Name: "C Sharp"}, ProposeOptions{})
	ts.wantCodes(p, WarnSharedAddress)
	if len(p.Redirects) > 0 || ts.read("content/links.md") != "[c](/sub/tags/c/)\n" {
		t.Errorf("%+v", p)
	}
	// Any page counts, not only a term.
	ts = openWithHugo(t, with(map[string]string{"content/other.md": "---\ntitle: O\nurl: /tags/ajax/\n---\n"}))
	p = ts.propose(RenameTerm{Term: ts.term("en", "tags", "ajax"), Name: "XHR"}, ProposeOptions{})
	ts.wantCodes(p, WarnSharedAddress)
	if strings.Contains(ts.read("content/tags/xhr/_index.md"), "/tags/ajax/") {
		t.Error("an alias would overwrite a page")
	}
	// A new term at the address of another one.
	ts = openWithHugo(t, termSite)
	p = ts.propose(RenameTerm{Term: ts.term("en", "tags", "ajax"), Name: "C++#"}, ProposeOptions{})
	if len(p.codes()) > 0 {
		t.Errorf("%+v", p.Warnings)
	}
	ts = openWithHugo(t, termSite)
	p = ts.propose(RenameTerm{Term: ts.term("en", "tags", "ajax"), Name: "C?"}, ProposeOptions{})
	ts.wantCodes(p, WarnSharedAddress)
}

// TestRenameThereAndBack must leave no alias at the address of the term.
func TestRenameThereAndBack(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	ts.propose(RenameTerm{Term: ts.term("en", "tags", "plain-tag"), Name: "Other"}, ProposeOptions{})
	ts.reload()
	ts.propose(RenameTerm{Term: ts.term("en", "tags", "other"), Name: "Plain Tag"}, ProposeOptions{})
	ts.wantAlike(with(map[string]string{"content/tags/plain-tag/_index.md": "---\ntitle: Plain Tag\naliases: [/tags/other/]\n---\n"}))
}

func TestFilesInATermsFolder(t *testing.T) {
	t.Parallel()
	files := with(map[string]string{
		"content/tags/ajax/cover.png":        "\x89PNG\x00",
		"content/tags/ajax/deep/_index.md":   "---\ntitle: Deep\n---\n",
		"content/tags/ajax/deep/own.txt":     "x",
		"content/tags/plain-tag/a/photo.jpg": "\xff\xd8",
	})
	ts := openWithHugo(t, files)
	ts.propose(RenameTerm{Term: ts.term("en", "tags", "ajax"), Name: "XHR"}, ProposeOptions{})
	got := ts.tree()
	// German still needs the picture, and ajax/deep is a term of its own.
	for name, want := range map[string]string{"content/tags/xhr/cover.png": "\x89PNG\x00", "content/tags/ajax/cover.png": "\x89PNG\x00",
		"content/tags/ajax/deep/_index.md": files["content/tags/ajax/deep/_index.md"], "content/tags/ajax/deep/own.txt": "x",
		"content/tags/xhr/deep/own.txt": "", "content/tags/ajax/_index.md": ""} {
		if got[name] != want {
			t.Errorf("%s holds %q, want %q", name, got[name], want)
		}
	}
	ts = openWithHugo(t, files)
	ts.propose(RenameTerm{Term: ts.term("en", "tags", "plain-tag"), Name: "Other"}, ProposeOptions{})
	got = ts.tree()
	if got["content/tags/other/a/photo.jpg"] != "\xff\xd8" || got["content/tags/plain-tag/a/photo.jpg"] != "" {
		t.Error("the picture did not go along")
	}
	ts = openWithHugo(t, files)
	p := ts.propose(MergeTerms{Terms: []int64{ts.term("en", "tags", "plain-tag")}, Into: ts.term("en", "tags", "ajax")}, ProposeOptions{})
	ts.wantCodes(p, WarnFilesLeft)
}

func TestMergeSaysWhatIsLost(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	p := ts.propose(MergeTerms{Terms: []int64{ts.term("en", "tags", "ajax")}, Into: ts.term("en", "tags", "plain-tag")}, ProposeOptions{})
	ts.wantCodes(p, WarnTextDropped)
}

func TestSplitByPage(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	ts.propose(SplitTerm{Term: ts.term("en", "tags", "ajax"), Into: []string{"Ajax", "Fetch"},
		Pages: map[int64][]string{ts.page("content/b.md"): {"fetch"}}}, ProposeOptions{})
	// One of the new terms is the old one, so its page stays.
	ts.wantAlike(with(map[string]string{
		"content/a.md":                 "---\ntitle: A\ntags: [C, 'C#', 'What?', ajax, fetch, Café]\n---\nText.\n",
		"content/b.md":                 "---\ntitle: B\ntags: ['C#', fetch, plain-tag]\n---\n",
		"content/tags/fetch/_index.md": "---\ntitle: Fetch\n---\n",
	}))
}

func TestMoveAWholeTaxonomy(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	ts.propose(MoveTerms{Language: "en", From: "categories", To: "topics"}, ProposeOptions{})
	for _, tt := range termCases {
		if tt.kind == "move_terms" {
			ts.wantAlike(with(tt.files))
		}
	}
}

func TestEditPages(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	yesPlease := true
	p := ts.propose(EditPages{
		Pages:       []int64{ts.page("content/a.md"), ts.page("content/a.de.md"), ts.page("content/a.md")},
		Set:         map[string]frontmatter.Value{"weight": "3", "slug": `"x"`},
		Unset:       []string{"title"},
		Archived:    &yesPlease,
		AddTerms:    map[string][]string{"tags": {"Plain Tag"}},
		RemoveTerms: []int64{ts.term("en", "tags", "c")},
	}, ProposeOptions{})
	ts.wantCodes(p)
	if want := []Redirect{{From: "/sub/a/", To: "/sub/x/"}, {From: "/sub/de/a/", To: "/sub/de/x/"}}; !slices.Equal(p.Redirects, want) {
		t.Errorf("redirects are %v, want %v", p.Redirects, want)
	}
	for name, want := range map[string]string{
		"content/a.md":    `tags:["C#","What?","ajax","Café","plain-tag"]; slug:"x"; weight:3; archived:true; aliases:["/a/"]`,
		"content/a.de.md": `tags:["C#","ajax","Plain Tag"]; slug:"x"; weight:3; archived:true; aliases:["/a/"]`,
	} {
		doc, err := frontmatter.Parse([]byte(ts.read(name)))
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, key := range doc.Keys() {
			got[key] = string(doc.Get(key))
		}
		for _, part := range strings.Split(want, "; ") {
			key, value, _ := strings.Cut(part, ":")
			if len(got) != 5 || got[key] != value {
				t.Errorf("%s has %v, want %s", name, got, want)
			}
		}
	}
	if ts.read("content/tags/plain-tag/_index.de.md") != "---\ntitle: Plain Tag\n---\n" {
		t.Error("the new German term has no page")
	}
}

func TestProposeRefuses(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	ajax, plain, german := ts.term("en", "tags", "ajax"), ts.term("en", "tags", "plain-tag"), ts.term("de", "tags", "ajax")
	page := ts.page("content/a.md")
	for _, tt := range []struct {
		name string
		edit Edit
		want error
	}{
		{"no such term", RenameTerm{Term: 999, Name: "X"}, ErrNoTerm},
		{"no name", RenameTerm{Term: ajax, Name: " "}, ErrInvalidName},
		{"a name that leads out", RenameTerm{Term: ajax, Name: "../../x"}, ErrInvalidName},
		{"a name with an empty part", RenameTerm{Term: ajax, Name: "a//b"}, ErrInvalidName},
		{"a line break", RenameTerm{Term: ajax, Name: "a\nb"}, ErrInvalidName},
		{"the same name", RenameTerm{Term: plain, Name: "Plain Tag"}, ErrNothingToChange},
		{"two languages", MergeTerms{Terms: []int64{german}, Into: ajax}, ErrMixedTerms},
		{"two taxonomies", MergeTerms{Terms: []int64{ts.term("en", "topics", "news")}, Into: ajax}, ErrMixedTerms},
		{"into itself", MergeTerms{Terms: []int64{ajax}, Into: ajax}, ErrNoTerm},
		{"split into one", SplitTerm{Term: ajax, Into: []string{"A b", "a B"}}, ErrInvalidName},
		{"redirect to another", SplitTerm{Term: ajax, Into: []string{"A", "B"}, RedirectTo: "C"}, ErrInvalidName},
		{"a page without the term", SplitTerm{Term: ajax, Into: []string{"A", "B"}, Pages: map[int64][]string{ts.page("content/c.md"): {"A"}}}, ErrNoPage},
		{"redirect to another language", RemoveTerm{Term: ajax, RedirectTo: german}, ErrMixedTerms},
		{"redirect to itself", RemoveTerm{Term: ajax, RedirectTo: ajax}, ErrNoTerm},
		{"no such taxonomy", MoveTerms{Language: "en", From: "tags", To: "moods"}, ErrNoTaxonomy},
		{"the same taxonomy", MoveTerms{Language: "en", From: "tags", To: "Tags"}, ErrInvalidEdit},
		{"terms of another taxonomy", MoveTerms{Language: "en", From: "categories", To: "topics", Terms: []int64{ajax}}, ErrMixedTerms},
		{"no such page", EditPages{Pages: []int64{999}}, ErrNoPage},
		{"terms as a key", EditPages{Pages: []int64{page}, Set: map[string]frontmatter.Value{"Tags": `["x"]`}}, ErrInvalidEdit},
		{"nothing", EditPages{Pages: []int64{page}, Set: map[string]frontmatter.Value{"title": `"A"`}}, ErrNothingToChange},
	} {
		p, err := ts.Propose(t.Context(), tt.edit, ProposeOptions{NoRedirects: true})
		if !errors.Is(err, tt.want) || p != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
	ts.wantOnly(termSite, nil)
	ts.exec(setField, "content/a.md", "weight", "1")
	_, err := ts.Propose(t.Context(), RenameTerm{Term: ajax, Name: "XHR"}, ProposeOptions{})
	if !errors.Is(err, ErrUnsavedEdits) {
		t.Errorf("unsaved edits: %v", err)
	}
}

func TestProposeLooksAtTheFilesFirst(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, termSite)
	ajax := ts.term("en", "tags", "ajax")
	ts.write("content/new.md", "---\ntags: [AJAX]\n---\n")
	ts.propose(RenameTerm{Term: ajax, Name: "XHR"}, ProposeOptions{})
	if got := ts.read("content/new.md"); got != "---\ntags: [XHR]\n---\n" {
		t.Errorf("the new page is\n%s", got)
	}
}

// interrupting is Hugo, with something else happening while it works.
type interrupting struct {
	siteurls.Source
	calls int
	do    func(call int) error
}

func (s *interrupting) PagesAfter(ctx context.Context, edits []sitefiles.Edit) ([]siteurls.Page, error) {
	s.calls++
	err := s.do(s.calls)
	if err != nil {
		return nil, err
	}
	return s.Source.PagesAfter(ctx, edits)
}

func TestProposeWhenTheSiteChangesMeanwhile(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(ts *testSite){
		"a page":       func(ts *testSite) { ts.write("content/late.md", "---\ntags: [ajax]\n---\n") },
		"the config":   func(ts *testSite) { ts.write("hugo.yaml", termSite["hugo.yaml"]+"title: New\n") },
		"the settings": func(ts *testSite) { ts.write(".javert/config.yaml", "ignore: [content/c.md]\n") },
		"the database": func(ts *testSite) { ts.exec(setField, "content/c.md", "weight", "1") },
	} {
		ts := openWithHugo(t, termSite)
		ts.urls = &interrupting{Source: ts.urls, do: func(call int) error {
			if call == 2 {
				change(ts)
			}
			return nil
		}}
		_, err := ts.Propose(t.Context(), RenameTerm{Term: ts.term("en", "tags", "ajax"), Name: "XHR"}, ProposeOptions{})
		if !errors.Is(err, ErrStale) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestProposeWithoutHugo(t *testing.T) {
	t.Parallel()
	ts := newTestSite(t, termSite)
	rename := RenameTerm{Term: ts.term("en", "tags", "ajax"), Name: "XHR"}
	_, err := ts.Propose(t.Context(), rename, ProposeOptions{})
	if !errors.Is(err, ErrURLsUnknown) || !errors.Is(err, siteurls.ErrUnknown) {
		t.Errorf("error = %v", err)
	}
	p := ts.propose(rename, ProposeOptions{NoRedirects: true})
	ts.wantCodes(p, WarnAddressesUnknown)
	if ts.read("content/tags/xhr/_index.md") != "---\ntitle: XHR\naliases: [/tags/old-ajax/]\n---\nAbout it.\n" {
		t.Errorf("the page is\n%s", ts.read("content/tags/xhr/_index.md"))
	}
}

// TestNewTermsAreWrittenAsTheSiteDoes: on this site pages write slugs, and
// the names are in the terms' own pages.
func TestNewTermsAreWrittenAsTheSiteDoes(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"hugo.yaml": "baseURL: https://terms.test/\ntaxonomies: {tag: tags}\n", "layouts/all.html": "x",
		"content/a.md":                    "---\ntags: [web-apps, api, plain]\n---\n",
		"content/b.md":                    "---\ntags: [web-apps]\n---\n",
		"content/tags/web-apps/_index.md": "---\ntitle: Web Apps\n---\n",
		"content/tags/api/_index.md":      "---\ntitle: API\n---\n",
		"content/tags/plain/_index.md":    "---\ntitle: plain\n---\n",
	}
	ts := openWithHugo(t, files)
	ts.propose(EditPages{Pages: []int64{ts.page("content/b.md")}, AddTerms: map[string][]string{"tags": {"New One", "Api"}}}, ProposeOptions{})
	if got := ts.read("content/b.md"); got != "---\ntags: [web-apps, new-one, api]\n---\n" {
		t.Errorf("added:\n%s", got)
	}
	if got := ts.read("content/tags/new-one/_index.md"); got != "---\ntitle: New One\n---\n" {
		t.Errorf("its page:\n%s", got)
	}
	// The name of this one is its slug, so only the others tell.
	ts.reload()
	ts.propose(RenameTerm{Term: ts.term("en", "tags", "plain"), Name: "Not Plain"}, ProposeOptions{})
	if got := ts.read("content/a.md"); got != "---\ntags: [web-apps, api, not-plain]\n---\n" {
		t.Errorf("renamed:\n%s", got)
	}
}
