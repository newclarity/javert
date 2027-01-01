package sitequery

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitefiles/localdir"
	"github.com/newclarity/javert/siteurls"
)

var files = map[string]string{
	"hugo.yaml": "baseURL: https://two.test/\ntitle: Two\ntaxonomies: {flavour: flavours, mood: moods}\n" +
		"languages: {en: {weight: 1}, fr: {weight: 2}}\n",
	"content/ice/_index.md":           "---\ntitle: Ice\n---\n",
	"content/ice/cream.md":            "---\ntitle: 100% Cream\ndate: 2024-01-01T10:00:00+05:00\nflavours: [Zest, Dark Chocolate, mint]\nrating: 5\nbig: 9007199254740993\nopen: true\nnothing:\nlist: [a, {b: 1.50}]\n---\nText.\n",
	"content/ice/cream.fr.md":         "---\ntitle: Crème\nflavours: [mint]\n---\n",
	"content/ice/sorbet.md":           "---\ntitle: under_score Sorbet\ndate: 2024-01-01T09:00:00Z\nflavours: [mint]\narchived: true\n---\n",
	"content/ice/quote.md":            "---\ntitle: \"It's a \\\\ \\\"quote\\\"\"\ntype: recipe\ndraft: true\n---\n",
	"content/plain.md":                "Nothing.\n",
	"content/flavours/mint/_index.md": "---\ntitle: Fresh Mint\n---\n",
	"content/broken.md":               "---\ntitle: [\n---\n",
}

// open loads the site above.
func open(t *testing.T) (q Querier) {
	t.Helper()
	return openSite(t).DB()
}

