package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls"
	"github.com/newclarity/javert/siteurls/localhugo"
)

// awkward are term names that Hugo's addresses do not spell the same way, or
// that look alike. C, C# and C: are three terms at one address, and so are
// TCP/IP and TCP//IP.
const awkward = `[C, 'C#', 'C++', 'C:', .NET, Node.js, Open Source, open  source, TCP/IP, TCP//IP, Café, Cafe, ÉCOLE, 'Q&A', 'What?', 100%, "It's", a_b, a--b, Straße, 日本語, 'x\y', ' Pad ', 'dir/', "tab\there"]`

// hugosAnswer is a layout for the home page of each language. It lists that
// language's terms by another road than the engine's own question to Hugo.
const hugosAnswer = `{{ $terms := slice }}{{ range $taxonomy, $all := .Site.Taxonomies }}{{ range $all }}
{{ $pages := slice }}{{ range .Pages }}{{ $pages = $pages | append .File.Filename }}{{ end }}
{{ $terms = $terms | append (dict "taxonomy" $taxonomy "path" .Page.Path "url" .Page.RelPermalink "title" .Page.Title "own" (and .Page.File true) "pages" $pages) }}
{{ end }}{{ end }}{{ dict "language" .Site.Language.Lang "terms" $terms | jsonify | safeHTML }}`

// twoLanguages are the two ways Hugo has to arrange translations, with the
// same content. en and de share some terms, and de has a taxonomy of its own.
var twoLanguages = map[string]map[string]string{
	"by file name": twoLanguageSite("{weight: 1}", "{weight: 2, ", func(language, file string) string {
		if language == "de" {
			file = strings.TrimSuffix(file, ".md") + ".de.md"
		}
		return "content/" + file
	}),
	"by folder": twoLanguageSite("{weight: 1, contentDir: content/en}", "{weight: 2, contentDir: content/de, ", func(language, file string) string {
		return "content/" + language + "/" + file
	}),
}

func twoLanguageSite(en, de string, place func(language, file string) string) map[string]string {
	return map[string]string{
		"hugo.yaml": "baseURL: https://two.test/sub/\ncapitalizeListTitles: false\ntaxonomies: {tag: tags}\n" +
			"languages:\n  en: " + en + "\n  de: " + de + "taxonomies: {tag: tags, thema: themen}}\n",
		"layouts/home.html":                    hugosAnswer,
		"layouts/all.html":                     "{{ .Path }}",
		place("en", "a.md"):                    "---\ntitle: A\ntags: " + awkward + "\n---\n",
		place("de", "a.md"):                    "---\ntitle: A\ntags: ['C#', Shared, Nur Deutsch]\nthemen: [Shared]\n---\n",
		place("en", "b.md"):                    "---\ntitle: B\ntags: [shared, 'c#', Moved, Slugged]\nthemen: [Not a term]\n---\n",
		place("de", "b.md"):                    "---\ntitle: B\ntags: [Shared]\n---\n",
		place("en", "tags/shared/_index.md"):   "---\ntitle: Shared in English\n---\n",
		place("de", "tags/shared/_index.md"):   "---\ntitle: Geteilt\n---\n",
		place("de", "themen/shared/_index.md"): "---\ntitle: Thema\n---\n",
		place("en", "tags/moved/_index.md"):    "---\ntitle: Moved\nurl: /elsewhere/\n---\n",
		place("en", "tags/slugged/_index.md"):  "---\ntitle: Slugged\nslug: another\n---\n",
		place("en", "tags/tcp/ip/_index.md"):   "---\ntitle: The Protocols\n---\n",
	}
}

