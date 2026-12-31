package localhugo

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHome(t *testing.T) {
	needHugo(t)
	dir := t.TempDir()
	for name, text := range map[string]string{
		"hugo.yaml": "baseURL: https://made.test/sub/\ntitle: Made\ndefaultContentLanguageInSubdir: true\ndefaultContentLanguage: en\n" +
			"module: {mounts: [{source: content, target: content}, {source: files, target: static/files}, {source: static, target: static}]}\n",
		"layouts/home.html": "{{ .Permalink }}|{{ range site.RegularPages }}{{ .Title }},{{ end }}",
		"layouts/page.html": "{{ errorf \"only the home page is made\" }}",
		"content/a.md":      "---\ntitle: Public\ndate: 2025-01-02\n---\n",
		"content/b.md":      "---\ntitle: Draft\ndraft: true\n---\n",
		"content/c.md":      "---\ntitle: Future\ndate: 2999-01-02\n---\n",
		"files/x/a.txt":     "mounted",
		"static/b.txt":      "static",
	} {
		name = filepath.Join(dir, name)
		err := os.MkdirAll(filepath.Dir(name), 0o700)
		if err == nil {
			err = os.WriteFile(name, []byte(text), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	h, err := newPreview(t, dir).Home(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	name, ok := h.Path()
	if !ok || name != "/sub/en/" {
		t.Fatalf("the home page is at %q, %v", name, ok)
	}
	for url, want := range map[string]string{
		name:                   "http://localhost:4321/sub/en/|Public,",
		"/sub/files/x/a.txt":   "mounted",
		"/sub/b.txt":           "static",
		"/sub/none.txt":        "Not Found 404 page not found\n",
		"/sub/../hugo.yaml":    "Not Found 404 page not found\n",
		"/sub/files/../b.html": "Not Found 404 page not found\n",
	} {
		if got := body(t, h, url); got != want {
			t.Errorf("%s: %q, want %q", url, got, want)
		}
	}
	_, err = os.Stat(filepath.Join(h.public(), "b.txt"))
	if err == nil {
		t.Error("static files are copied")
	}
	built := h.dir
	err = h.Stop()
	if err != nil {
		t.Error(err)
	}
	_, err = os.Stat(built)
	if err == nil {
		t.Error("the build is still there")
	}
	_, err = os.Stat(filepath.Join(dir, "public"))
	if err == nil {
		t.Error("Hugo wrote to the site")
	}
}
