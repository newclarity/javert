package pageedit

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/internal/testgit"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitefiles/localdir"
	"github.com/newclarity/javert/sitehistory/localgit"
	"github.com/newclarity/javert/sitequery"
	"github.com/newclarity/javert/siteurls/localhugo"
)

// iceSite has an odd setup on purpose: a base URL with a folder, languages
// that share a content folder, and taxonomies of its own.
var iceSite = map[string]string{
	"hugo.yaml": "baseURL: https://ice.test/sub/\ntitle: Ice\ncontentDir: texts\ntaxonomies: {flavour: flavours, mood: moods}\n" +
		"languages: {en: {weight: 1}, fr: {weight: 2}}\n",
	"texts/ice/_index.md":             "---\ntitle: Ice\n---\n",
	"texts/ice/cream.md":              "---\ntitle: Cream # sweet\nflavours: [Mint]\nrating: 5\n---\nText.\n",
	"texts/ice/cone/index.md":         "---\ntitle: Cone\naliases: [/older/, relative]\n---\nCone.\n",
	"texts/ice/cone/pictures/a.png":   "\x89PNG\x00\xff",
	"texts/ice/cone/recipe.md":        "---\ntitle: Recipe\n---\n",
	"texts/ice/pair/index.md":         "---\ntitle: Pair\n---\n",
	"texts/ice/pair/index.fr.md":      "---\ntitle: Paire\n---\n",
	"texts/ice/pair/shared.txt":       "Shared.",
	"texts/ice/cornet.fr.md":          "---\ntitle: Cornet\n---\n",
	"texts/ice/glace.fr.md":           "---\ntitle: Glace\n---\n",
	"texts/ice/taken/other/_index.md": "---\ntitle: Other\n---\n",
	"layouts/all.html":                "{{ .Title }}|{{ .Content }}",
}

type fixture struct {
	Editor
	t   *testing.T
	dir string
	git testgit.Repo
}

// newFixture makes the site. Everything in it was committed some time ago.
func newFixture(t *testing.T, ago time.Duration) *fixture {
	t.Helper()
	f := &fixture{t: t, dir: t.TempDir()}
	f.git = testgit.New(t, f.dir)
	for name, text := range iceSite {
		f.git.Write(name, text)
	}
	f.git.Commit(ago)
	store, err := localdir.Open(dt.DirPath(f.dir))
	if err != nil {
		t.Fatal(err)
	}
	site, err := engine.Open(t.Context(), engine.Options{Store: store, Database: dt.Filepath(filepath.Join(t.TempDir(), "site.db")),
		History: localgit.Source{Dir: dt.DirPath(f.dir)}, URLs: localhugo.Source{Dir: dt.DirPath(f.dir)}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		err := errors.Join(site.Close(), store.Close())
		if err != nil {
			t.Error(err)
		}
	})
	f.Editor = Editor{Site: site, Store: store, By: engine.By{Author: "Ann", Source: engine.Source{Kind: engine.SourceBrowser, ID: "1", Name: "Browser"}}}
	return f
}

func (f *fixture) page(file string) sitequery.PageDetail {
	f.t.Helper()
	page, err := f.pageAt(f.t.Context(), sitefiles.Path(file))
	if err != nil {
		f.t.Fatal(err)
	}
	return page
}

func (f *fixture) version(file string) sitefiles.Version {
	f.t.Helper()
	return sitefiles.Version(f.page(file).Version)
}

