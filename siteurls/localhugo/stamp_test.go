package localhugo

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mikeschinkel/go-dt"
)

func TestStamp(t *testing.T) {
	needHugo(t)
	t.Parallel()
	theme := newSite(t, map[string]string{"layouts/all.html": "theme", "hugo.yaml": "params: {a: 1}\n"})
	dir := newSite(t, map[string]string{
		"hugo.yaml": "theme: linked\n", "config/_default/params.yaml": "a: 1\n", "layouts/all.html": "x", "data/d.yaml": "a: 1\n",
		"content/a.md": page, "static/a.txt": "x", "public/index.html": "x", "themes/other.txt": "x",
	})
	err := os.Symlink(theme, filepath.Join(dir, "themes", "linked"))
	if err != nil {
		t.Fatal(err)
	}
	stamp := func() string {
		t.Helper()
		stamp, err := Source{Dir: dt.DirPath(dir)}.Stamp(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return stamp
	}
	write := func(name, text string) {
		t.Helper()
		err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644)
		if err != nil {
			t.Fatal(err)
		}
	}
	last := stamp()
	if stamp() != last {
		t.Fatal("the stamp changes by itself")
	}
	for _, name := range []string{"public/index.html", "static/a.txt", "themes/other.txt", ".hugo_build.lock"} {
		write(name, "changed")
		if stamp() != last {
			t.Errorf("%s matters", name)
		}
	}
	for _, name := range []string{"config/_default/params.yaml", "layouts/all.html", "layouts/new.html", "data/d.yaml",
		"content/a.md", "themes/linked/layouts/all.html", "themes/linked/hugo.yaml", "hugo.yaml"} {
		// The theme stays, and then the config is broken.
		text := "a: 2\n"
		if name == "hugo.yaml" {
			text = "theme: [\n"
		}
		write(name, text)
		now := stamp()
		if now == last {
			t.Errorf("a change of %s is not noticed", name)
		}
		last = now
	}
	write("hugo.yaml", "theme: linked\n")
	if stamp() == last {
		t.Error("it is not noticed that the config is repaired")
	}
}
