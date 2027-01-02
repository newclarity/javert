package localhugo

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/internal/testsites"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls"
)

func edit(name, text string) sitefiles.Edit {
	return sitefiles.Edit{Path: sitefiles.Path(name), After: sitefiles.Content{Exists: text != "", Data: []byte(text)}}
}

// TestPagesAfter compares the answer for edits with the one for a site that
// has them, in the ways that a site can have its content folders.
func TestPagesAfter(t *testing.T) {
	needHugo(t)
	const base = "baseURL: https://after.test/sub/\npermalinks: {term: {tags: '/t/:slug/'}}\n"
	for name, tt := range map[string]struct{ config, en, de string }{
		"by file name": {base + "languages: {en: {weight: 1}, de: {weight: 2}}\n", "content/%.md", "content/%.de.md"},
		"by folder": {base + "languages: {en: {weight: 1, contentDir: content/en}, de: {weight: 2, contentDir: content/de}}\n",
			"content/en/%.md", "content/de/%.md"},
		"by mount": {base + "languages: {en: {weight: 1}, de: {weight: 2}}\nmodule: {mounts: [{source: texts/en, target: content, sites: {matrix: {languages: [en]}}}, " +
			"{source: texts/de, target: content, sites: {matrix: {languages: [de]}}}, {source: layouts, target: layouts}]}\n", "texts/en/%.md", "texts/de/%.md"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			at := func(pattern, name string) string { return strings.Replace(pattern, "%", name, 1) }
			before := map[string]string{
				"hugo.yaml": tt.config, "layouts/all.html": "x",
				at(tt.en, "a"): "---\ntags: ['C#', Old]\n---\n", at(tt.de, "a"): "---\ntags: [Old]\n---\n", at(tt.en, "gone"): "---\ntags: [Gone]\n---\n",
			}
			changes := map[string]string{
				at(tt.en, "a"): "---\ntags: ['What?', Old]\n---\n", at(tt.en, "gone"): "",
				at(tt.en, "tags/what?/_index"): "---\ntitle: A Question\n---\n", at(tt.de, "tags/old/_index"): "---\ntitle: Größe\n---\n",
			}
			after := maps.Clone(before)
			maps.Copy(after, changes)
			maps.DeleteFunc(after, func(_, text string) bool { return text == "" })
			var edits []sitefiles.Edit
			for name, text := range changes {
				edits = append(edits, edit(name, text))
			}
			dir := newSite(t, before)
			original := tree(t, dir)
			got, err := Source{Dir: dt.DirPath(dir)}.PagesAfter(t.Context(), edits)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(tree(t, dir), original) {
				t.Error("the site has changed")
			}
			want, err := Source{Dir: dt.DirPath(newSite(t, after))}.Pages(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			wantSamePages(t, got, want)
			if !slices.ContainsFunc(got, func(p siteurls.Page) bool { return p.URL == "/sub/de/t/gr%C3%B6%C3%9Fe/" && p.Term != "" }) {
				t.Errorf("the pages are %+v", got)
			}
		})
	}
}

func wantSamePages(t *testing.T, got, want []siteurls.Page) {
	t.Helper()
	count := map[siteurls.Page]int{}
	for _, p := range got {
		count[p]++
	}
	for _, p := range want {
		count[p]--
	}
	for p, n := range count {
		if n != 0 {
			t.Errorf("%+d times %+v", n, p)
		}
	}
}