func (f *fixture) tree() map[string]string {
	f.t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(f.dir, func(name string, e fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case e.IsDir() && (name == filepath.Join(f.dir, ".javert/work") || slices.Contains([]string{".git", "public"}, e.Name())):
			return fs.SkipDir
		case !e.Type().IsRegular():
			return nil
		}
		data, err := os.ReadFile(name)
		rel, _ := filepath.Rel(f.dir, name)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return files
}

// wantTree checks what is in the site's folder. A text of "-" means no file.
func (f *fixture) wantTree(changed map[string]string) {
	f.t.Helper()
	want := maps.Clone(iceSite)
	maps.Copy(want, changed)
	maps.DeleteFunc(want, func(_, text string) bool { return text == "-" })
	got := f.tree()
	for _, name := range slices.Sorted(maps.Keys(want)) {
		if text, exists := got[name]; !exists || text != want[name] {
			f.t.Errorf("%s (exists: %v):\n%s\nwant:\n%s", name, exists, text, want[name])
		}
		delete(got, name)
	}
	for name := range got {
		f.t.Errorf("new file %s", name)
	}
}

func (f *fixture) undo(change int64) {
	f.t.Helper()
	_, err := f.Site.Undo(f.t.Context(), change, engine.UndoRequest{By: f.By})
	if err != nil {
		f.t.Fatal(err)
	}
}

func fieldsOf(t *testing.T, text string) (fields Fields) {
	t.Helper()
	err := json.Unmarshal([]byte(text), &fields)
	if err != nil {
		t.Fatal(err)
	}
	return fields
}

func TestCreate(t *testing.T) {
	const long = "One very long title that goes on and on until it is much longer than anybody would ever want the name of a folder to be"
	for name, tt := range map[string]struct {
		page New
		file string
		text string
	}{
		"slug from the title": {New{Section: "ice", Fields: fieldsOf(t, `{"title": "It's «Crème» & 2 more!"}`)},
			"texts/ice/its-crème-2-more/index.md", "---\ntitle: It's «Crème» & 2 more!\ndraft: true\n---\n"},
		"everything": {New{Section: "ice/deep", Slug: "Big", Single: true, Fields: fieldsOf(t, `{"zebra": [1, {"a": null}], "title": "Big", "draft": false, "gone": null, "date": "2024-05-06"}`),
			Terms: map[string][]string{"Flavours": {"Dark Chocolate", "mint", "Mint"}, "moods": {}}, Archived: true, Body: "Hello.\n"},
			"texts/ice/deep/Big.md", "---\nzebra:\n  - 1\n  - a: null\ntitle: Big\ndate: 2024-05-06\ndraft: false\narchived: true\nflavours:\n  - Dark Chocolate\n  - mint\n---\nHello.\n"},
		"another language":                      {New{Slug: "eau", Language: "FR", Format: "toml"}, "texts/eau/index.fr.md", "+++\ndraft = true\n+++\n"},
		"json, by path":                         {New{Path: "texts/x.markdown", Format: "json"}, "texts/x.markdown", "{\n  \"draft\": true\n}\n"},
		"translation":                           {New{Path: "texts/ice/cream.fr.md"}, "texts/ice/cream.fr.md", "---\ndraft: true\n---\n"},
		"in the same folder as its translation": {New{Path: "texts/ice/cone/index.fr.md"}, "texts/ice/cone/index.fr.md", "---\ndraft: true\n---\n"},
		"long title": {New{Fields: fieldsOf(t, `{"title": "`+long+`"}`)},
			"texts/one-very-long-title-that-goes-on-and-on-until-it-is-much-longer-than-anybody-would-ever-want-the/index.md", "---\ntitle: " + long + "\ndraft: true\n---\n"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, time.Hour)
			d, err := f.Create(t.Context(), tt.page)
			if err != nil {
				t.Fatal(err)
			}
			if d.Page == nil || d.Page.Path != tt.file || d.Change == 0 {
				t.Errorf("%+v", d)
			}
			f.wantTree(map[string]string{tt.file: tt.text})
			f.undo(d.Change)
			f.wantTree(nil)
		})
	}
}

