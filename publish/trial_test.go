package publish

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls/localhugo"
)

func TestTrial(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	site := map[string]string{
		"hugo.yaml":                    "baseURL: https://trial.test/\ndisableKinds: [rss, sitemap]\n",
		"layouts/all.html":             `x{{ .Content }}{{ range .Params.tags }}{{ if not (index hugo.Data.names (urlize .)) }}{{ errorf "%s: no name for %s" $.File.Path . }}{{ end }}{{ end }}`,
		"data/names.yaml":              "old: Old\nother: Other\n",
		"content/a.md":                 "---\ntags: [Old]\n---\n[made](/made/old/)\n",
		"content/c.md":                 "---\ntags: [Old]\n---\n[nowhere](/nowhere/)\n",
		"content/made/_content.gotmpl": `{{ range $name, $x := hugo.Data.names }}{{ $.AddPage (dict "path" $name "title" $name) }}{{ end }}`,
	}
	edit := func(name, text string) sitefiles.Edit {
		return sitefiles.Edit{Path: sitefiles.Path(name), After: sitefiles.Content{Exists: text != "", Data: []byte(text)}}
	}
	newNames := edit("data/names.yaml", "new: New\nother: Other\n")
	renamed := []sitefiles.Edit{edit("content/a.md", strings.Replace(site["content/a.md"], "Old", "New", 1)), edit("content/c.md", strings.Replace(site["content/c.md"], "Old", "New", 1))}
	for _, tt := range []struct {
		name  string
		extra map[string]string
		edits []sitefiles.Edit
		want  []string
		fails bool
	}{
		{"nothing serious", nil, []sitefiles.Edit{edit("content/b.md", "B")}, nil, false},
		{"Hugo gives up", nil, renamed, []string{"failed a.md: no name for New (and another error)"}, false},
		{"a page and a link are lost", nil, append(slices.Clone(renamed), newNames), []string{
			"links content/a.md /a/ It links to /made/old/, and nothing is there.",
			"lost_urls /made/old/ This page is online now, and would be gone, without a redirect that Javert can see.",
			"lost_urls /tags/old/ This page is online now, and would be gone, without a redirect that Javert can see."}, false},
		{"broken before", map[string]string{"data/names.yaml": "x: X\n"}, renamed, nil, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, files := range []map[string]string{site, tt.extra} {
				for name, text := range files {
					name = filepath.Join(dir, name)
					err := os.MkdirAll(filepath.Dir(name), 0o755)
					if err == nil {
						err = os.WriteFile(name, []byte(text), 0o644)
					}
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			hugo := localhugo.Source{Dir: dt.DirPath(dir)}
			before, err := hugo.Pages(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			after, err := hugo.PagesAfter(t.Context(), tt.edits)
			if err != nil {
				t.Fatal(err)
			}
			problems, err := Trial{Hugo: hugo, Work: dt.DirPath(t.TempDir())}.Problems(t.Context(), tt.edits, before, after)
			if errors.Is(err, ErrBuild) != tt.fails || err != nil && !tt.fails {
				t.Fatal(err)
			}
			var got []string
			for _, p := range problems {
				got = append(got, strings.Join(slices.DeleteFunc([]string{p.Check, p.Path, p.URL, p.Message}, func(s string) bool { return s == "" }), " "))
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("problems are\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}