func openSite(t *testing.T) *engine.Site {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	store, err := localdir.Open(dt.DirPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	site, err := engine.Open(t.Context(), engine.Options{Store: store, Database: dt.Filepath(filepath.Join(t.TempDir(), "site.db")), URLs: answer{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		err := errors.Join(site.Close(), store.Close())
		if err != nil {
			t.Error(err)
		}
	})
	return site
}

// answer is what Hugo would say, in part.
type answer struct{}

func (answer) Pages(context.Context) ([]siteurls.Page, error) {
	return []siteurls.Page{
		{Language: "en", Kind: "page", URL: "/ice/cream/", MadeFrom: siteurls.FromFile, File: "content/ice/cream.md"},
		{Language: "en", Kind: "page", URL: "/made/", MadeFrom: siteurls.Generated},
		{Language: "en", Kind: "home", URL: "/", MadeFrom: siteurls.Automatic},
		{Language: "en", Kind: "term", URL: "/flavours/zest/", MadeFrom: siteurls.Automatic, Taxonomy: "flavours", Term: "Zest"},
		{Language: "en", Kind: "page", URL: "/flavours/zest/", MadeFrom: siteurls.FromFile, File: "content/ice/quote.md", Unbuilt: siteurls.Draft},
		{Language: "en", Kind: "page", MadeFrom: siteurls.FromFile, File: "content/plain.md", Unbuilt: siteurls.NeverRendered},
	}, nil
}

func (answer) Stamp(context.Context) (siteurls.Stamp, error) { return nil, nil }

func (a answer) PagesAfter(ctx context.Context, _ []sitefiles.Edit) ([]siteurls.Page, error) {
	return a.Pages(ctx)
}

func TestHugoPages(t *testing.T) {
	site := openSite(t)
	q := site.DB()
	_, err := HugoPagesAt(t.Context(), q, "/")
	if !errors.Is(err, ErrURLsUnknown) || !strings.Contains(err.Error(), "not been asked") {
		t.Errorf("before asking Hugo: %v", err)
	}
	err = site.LoadURLs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	describe := func(pages []HugoPage, err error) (lines []string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range pages {
			line := string(p.MadeFrom) + " " + p.Kind + " " + string(p.Unbuilt)
			if p.PageID != nil {
				detail, err := PageByID(t.Context(), q, *p.PageID)
				if err != nil || p.File == nil || *p.File != detail.Path {
					t.Errorf("%+v is %s, %v", p, detail.Path, err)
				}
				line += " " + detail.Path
			}
			if p.TermID != nil {
				detail, err := TermByID(t.Context(), q, *p.TermID)
				if err != nil {
					t.Fatal(err)
				}
				line += " " + detail.Slug
			}
			lines = append(lines, line)
		}
		return lines
	}
	want(t, "a file", describe(HugoPagesAt(t.Context(), q, "/ice/cream/")), "file page  content/ice/cream.md")
	want(t, "generated", describe(HugoPagesAt(t.Context(), q, "/made/")), "generated page ")
	want(t, "automatic", describe(HugoPagesAt(t.Context(), q, "/")), "automatic home ")
	want(t, "two at one URL", describe(HugoPagesAt(t.Context(), q, "/flavours/zest/")), "file page draft content/ice/quote.md", "automatic term  zest")
	want(t, "no such URL", describe(HugoPagesAt(t.Context(), q, "/nothing/")))
	pages, err := HugoPagesAt(t.Context(), q, "/ice/cream/")
	if err != nil {
		t.Fatal(err)
	}
	of, err := HugoPagesOf(t.Context(), q, *pages[0].PageID)
	if err != nil || len(of) != 1 || of[0].URL == nil || *of[0].URL != "/ice/cream/" {
		t.Errorf("by id: %+v, %v", of, err)
	}
}

func pagesOf(t *testing.T, q Querier, f PageFilter, sort string) (paths []string) {
	t.Helper()
	list, err := Pages(t.Context(), q, f, Window{Sort: sort, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list.Items {
		paths = append(paths, strings.TrimSuffix(strings.TrimPrefix(p.Path, "content/"), ".md"))
	}
	if list.Total != len(paths) {
		t.Errorf("total is %d for %q", list.Total, paths)
	}
	return paths
}

func want(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: got %q, want %q", what, got, want)
	}
}

func TestPageFilters(t *testing.T) {
	q := open(t)
	terms, err := Terms(t.Context(), q, TermFilter{Language: "en", Name: "fresh"}, Window{Sort: "name", Limit: 1})
	if err != nil || len(terms.Items) != 1 {
		t.Fatalf("%+v, %v", terms, err)
	}
	mint := terms.Items[0].ID
	for _, test := range []struct {
		what  string
		given PageFilter
		want  []string
	}{
		{"kind", PageFilter{Kind: "section"}, []string{"ice/_index"}},
		{"section", PageFilter{Section: "ice", Kind: "page"}, []string{"ice/cream.fr", "ice/cream", "ice/quote", "ice/sorbet"}},
		{"language", PageFilter{Language: "fr"}, []string{"ice/cream.fr"}},
		{"type in the front matter", PageFilter{Type: "recipe"}, []string{"ice/quote"}},
		{"type of a section", PageFilter{Type: "ice", Kind: "page"}, []string{"ice/cream.fr", "ice/cream", "ice/sorbet"}},
		{"type of a page in no section", PageFilter{Type: "page"}, []string{"plain"}},
		{"term", PageFilter{Term: &mint}, []string{"ice/cream", "ice/sorbet"}},
		{"archived", PageFilter{Archived: new(true)}, []string{"ice/sorbet"}},
		{"not archived, with a term", PageFilter{Archived: new(false), Term: &mint}, []string{"ice/cream"}},
		{"draft", PageFilter{Draft: new(true)}, []string{"ice/quote"}},
		{"words in any order", PageFilter{Title: "sorbet UNDER"}, []string{"ice/sorbet"}},
		{"percent sign", PageFilter{Title: "%"}, []string{"ice/cream"}},
		{"underscore", PageFilter{Title: "_"}, []string{"ice/sorbet"}},
		{"backslash", PageFilter{Title: `\`}, []string{"ice/quote"}},
		{"quotes", PageFilter{Title: `It's "quote"`}, []string{"ice/quote"}},
		{"SQL as a title", PageFilter{Title: "' OR 1=1 --"}, nil},
		{"SQL as a section", PageFilter{Section: "ice' OR '1'='1"}, nil},
		{"SQL as a type", PageFilter{Type: "'; DROP TABLE pages; --"}, nil},
		{"SQL as a language", PageFilter{Language: "en' --"}, nil},
	} {
		want(t, test.what, pagesOf(t, q, test.given, "path"), test.want...)
	}
}

func TestPageOrder(t *testing.T) {
	q := open(t)
	f := PageFilter{Kind: "page"}
	// 10:00+05:00 is before 09:00Z. Pages without a date come last both ways.
	want(t, "date", pagesOf(t, q, f, "date")[:2], "ice/cream", "ice/sorbet")
	want(t, "-date", pagesOf(t, q, f, "-date")[:2], "ice/sorbet", "ice/cream")
	want(t, "title", pagesOf(t, q, f, "title"), "ice/cream", "ice/cream.fr", "ice/quote", "ice/sorbet", "plain")
	for _, bad := range []string{"", "body", "--date", "path; DROP TABLE pages", "p.path", "PATH"} {
		_, err := Pages(t.Context(), q, f, Window{Sort: bad, Limit: 1})
		if !errors.Is(err, ErrInvalidSort) {
			t.Errorf("sort %q: %v", bad, err)
		}
	}
	list, err := Pages(t.Context(), q, f, Window{Sort: "path", Limit: 2, Offset: 3})
	if err != nil || list.Total != 5 || len(list.Items) != 2 || list.Items[1].Path != "content/plain.md" {
		t.Errorf("part of the list: %+v, %v", list, err)
	}
	list, err = Pages(t.Context(), q, f, Window{Sort: "path", Limit: 2, Offset: 50})
	if err != nil || list.Total != 5 || list.Items == nil || len(list.Items) != 0 {
		t.Errorf("past the end: %+v, %v", list, err)
	}
}

func TestPageDetail(t *testing.T) {
	q := open(t)
	list, err := Pages(t.Context(), q, PageFilter{Title: "100%"}, Window{Sort: "path", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	page, err := PageByID(t.Context(), q, list.Items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(page.Fields)
	const fields = `"rating":5,"big":9007199254740993,"open":true,"nothing":null,"list":["a",{"b":1.5`
	if err != nil || !strings.Contains(string(data), fields) {
		t.Errorf("fields are %s, %v", data, err)
	}
	var names []string
	for _, term := range page.Terms["flavours"] {
		names = append(names, term.Label+"="+term.Name)
	}
	want(t, "terms", names, "Zest=Zest", "Dark Chocolate=Dark Chocolate", "mint=Fresh Mint")
	if page.Terms["moods"] == nil || len(page.Terms) != 2 {
		t.Errorf("a taxonomy without terms is missing: %+v", page.Terms)
	}
	if page.Body != "Text.\n" || page.Format != "yaml" || page.Version == "" {
		t.Errorf("got %+v", page)
	}
	_, err = PageByID(t.Context(), q, 1<<40)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("no such page: %v", err)
	}
}

func TestTermsAndCounts(t *testing.T) {
	q := open(t)
	list, err := Terms(t.Context(), q, TermFilter{Taxonomy: "flavours", Language: "en"}, Window{Sort: "-current_pages", Limit: 10})
	if err != nil || list.Total != 3 {
		t.Fatalf("%+v, %v", list, err)
	}
	for _, term := range list.Items {
		archived := 0
		if term.Slug == "mint" {
			archived = 1
		}
		// Nobody asked Hugo here, so the URL is unknown.
		if term.CurrentPages != 1 || term.ArchivedPages != archived || term.URL != nil {
			t.Errorf("%+v", term)
		}
	}
	detail, err := TermByID(t.Context(), q, list.Items[0].ID)
	if err != nil || detail.Term != list.Items[0] {
		t.Errorf("%+v, %v", detail, err)
	}
	_, err = TermByID(t.Context(), q, -1)
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("no such term: %v", err)
	}
	list, err = Terms(t.Context(), q, TermFilter{Name: "%"}, Window{Sort: "name", Limit: 10})
	if err != nil || list.Total != 0 {
		t.Errorf("percent sign: %+v, %v", list, err)
	}
	types, err := Types(t.Context(), q)
	if err != nil || !slices.Equal(types, []TypeCount{{"ice", 2, 1}, {"page", 1, 0}, {"recipe", 1, 0}}) {
		t.Errorf("types %+v, %v", types, err)
	}
	sections, err := Sections(t.Context(), q)
	if err != nil || len(sections) == 0 || !slices.IsSortedFunc(sections, func(a, b SectionCount) int { return strings.Compare(a.Section, b.Section) }) {
		t.Errorf("sections %+v, %v", sections, err)
	}
	for _, s := range sections {
		yes, no := true, false
		for archived, want := range map[*bool]int{&yes: s.ArchivedPages, &no: s.CurrentPages} {
			f := PageFilter{Section: s.Section, Kind: "page", Archived: archived}
			list, err := Pages(t.Context(), q, f, Window{Sort: "title", Limit: 100})
			if s.Section != "" && (err != nil || list.Total != want) {
				t.Errorf("section %+v has %d pages, %v", s, list.Total, err)
			}
		}
	}
	site, err := Site(t.Context(), q)
	if err != nil || site.Title != "Two" || len(site.Languages) != 2 || !site.Languages[0].Default || len(site.Problems) != 1 ||
		len(site.Taxonomies) != 4 || site.Revision == "" || site.URLsError == "" || site.Warnings == nil {
		t.Errorf("site %+v, %v", site, err)
	}
}

func TestFailedQueryIsAnError(t *testing.T) {
	q := open(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := Site(ctx, q)
	if !errors.Is(err, ErrQuerying) {
		t.Errorf("got %v", err)
	}
}
