package engine

import (
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// termSite is what every term case starts from. C, C# and their like share an
// address, "ajax" exists in both languages, and pages write some terms as the
// slug and others as the name.
var termSite = map[string]string{
	"hugo.yaml": "baseURL: https://terms.test/sub/\ndisableKinds: [rss]\ncapitalizeListTitles: false\n" +
		"taxonomies: {tag: tags, category: categories, topic: topics}\nlanguages:\n  en: {weight: 1}\n  de: {weight: 2}\n",
	"layouts/all.html":                 "LIVE {{ .Kind }} [{{ .Title }}]",
	"content/a.md":                     "---\ntitle: A\ntags: [C, 'C#', 'What?', ajax, Café]\n---\nText.\n",
	"content/b.md":                     "---\ntitle: B\ntags: ['C#', ajax, plain-tag]\n---\n",
	"content/c.md":                     "---\ntitle: C\ncategories: [News, Old Stuff]\ntopics: [News]\n---\n",
	"content/a.de.md":                  "---\ntitle: A\ntags: ['C#', ajax]\n---\n",
	"content/tags/ajax/_index.md":      "---\ntitle: Ajax\naliases: [/tags/old-ajax/]\n---\nAbout it.\n",
	"content/tags/ajax/_index.de.md":   "---\ntitle: Ajax auf Deutsch\n---\n",
	"content/tags/plain-tag/_index.md": "---\ntitle: Plain Tag\n---\n",
	"content/topics/news/_index.md":    "---\ntitle: The News\n---\n",
}

// gone is the content of a file that is deleted.
const gone = "\x00gone"

// termCase is one edit of terms and the files it should leave.
type termCase struct {
	name string
	// kind and the rest say what to do. Terms are written as they are in
	// terms.slug, all in one language and taxonomy.
	kind               string
	language, taxonomy string
	terms              []string
	// into holds the new names; for a merge or a removal, the slug of the
	// term that takes over; and for a move, the other taxonomy.
	into []string
	// hugo2db is the same edit for hugo2db, to compare the two with. It is
	// empty where its SQL is not known yet.
	hugo2db string
	// files are those that differ from termSite afterwards.
	files map[string]string
	// redirects maps the old addresses that a page must not answer any more
	// to where they lead.
	redirects map[string]string
	// titles maps addresses to the title of the page there.
	titles map[string]string
}

var termCases = []termCase{
	{
		name: "rename, with the page's way of writing it", kind: "rename_term", language: "en", taxonomy: "tags",
		terms: []string{"ajax"}, into: []string{"What now?"},
		hugo2db: `UPDATE terms SET new_slug = 'what-now', name = 'What now?' WHERE taxonomy = 'tags' AND slug = 'ajax'`,
		files: map[string]string{
			"content/a.md":                     "---\ntitle: A\ntags: [C, 'C#', 'What?', 'what-now?', Café]\n---\nText.\n",
			"content/b.md":                     "---\ntitle: B\ntags: ['C#', 'what-now?', plain-tag]\n---\n",
			"content/tags/ajax/_index.md":      gone,
			"content/tags/what-now?/_index.md": "---\ntitle: What now?\naliases: [/tags/old-ajax/, /tags/ajax/]\n---\nAbout it.\n",
		},
		redirects: map[string]string{"/tags/ajax/": "/tags/what-now/", "/tags/old-ajax/": "/tags/what-now/"},
		titles:    map[string]string{"/tags/what-now/": "What now?", "/de/tags/ajax/": "Ajax auf Deutsch"},
	},
	{
		name: "rename a term whose address another one has too", kind: "rename_term", language: "en", taxonomy: "tags",
		terms: []string{"c#"}, into: []string{"C Sharp"},
		files: map[string]string{
			"content/a.md":                   "---\ntitle: A\ntags: [C, C Sharp, 'What?', ajax, Café]\n---\nText.\n",
			"content/b.md":                   "---\ntitle: B\ntags: [C Sharp, ajax, plain-tag]\n---\n",
			"content/tags/c-sharp/_index.md": "---\ntitle: C Sharp\n---\n",
		},
		titles: map[string]string{"/tags/c/": "C", "/tags/c-sharp/": "C Sharp", "/de/tags/c/": "C#"},
	},
	{
		name: "rename the same term in the other language", kind: "rename_term", language: "de", taxonomy: "tags",
		terms: []string{"c#"}, into: []string{"C Sharp"},
		files: map[string]string{
			"content/a.de.md":                   "---\ntitle: A\ntags: [C Sharp, ajax]\n---\n",
			"content/tags/c-sharp/_index.de.md": "---\ntitle: C Sharp\naliases: [/tags/c/]\n---\n",
		},
		redirects: map[string]string{"/de/tags/c/": "/de/tags/c-sharp/"},
		titles:    map[string]string{"/de/tags/c-sharp/": "C Sharp"},
	},
	{
		name: "rename to a term that exists, at the same address", kind: "rename_term", language: "en", taxonomy: "tags",
		terms: []string{"c#"}, into: []string{"C"},
		files: map[string]string{
			"content/a.md":             "---\ntitle: A\ntags: [C, 'What?', ajax, Café]\n---\nText.\n",
			"content/b.md":             "---\ntitle: B\ntags: [C, ajax, plain-tag]\n---\n",
			"content/tags/c/_index.md": "---\ntitle: C\n---\n",
		},
		titles: map[string]string{"/tags/c/": "C"},
	},
	{
		name: "rename that keeps the slug", kind: "rename_term", language: "en", taxonomy: "tags",
		terms: []string{"plain-tag"}, into: []string{"PLAIN tag"},
		hugo2db: `UPDATE terms SET name = 'PLAIN tag' WHERE taxonomy = 'tags' AND slug = 'plain-tag'`,
		files:   map[string]string{"content/tags/plain-tag/_index.md": "---\ntitle: PLAIN tag\n---\n"},
		titles:  map[string]string{"/tags/plain-tag/": "PLAIN tag"},
	},
	{
		name: "rename to a name that needs quotes", kind: "rename_term", language: "en", taxonomy: "tags",
		terms: []string{"plain-tag"}, into: []string{`runat="server": yes`},
		files: map[string]string{
			"content/b.md":                               "---\ntitle: B\ntags: ['C#', ajax, 'runat=\"server\":-yes']\n---\n",
			"content/tags/plain-tag/_index.md":           gone,
			`content/tags/runat="server":-yes/_index.md`: "---\ntitle: 'runat=\"server\": yes'\naliases: [/tags/plain-tag/]\n---\n",
		},
		redirects: map[string]string{"/tags/plain-tag/": "/tags/runatserver-yes/"},
		titles:    map[string]string{"/tags/runatserver-yes/": `runat=&#34;server&#34;: yes`},
	},
	{
		name: "rename from an address with an accent", kind: "rename_term", language: "en", taxonomy: "tags",
		terms: []string{"café"}, into: []string{"Größe"},
		files: map[string]string{
			"content/a.md":                 "---\ntitle: A\ntags: [C, 'C#', 'What?', ajax, Größe]\n---\nText.\n",
			"content/tags/größe/_index.md": "---\ntitle: Größe\naliases: [/tags/café/]\n---\n",
		},
		redirects: map[string]string{"/tags/café/": "/tags/gr%C3%B6%C3%9Fe/"},
		titles:    map[string]string{"/tags/größe/": "Größe"},
	},
	{
		name: "merge", kind: "merge_terms", language: "en", taxonomy: "tags",
		terms: []string{"ajax", "what?"}, into: []string{"plain-tag"},
		files: map[string]string{
			"content/a.md":                     "---\ntitle: A\ntags: [C, 'C#', plain-tag, Café]\n---\nText.\n",
			"content/b.md":                     "---\ntitle: B\ntags: ['C#', plain-tag]\n---\n",
			"content/tags/ajax/_index.md":      gone,
			"content/tags/plain-tag/_index.md": "---\ntitle: Plain Tag\naliases: [/tags/old-ajax/, /tags/ajax/, /tags/what/]\n---\n",
		},
		redirects: map[string]string{"/tags/ajax/": "/tags/plain-tag/", "/tags/old-ajax/": "/tags/plain-tag/", "/tags/what/": "/tags/plain-tag/"},
		titles:    map[string]string{"/tags/plain-tag/": "Plain Tag", "/de/tags/ajax/": "Ajax auf Deutsch"},
	},
	{
		name: "split", kind: "split_term", language: "en", taxonomy: "tags",
		terms: []string{"ajax"}, into: []string{"Foo ONE", "Foo TWO"},
		hugo2db: `UPDATE terms SET new_slug = 'foo-one|foo-two', name = 'Foo ONE|Foo TWO' WHERE taxonomy = 'tags' AND slug = 'ajax'`,
		files: map[string]string{
			"content/a.md":                   "---\ntitle: A\ntags: [C, 'C#', 'What?', foo-one, foo-two, Café]\n---\nText.\n",
			"content/b.md":                   "---\ntitle: B\ntags: ['C#', foo-one, foo-two, plain-tag]\n---\n",
			"content/tags/ajax/_index.md":    gone,
			"content/tags/foo-one/_index.md": "---\ntitle: Foo ONE\naliases: [/tags/old-ajax/, /tags/ajax/]\n---\nAbout it.\n",
			"content/tags/foo-two/_index.md": "---\ntitle: Foo TWO\n---\n",
		},
		redirects: map[string]string{"/tags/ajax/": "/tags/foo-one/", "/tags/old-ajax/": "/tags/foo-one/"},
		titles:    map[string]string{"/tags/foo-one/": "Foo ONE", "/tags/foo-two/": "Foo TWO"},
	},
	{
		name: "split into a term that exists", kind: "split_term", language: "en", taxonomy: "tags",
		terms: []string{"what?"}, into: []string{"plain tag", "New"},
		files: map[string]string{
			"content/a.md":                     "---\ntitle: A\ntags: [C, 'C#', plain-tag, New, ajax, Café]\n---\nText.\n",
			"content/tags/plain-tag/_index.md": "---\ntitle: Plain Tag\naliases: [/tags/what/]\n---\n",
			"content/tags/new/_index.md":       "---\ntitle: New\n---\n",
		},
		redirects: map[string]string{"/tags/what/": "/tags/plain-tag/"},
		titles:    map[string]string{"/tags/plain-tag/": "Plain Tag", "/tags/new/": "New"},
	},
	{
		name: "removal, with a term to redirect to", kind: "remove_term", language: "en", taxonomy: "tags",
		terms: []string{"what?"}, into: []string{"plain-tag"},
		files: map[string]string{
			"content/a.md":                     "---\ntitle: A\ntags: [C, 'C#', ajax, Café]\n---\nText.\n",
			"content/tags/plain-tag/_index.md": "---\ntitle: Plain Tag\naliases: [/tags/what/]\n---\n",
		},
		redirects: map[string]string{"/tags/what/": "/tags/plain-tag/"},
	},
	{
		name: "move to another taxonomy", kind: "move_terms", language: "en", taxonomy: "categories",
		terms: []string{"news", "old-stuff"}, into: []string{"topics"},
		files: map[string]string{
			"content/c.md":                       "---\ntitle: C\ntopics: [News, Old Stuff]\n---\n",
			"content/topics/news/_index.md":      "---\ntitle: The News\naliases: [/categories/news/]\n---\n",
			"content/topics/old-stuff/_index.md": "---\ntitle: Old Stuff\naliases: [/categories/old-stuff/]\n---\n",
		},
		redirects: map[string]string{"/categories/news/": "/topics/news/", "/categories/old-stuff/": "/topics/old-stuff/"},
		titles:    map[string]string{"/topics/news/": "The News", "/topics/old-stuff/": "Old Stuff"},
	},
}

// after returns the files the case should leave.
func (c termCase) after() map[string]string {
	files := maps.Clone(termSite)
	maps.Copy(files, c.files)
	maps.DeleteFunc(files, func(_, text string) bool { return text == gone })
	return files
}

var redirectPage = regexp.MustCompile(`(?s)^<!DOCTYPE html>.*rel="canonical" href="https://terms\.test/sub([^"]*)"`)

// publish builds a site with Hugo and returns its pages by address, without
// the escapes.
func publish(t *testing.T, files map[string]string) map[string]string {
	t.Helper()
	dir, public := t.TempDir(), t.TempDir()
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
	cmd := exec.Command("hugo", "--destination", public, "--noBuildLock")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	pages := map[string]string{}
	err = fs.WalkDir(os.DirFS(public), ".", func(name string, e fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(name, "index.html") {
			return err
		}
		data, err := os.ReadFile(filepath.Join(public, name))
		pages["/"+strings.TrimSuffix(name, "index.html")] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return pages
}

// TestTermCasesAreRight has Hugo check the cases themselves: that every
// address there was still leads somewhere, to where the case says, and that no
// redirect took the place of a page. What the engine makes of the same edits
// is not tested here.
func TestTermCasesAreRight(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	before := publish(t, termSite)
	for _, tt := range termCases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pages := publish(t, tt.after())
			for _, address := range slices.Sorted(maps.Keys(before)) {
				page, exists := pages[address]
				want, moved := tt.redirects[address]
				found := redirectPage.FindStringSubmatch(page)
				wasPage := strings.HasPrefix(before[address], "LIVE")
				switch {
				case !exists:
					t.Errorf("%s leads nowhere", address)
				case moved && (found == nil || found[1] != want):
					t.Errorf("%s does not lead to %s: %s", address, want, page)
				case !moved && wasPage && !strings.HasPrefix(page, "LIVE"):
					t.Errorf("%s was replaced by: %s", address, page)
				}
			}
			for address, title := range tt.titles {
				if !strings.HasSuffix(pages[address], "["+title+"]") {
					t.Errorf("%s has the title of %q, want %s", address, pages[address], title)
				}
			}
		})
	}
}