func openWithHugo(t *testing.T, files map[string]string) (ts *testSite) {
	t.Helper()
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	ts = newTestSite(t, files)
	ts.urls = localhugo.Source{Dir: dt.DirPath(ts.dir)}
	err = ts.LoadURLs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

// rows returns the lines a query gives, sorted.
func (ts *testSite) rows(query string, args ...any) (lines []string) {
	ts.t.Helper()
	err := eachRow(ts.t.Context(), ts.DB(), query, func(scan scanFunc) error {
		var line string
		err := scan(&line)
		lines = append(lines, line)
		return err
	}, args...)
	if err != nil {
		ts.t.Fatalf("%s: %v", query, err)
	}
	slices.Sort(lines)
	return lines
}

func TestTermsAreAsInHugo(t *testing.T) {
	for name, files := range twoLanguages {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ts := openWithHugo(t, files)
			got := ts.rows(`
				SELECT concat_ws(' | ', t.language, t.taxonomy, t.slug, t.url, (SELECT title FROM v_pages WHERE id = t.page_id),
					(SELECT group_concat(path, ' ') FROM (SELECT p.path FROM page_terms pt JOIN pages p ON p.id = pt.page_id WHERE pt.term_id = t.id ORDER BY p.path)))
				FROM terms t`)
			public := t.TempDir()
			cmd := exec.Command("hugo", "--destination", public, "--noBuildLock")
			cmd.Dir = ts.dir
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			var want []string
			for _, home := range []string{"index.html", "de/index.html"} {
				want = append(want, readAnswer(t, filepath.Join(public, home))...)
			}
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("got:\n%s\nHugo has:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			// Every address is that of a page that was published.
			for _, address := range ts.rows(`SELECT DISTINCT url FROM terms`) {
				file, err := url.PathUnescape(strings.TrimPrefix(address, "/sub"))
				if err != nil {
					t.Fatal(err)
				}
				_, err = os.Stat(filepath.Join(public, file, "index.html"))
				if err != nil {
					t.Error(err)
				}
			}
		})
	}
}

func readAnswer(t *testing.T, file string) (lines []string) {
	t.Helper()
	var answer struct {
		Language string
		Terms    []struct {
			Taxonomy, Path, URL, Title string
			Own                        bool
			Pages                      []string
		}
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	err = json.Unmarshal(data, &answer)
	if err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	for _, term := range answer.Terms {
		parts := []string{answer.Language, term.Taxonomy, strings.TrimPrefix(term.Path, "/"+term.Taxonomy+"/"), term.URL}
		if term.Own {
			parts = append(parts, term.Title)
		}
		for i, page := range term.Pages {
			_, rel, _ := strings.Cut(filepath.ToSlash(page), "/content/")
			term.Pages[i] = "content/" + rel
		}
		slices.Sort(term.Pages)
		lines = append(lines, strings.Join(append(parts, strings.Join(term.Pages, " ")), " | "))
	}
	return lines
}

func TestTermsAtOneAddressStayApart(t *testing.T) {
	files := twoLanguages["by file name"]
	ts := openWithHugo(t, files)
	got := strings.Join(ts.rows(`SELECT language || ' ' || slug || ' ' || url || ' ' || pages || ' ' || same_url FROM v_terms WHERE slug IN ('c', 'c#', 'c:', 'c++', 'tcp/ip', 'tcp//ip')`), ", ")
	const want = "de c# /sub/de/tags/c/ 1 0, en c /sub/tags/c/ 1 2, en c# /sub/tags/c/ 2 2, en c++ /sub/tags/c++/ 1 0, en c: /sub/tags/c/ 1 2, " +
		"en tcp//ip /sub/tags/tcp/ip/ 1 1, en tcp/ip /sub/tags/tcp/ip/ 1 1"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	// An edit of one of them leaves the others as they are.
	ts.mustSave(`DELETE FROM page_terms WHERE term_id = (SELECT id FROM terms WHERE slug = 'c#' AND language = 'en')`)
	ts.wantOnly(files, map[string]string{
		"content/a.md": strings.Replace(files["content/a.md"], "C, 'C#', 'C++'", "C, 'C++'", 1),
		"content/b.md": strings.Replace(files["content/b.md"], "shared, 'c#'", "shared", 1),
	})
}

// TestTermEditsStayInOneLanguage edits a term that both languages have.
func TestTermEditsStayInOneLanguage(t *testing.T) {
	const theTerm = `(SELECT id FROM terms WHERE taxonomy = 'tags' AND slug = 'shared' AND language = 'de')`
	for name, files := range twoLanguages {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Only German files may change, whatever they are called.
			var a, b, own string
			for file := range files {
				switch {
				case !strings.Contains(file, ".de.") && !strings.Contains(file, "/de/"):
				case strings.Contains(file, "tags/shared"):
					own = file
				case strings.HasSuffix(file, "/a.md"), strings.HasSuffix(file, "/a.de.md"):
					a = file
				case strings.HasSuffix(file, "/b.md"), strings.HasSuffix(file, "/b.de.md"):
					b = file
				}
			}
			for _, tt := range []struct {
				name, query string
				want        map[string]string
			}{
				{"renamed", `UPDATE page_terms SET label = 'Gemeinsam' WHERE term_id = ` + theTerm, map[string]string{
					a: strings.Replace(files[a], "Shared, Nur", "'Gemeinsam', Nur", 1), b: strings.Replace(files[b], "[Shared]", "[Gemeinsam]", 1)}},
				{"removed", `DELETE FROM page_terms WHERE term_id = ` + theTerm, map[string]string{
					a: strings.Replace(files[a], "Shared, Nur", "Nur", 1), b: strings.Replace(files[b], "tags: [Shared]\n", "", 1)}},
				{"its page", `UPDATE fields SET value = '"Neu"' WHERE key = 'title' AND page_id = (SELECT page_id FROM terms WHERE id = ` + theTerm + `)`,
					map[string]string{own: strings.Replace(files[own], "Geteilt", "Neu", 1)}},
			} {
				ts := newTestSite(t, files)
				if got := ts.text(`SELECT pages || name FROM v_terms WHERE id = ` + theTerm); got != "2Geteilt" {
					t.Errorf("%s: the term is %s", tt.name, got)
				}
				saved := ts.mustSave(tt.query)
				ts.wantOnly(files, tt.want)
				_, err := ts.Undo(t.Context(), saved.ID, UndoRequest{By: bob})
				if err != nil {
					t.Fatal(err)
				}
				ts.wantOnly(files, nil)
			}

			// The files change after they were loaded, in both languages.
			ts := newTestSite(t, files)
			ts.write(a, strings.Replace(files[a], "Nur Deutsch", "Von Hand", 1))
			ts.write("content/new.de.md", "---\ntags: [Shared]\n---\n")
			now := ts.tree()
			saved := ts.mustSave(`UPDATE page_terms SET label = 'Gemeinsam' WHERE term_id = ` + theTerm)
			ts.wantOnly(now, map[string]string{
				a: strings.Replace(files[a], "Shared, Nur Deutsch", "Von Hand, 'Gemeinsam'", 1), b: strings.Replace(files[b], "[Shared]", "[Gemeinsam]", 1)})
			// Another edit by hand, so that the undo has to merge too.
			ts.write(a, strings.Replace(ts.read(a), "'C#'", "Rot", 1))
			_, err := ts.Undo(t.Context(), saved.ID, UndoRequest{By: bob})
			if err != nil {
				t.Fatal(err)
			}
			ts.wantOnly(now, map[string]string{a: strings.Replace(files[a], "'C#', Shared, Nur Deutsch", "Rot, Von Hand, Shared", 1)})
		})
	}
}

