package localhugo

import (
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
			terms, err := Source{Dir: dt.DirPath(dir)}.Terms(t.Context())
			if !maps.Equal(tree(t, dir), before) {
				t.Errorf("the site changed: %v", slices.Sorted(maps.Keys(tree(t, dir))))
			}
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, x := range terms {
				got = append(got, fmt.Sprintf("%s %s %s %s", x.Language, x.Taxonomy, x.Text, x.URL))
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
		terms, err := tt.source.Terms(tt.ctx)
		if !errors.Is(err, siteurls.ErrUnknown) || terms != nil || !strings.Contains(err.Error(), tt.message) {
			t.Errorf("%s: %v, %v", tt.name, terms, err)
		}
	}
}
