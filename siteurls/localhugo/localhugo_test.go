package localhugo

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/siteurls"
)

const page = "---\ntitle: A\ntags: [C, 'C#', Two Words]\n---\n"

// always is what every site below must give.
const always = "en tags C /tags/c/, en tags C# /tags/c/, en tags Two Words /tags/two-words/"

func newSite(t *testing.T, files map[string]string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	for name, text := range files {
		name = filepath.Join(dir, name)
		err := os.MkdirAll(filepath.Dir(name), 0o755)
		if err != nil {
			t.Fatal(err)
		}
		err = os.WriteFile(name, []byte(text), 0o644)
		if err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// tree returns the text of every file and the name of every folder.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(name string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			files[name] = "(folder)"
			return err
		}
		data, err := os.ReadFile(name)
		files[name] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func needHugo(t *testing.T) {
	t.Helper()
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
}

func TestTerms(t *testing.T) {
	needHugo(t)
	for _, tt := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"nothing set", map[string]string{"hugo.toml": ""}, always},
		{"config in a folder only", map[string]string{"config/_default/hugo.yaml": "title: x\n"}, always},
		{"the config file Hugo prefers", map[string]string{"hugo.yaml": "", "config.toml": "[taxonomies]\nx = \"xs\"\n"}, always},
		{"a theme", map[string]string{"hugo.toml": "theme = 'plain'\n", "themes/plain/layouts/all.html": "x",
			"themes/plain/content/more.md": "---\ntags: [Themed]\n---\n"}, always + ", en tags Themed /tags/themed/"},
		{"modules", map[string]string{
			"hugo.toml":                "[module]\nreplacements = 'x.test/m -> more'\n[[module.imports]]\npath = 'x.test/m'\n",
			"themes/more/content/m.md": "---\ntags: [More]\n---\n", "go.mod": "module x.test/site\n\ngo 1.27\n"}, always + ", en tags More /tags/more/"},
		{"a list of replacements", map[string]string{
			"hugo.yaml":                "module:\n  replacements: ['x.test/m -> more']\n  imports: [{path: x.test/m}]\n",
			"themes/more/content/m.md": "---\ntags: [More]\n---\n", "go.mod": "module x.test/site\n\ngo 1.27\n"}, always + ", en tags More /tags/more/"},
		{"settings that write to the site", map[string]string{"hugo.yaml": "build: {buildStats: {enable: true}}\nenableGitInfo: false\n",
			"hugo_stats.json": "{\"mine\": 1}"}, always},
		{"minified output", map[string]string{"hugo.yaml": "minify: {minifyOutput: true}\n"}, always},
		{"segments of its own", map[string]string{"hugo.yaml": "segments: {s: {includes: [{kind: home}]}}\nrenderSegments: [s]\n"}, always},
		{"a deprecated setting", map[string]string{"hugo.yaml": "languageCode: en-us\ndisableLanguages: [x]\n"}, always},
		{"a warning in a template", map[string]string{"hugo.yaml": "", "layouts/all.html": "{{ warnf \"careful\" }}"}, always},
		{"address, drafts and permalinks", map[string]string{"hugo.yaml": "baseURL: https://x.test/sub/\npermalinks: {term: {tags: '/t/:slug/'}}\n",
			"content/d.md": "---\ndraft: true\ndate: 2999-01-01\ntags: [Drafty]\n---\n"},
			"en tags C /sub/t/c/, en tags C# /sub/t/c/, en tags Drafty /sub/t/drafty/, en tags Two Words /sub/t/two-words/"},
		{"languages, each with its own", map[string]string{
			"hugo.yaml":          "languages:\n  en: {weight: 1}\n  pt-BR: {weight: 2, taxonomies: {marca: marcas}}\n",
			"content/a.md":       page,
			"content/b.pt-br.md": "---\nmarcas: [C]\ntags: [C]\n---\n"}, always + ", pt-br marcas C /pt-br/marcas/c/"},
		{"no page for a term", map[string]string{"hugo.yaml": "disableKinds: [term]\n"}, ""},
		{"a page that is not published", map[string]string{"hugo.yaml": "", "content/tags/c/_index.md": "---\nbuild: {render: never}\n---\n"},
			"en tags C , en tags C# /tags/c/, en tags Two Words /tags/two-words/"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.files["content/a.md"] = page
			dir := newSite(t, tt.files)
			before := tree(t, dir)
			pages, err := Source{Dir: dt.DirPath(dir)}.Pages(t.Context())
			if !maps.Equal(tree(t, dir), before) {
				t.Errorf("the site changed: %v", slices.Sorted(maps.Keys(tree(t, dir))))
			}
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, x := range pages {
				if x.Kind == "term" {
					got = append(got, fmt.Sprintf("%s %s %s %s", x.Language, x.Taxonomy, x.Term, x.URL))
				}
			}
			want := strings.Split(tt.want, ", ")
			slices.Sort(got)
			slices.Sort(want)
			if text := strings.Join(got, ", "); text != strings.Join(want, ", ") {
				t.Errorf("got  %s\nwant %s", text, strings.Join(want, ", "))
			}
		})
	}
}