func TestCreateRefused(t *testing.T) {
	f := newFixture(t, time.Hour)
	for name, tt := range map[string]struct {
		page New
		want error
	}{
		"no name":                      {New{Section: "ice"}, ErrInvalidName},
		"title without letters":        {New{Fields: fieldsOf(t, `{"title": "!?"}`)}, ErrInvalidName},
		"slug with a folder":           {New{Slug: "a/b"}, ErrInvalidName},
		"slug that is an index":        {New{Slug: "_index", Single: true}, ErrInvalidName},
		"hidden":                       {New{Slug: ".git"}, ErrInvalidName},
		"out of the site":              {New{Section: "../..", Slug: "x"}, ErrInvalidName},
		"absolute path":                {New{Path: "/etc/x.md"}, ErrInvalidName},
		"hidden path":                  {New{Path: "texts/.git/hooks.md"}, ErrInvalidName},
		"path and slug":                {New{Path: "texts/x.md", Slug: "x"}, ErrInvalidName},
		"path outside the content":     {New{Path: "layouts/x.md"}, engine.ErrNoPlace},
		"not a content file":           {New{Path: "texts/x.txt"}, engine.ErrNoPlace},
		"a section":                    {New{Path: "texts/new/_index.md"}, ErrInvalidName},
		"in another page's folder":     {New{Section: "ice/cone", Slug: "x"}, ErrInvalidName},
		"no such language":             {New{Slug: "x", Language: "de"}, engine.ErrNoLanguage},
		"exists":                       {New{Section: "ice", Slug: "cone"}, ErrExists},
		"exists in another case":       {New{Section: "ice", Slug: "CREAM", Single: true}, ErrExists},
		"exists as a file":             {New{Section: "ice", Slug: "cream"}, ErrExists},
		"exists as a folder":           {New{Section: "ice", Slug: "cone", Single: true}, ErrExists},
		"folder with other pages":      {New{Section: "ice", Slug: "taken"}, ErrExists},
		"no such taxonomy":             {New{Slug: "x", Terms: map[string][]string{"colours": {"red"}}}, ErrNoTaxonomy},
		"empty term":                   {New{Slug: "x", Terms: map[string][]string{"moods": {" "}}}, ErrInvalidField},
		"taxonomy as a field":          {New{Slug: "x", Fields: fieldsOf(t, `{"Moods": ["x"]}`)}, ErrInvalidField},
		"archived as a field":          {New{Slug: "x", Fields: fieldsOf(t, `{"archived": false}`)}, ErrInvalidField},
		"no such format":               {New{Slug: "x", Format: "org"}, ErrInvalidField},
		"key that cannot be written":   {New{Slug: "x", Fields: fieldsOf(t, `{"a: b": 1}`)}, ErrInvalidField},
		"null that TOML does not have": {New{Slug: "x", Format: "toml", Fields: fieldsOf(t, `{"a": [null]}`)}, ErrInvalidField},
	} {
		_, err := f.Create(t.Context(), tt.page)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", name, err, tt.want)
		}
	}
	f.wantTree(nil)
	for _, text := range []string{`{"a": 1, "A": 2}`, `[]`, `{"a": }`} {
		var fields Fields
		if json.Unmarshal([]byte(text), &fields) == nil {
			t.Errorf("%s was read", text)
		}
	}
}

func TestChange(t *testing.T) {
	const cream = "texts/ice/cream.md"
	body, archived := "New.\n", true
	for name, tt := range map[string]struct {
		change Change
		want   string
	}{
		"fields": {Change{Fields: fieldsOf(t, `{"Title": "Ice", "rating": null, "size": {"cm": 3}, "none": null}`)},
			"---\ntitle: Ice # sweet\nflavours: [Mint]\nsize:\n  cm: 3\n---\nText.\n"},
		"terms": {Change{Terms: map[string][]string{"flavours": {"Lime", "Mint"}, "moods": {"Very Happy"}}},
			"---\ntitle: Cream # sweet\nflavours: [Lime, Mint]\nrating: 5\nmoods:\n  - Very Happy\n---\nText.\n"},
		"no terms": {Change{Terms: map[string][]string{"flavours": {}}}, "---\ntitle: Cream # sweet\nrating: 5\n---\nText.\n"},
		"body":     {Change{Body: &body}, "---\ntitle: Cream # sweet\nflavours: [Mint]\nrating: 5\n---\nNew.\n"},
		"archived": {Change{Archived: &archived}, "---\ntitle: Cream # sweet\narchived: true\nflavours: [Mint]\nrating: 5\n---\nText.\n"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, 99*time.Hour)
			page := f.page(cream)
			d, err := f.Change(t.Context(), page.ID, sitefiles.Version(page.Version), tt.change)
			if err != nil {
				t.Fatal(err)
			}
			if d.Page == nil || d.Page.Version == page.Version || d.Page.ID != page.ID {
				t.Errorf("%+v", d)
			}
			f.wantTree(map[string]string{cream: tt.want})
			// The new version is the one to go on from; the old one is not.
			_, err = f.Change(t.Context(), page.ID, sitefiles.Version(page.Version), tt.change)
			if !errors.Is(err, engine.ErrStale) {
				t.Errorf("the old version: %v", err)
			}
			again, err := f.Change(t.Context(), page.ID, sitefiles.Version(d.Page.Version), tt.change)
			if err != nil || again.Change != 0 || again.Page == nil {
				t.Errorf("the same change again: %+v, %v", again, err)
			}
			f.undo(d.Change)
			f.wantTree(nil)
		})
	}
}

