package localhugo

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/siteurls"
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
	cached := Source{Dir: dt.DirPath(dir), Modules: &ModuleCache{}}
	stamp := func() siteurls.Stamp {
		t.Helper()
		stamp, err := cached.Stamp(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		fresh, err := Source{Dir: dt.DirPath(dir)}.Stamp(t.Context())
		if err != nil || !maps.Equal(stamp, fresh) {
			t.Errorf("without the cache it differs: %v, %v", stamp.Changed(fresh), err)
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
	if !maps.Equal(stamp(), last) {
		t.Fatal("the stamp changes by itself")
	}
	for _, name := range []string{"public/index.html", "static/a.txt", "themes/other.txt", ".hugo_build.lock", "content/a.png"} {
		write(name, "changed")
		if !maps.Equal(stamp(), last) {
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
		if got := last.Changed(now); name != "hugo.yaml" && (len(got) != 1 || !strings.HasSuffix(got[0], filepath.Base(name))) {
			t.Errorf("after a change of %s: %v", name, got)
		}
		last = now
	}
	write("hugo.yaml", "theme: linked\n")
	if len(stamp()) == len(last) {
		t.Error("it is not noticed that the config is repaired")
	}
}