// oddPages is a site with every way there is for a page to be out of sight.
var oddPages = map[string]string{
	"hugo.yaml": `baseURL: https://x.test/sub/
languages: {en: {weight: 1}, pt-BR: {weight: 2}}
taxonomies: {tag: tags}
module:
  mounts: [{source: content, target: content}, {source: extra, target: content/more}, {source: one.md, target: content/single.md}, {source: none, target: content/none}]
  imports: [{path: x.test/m}]
  replacements: 'x.test/m -> more'
`,
	"go.mod":                       "module x.test/site\n\ngo 1.27\n",
	"content/posts/plain.md":       "---\ntags: [A]\n---\n",
	"content/posts/plain.pt-br.md": "---\ntitle: P\n---\n",
	"content/posts/draft.md":       "---\ndraft: true\ntags: [B]\n---\n",
	"content/posts/future.md":      "---\ndate: 2999-01-01\n---\n",
	"content/posts/expired.md":     "---\nexpiryDate: 2001-01-01\n---\n",
	"content/posts/moved.md":       "---\nurl: /else/\n---\n",
	"content/head/index.md":        "---\nheadless: true\n---\n",
	"content/head/part.md":         "---\ntitle: Part\n---\n",
	"content/link.md":              "---\nbuild: {render: link}\n---\n",
	"content/nolist/Sp ace.md":     "---\nbuild: {list: never}\n---\n",
	"content/nolist/two.md":        "---\nbuild: {list: never}\n---\n",
	"content/nolist/two.pt-br.md":  "---\nbuild: {list: never}\n---\n",
	"content/nolist/draft.md":      "---\ndraft: true\nbuild: {list: never}\n---\n",
	"content/nolist/neither.md":    "---\nbuild: {list: never, render: never}\n---\n",
	"content/tags/z/_index.md":     "---\nbuild: {list: never}\n---\n",
	"content/shop/_content.gotmpl": `{{ .AddPage (dict "path" "item" "title" "I" "kind" "page") }}`,
	"content/quiet/_index.md":      "---\ncascade: {build: {render: link}}\n---\n",
	"content/quiet/a.md":           "---\ntitle: A\n---\n",
	"extra/e.md":                   "---\nbuild: {list: never}\n---\n",
	"one.md":                       "---\ntitle: One\n---\n",
	"themes/more/content/t.md":     "---\nbuild: {list: never}\n---\n",
	"layouts/all.html":             "x",
}

const oddPagesList = `en home /sub/ automatic
en page - file never content/head/index.md
en page - file never content/nolist/neither.md
en page /sub/else/ file content/posts/moved.md
en page /sub/link/ file link content/link.md
en page /sub/more/e/ file extra/e.md
en page /sub/nolist/draft/ file draft content/nolist/draft.md
en page /sub/nolist/sp-ace/ file content/nolist/Sp ace.md
en page /sub/nolist/two/ file content/nolist/two.md
en page /sub/posts/draft/ file draft content/posts/draft.md
en page /sub/posts/expired/ file expired content/posts/expired.md
en page /sub/posts/future/ file future content/posts/future.md
en page /sub/posts/plain/ file content/posts/plain.md
en page /sub/quiet/a/ file link content/quiet/a.md
en page /sub/shop/item/ generated
en page /sub/single/ file one.md
en page /sub/t/ file themes/more/content/t.md
en section /sub/more/ automatic
en section /sub/nolist/ automatic
en section /sub/posts/ automatic
en section /sub/quiet/ file link content/quiet/_index.md
en section /sub/shop/ automatic
en taxonomy /sub/tags/ automatic
en term /sub/tags/a/ automatic
en term /sub/tags/b/ automatic
en term /sub/tags/z/ file content/tags/z/_index.md
pt-br home /sub/pt-br/ automatic
pt-br page /sub/pt-br/nolist/two/ file content/nolist/two.pt-br.md
pt-br page /sub/pt-br/posts/plain/ file content/posts/plain.pt-br.md
pt-br section /sub/pt-br/nolist/ automatic
pt-br section /sub/pt-br/posts/ automatic
pt-br taxonomy /sub/pt-br/tags/ automatic`