func TestChangeRefused(t *testing.T) {
	const cream = "texts/ice/cream.md"
	f := newFixture(t, 99*time.Hour)
	page := f.page(cream)
	for name, tt := range map[string]struct {
		change Change
		want   error
	}{
		"nothing":                           {Change{}, ErrNothingToSave},
		"draft":                             {Change{Fields: fieldsOf(t, `{"draft": true}`)}, engine.ErrWasPublished},
		"as text":                           {Change{Fields: fieldsOf(t, `{"draft": "true"}`)}, engine.ErrWasPublished},
		"no taxonomy":                       {Change{Terms: map[string][]string{"x": {"a"}}}, ErrNoTaxonomy},
		"bad key":                           {Change{Fields: fieldsOf(t, `{"": 1}`)}, ErrInvalidField},
		"override without the command line": {Change{Fields: fieldsOf(t, `{"draft": true}`), Permission: Permission{Reason: "x", Override: true}}, engine.ErrOverrideRefused},
	} {
		_, err := f.Change(t.Context(), page.ID, sitefiles.Version(page.Version), tt.change)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", name, err, tt.want)
		}
	}
	_, err := f.Change(t.Context(), 999, "x", Change{Fields: fieldsOf(t, `{"a": 1}`)})
	if !errors.Is(err, sitequery.ErrNotFound) {
		t.Errorf("no page: %v", err)
	}
	f.wantTree(nil)
	// Edited by hand since it was loaded, in another key.
	edited := strings.Replace(iceSite[cream], "rating: 5", "rating: 6", 1)
	f.git.Write(cream, edited)
	_, err = f.Change(t.Context(), page.ID, sitefiles.Version(page.Version), Change{Fields: fieldsOf(t, `{"title": "T"}`)})
	if !errors.Is(err, engine.ErrStale) {
		t.Errorf("edited by hand: %v", err)
	}
	f.wantTree(map[string]string{cream: edited})
}

func TestFiles(t *testing.T) {
	const cone = "texts/ice/cone/index.md"
	ctx := t.Context()
	f := newFixture(t, 99*time.Hour)
	id := f.page(cone).ID
	names := func() (names []string) {
		files, err := f.Files(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			names = append(names, file.Name)
		}
		return names
	}
	if got := names(); !slices.Equal(got, []string{"pictures/a.png", "recipe.md"}) {
		t.Errorf("files: %q", got)
	}
	file, data, err := f.ReadFile(ctx, id, "pictures/a.png")
	if err != nil || string(data) != iceSite["texts/ice/cone/pictures/a.png"] || file.Size != len(data) {
		t.Errorf("%+v, %q, %v", file, data, err)
	}
	none, other := sitefiles.NoFile, sitefiles.Version("other")
	change, created, err := f.PutFile(ctx, id, "pictures/new.bin", []byte("\x00\x01"), &none)
	if err != nil || !created || change == 0 {
		t.Errorf("new: %d, %v, %v", change, created, err)
	}
	replaced, created, err := f.PutFile(ctx, id, "pictures/a.png", []byte("new"), &file.Version)
	if err != nil || created {
		t.Errorf("replaced: %v, %v", created, err)
	}
	removed, err := f.RemoveFile(ctx, id, "recipe.md", nil)
	if err != nil {
		t.Error(err)
	}
	f.wantTree(map[string]string{"texts/ice/cone/pictures/new.bin": "\x00\x01", "texts/ice/cone/pictures/a.png": "new", "texts/ice/cone/recipe.md": "-"})
	for _, version := range []*sitefiles.Version{&none, &other} {
		_, _, err = f.PutFile(ctx, id, "pictures/a.png", []byte("x"), version)
		_, removeErr := f.RemoveFile(ctx, id, "pictures/a.png", version)
		if !errors.Is(err, engine.ErrStale) || !errors.Is(removeErr, engine.ErrStale) {
			t.Errorf("version %q: %v, %v", *version, err, removeErr)
		}
	}
	for _, change := range []int64{removed, replaced, change} {
		f.undo(change)
	}
	f.wantTree(nil)
}

