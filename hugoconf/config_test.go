package hugoconf

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/sitefiles/localdir"
)

func load(t *testing.T, files map[string]string) (c *Config, dir string, err error) {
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
	store, err := localdir.Open(dt.DirPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		err := store.Close()
		if err != nil {
			t.Error(err)
		}
	})
	c, err = Load(t.Context(), store, Production)
	return c, dir, err
}

func TestLoad(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		// taxonomies holds those of the default language, then language:name.
		taxonomies string
		// roots holds source>target:language, with ! at the end for a warning.
		roots string
	}{
		{"nothing set", map[string]string{"hugo.toml": ""}, "categories tags", "content>:en"},
		{"no taxonomies", map[string]string{"hugo.yaml": "taxonomies: {}"}, "", "content>:en"},
		{"json, own names, case ignored", map[string]string{"config.json": `{"Taxonomies": {"Author": "authors"}, "ContentDir": "texts"}`}, "authors", "texts>:en"},
		{"config folders merge", map[string]string{
			"hugo.toml":                       "[taxonomies]\na = \"as\"\n",
			"config/_default/taxonomies.toml": "b = \"bs\"\n",
			"config/production/hugo.yaml":     "taxonomies: {c: cs}\n",
			"config/staging/hugo.yaml":        "taxonomies: {d: ds}\n",
		}, "as bs cs", "content>:en"},
		{"a content folder for each language", map[string]string{
			"hugo.yaml": "defaultContentLanguage: fr\nlanguages:\n  en: {contentDir: content/en}\n  fr: {contentDir: content/fr}\n",
		}, "categories tags", "content/en>:en content/fr>:fr"},
		{"languages by file name", map[string]string{
			"hugo.yaml": "defaultContentLanguage: fr\nlanguages: {en: {weight: 1}, fr: {weight: 2}}\n",
		}, "categories tags", "content>:fr"},
		{"a language's own taxonomies replace the site's", map[string]string{
			"hugo.yaml": "languages:\n  en: {weight: 1}\n  fr: {weight: 2, taxonomies: {sujet: sujets}}\n",
		}, "categories tags fr:sujets", "content>:en"},
		{"mounts for one language and for several", map[string]string{
			"hugo.yaml": "languages: {en: {weight: 1}, fr: {weight: 2}}\nmodule:\n  mounts:\n" +
				"  - {source: content, target: content}\n  - {source: a, target: content, sites: {matrix: {languages: [fr]}}}\n" +
				"  - {source: b, target: content, sites: {matrix: {languages: ['**']}}}\n",
		}, "categories tags", "content>:en a>:fr b>:en!"},
		{"mounts", map[string]string{
			"hugo.toml": "[[module.mounts]]\nsource = \"assets\"\ntarget = \"assets\"\n[[module.mounts]]\nsource = \"content\"\ntarget = \"content\"\n[[module.mounts]]\nsource = \"more\"\ntarget = \"content/deep\"\n",
		}, "categories tags", "content>:en more>deep:en"},
		{"mounts of other things leave content alone", map[string]string{
			"hugo.toml": "[[module.mounts]]\nsource = \"assets\"\ntarget = \"assets\"\n",
		}, "categories tags", "content>:en"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, dir, err := load(t, tt.files)
			if err != nil {
				t.Fatal(err)
			}
			var taxonomies, roots []string
			for _, x := range c.Taxonomies {
				_, isEverywhere := c.Taxonomy(c.DefaultLanguage, x.Name)
				if !isEverywhere {
					taxonomies = append(taxonomies, x.Language+":"+x.Name)
				}
				if x.Language == c.DefaultLanguage {
					taxonomies = append(taxonomies, x.Name)
				}
			}
			for _, r := range c.Roots {
				roots = append(roots, string(r.Source)+">"+r.Target+":"+r.Language)
			}
			if got := strings.Join(taxonomies, " "); got != tt.taxonomies {
				t.Errorf("taxonomies = %s, want %s", got, tt.taxonomies)
			}
			if len(c.Warnings) > 0 {
				roots[len(roots)-1] += "!"
			}
			if got := strings.Join(roots, " "); got != tt.roots {
				t.Errorf("roots = %s, want %s", got, tt.roots)
			}
			if got := hugoTaxonomies(t, dir); !strings.HasPrefix(tt.taxonomies, got) {
				t.Errorf("Hugo has taxonomies %s, want %s", got, tt.taxonomies)
			}
		})
	}
}

// hugoTaxonomies asks Hugo itself, so that the wants above are not just what
// we believe.
func hugoTaxonomies(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("hugo", "config", "--format", "json")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Skip("Hugo is not installed, or does not take this config:", err)
	}
	var config struct{ Taxonomies map[string]string }
	err = json.Unmarshal(out, &config)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(slices.Sorted(maps.Values(config.Taxonomies)), " ")
}

func TestHolds(t *testing.T) {
	c, _, err := load(t, map[string]string{
		"hugo.yaml": "ignoreFiles: ['\\.draft\\.md$']\nmodule:\n  mounts:\n    - {source: content, target: content, files: ['! private/**']}\n    - {source: content/fr, target: content}\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]bool{
		"a.md": true, "x/a.md": true, "a.draft.md": false, "private/a.md": false,
		"fr/a.md": false, ".git/a.md": false, "#a.md": false, "a.md~": false,
	} {
		if got := c.Holds(c.Roots[0], file); got != want {
			t.Errorf("%s: %v", file, got)
		}
	}
}

func TestUnusableConfig(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"none":      {"readme.md": ""},
		"broken":    {"hugo.toml": "x = "},
		"bad regex": {"hugo.toml": "ignoreFiles = ['(']"},
	} {
		_, _, err := load(t, files)
		if err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	c, _, err := load(t, map[string]string{"hugo.toml": "contentDir = '../elsewhere'"})
	if err != nil || len(c.Warnings) != 1 {
		t.Errorf("content outside the site: %+v, %v", c, err)
	}
}