func pageLines(t *testing.T, dir string) (lines []string) {
	t.Helper()
	pages, err := Source{Dir: dt.DirPath(dir)}.Pages(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		line := fmt.Sprintf("%s %s %s %s %s %s", p.Language, p.Kind, cmp.Or(p.URL, "-"), p.MadeFrom, p.Unbuilt, p.File)
		lines = append(lines, strings.TrimSpace(strings.Replace(line, "  ", " ", 1)))
	}
	slices.Sort(lines)
	return lines
}

func TestEveryPage(t *testing.T) {
	needHugo(t)
	dir := newSite(t, oddPages)
	before := tree(t, dir)
	want := strings.Split(oddPagesList, "\n")
	link := filepath.Join(t.TempDir(), "link")
	err := os.Symlink(dir, link)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{dir, link} {
		got := pageLines(t, name)
		if !slices.Equal(got, want) {
			t.Errorf("%s:\ngot:\n%s\nwant:\n%s", name, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
	if !maps.Equal(tree(t, dir), before) {
		t.Error("the site changed")
	}
}

// TestSiteBuildsDrafts: what a site builds is up to its own settings.
func TestSiteBuildsDrafts(t *testing.T) {
	needHugo(t)
	dir := newSite(t, map[string]string{
		"hugo.yaml":    "buildDrafts: true\nbuildExpired: true\nbuildFuture: true\ndisableKinds: [home, taxonomy, term]\n",
		"content/d.md": "---\ndraft: true\n---\n", "content/e.md": "---\nexpiryDate: 2001-01-01\n---\n", "content/f.md": "---\ndate: 2999-01-01\n---\n"})
	got := strings.Join(pageLines(t, dir), ", ")
	if got != "en page /d/ file content/d.md, en page /e/ file content/e.md, en page /f/ file content/f.md" {
		t.Error(got)
	}
}

func TestTitleAndHome(t *testing.T) {
	needHugo(t)
	const inSubfolders = "baseURL: https://x.test/sub/\ndefaultContentLanguageInSubdir: true\nlanguages: {en: {weight: 1}, fr: {weight: 2}}\n"
	for _, tt := range []struct{ name, config, want string }{
		{"no base URL", "", `en C Sharp /, en Ça /`},
		{"a folder in the base URL", "baseURL: https://x.test/sub\n", `en C Sharp /sub/, en Ça /sub/`},
		{"ugly URLs", "uglyURLs: true\n", `en C Sharp /, en Ça /`},
		{"no home page", inSubfolders + "disableKinds: [home]\n", `en C Sharp /sub/en/, en Ça /sub/en/, fr Été /sub/fr/`},
		{"a host each", "languages: {en: {baseURL: 'https://a.test/x/'}, fr: {baseURL: 'https://b.test/'}}\n", `en C Sharp /x/, en Ça /x/, fr Été /`},
	} {
		dir := newSite(t, map[string]string{"hugo.yaml": tt.config, "content/a.md": "---\ntitle: Ça\ntags: ['C#']\n---\n",
			"content/tags/c#/_index.md": "---\ntitle: C Sharp\n---\n", "content/a.fr.md": "---\ntitle: Été\n---\n"})
		pages, err := Source{Dir: dt.DirPath(dir)}.Pages(t.Context())
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		var got []string
		for _, p := range pages {
			if p.Kind == "term" || (p.Kind == "page" && !strings.Contains(p.File, "fr") == (p.Language == "en")) {
				got = append(got, p.Language+" "+p.Title+" "+p.Home)
			}
		}
		slices.Sort(got)
		if text := strings.Join(got, ", "); text != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, text, tt.want)
		}
	}
}

func TestUnknown(t *testing.T) {
	needHugo(t)
	good := newSite(t, map[string]string{"hugo.toml": "", "content/a.md": page})
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tt := range []struct {
		name   string
		ctx    context.Context
		source Source
		// message must be in the error.
		message string
	}{
		{"no Hugo", t.Context(), Source{Dir: dt.DirPath(good), Hugo: "no-such-hugo"}, "no-such-hugo"},
		{"no site", t.Context(), Source{Dir: dt.DirPath(t.TempDir())}, "config"},
		{"a page that breaks the build", t.Context(), Source{Dir: dt.DirPath(newSite(t, map[string]string{"hugo.toml": "", "content/bad.md": "---\ntitle: [\n---\n"}))}, "bad.md"},
		{"given up", cancelled, Source{Dir: dt.DirPath(good)}, "canceled"},
	} {
		pages, err := tt.source.Pages(tt.ctx)
		if !errors.Is(err, siteurls.ErrUnknown) || pages != nil || !strings.Contains(err.Error(), tt.message) {
			t.Errorf("%s: %v, %v", tt.name, pages, err)
		}
	}
}