// TestOnlyALanguagesOwnTaxonomiesHoldTerms: themen is a taxonomy in de, and
// an ordinary key in en.
func TestOnlyALanguagesOwnTaxonomiesHoldTerms(t *testing.T) {
	files := twoLanguages["by folder"]
	ts := newTestSite(t, files)
	got := strings.Join(ts.rows(`SELECT p.path || ' ' || f.value FROM fields f JOIN pages p ON p.id = f.page_id WHERE key = 'themen'`), ", ")
	if got != `content/en/b.md ["Not a term"]` {
		t.Error(got)
	}
	ts.mustSave(setField, "content/en/b.md", "themen", `"x"`)
	ts.wantOnly(files, map[string]string{"content/en/b.md": strings.Replace(files["content/en/b.md"], "[Not a term]", "x", 1)})
	_, err := ts.save(setField, "content/de/b.md", "themen", `"x"`)
	if !errors.Is(err, ErrEditing) {
		t.Errorf("error = %v", err)
	}
}

// fakeSource answers in Hugo's place.
type fakeSource func() ([]siteurls.Page, error)

func (f fakeSource) Pages(context.Context) ([]siteurls.Page, error) {
	return f()
}

func (f fakeSource) PagesAfter(context.Context, []sitefiles.Edit) ([]siteurls.Page, error) {
	return f()
}

func (f fakeSource) Stamp(context.Context) (siteurls.Stamp, error) { return nil, nil }