// TestFileNames tries to get out of a page's folder, and to its own file.
func TestFileNames(t *testing.T) {
	ctx := t.Context()
	f := newFixture(t, time.Hour)
	page := f.page("texts/ice/cone/index.md")
	secret := filepath.Join(t.TempDir(), "secret.txt")
	err := os.WriteFile(secret, []byte("secret"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]string{"out.txt": secret, "outside": filepath.Dir(secret), "inside": "../../../layouts", "same.md": "index.md"} {
		err := os.Symlink(to, filepath.Join(f.dir, "texts/ice/cone", name))
		if err != nil {
			t.Skip("no links here:", err)
		}
	}
	for _, name := range []string{"", ".", "..", "../cream.md", "pictures/../../cream.md", "/etc/passwd", "a//b", "a/", ".htaccess", "pictures/.git/config",
		`..\x`, "a\x00b", "a\nb", "c:x", "index.md", "INDEX.md", "_index.md", "index.fr.md", "Index.HTML", "sub/index.md",
		"out.txt", "outside/secret.txt", "outside/new.txt", "inside/all.html", "inside/new.html", "same.md", strings.Repeat("x", 300)} {
		_, _, readErr := f.ReadFile(ctx, page.ID, name)
		_, _, putErr := f.PutFile(ctx, page.ID, name, []byte("x"), nil)
		_, removeErr := f.RemoveFile(ctx, page.ID, name, nil)
		if readErr == nil || putErr == nil || removeErr == nil {
			t.Errorf("%q: %v, %v, %v", name, readErr, putErr, removeErr)
		}
	}
	_, _, err = f.PutFile(ctx, page.ID, "Recipe.MD", nil, nil)
	if !errors.Is(err, ErrExists) {
		t.Errorf("another case: %v", err)
	}
	_, _, err = f.PutFile(ctx, page.ID, "big", make([]byte, MaxFile+1), nil)
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("large: %v", err)
	}
	for _, file := range []string{"texts/ice/cream.md", "texts/ice/_index.md", "texts/ice/cone/recipe.md"} {
		id := f.page(file).ID
		files, err := f.Files(ctx, id)
		_, _, putErr := f.PutFile(ctx, id, "x.txt", nil, nil)
		if err != nil || len(files) != 0 || !errors.Is(putErr, ErrNoFolder) {
			t.Errorf("%s: %v, %v, %v", file, files, err, putErr)
		}
	}
	data, err := os.ReadFile(secret)
	if err != nil || string(data) != "secret" {
		t.Errorf("%q, %v", data, err)
	}
	f.wantTree(nil)
}

func TestDelete(t *testing.T) {
	folder := map[string]string{"texts/ice/cone/index.md": "-", "texts/ice/cone/pictures/a.png": "-", "texts/ice/cone/recipe.md": "-"}
	for file, gone := range map[string]map[string]string{
		"texts/ice/cone/index.md":    folder,
		"texts/ice/cream.md":         {"texts/ice/cream.md": "-"},
		"texts/ice/pair/index.fr.md": {"texts/ice/pair/index.fr.md": "-"},
		"texts/ice/pair/index.md":    {"texts/ice/pair/index.md": "-"},
	} {
		t.Run(file, func(t *testing.T) {
			f := newFixture(t, time.Hour)
			d, err := f.Delete(t.Context(), f.page(file).ID, f.version(file), Removal{Permission: Permission{Reason: "Why"}})
			if err != nil {
				t.Fatal(err)
			}
			f.wantTree(gone)
			f.undo(d.Change)
			f.wantTree(nil)
		})
	}
}

func TestDeleteRefused(t *testing.T) {
	f := newFixture(t, 5*time.Hour)
	for file, want := range map[string]error{"texts/ice/_index.md": ErrNotDeletable, "texts/ice/cone/recipe.md": ErrNotDeletable, "texts/ice/cream.md": engine.ErrWasPublished} {
		_, err := f.Delete(t.Context(), f.page(file).ID, f.version(file), Removal{})
		if !errors.Is(err, want) {
			t.Errorf("%s: %v", file, err)
		}
	}
	page := f.page("texts/ice/cream.md")
	_, err := f.Delete(t.Context(), page.ID, "old", Removal{})
	if !errors.Is(err, engine.ErrStale) {
		t.Errorf("old version: %v", err)
	}
	f.wantTree(nil)
	f.By.Source = engine.Source{Kind: engine.SourceCommandLine}
	d, err := f.Delete(t.Context(), page.ID, sitefiles.Version(page.Version), Removal{Permission: Permission{Reason: "Why", Override: true}})
	if err != nil {
		t.Fatal(err)
	}
	history, err := f.Site.History(t.Context())
	if err != nil || history[0].ID != d.Change || history[0].Reason != "Why" || history[0].By != f.By {
		t.Errorf("%+v, %v", history, err)
	}
}