// TestPagesAfterOnSites makes an edit that changes nothing, so that Hugo must
// say of the copy of a real site what it says of the site.
func TestPagesAfterOnSites(t *testing.T) {
	needHugo(t)
	for _, site := range testsites.All(t) {
		t.Run(site.Name, func(t *testing.T) {
			t.Parallel()
			source := Source{Dir: dt.DirPath(site.Copy(t))}
			want, err := source.Pages(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			got, err := source.PagesAfter(t.Context(), []sitefiles.Edit{edit("elsewhere/x.md", "x")})
			if err != nil {
				t.Fatal(err)
			}
			wantSamePages(t, got, want)
			t.Logf("%d pages", len(got))
		})
	}
}

// readingSite is a site whose templates read its files by name, and whose theme
// is beside it.
func readingSite(t *testing.T) (dir string) {
	t.Helper()
	around := newSite(t, map[string]string{
		"themes/plain/layouts/all.html": `{{ .Title }}{{ if not (fileExists "content/tags/a/_index.md") }}{{ errorf "no page for a" }}{{ end }}`,
		"site/hugo.yaml":                "baseURL: https://read.test/\ntheme: plain\nthemesDir: ../themes\nbuild: {buildStats: {enable: true}}\n",
		"site/static/x.txt":             "x",
		"site/content/tags/a/_index.md": "---\ntitle: A\n---\n",
		"site/content/all/_content.gotmpl": `{{ range os.ReadDir "content/tags" }}{{ if .IsDir }}{{ $.AddPage (dict "path" .Name "title" .Name) }}{{ end }}{{ end }}` +
			`{{ range $name, $x := hugo.Data.made }}{{ $.AddPage (dict "path" $name "title" $name) }}{{ end }}`,
		"site/data/made.yaml": "one: 1\n",
	})
	return filepath.Join(around, "site")
}

// TestPagesMadeFromFiles checks that the pages which an adapter makes from the
// site's files follow the edits, whichever way it reads the files.
func TestPagesMadeFromFiles(t *testing.T) {
	needHugo(t)
	dir := readingSite(t)
	original := tree(t, filepath.Dir(dir))
	got, err := Source{Dir: dt.DirPath(dir)}.PagesAfter(t.Context(), []sitefiles.Edit{
		edit("content/tags/a/_index.md", ""), edit("content/tags/b/_index.md", "---\ntitle: B\n---\n"), edit("data/made.yaml", "two: 2\n")})
	if err != nil {
		t.Fatal(err)
	}
	var urls []string
	for _, p := range got {
		if p.MadeFrom == siteurls.Generated {
			urls = append(urls, p.URL)
		}
	}
	slices.Sort(urls)
	// The folder of a stays, as a folder can have other files.
	if want := []string{"/all/a/", "/all/b/", "/all/two/"}; !slices.Equal(urls, want) {
		t.Errorf("the pages are %q, want %q", urls, want)
	}
	if !maps.Equal(tree(t, filepath.Dir(dir)), original) {
		t.Error("the site has changed")
	}
}

func TestBuildAfter(t *testing.T) {
	needHugo(t)
	dir := readingSite(t)
	original := tree(t, filepath.Dir(dir))
	source := Source{Dir: dt.DirPath(dir)}
	public, work := t.TempDir(), dt.DirPath(t.TempDir())
	err := source.BuildAfter(t.Context(), []sitefiles.Edit{edit("content/new.md", "---\ntitle: New\n---\n")}, dt.DirPath(public), work)
	if err != nil {
		t.Fatal(err)
	}
	files := tree(t, public)
	if files[filepath.Join(public, "new", "index.html")] != "New" || files[filepath.Join(public, "x.txt")] != "x" {
		t.Errorf("Hugo built %q", files)
	}
	err = source.BuildAfter(t.Context(), []sitefiles.Edit{edit("content/tags/a/_index.md", "")}, dt.DirPath(t.TempDir()), work)
	if message := Message(err); !strings.Contains(message, "no page for a") || strings.Contains(message, "around") {
		t.Errorf("Hugo says %q", message)
	}
	if !maps.Equal(tree(t, filepath.Dir(dir)), original) {
		t.Error("the site has changed")
	}
}

// TestNoEditThroughALink checks that an edit cannot reach the site by way of a
// link that is copied with its folder.
func TestNoEditThroughALink(t *testing.T) {
	dir := newSite(t, map[string]string{"elsewhere/a.md": "a", "content/b.md": "b"})
	err := os.Symlink(filepath.Join(dir, "elsewhere"), filepath.Join(dir, "content", "link"))
	if err != nil {
		t.Skip(err)
	}
	for _, text := range []string{"", "changed"} {
		_, err = Source{Dir: dt.DirPath(dir)}.edited(t.TempDir(), []sitefiles.Edit{edit("content/link/a.md", text)})
		got, readErr := os.ReadFile(filepath.Join(dir, "elsewhere", "a.md"))
		if readErr != nil || string(got) != "a" {
			t.Fatalf("the site's file is %q, %v", got, readErr)
		}
		if err == nil {
			t.Logf("%q: the link is not in the copy", text)
		}
	}
}

// TestEditOfSettings checks that an edit of Javert's own settings can be tried,
// and stays out of the site.
func TestEditOfSettings(t *testing.T) {
	const file = ".javert/config.yaml"
	dir := newSite(t, map[string]string{file: "a", ".javert/work/journal.json": "b", "content/b.md": "b"})
	to := t.TempDir()
	copied, err := Source{Dir: dt.DirPath(dir)}.edited(to, []sitefiles.Edit{edit(file, "changed")})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil || string(got) != "a" {
		t.Errorf("the site's file is %q, %v", got, err)
	}
	got, err = os.ReadFile(filepath.Join(string(copied.Dir), file))
	if err != nil || string(got) != "changed" {
		t.Errorf("the copy's file is %q, %v", got, err)
	}
	_, err = os.Stat(filepath.Join(string(copied.Dir), ".javert/work"))
	if err == nil {
		t.Error("the working files are in the copy")
	}
}