func TestURLsAreUnknownRatherThanGuessed(t *testing.T) {
	ts := newTestSite(t, oddSite)
	const known = `SELECT coalesce(group_concat(language || slug || url), 'none') FROM (SELECT * FROM terms WHERE url IS NOT NULL ORDER BY language, slug)`
	check := func(name, want, reason string) {
		t.Helper()
		if got := ts.text(known); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
		if got := ts.text(`SELECT count(*) FROM hugo_pages`); (got == "0") != (want == "none") {
			t.Errorf("%s: %s pages", name, got)
		}
		if got := ts.text(`SELECT urls_error FROM site`); !strings.Contains(got, reason) || (reason == "") != (got == "") {
			t.Errorf("%s: the reason is %q, want %q", name, got, reason)
		}
	}
	check("after loading", "none", URLsNotAsked)
	err := ts.LoadURLs(t.Context())
	if !errors.Is(err, siteurls.ErrUnknown) {
		t.Errorf("no source: %v", err)
	}
	check("no source", "none", "without a way to ask Hugo")

	answer := []siteurls.Page{
		{Language: "fr", Kind: KindTerm, Taxonomy: "Flavours", Term: "Mint", URL: "/fr/m/", MadeFrom: siteurls.Automatic},
		{Language: "en", Kind: KindTerm, Taxonomy: "flavours", Term: "not loaded", URL: "/x/", MadeFrom: siteurls.Automatic},
		{Language: "en", Kind: KindTerm, Taxonomy: "moods", Term: "Happy", MadeFrom: siteurls.Automatic, Unbuilt: siteurls.NeverRendered},
		{Language: "en", Kind: KindPage, URL: "/ice/cream/", MadeFrom: siteurls.FromFile, File: cream},
	}
	ts.urls = fakeSource(func() ([]siteurls.Page, error) { return answer, nil })
	err = ts.LoadURLs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	check("known", "frmint/fr/m/", "")
	got := strings.Join(ts.rows(`SELECT concat_ws(' ', language, kind, coalesce(url, '-'), made_from, unbuilt,
		(SELECT path FROM pages WHERE id = page_id), (SELECT slug FROM terms WHERE id = term_id)) FROM hugo_pages`), ", ")
	if got != "en page /ice/cream/ file  "+cream+", en term - automatic never happy, en term /x/ automatic , fr term /fr/m/ automatic  mint" {
		t.Errorf("pages: %s", got)
	}
	_, err = ts.DB().ExecContext(t.Context(), `UPDATE hugo_pages SET url = '/mine/'`)
	if err == nil {
		t.Error("an edit of hugo_pages was accepted")
	}
	plan, err := ts.Plan(t.Context())
	if err != nil || !plan.Empty() {
		t.Errorf("the URLs count as edits: %+v, %v", plan, err)
	}

	// Edits that are not saved yet survive.
	ts.exec(setField, cream, "rating", "1")
	err = ts.LoadURLs(t.Context())
	if err != nil || ts.text(`SELECT value FROM fields WHERE key = 'rating'`) != "1" {
		t.Errorf("an unsaved edit was lost: %v", err)
	}
	ts.mustSave("")
	check("after a save", "none", URLsNotAsked)

	err = ts.LoadURLs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ts.urls = fakeSource(func() ([]siteurls.Page, error) { return nil, fmt.Errorf("%w: it is out", siteurls.ErrUnknown) })
	err = ts.LoadURLs(t.Context())
	if !errors.Is(err, siteurls.ErrUnknown) {
		t.Errorf("failure: %v", err)
	}
	check("after a failure", "none", "it is out")

	// A save while Hugo is busy: its answer may be about the old files.
	ts.urls = fakeSource(func() ([]siteurls.Page, error) {
		ts.mustSave(setField, cream, "weight", "2")
		return answer, nil
	})
	err = ts.LoadURLs(t.Context())
	if !errors.Is(err, ErrStale) {
		t.Errorf("saved meanwhile: %v", err)
	}
	check("saved meanwhile", "none", URLsNotAsked)
}

// busy is Hugo with something that happens before its answer is there.
type busy struct {
	siteurls.Source
	calls int
	do    func(call int)
}

func (b *busy) Pages(ctx context.Context) ([]siteurls.Page, error) {
	b.calls++
	pages, err := b.Source.Pages(ctx)
	b.do(b.calls)
	return pages, err
}