func TestMayTakeDown(t *testing.T) {
	recent, old := newFixture(t, time.Hour), newFixture(t, 5*time.Hour)
	for _, tt := range []struct {
		f                 *fixture
		file              string
		remove, draft     error
		until, untilDraft bool
	}{
		{recent, "texts/ice/cream.md", nil, nil, true, true},
		{recent, "texts/ice/_index.md", ErrNotDeletable, nil, false, true},
		{old, "texts/ice/cream.md", engine.ErrWasPublished, engine.ErrWasPublished, false, false},
		{old, "texts/ice/_index.md", ErrNotDeletable, engine.ErrWasPublished, false, false},
		{old, "texts/ice/cone/recipe.md", ErrNotDeletable, nil, false, false},
	} {
		a, err := tt.f.MayTakeDown(t.Context(), tt.f.page(tt.file))
		if err != nil || !errors.Is(a.Delete.Err, tt.remove) || !errors.Is(a.MakeDraft.Err, tt.draft) ||
			a.Delete.Until.IsZero() == tt.until || a.MakeDraft.Until.IsZero() == tt.untilDraft {
			t.Errorf("%s: %+v, %v", tt.file, a, err)
		}
	}
}

// TestOldURLs has Hugo build the site after a page was deleted, and looks for
// what is at its old URL.
func TestOldURLs(t *testing.T) {
	for name, tt := range map[string]struct {
		file, target string
		gone         bool
		// want has a part of what is at each address.
		want map[string]string
	}{
		"redirect": {"texts/ice/cone/index.md", "texts/ice/cream.md", false,
			map[string]string{"ice/cone": "url=https://ice.test/sub/ice/cream/", "older": "url=https://ice.test/sub/ice/cream/"}},
		"redirect in another language": {"texts/ice/cornet.fr.md", "texts/ice/glace.fr.md", false,
			map[string]string{"fr/ice/cornet": "url=https://ice.test/sub/fr/ice/glace/"}},
		"gone":                     {"texts/ice/cone/index.md", "", true, map[string]string{"ice/cone": "Page removed|<p>This page was removed.</p>"}},
		"gone in another language": {"texts/ice/cornet.fr.md", "", true, map[string]string{"fr/ice/cornet": "Page removed|<p>This page was removed.</p>"}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := exec.LookPath("hugo"); err != nil {
				t.Skip("no Hugo here")
			}
			f := newFixture(t, time.Hour)
			r := Removal{Gone: tt.gone}
			if tt.target != "" {
				r.RedirectTo = f.page(tt.target).ID
			}
			_, err := f.Delete(t.Context(), f.page(tt.file).ID, f.version(tt.file), r)
			if !errors.Is(err, sitequery.ErrURLsUnknown) {
				t.Errorf("before asking Hugo: %v", err)
			}
			err = f.Site.LoadURLs(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			d, err := f.Delete(t.Context(), f.page(tt.file).ID, f.version(tt.file), r)
			if err != nil {
				t.Fatal(err)
			}
			public := filepath.Join(t.TempDir(), "public")
			cmd := exec.Command("hugo", "--quiet", "--noBuildLock", "--destination", public)
			cmd.Dir = f.dir
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			for address, part := range tt.want {
				data, err := os.ReadFile(filepath.Join(public, address, "index.html"))
				if err != nil || !strings.Contains(string(data), part) {
					t.Errorf("%s: %v, %s", address, err, data)
				}
			}
			f.undo(d.Change)
			f.wantTree(nil)
		})
	}
}

func TestBadRedirects(t *testing.T) {
	if _, err := exec.LookPath("hugo"); err != nil {
		t.Skip("no Hugo here")
	}
	const cone = "texts/ice/cone/index.md"
	f := newFixture(t, time.Hour)
	d, err := f.Create(t.Context(), New{Slug: "draft"})
	if err != nil {
		t.Fatal(err)
	}
	err = f.Site.LoadURLs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	id := func(file string) int64 { return f.page(file).ID }
	for name, r := range map[string]Removal{
		"to itself":       {RedirectTo: id(cone)},
		"to its own file": {RedirectTo: id("texts/ice/cone/recipe.md")},
		"other language":  {RedirectTo: id("texts/ice/glace.fr.md")},
		"to a draft":      {RedirectTo: d.Page.ID},
		"both":            {Gone: true, RedirectTo: id("texts/ice/cream.md")},
	} {
		_, err := f.Delete(t.Context(), id(cone), f.version(cone), r)
		if !errors.Is(err, ErrBadRedirect) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err = f.Delete(t.Context(), id(cone), f.version(cone), Removal{RedirectTo: 999})
	if !errors.Is(err, sitequery.ErrNotFound) {
		t.Errorf("to nothing: %v", err)
	}
	f.undo(d.Change)
	f.wantTree(nil)
}
