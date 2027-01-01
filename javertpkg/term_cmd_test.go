package javertpkg

import (
	"database/sql"
	"maps"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/newclarity/javert/internal/testgit"
)

var termFiles = map[string]string{
	"hugo.yaml":                       "baseURL: https://ice.test/\ndisableKinds: [rss]\ntaxonomies: {flavour: flavours, mood: moods}\nlanguages: {en: {weight: 1}, de: {weight: 2}}\n",
	"layouts/all.html":                "x",
	"content/ice/a.md":                "---\ntitle: A\nflavours: [mint, Lime]\n---\nSee [mint](/flavours/mint/).\n",
	"content/ice/b.md":                "---\ntitle: B\nflavours: [Lime]\n---\n",
	"content/ice/b.de.md":             "---\ntitle: B\nflavours: [mint]\n---\n",
	"content/flavours/mint/_index.md": "---\ntitle: Fresh Mint\n---\n",
}

func newTermConsole(t *testing.T) *console {
	t.Helper()
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	dir := t.TempDir()
	r := testgit.New(t, dir)
	for name, text := range termFiles {
		r.Write(name, text)
	}
	r.Commit(9 * time.Hour)
	return newConsole(t, r, dir)
}

var planID = regexp.MustCompile(`javert change save (\w+) --site site`)

func TestTermCommands(t *testing.T) {
	t.Parallel()
	c := newTermConsole(t)
	original := c.tree()

	// The change is shown first, and is made only on a yes.
	text := c.ok("Rename \"Fresh Mint\" to \"Peppermint\" in flavours", "yes\n", "term", "rename", "flavours/mint", "--to", "Peppermint")
	for _, part := range []string{"changed  content/ice/a.md  (flavours, text)", "deleted  content/flavours/mint/_index.md",
		"created  content/flavours/peppermint/_index.md", "3 files", "Redirect: /flavours/mint/ leads to /flavours/peppermint/", "Done, as change 1."} {
		if !strings.Contains(text, part) {
			t.Errorf("%q is not in\n%s", part, text)
		}
	}
	if got := c.tree()["content/ice/a.md"]; got != "---\ntitle: A\nflavours: [peppermint, Lime]\n---\nSee [mint](/flavours/peppermint/).\n" {
		t.Errorf("the page is\n%s", got)
	}
	c.refused("nothing was changed", "no\n", "change", "undo", "1")
	c.ok("Done, as change 2.", "", "change", "undo", "1", "--yes")
	if !maps.Equal(c.tree(), original) {
		t.Error("the undo did not bring everything back")
	}
	c.refused("already undone", "", "change", "undo", "1", "--yes")

	undo := func(id string) {
		t.Helper()
		c.ok("Done", "", "change", "undo", id, "--yes")
		if !maps.Equal(c.tree(), original) {
			t.Errorf("after undoing %s the site is another", id)
		}
	}
	// By the name that readers see, and by the slug.
	c.ok("Merge", "", "term", "merge", "flavours/Fresh Mint", "--into", "flavours/lime", "--yes", "--reason", "one is enough")
	undo("3")
	c.ok("Split", "", "term", "split", "flavours/lime", "--into", "Key Lime", "--into", "Kaffir Lime", "--redirect-to", "Kaffir Lime", "--yes")
	undo("5")
	c.ok("/flavours/lime/ leads to /flavours/", "", "term", "remove", "flavours/lime", "-y")
	undo("7")
	c.ok("Remove", "", "term", "remove", "flavours/mint", "--language", "de", "--yes")
	if got := c.tree(); got["content/ice/a.md"] != original["content/ice/a.md"] || strings.Contains(got["content/ice/b.de.md"], "mint") {
		t.Error("the wrong language was changed")
	}
	undo("9")
	c.ok("Move", "", "term", "move", "flavours", "--to", "moods", "--term", "lime", "--yes")
	undo("11")
	c.ok("2 files", "", "page", "bulk-edit", "--with-term", "flavours/lime", "--language", "en", "--set", "rating=5", "--set", "note=a, b", "--archive",
		"--remove-term", "flavours/lime", "--yes")
	if got := c.tree()["content/ice/b.md"]; !strings.Contains(got, "rating: 5\n") || !strings.Contains(got, "note: a, b\n") || !strings.Contains(got, "archived: true\n") || strings.Contains(got, "Lime") {
		t.Errorf("the page is\n%s", got)
	}
	undo("13")
	c.ok("1 file\n", "", "page", "bulk-edit", "content/ice/b.md", "--unset", "title", "--yes")
	undo("15")

	list := c.ok("16 changes", "", "change", "list", "--limit", "3", "--offset", "12")
	if !strings.Contains(list, "undone") || strings.Count(list, "\n") != 6 {
		t.Errorf("the history is\n%s", list)
	}
}

