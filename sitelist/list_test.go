package sitelist

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/userstate"
)

func newList(t *testing.T) *List {
	t.Helper()
	folder, err := userstate.Open(dt.DirPath(filepath.Join(t.TempDir(), "state")))
	if err != nil {
		t.Fatal(err)
	}
	return NewList(folder)
}

// newSite makes a folder with a Hugo config, or without if it is "".
func newSite(t *testing.T, name, config string) dt.DirPath {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	err := os.Mkdir(dir, 0o755)
	if err == nil && config != "" {
		err = os.WriteFile(filepath.Join(dir, "hugo.toml"), []byte(config), 0o644)
	}
	if err != nil {
		t.Fatal(err)
	}
	return dt.DirPath(dir)
}

func names(t *testing.T, l *List) (names []string) {
	t.Helper()
	sites, err := l.Sites()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sites {
		names = append(names, s.Name)
	}
	return names
}

func TestNames(t *testing.T) {
	for _, test := range []struct{ folder, config, given, want string }{
		{"a", "baseURL = 'https://WWW.Example.com:8080/sub/'", "", "www.example.com"},
		{"a", "baseURL = 'https://example.com/'", "mine", "mine"},
		{"My Site!", "title = 'no base URL'", "", "my-site"},
		{"my.site", "baseURL = '/'", "", "my.site"},
		{"my.site", "baseURL = 'https://ex ample/%zz'", "", "my.site"},
	} {
		site, err := newList(t).Add(t.Context(), newSite(t, test.folder, test.config), test.given)
		if err != nil || site.Name != test.want {
			t.Errorf("%+v: named %q, %v", test, site.Name, err)
		}
	}
	for _, bad := range []string{"a/b", "..", "A", "a b", "é", "a?b", "-a"} {
		_, err := newList(t).Add(t.Context(), newSite(t, "a", "title = 'a'"), bad)
		if !errors.Is(err, ErrInvalidName) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestAddRefuses(t *testing.T) {
	l := newList(t)
	one, two := newSite(t, "one", "baseURL = 'https://example.com/'"), newSite(t, "two", "baseURL = 'https://example.com/'")
	_, err := l.Add(t.Context(), one, "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = l.Add(t.Context(), two, "")
	if !errors.Is(err, ErrNameTaken) {
		t.Errorf("same name: %v", err)
	}
	link := filepath.Join(t.TempDir(), "link")
	err = os.Symlink(string(one), link)
	if err != nil {
		t.Fatal(err)
	}
	_, err = l.Add(t.Context(), dt.DirPath(link), "other")
	if !errors.Is(err, ErrListed) {
		t.Errorf("same folder: %v", err)
	}
	_, err = l.Add(t.Context(), newSite(t, "empty", ""), "")
	if err == nil {
		t.Error("a folder that is not a Hugo site was added")
	}
	_, err = l.Add(t.Context(), one+"/hugo.toml", "file")
	if err == nil {
		t.Error("a file was added")
	}
	_, err = l.Add(t.Context(), one+"/missing", "missing")
	if err == nil {
		t.Error("a missing folder was added")
	}
	if got := names(t, l); len(got) != 1 {
		t.Errorf("listed %q", got)
	}
}

func TestRemoveOnlyForgets(t *testing.T) {
	l := newList(t)
	dir := newSite(t, "one", "baseURL = 'https://example.com/'")
	site, err := l.Add(t.Context(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	database, err := l.Database(site)
	if err != nil {
		t.Fatal(err)
	}
	err = os.WriteFile(string(database), []byte("edits"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = l.Remove(site.Name)
	if err != nil || len(names(t, l)) != 0 {
		t.Errorf("listed %q, %v", names(t, l), err)
	}
	entries, err := os.ReadDir(string(dir))
	if err != nil || len(entries) != 1 {
		t.Errorf("the site's folder has %v, %v", entries, err)
	}
	_, err = l.Remove(site.Name)
	if !errors.Is(err, ErrNoSite) {
		t.Errorf("removed twice: %v", err)
	}
	// Edits that were not saved are there again, under any name.
	site, err = l.Add(t.Context(), dir, "again")
	if err != nil {
		t.Fatal(err)
	}
	again, err := l.Database(site)
	data, readErr := os.ReadFile(string(again))
	if err != nil || readErr != nil || string(data) != "edits" {
		t.Errorf("the database holds %q, %v, %v", data, err, readErr)
	}
}
