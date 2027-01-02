package javertpkg

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/internal/owner"
	"github.com/newclarity/javert/internal/testgit"
	"github.com/newclarity/javert/internal/testsites"
	"github.com/newclarity/javert/sitefiles/localdir"
)

// console is a user at a terminal, with one site.
type console struct {
	t          *testing.T
	dir, state string
	git        testgit.Repo
	// isOwner is what the system says when it asks for the password.
	isOwner bool
	// asked counts how often it did.
	asked int
	// images is where Hugo keeps the images it makes.
	images string
}

func newConsole(t *testing.T, r testgit.Repo, dir string) *console {
	t.Helper()
	c := &console{t: t, dir: dir, git: r, state: filepath.Join(t.TempDir(), "state")}
	c.ok("Added", "", "site", "add", dir, "--name", "site")
	return c
}

// run runs a command, with input as what the user types.
func (c *console) run(input string, words ...string) (ok bool, text string) {
	c.t.Helper()
	var out output
	ctx := owner.With(c.t.Context(), func(context.Context, string) error {
		c.asked++
		if !c.isOwner {
			return owner.ErrNotConfirmed
		}
		return nil
	})
	code := Run(ctx, append(words, "--state-dir", c.state), dt.NewStdIO(&out, &out, strings.NewReader(input)))
	return code == 0, out.String()
}

func (c *console) ok(want, input string, words ...string) (text string) {
	c.t.Helper()
	ok, text := c.run(input, words...)
	if !ok || !strings.Contains(text, want) {
		c.t.Fatalf("javert %q: ok is %v, want %q in\n%s", words, ok, want, text)
	}
	return text
}

func (c *console) refused(want, input string, words ...string) {
	c.t.Helper()
	ok, text := c.run(input, words...)
	if ok || !strings.Contains(text, want) {
		c.t.Errorf("javert %q: ok is %v, want %q in\n%s", words, ok, want, text)
	}
}

func (c *console) tree() map[string]string {
	c.t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(c.dir, func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() && (name == filepath.Join(c.dir, ".javert/work") || e.Name() == ".git") {
			return fs.SkipDir
		}
		if !e.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(name)
		rel, _ := filepath.Rel(c.dir, name)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		c.t.Fatal(err)
	}
	return files
}

// wantTree checks that the site's folder is as it was.
func (c *console) wantTree(want map[string]string, when string) {
	c.t.Helper()
	got := c.tree()
	if maps.Equal(got, want) {
		return
	}
	for name := range want {
		if got[name] != want[name] {
			c.t.Errorf("%s: %s is different or gone", when, name)
		}
	}
	for name := range got {
		if _, there := want[name]; !there {
			c.t.Errorf("%s: %s is new", when, name)
		}
	}
}

// database returns the only database there is.
func (c *console) database() string {
	c.t.Helper()
	names, err := filepath.Glob(filepath.Join(c.state, "databases", "*.db"))
	if err != nil || len(names) != 1 {
		c.t.Fatalf("%q, %v", names, err)
	}
	return names[0]
}

// withEngine opens the site as a program does.
func (c *console) withEngine(do func(site *engine.Site) error) {
	c.t.Helper()
	store, err := localdir.Open(dt.DirPath(c.dir))
	if err != nil {
		c.t.Fatal(err)
	}
	site, err := engine.Open(c.t.Context(), engine.Options{Store: store, Database: dt.Filepath(c.database())})
	if err != nil {
		c.t.Fatal(err)
	}
	err = errors.Join(do(site), site.Close(), store.Close())
	if err != nil {
		c.t.Fatal(err)
	}
}

var changePattern = regexp.MustCompile(`\(change (\d+)\)`)

// undo takes back the change that a command reported.
func (c *console) undo(text string) {
	c.t.Helper()
	m := changePattern.FindStringSubmatch(text)
	if m == nil {
		c.t.Fatalf("no change in %s", text)
	}
	id, _ := strconv.ParseInt(m[1], 10, 64)
	c.withEngine(func(site *engine.Site) error {
		by := engine.By{Author: "Ann", Source: engine.Source{Kind: engine.SourceCommandLine}}
		history, err := site.History(c.t.Context())
		if err != nil {
			return err
		}
		o := &engine.Override{}
		for _, change := range history {
			o.Pages = append(o.Pages, change.Files...)
		}
		_, err = site.Undo(c.t.Context(), id, engine.UndoRequest{By: by, Reason: "Test", Override: o})
		return err
	})
}