// TestFilesChangeWhileHugoReads: the answer is about files that are no longer
// so, and the loaded revision does not tell, as it is only about content as it
// was loaded.
func TestFilesChangeWhileHugoReads(t *testing.T) {
	t.Parallel()
	const config = "baseURL: https://busy.test/\n"
	const all = `SELECT url FROM hugo_pages WHERE kind = 'page'`
	files := map[string]string{
		"hugo.yaml": config, "layouts/all.html": "x", "layouts/_partials/path.txt": "old",
		"content/a.md":                 "---\ntitle: A\n---\n",
		"content/made/_content.gotmpl": `{{ $.AddPage (dict "path" (strings.TrimSpace (partial "path.txt" .)) "title" "M") }}`,
	}
	for _, tt := range []struct {
		name, file, before, after, want string
	}{
		{"the config", "hugo.yaml", config, config + "permalinks: {page: {made: '/moved/:slug/'}}\n", "/a/, /moved/m/"},
		{"a layout", "layouts/_partials/path.txt", "old", "new", "/a/, /made/new/"},
		{"a layout that was broken", "layouts/_partials/path.txt", "{{ nonsense }}", "new", "/a/, /made/new/"},
		{"a new page", "content/b.md", "", "---\ntitle: B\n---\n", "/a/, /b/, /made/old/"},
	} {
		ts := openWithHugo(t, files)
		if tt.before != "" {
			ts.write(tt.file, tt.before)
		}
		hugo := &busy{Source: ts.urls, do: func(call int) {
			if call == 1 {
				ts.write(tt.file, tt.after)
			}
		}}
		ts.urls = hugo
		err := ts.LoadURLs(t.Context())
		if got := strings.Join(ts.rows(all), ", "); err != nil || got != tt.want || hugo.calls != 2 {
			t.Errorf("%s: %s after %d calls, want %s; %v", tt.name, got, hugo.calls, tt.want, err)
		}
	}

	ts := openWithHugo(t, files)
	hugo := &busy{Source: ts.urls, do: func(call int) { ts.write("layouts/all.html", strings.Repeat("x", call+1)) }}
	ts.urls = hugo
	err := ts.LoadURLs(t.Context())
	if !errors.Is(err, siteurls.ErrUnknown) || !errors.Is(err, siteurls.ErrChanging) || hugo.calls != changingTries {
		t.Errorf("always changing: %v after %d calls", err, hugo.calls)
	}
	if got := ts.text(`SELECT urls_error FROM site`); len(ts.rows(all)) != 0 || !strings.Contains(got, "kept changing") {
		t.Errorf("always changing: %v, %s", ts.rows(all), got)
	}

	// A save by Javert is for the caller to deal with, at once.
	ts = openWithHugo(t, files)
	hugo = &busy{Source: ts.urls, do: func(int) { ts.mustSave(setField, "content/a.md", "weight", "2") }}
	ts.urls = hugo
	err = ts.LoadURLs(t.Context())
	if !errors.Is(err, ErrStale) || hugo.calls != 1 {
		t.Errorf("a save: %v after %d calls", err, hugo.calls)
	}
}

// TestDatabaseOfAnOlderVersion checks that it is refused and left alone, since
// it holds the undo history.
func TestDatabaseOfAnOlderVersion(t *testing.T) {
	ts := newTestSite(t, oddSite)
	ts.mustSave(setField, cream, "rating", "1")
	ts.exec(`DROP VIEW v_terms; DROP VIEW v_pages; DROP TABLE page_terms; DROP TABLE terms; DROP TABLE taxonomies;
		CREATE TABLE taxonomies (name TEXT PRIMARY KEY COLLATE NOCASE, singular TEXT NOT NULL); PRAGMA user_version = 1`)
	_, err := Open(t.Context(), Options{Store: ts.store, Database: ts.db})
	if !errors.Is(err, ErrOtherSchema) || !strings.Contains(err.Error(), "undo history") {
		t.Errorf("error = %v", err)
	}
	if got := ts.text(`SELECT count(*) || author || (SELECT user_version FROM pragma_user_version) FROM changes`); got != "1Ann1" {
		t.Errorf("the old database has changed: %s", got)
	}
}