func TestPlanNowAndSaveLater(t *testing.T) {
	t.Parallel()
	c := newTermConsole(t)
	original := c.tree()
	for _, words := range [][]string{{"term", "remove", "flavours/lime", "--plan-only"}, {"term", "remove", "flavours/lime"}} {
		// Without a flag, there is nobody to answer.
		text := c.ok("Nothing was changed.", "", words...)
		if !maps.Equal(c.tree(), original) {
			t.Fatal("a file was changed")
		}
		id := planID.FindStringSubmatch(text)
		if id == nil {
			t.Fatalf("no plan in\n%s", text)
		}
		c.ok("Done, as change", "yes\n", "change", "save", id[1])
		c.ok("That was done already", "", "change", "save", id[1])
		c.ok("Done", "", "change", "undo", map[bool]string{true: "1", false: "3"}[len(words) == 4], "--yes")
	}
	text := c.ok("Nothing was changed.", "", "term", "remove", "flavours/lime", "--plan-only")
	c.git.Write("content/ice/new.md", "---\ntitle: New\n---\n")
	c.refused("the site changed after this was worked out", "", "change", "save", planID.FindStringSubmatch(text)[1], "--yes")
	c.refused("no such plan", "", "change", "save", "NOSUCHPLAN", "--yes")
}

func TestSaveSQL(t *testing.T) {
	t.Parallel()
	c := newTermConsole(t)
	c.ok("Javert has not changed this site yet", "", "change", "list")
	found, err := filepath.Glob(filepath.Join(c.state, "*", "*.db"))
	if err != nil || len(found) != 1 {
		t.Fatalf("databases: %q, %v", found, err)
	}
	db, err := sql.Open("sqlite", found[0])
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(t.Context(), `UPDATE terms SET label = 'Lemon' WHERE slug = 'lime'`)
	if err != nil {
		t.Fatal(err)
	}
	err = db.Close()
	if err != nil {
		t.Fatal(err)
	}
	c.refused("`javert change save-sql` saves them", "", "term", "remove", "flavours/mint", "--yes")
	c.ok("Done, as change 1", "", "change", "save-sql", "--yes")
	if got := c.tree()["content/ice/b.md"]; got != "---\ntitle: B\nflavours: [Lemon]\n---\n" {
		t.Errorf("the page is\n%s", got)
	}
}

func TestTermCommandMistakes(t *testing.T) {
	t.Parallel()
	c := newTermConsole(t)
	original := c.tree()
	for _, tt := range []struct {
		want  string
		words []string
	}{
		{"write it as taxonomy/name", []string{"term", "remove", "mint"}},
		{"the site has no such term", []string{"term", "remove", "flavours/none"}},
		{"no such language", []string{"term", "remove", "flavours/mint", "--language", "fr"}},
		{"no such taxonomy", []string{"term", "move", "flavours", "--to", "colours"}},
		{"a term cannot have that name", []string{"term", "rename", "flavours/mint", "--to", "../x"}},
		{"say which pages", []string{"page", "bulk-edit", "--archive"}},
		{"say which pages", []string{"page", "bulk-edit", "content/ice/a.md", "--section", "ice", "--archive"}},
		{"no page is like that", []string{"page", "bulk-edit", "--section", "none", "--archive"}},
		{"it must be key=value", []string{"page", "bulk-edit", "--section", "ice", "--set", "x"}},
		{"published too long ago", []string{"page", "bulk-edit", "--section", "ice", "--set", "draft=true"}},
		{"no such change", []string{"change", "undo", "x"}},
		{"cannot be less than", []string{"change", "list", "--limit", "0"}},
	} {
		c.refused(tt.want, "yes\n", tt.words...)
	}
	c.git.Write("layouts/all.html", "{{ nonsense }}")
	c.refused("--no-redirects", "", "term", "remove", "flavours/lime", "--yes")
	c.git.Write("layouts/all.html", "x")
	if !maps.Equal(c.tree(), original) {
		t.Error("a mistake changed something")
	}
}