func newIce(t *testing.T) *console {
	t.Helper()
	r := testgit.New(t, t.TempDir())
	for name, text := range map[string]string{
		"hugo.yaml":              "baseURL: https://ice.test/\ntitle: Ice\ntaxonomies: {flavour: flavours}\n",
		"content/_index.md":      "---\ntitle: Home\n---\n",
		"content/cone/index.md":  "---\ntitle: Cone\ndate: 2024-01-02\nflavours: [Mint]\n---\nText.\n",
		"content/cone/old.png":   "\x00old",
		"content/cream.md":       "---\ntitle: Cream\n---\n",
		"content/draft/index.md": "---\ntitle: Draft\ndraft: true\n---\n",
	} {
		r.Write(name, text)
	}
	r.Commit(9 * time.Hour)
	return newConsole(t, r, r.Dir)
}

func TestPageCommands(t *testing.T) {
	c := newIce(t)
	before := c.tree()
	c.ok("Cone", "", "page", "list")
	if text := c.ok("Draft", "", "page", "list", "--drafts"); strings.Contains(text, "Cone") {
		t.Errorf("not only drafts: %s", text)
	}
	if text := c.ok("These are 1 of 4", "", "page", "list", "--kind", "any", "--limit", "1", "--sort", "path"); !strings.Contains(text, "_index.md") {
		t.Errorf("one page: %s", text)
	}
	c.ok(`"total": 3`, "", "page", "list", "--json")
	c.refused("not something to sort by", "", "page", "list", "--sort", "size")
	c.ok("First published on", "", "page", "show", "content/cone/index.md")
	c.ok("Never published", "", "page", "show", "content/draft/index.md")
	c.ok(`"flavours"`, "", "page", "show", "content/cone/index.md", "--json")
	c.refused("no such page", "", "page", "show", "content/none.md")
	c.refused("no such page", "", "page", "show", "999")
	c.refused("no site has that name", "", "page", "list", "--site", "other")

	c.ok("a draft: content/cups/two-cups/index.md", "Hello.\n", "page", "create", "--title", "Two Cups", "--section", "cups",
		"--field", "rating=4", "--field", `size={"cm": 3}`, "--field", "note=a=b", "--term", "flavours=Mint", "--term", "flavours=Dark, bitter", "--body-file", "-")
	const file = "content/cups/two-cups/index.md"
	if got := c.tree()[file]; got != "---\ntitle: Two Cups\ndraft: true\nrating: 4\nsize:\n  cm: 3\nnote: a=b\nflavours:\n  - Mint\n  - Dark, bitter\n---\nHello.\n" {
		t.Errorf("created:\n%s", got)
	}
	c.refused("there already", "", "page", "create", "--title", "Two Cups", "--section", "cups")
	c.refused("either a draft or", "", "page", "edit", file, "--draft", "--publish")
	c.refused("key=value", "", "page", "edit", file, "--field", "x")
	c.refused("nothing to change", "", "page", "edit", file)
	c.ok("Saved", "", "page", "edit", file, "--title", "Cups", "--remove-field", "size", "--no-terms", "flavours", "--field", "note=")
	c.ok("has these values already", "", "page", "edit", file, "--title", "Cups")
	c.ok("Saved", "", "page", "archive", file)
	c.ok("Cups", "", "page", "list", "--archived")
	c.ok("Saved", "", "page", "unarchive", file)
	if got := c.tree()[file]; got != "---\ntitle: Cups\ndraft: true\nrating: 4\nnote: ''\n---\nHello.\n" && got != "---\ntitle: Cups\ndraft: true\nrating: 4\nnote: \"\"\n---\nHello.\n" {
		t.Errorf("edited:\n%s", got)
	}

	picture := filepath.Join(t.TempDir(), "cup.png")
	err := os.WriteFile(picture, []byte("\x00cup"), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	c.ok("no other files", "", "page", "file", "list", file)
	c.ok("Added cup.png", "", "page", "file", "put", file, picture)
	c.ok("Added big/cup.png", "", "page", "file", "put", file, picture, "--name", "big/cup.png")
	c.refused("use --replace", "", "page", "file", "put", file, picture)
	c.ok("Replaced", "", "page", "file", "put", file, picture, "--name", "big/cup.png", "--replace")
	c.ok("big/cup.png", "", "page", "file", "list", file)
	c.ok("\x00cup", "", "page", "file", "get", file, "cup.png", "--to", "-")
	copied := filepath.Join(t.TempDir(), "copy.png")
	c.ok("Wrote", "", "page", "file", "get", file, "cup.png", "--to", copied)
	c.refused("file exists", "", "page", "file", "get", file, "cup.png", "--to", copied)
	c.refused("", "", "page", "file", "get", file, "../../cream.md", "--to", "-")
	c.ok("Deleted cup.png", "", "page", "file", "delete", file, "cup.png")
	c.refused("too few", "", "page", "file", "delete", file)

	// Never published, so no password and no question about the URL.
	c.ok("Deleted", "A test\ndelete\n", "page", "delete", file)
	c.wantTree(before, "after deleting it")
	if c.asked != 0 {
		t.Error("the password was asked for")
	}
}

func TestDeleteOldPage(t *testing.T) {
	c := newIce(t)
	before := c.tree()
	const cone = "content/cone/index.md"
	flags := []string{"page", "delete", cone, "--reason", "Wrong", "--no-redirect", "--yes"}
	c.refused("not confirmed", "", flags...)
	c.refused("not confirmed", "", "page", "edit", cone, "--draft", "--reason", "Wrong", "--yes")
	c.wantTree(before, "without the password")
	c.isOwner = true
	c.refused("was not answered", "", "page", "delete", cone)
	c.refused("reason cannot be empty", "\n", "page", "delete", cone)
	c.refused(`"9" is not one of the answers`, "Why\n9\n", "page", "delete", cone)
	c.refused("nothing was changed", "Why\n3\nno\n", "page", "delete", cone)
	c.refused("only one of", "", append(flags, "--gone")...)
	c.refused("only regular pages", "", "page", "delete", "content/_index.md", "--reason", "x", "--yes")
	c.wantTree(before, "after refusals")

	text := c.ok("keeps its URL: javert page archive", "Wrong page\n3\ndelete\n", "page", "delete", cone)
	if c.tree()[cone] != "" || c.tree()["content/cone/old.png"] != "" {
		t.Error("the page is still there")
	}
	c.withEngine(func(site *engine.Site) error {
		history, err := site.History(t.Context())
		if err == nil && (history[0].Reason != "Wrong page" || history[0].By != engine.By{Author: "Ann Author", Source: engine.Source{Kind: engine.SourceCommandLine}} || history[0].Time.IsZero()) {
			t.Errorf("%+v", history[0])
		}
		return err
	})
	c.undo(text)
	c.wantTree(before, "after undoing it")

	text = c.ok("Saved", "Not ready\ndraft\n", "page", "edit", cone, "--draft")
	if !strings.Contains(c.tree()[cone], "draft: true") {
		t.Error("the page is no draft")
	}
	c.undo(text)
	c.wantTree(before, "after undoing the draft")
	if _, err := exec.LookPath("hugo"); err != nil {
		return
	}
	text = c.ok("Deleted", "Moved\n1\ncontent/cream.md\nyes\ndelete\n", "page", "delete", cone)
	if !strings.Contains(c.tree()["content/cream.md"], "- /cone/") {
		t.Errorf("no redirect:\n%s", c.tree()["content/cream.md"])
	}
	c.undo(text)
	text = c.ok("status 200", "Removed\n2\nyes\ndelete\n", "page", "delete", cone)
	if !strings.Contains(c.tree()[cone], "This page was removed.") {
		t.Errorf("no such page:\n%s", c.tree()[cone])
	}
	c.undo(text)
	c.wantTree(before, "after undoing all")

	// Back from what was learned after choosing, twice, with nothing lost.
	text = c.ok("Deleted", "Kept\n2\nback\n1\nback\n1\n999\ncontent/none.md\ncontent/draft/index.md\ncontent/cone/index.md\n\n"+
		filepath.Join(c.dir, "content/cream.md")+"\nback\n2\nwhat\nyes\ndelete\n", "page", "delete", cone)
	for _, want := range []string{"Please provide a reason for deleting this page.\nThis is kept in history. (Ctrl-C to cancel)\nReason:",
		"https://ice.test/cone/ will stop working", "404 (Not Found)", "id=999", "file=content/none.md", "it is a draft", "it is the page that is deleted",
		"will redirect to https://ice.test/cream/", "(Cream, content/cream.md)", `"what" is not one of the answers`, "1 other file in its folder"} {
		if !strings.Contains(text, want) {
			t.Errorf("want %q in\n%s", want, text)
		}
	}
	if strings.Count(text, "Reason:") != 1 || strings.Contains(c.tree()["content/cream.md"], "aliases") {
		t.Errorf("going back lost the reason, or left the redirect:\n%s", text)
	}
	c.undo(text)
	c.wantTree(before, "after going back")
}

func TestEditThatMovesAPage(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	c := newIce(t)
	before := c.tree()
	const cone = "content/cone/index.md"
	move := []string{"page", "edit", cone, "--field", "slug=waffle"}
	with := func(flags ...string) []string { return append(slices.Clone(move), flags...) }
	c.refused("--redirect or --no-redirect", "", move...)
	c.refused("only one of", "", with("--redirect", "--no-redirect")...)
	c.refused("not confirmed", "2\nyes\n", move...)
	c.refused("another page has that URL", "", "page", "edit", cone, "--field", "slug=cream", "--redirect")
	c.wantTree(before, "after refusals")

	text := c.ok("https://ice.test/cone/ redirects to https://ice.test/waffle/", "\n", move...)
	for _, want := range []string{"from  https://ice.test/cone/\n  to    https://ice.test/waffle/", "1  redirect to the new one (recommended)"} {
		if !strings.Contains(text, want) {
			t.Errorf("want %q in\n%s", want, text)
		}
	}
	if !strings.Contains(c.tree()[cone], "- /cone/") {
		t.Errorf("no redirect:\n%s", c.tree()[cone])
	}
	// Long after, an undo asks the same.
	c.withEngine(func(site *engine.Site) error {
		_, err := site.DB().ExecContext(t.Context(), `UPDATE changes SET saved_at = '2020-01-01T00:00:00Z'`)
		return err
	})
	c.isOwner = true
	c.refused("--redirect or --no-redirect", "", "change", "undo", "1")
	c.ok("Done", "1\nyes\n", "change", "undo", "1")
	if text := c.tree()[cone]; !strings.Contains(text, "- /waffle/") || strings.Contains(text, "slug") {
		t.Errorf("undone:\n%s", text)
	}
	c.ok("Done", "", "change", "undo", "2", "--yes")
	c.ok("Done", "2\nyes\nBack\nyes\n", "change", "undo", "1")
	c.wantTree(before, "after undoing it without a redirect")

	asked := c.asked
	text = c.ok("Saved", "2\nback\n2\nyes\nNobody read it\nbreak\n", move...)
	if c.asked != asked+1 || strings.Contains(c.tree()[cone], "aliases") || !strings.Contains(text, "https://ice.test/cone/ will return 404") {
		t.Errorf("without a redirect, asked %d times:\n%s", c.asked-asked, text)
	}
	c.undo(text)
	c.ok("Saved", "", with("--yes")...)
	c.ok("Done", "", "change", "undo", "7", "--yes")
	c.wantTree(before, "after undoing it at once")
	c.ok("because its expiry date would be in the past", "Old\nbreak\n", "page", "edit", "content/cream.md", "--field", "expiryDate=2020-01-01")
	c.ok("The page expires on 1 January 2099", "", "page", "edit", "content/draft/index.md", "--field", "expiryDate=2099-01-01T12:00:00Z")
	c.ok("Saved", "", "page", "edit", cone, "--field", "rating=5")

	// What Hugo fails on can still be repaired.
	c.git.Write("content/draft/index.md", "---\ntitle: Draft\ndate: never\n---\n")
	c.refused("Hugo could not be asked", "", move...)
	c.ok("Saved", "Repair\nbreak\n", with("--no-redirect")...)
}

func TestLegalRemovalAsks(t *testing.T) {
	c := newIce(t)
	before := c.tree()
	const cone = "content/cone/index.md"
	flags := []string{"page", "delete", cone, "--reason", "The law", "--no-redirect", "--yes"}
	both := append(slices.Clone(flags), "--erase-copy", "--erase-git-history")
	c.refused("not confirmed", "erase\nrewrite\n", both...)
	c.isOwner = true
	head := c.git.Git("rev-parse", "HEAD")
	// Each has to be agreed to by itself, and --yes is not enough.
	c.refused("was not answered", "", both...)
	c.refused("was not answered", "erase\n", both...)
	c.refused("nothing was changed", "erase\nyes\n", both...)
	c.refused("nothing was changed", "rewrite\nerase\n", both...)
	c.wantTree(before, "after refusals")
	if c.git.Git("rev-parse", "HEAD") != head {
		t.Error("the Git history changed")
	}
	text := c.ok("cannot be undone", "erase\n", append(slices.Clone(flags), "--erase-copy")...)
	if !strings.Contains(text, "until you publish it again") {
		t.Errorf("nothing says where else the page can be: %s", text)
	}
	if strings.Contains(text, "git push") || c.git.Git("rev-parse", "HEAD") != head {
		t.Error("the Git history changed, though nobody asked for that")
	}
}

// TestSitesFromTheCommandLine does every task on a copy of each real site.
func TestSitesFromTheCommandLine(t *testing.T) {
	const secret = "NobodyMayReadThisAnyMore"
	for _, site := range testsites.All(t) {
		t.Run(site.Name, func(t *testing.T) {
			t.Parallel()
			r, dir := cloneSite(t, site)
			c := newConsole(t, r, dir)
			original := c.tree()
			// Making them again takes most of the time, so they stay there.
			c.images = filepath.Join(testsites.Repo(t), ".work", "test-images", site.Name)

			c.ok("ID", "", "page", "list", "--kind", "any")
			c.ok("a draft", "", "page", "create", "--title", "Javert Test", "--section", "javert-test", "--field", "weight=3")
			const page = "content/javert-test/javert-test/index.md"
			c.ok("Never published", "", "page", "show", page)
			var taxonomy string
			c.withEngine(func(site *engine.Site) error {
				return site.DB().QueryRowContext(t.Context(), `SELECT coalesce(min(name), '') FROM taxonomies`).Scan(&taxonomy)
			})
			edit := []string{"page", "edit", page, "--title", "Edited", "--body-file", "-"}
			if taxonomy != "" {
				edit = append(edit, "--term", taxonomy+"=Javert Test")
			}
			c.ok("Saved", "Text "+secret+"\n", edit...)
			c.ok("Saved", "", "page", "archive", page)
			c.ok("Saved", "", "page", "unarchive", page)
			picture := filepath.Join(t.TempDir(), "picture.png")
			err := os.WriteFile(picture, []byte("\x00"+secret), 0o644)
			if err != nil {
				t.Fatal(err)
			}
			c.ok("Added", "", "page", "file", "put", page, picture)
			c.ok("picture.png", "", "page", "file", "list", page)
			c.ok(secret, "", "page", "file", "get", page, "picture.png", "--to", "-")
			c.ok("Deleted", "", "page", "file", "delete", page, "picture.png")
			text := c.ok("Deleted", "", "page", "delete", page, "--reason", "Test", "--yes")
			c.wantTree(original, "after deleting the draft")
			c.undo(text)
			c.ok("Edited", "", "page", "show", page)
			c.ok("Added", "", "page", "file", "put", page, picture)

			// The page is published, and that was long ago.
			c.ok("Saved", "", "page", "edit", page, "--publish")
			c.withEngine(func(site *engine.Site) error {
				_, err := site.DB().ExecContext(t.Context(), `UPDATE changes SET saved_at = '2020-01-01T00:00:00Z'`)
				return err
			})
			r.Commit(9 * time.Hour)
			bare := testgit.NewBare(t)
			branch := r.Git("branch", "--show-current")
			r.Git("remote", "add", "hub", bare.Dir)
			r.Git("push", "-q", "hub", branch, "--tags")
			published := c.tree()
			c.refused("not confirmed", "", "page", "delete", page, "--reason", "Test", "--no-redirect", "--yes")
			c.wantTree(published, "without the password")
			c.isOwner = true
			text = c.ok("Saved", "", "page", "edit", page, "--draft", "--reason", "Test", "--yes")
			c.undo(text)
			c.wantTree(published, "after undoing the draft")

			// Its URL can change if the old one redirects.
			text = c.ok("redirects to", "", "page", "edit", page, "--field", "slug=javert-moved", "--redirect")
			wantAtOldURL(t, c, page, page, "url=")
			c.undo(text)
			c.wantTree(published, "after undoing the move")
			c.isOwner = false
			c.refused("not confirmed", "", "page", "edit", page, "--field", "slug=javert-moved", "--no-redirect", "--reason", "Test")
			c.refused("not confirmed", "", "page", "edit", page, "--field", "expiryDate=2020-01-01", "--reason", "Test")
			c.isOwner = true
			c.wantTree(published, "after refusing to break the URL")

			c.ok("a live page", "", "page", "create", "--title", "Javert Heir", "--section", "javert-test", "--publish")
			const heir = "content/javert-test/javert-heir/index.md"
			withHeir := c.tree()
			text = c.ok("Deleted", "", "page", "delete", page, "--reason", "Test", "--redirect-to", heir, "--yes")
			wantAtOldURL(t, c, page, heir, "url=")
			c.undo(text)
			text = c.ok("Deleted", "", "page", "delete", page, "--reason", "Test", "--gone", "--yes")
			if !strings.Contains(c.tree()[page], "This page was removed.") {
				t.Error("nothing says that the page is gone")
			}
			c.undo(text)
			c.wantTree(withHeir, "after undoing the deletions")

			// Legal removal, with what the user has to do.
			text = c.ok("cannot be undone", "erase\nrewrite\n", "page", "delete", page, "--reason", "The law", "--no-redirect", "--yes",
				"--erase-copy", "--erase-git-history")
			if !strings.Contains(bare.Git("log", "--all", "--format=", "--name-only"), "javert-test/index.md") {
				t.Error("Javert pushed by itself")
			}
			ran := 0
			for line := range strings.Lines(text) {
				if command := strings.TrimSpace(line); strings.HasPrefix(command, "git ") {
					cmd := exec.Command("sh", "-c", command)
					cmd.Dir = dir
					out, err := cmd.CombinedOutput()
					if err != nil {
						t.Fatalf("%s: %v: %s", command, err, out)
					}
					ran++
				}
			}
			if ran < 3 {
				t.Errorf("only %d commands in %s", ran, text)
			}
			bare.Git("gc", "-q", "--prune=now")
			for name, repo := range map[string]testgit.Repo{"the site's": r, "the server's": bare} {
				if strings.Contains(repo.Git("cat-file", "--batch-all-objects", "--batch", "--unordered"), secret) {
					t.Errorf("the text is still in %s repository", name)
				}
			}
			for _, where := range []string{c.state, dir} {
				if found := grep(t, where, secret); len(found) > 0 {
					t.Errorf("the text is still in %q", found)
				}
			}
			c.ok("Deleted", "", "page", "delete", heir, "--reason", "Test", "--no-redirect", "--yes")
			c.wantTree(original, "at the end")
		})
	}
}

// cloneSite copies a site with its Git history. One without gets a new one.
func cloneSite(t *testing.T, site testsites.Site) (r testgit.Repo, dir string) {
	t.Helper()
	site.Need(t)
	fetched := filepath.Join(testsites.Repo(t), ".work", "test-sites")
	for root := site.Dir; root != fetched; root = filepath.Dir(root) {
		_, err := os.Stat(filepath.Join(root, ".git"))
		if err != nil {
			continue
		}
		r = testgit.Clone(t, root)
		rel, err := filepath.Rel(root, site.Dir)
		if err != nil {
			t.Fatal(err)
		}
		return r, filepath.Join(r.Dir, rel)
	}
	dir = site.Copy(t)
	r = testgit.New(t, dir)
	r.Commit(99 * time.Hour)
	return r, dir
}

// wantAtOldURL has Hugo build the site, and looks at where the page was.
func wantAtOldURL(t *testing.T, c *console, page, heir, part string) {
	t.Helper()
	public := filepath.Join(t.TempDir(), "public")
	cmd := exec.Command("hugo", "--quiet", "--noBuildLock", "--destination", public)
	cmd.Dir = c.dir
	// Hugo keeps the images it makes, which must not end up in the site.
	cmd.Env = append(os.Environ(), "HUGO_RESOURCEDIR="+c.images)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Logf("Hugo cannot build this site, so the old URL was not looked at: %v: %.300s", err, out)
		return
	}
	aliases := regexp.MustCompile(`- (/\S*)`).FindStringSubmatch(c.tree()[heir])
	if aliases == nil {
		t.Fatalf("no redirect in\n%s", c.tree()[heir])
	}
	data, err := os.ReadFile(filepath.Join(public, aliases[1], "index.html"))
	if err != nil || !strings.Contains(string(data), part) {
		t.Errorf("at %s, where %s was: %v, %s", aliases[1], page, err, data)
	}
}

// grep returns the files below dir that have a text in them.
func grep(t *testing.T, dir, text string) (found []string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(name string, e fs.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(name)
		if strings.Contains(string(data), text) {
			found = append(found, name)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}
