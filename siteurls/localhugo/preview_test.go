package localhugo

import (
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"
)

// shower is what a Server and a Once have in common.
type shower interface {
	http.Handler
	Holds(file string) bool
	Stop() error
}

const previewLayout = "{{ .Title }}|{{ .Content | plainify | strings.TrimSpace }}|{{ .Permalink }}"

func draftOf(file, title string, revision int64) Draft {
	return Draft{File: file, Text: []byte("---\ntitle: " + title + "\n---\nText of " + title + "\n"), Revision: revision}
}

// body returns what a browser would get at url.
func body(t *testing.T, from http.Handler, url string) (text string) {
	t.Helper()
	w := httptest.NewRecorder()
	from.ServeHTTP(w, httptest.NewRequest("GET", url, nil))
	data, err := io.ReadAll(w.Result().Body)
	if err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusOK {
		text = http.StatusText(w.Code) + " "
	}
	return text + string(data)
}

func newPreview(t *testing.T, dir string) Preview {
	t.Helper()
	return Preview{Source: Source{Dir: dt.DirPath(dir)}, Work: dt.DirPath(filepath.Join(t.TempDir(), "work")), Host: "http://localhost:4321"}
}

func stop(t *testing.T, s shower) {
	t.Helper()
	err := s.Stop()
	if err != nil {
		t.Error(err)
	}
}

func TestPreviewOfAnySite(t *testing.T) {
	needHugo(t)
	const old = "---\ntitle: Old\n---\nOld text\n"
	for _, tt := range []struct {
		name, config, file, url string
		more                    map[string]string
	}{
		{"plain", "", "content/a.md", "/a/", nil},
		{"a name with odd characters", "", "content/My [Post] {1}.md", "/my-post-1/", nil},
		{"a bundle", "", "content/posts/b/index.md", "/posts/b/", map[string]string{"content/posts/b/other.md": old}},
		{"a section", "", "content/posts/_index.md", "/posts/", nil},
		{"the home page", "", "content/_index.md", "/", nil},
		{"a term", "", "content/tags/x/_index.md", "/tags/x/", nil},
		{"a base path", "baseURL: https://x.test/sub/dir/\n", "content/a.md", "/sub/dir/a/", nil},
		{"ugly URLs", "uglyURLs: true\n", "content/a.md", "/a.html", nil},
		{"permalinks", "permalinks: {page: {posts: '/:slug/x/'}}\n", "content/posts/a.md", "/new-2/x/", nil},
		{"minified", "minify: {minifyOutput: true}\n", "content/a.md", "/a/", nil},
		{"segments of its own", "segments: {s: {includes: [{kind: home}]}}\nrenderSegments: [s]\n", "content/a.md", "/a/", nil},
		{"a content folder of its own", "contentDir: texts\n", "texts/a.md", "/a/", nil},
		{"languages by file name", "languages: {en: {weight: 1}, fr: {weight: 2}}\n", "content/a.fr.md", "/fr/a/", map[string]string{"content/a.md": old}},
		{"the first language, beside another", "languages: {en: {weight: 1}, fr: {weight: 2}}\n", "content/a.md", "/a/", map[string]string{"content/a.fr.md": old}},
		{"languages by folder", "languages: {en: {weight: 1, contentDir: content/en}, fr: {weight: 2, contentDir: content/fr}}\n", "content/fr/a.md", "/fr/a/", map[string]string{"content/en/a.md": old}},
		{"every language in a subfolder", "baseURL: https://x.test/s/\ndefaultContentLanguageInSubdir: true\nlanguages: {en: {weight: 1}, fr: {weight: 2}}\n", "content/a.md", "/s/en/a/", nil},
		{"mounts", "module: {mounts: [{source: content, target: content}, {source: extra/in, target: content/more}]}\n", "extra/in/a.md", "/more/a/", nil},
		{"one file mounted", "module: {mounts: [{source: content, target: content}, {source: one.md, target: content/single.md}]}\n", "one.md", "/single/", nil},
		{"a theme", "theme: plain\n", "content/a.md", "/a/", map[string]string{"themes/plain/layouts/_partials/x.html": "x"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{"hugo.yaml": tt.config, "layouts/all.html": previewLayout, "content/z.md": old, tt.file: old}
			maps.Copy(files, tt.more)
			dir := newSite(t, files)
			before := tree(t, dir)
			p := newPreview(t, dir)
			for name, begin := range map[string]func(Draft) (shower, map[string]Shown, error){
				"server": func(d Draft) (shower, map[string]Shown, error) { return p.Serve(t.Context(), []Draft{d}) },
				"once":   func(d Draft) (shower, map[string]Shown, error) { return p.Once(t.Context(), []Draft{d}) },
			} {
				s, shown, err := begin(draftOf(tt.file, "New 2", 7))
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if shown[tt.file] != (Shown{Revision: 7, URL: tt.url}) {
					t.Errorf("%s: shown %+v", name, shown)
				}
				if got := body(t, s, tt.url); got != "New 2|Text of New 2|http://localhost:4321"+tt.url {
					t.Errorf("%s: %s", name, got)
				}
				if !s.Holds(tt.file) || s.Holds("content/z.md") {
					t.Errorf("%s: the wrong files are held", name)
				}
				stop(t, s)
			}
			if !maps.Equal(tree(t, dir), before) {
				t.Errorf("the site changed: %v", slices.Sorted(maps.Keys(tree(t, dir))))
			}
		})
	}
}

func TestServerRefreshes(t *testing.T) {
	needHugo(t)
	const a, b = "content/a.md", "content/b/index.md"
	files := map[string]string{"hugo.yaml": "", "layouts/all.html": previewLayout, a: "---\ntitle: A\n---\n", b: "---\ntitle: B\n---\n",
		"content/b/picture.txt": "old picture", "static/still.txt": "old still"}
	dir := newSite(t, files)
	p := newPreview(t, dir)
	s, _, err := p.Serve(t.Context(), []Draft{draftOf(a, "A1", 1), draftOf(b, "B1", 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer stop(t, s)
	before := tree(t, dir)
	shown, err := s.Refresh(t.Context(), []Draft{draftOf(a, "A2", 2)})
	if err != nil || shown[a].Revision != 2 || shown[b].Revision != 1 || !strings.HasPrefix(body(t, s, "/a/"), "A2|") {
		t.Errorf("refreshed: %+v, %v, %s", shown, err, body(t, s, "/a/"))
	}
	// A draft that Hugo cannot build leaves the last good one.
	broken := draftOf(a, "A3", 3)
	broken.Text = append(broken.Text, "{{< nothing >}}"...)
	shown, err = s.Refresh(t.Context(), []Draft{broken})
	if !errors.Is(err, ErrRunning) || !strings.Contains(Message(err), `"content/a.md:5:1"`) || !strings.Contains(Message(err), `shortcode "nothing" not found`) || shown[a].Revision != 2 {
		t.Errorf("broken: %+v, %v", shown, err)
	}
	if got := body(t, s, "/a/"); !strings.HasPrefix(got, "A2|") {
		t.Errorf("the last good preview is gone: %s", got)
	}
	sound, err := s.Restore([]Draft{draftOf(a, "A2", 2)})
	if err != nil || !sound {
		t.Errorf("restored: %v, %v", sound, err)
	}
	shown, err = s.Refresh(t.Context(), []Draft{draftOf(b, "B2", 2)})
	if err != nil || shown[b].Revision != 2 {
		t.Errorf("another draft after it: %+v, %v", shown, err)
	}
	if !maps.Equal(tree(t, dir), before) {
		t.Error("the site changed")
	}
	// Files of the site that change while the server runs, under one name.
	for url, file := range map[string]string{"/b/picture.txt": "content/b/picture.txt", "/still.txt": "static/still.txt"} {
		if got := body(t, s, url); !strings.HasPrefix(got, "old ") {
			t.Errorf("%s before: %s", url, got)
		}
		err = os.WriteFile(filepath.Join(dir, file), []byte("new one"), 0o644)
		if err != nil {
			t.Fatal(err)
		}
		waitUntil(t, url+" is new", func() bool { return body(t, s, url) == "new one" })
	}
	// Without its draft, the page is the site's own again.
	err = s.Remove(a)
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the draft is gone", func() bool { return strings.HasPrefix(body(t, s, "/a/"), "A||") })
	// The server ends.
	err = s.command.Process.Kill()
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Refresh(t.Context(), []Draft{draftOf(b, "B3", 3)})
	if !errors.Is(err, ErrStopped) {
		t.Errorf("after the end: %v", err)
	}
}

func waitUntil(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if is() {
			return
		}
	}
	t.Errorf("waited too long until %s", what)
}

func TestOnceKeepsTheLastGoodPage(t *testing.T) {
	needHugo(t)
	const a = "content/a.md"
	dir := newSite(t, map[string]string{"hugo.yaml": "", "layouts/all.html": "{{ .Title }}{{ if eq .Title \"Bad\" }}{{ .Nothing }}{{ end }}", a: "---\ntitle: A\n---\n"})
	o, _, err := newPreview(t, dir).Once(t.Context(), []Draft{draftOf(a, "Good", 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer stop(t, o)
	_, err = o.Refresh(t.Context(), []Draft{draftOf(a, "Bad", 2)})
	if !errors.Is(err, ErrRunning) || !strings.Contains(err.Error(), "Nothing") || body(t, o, "/a/") != "Good" {
		t.Errorf("%v, %s", err, body(t, o, "/a/"))
	}
	shown, err := o.Refresh(t.Context(), []Draft{draftOf(a, "Fixed", 3)})
	if err != nil || shown[a].Revision != 3 || body(t, o, "/a/") != "Fixed" {
		t.Errorf("%+v, %v, %s", shown, err, body(t, o, "/a/"))
	}
}

func TestPagesWithoutAPreview(t *testing.T) {
	needHugo(t)
	dir := newSite(t, map[string]string{"hugo.yaml": "", "layouts/all.html": "x", "content/a.md": "x\n"})
	never := Draft{File: "content/a.md", Revision: 1, Text: []byte("---\nbuild: {render: never}\n---\n")}
	link := Draft{File: "content/a.md", Revision: 1, Text: []byte("---\nbuild: {render: link}\n---\n")}
	for _, d := range []Draft{never, link} {
		o, shown, err := newPreview(t, dir).Once(t.Context(), []Draft{d})
		if err != nil || shown[d.File] != (Shown{Revision: 1}) {
			t.Fatalf("%+v, %v", shown, err)
		}
		stop(t, o)
	}
	_, _, err := newPreview(t, dir).Once(t.Context(), []Draft{draftOf("data/a.md", "X", 1)})
	if !errors.Is(err, ErrNotContent) {
		t.Errorf("not content: %v", err)
	}
	dir = newSite(t, map[string]string{"hugo.yaml": "languages: {en: {baseURL: 'https://a.test/'}, fr: {baseURL: 'https://b.test/'}}\n", "layouts/all.html": "x", "content/a.md": "x\n"})
	for name, begin := range map[string]func(p Preview, d []Draft) error{
		"server": func(p Preview, d []Draft) error { _, _, err := p.Serve(t.Context(), d); return err },
		"once":   func(p Preview, d []Draft) error { _, _, err := p.Once(t.Context(), d); return err },
	} {
		err = begin(newPreview(t, dir), []Draft{draftOf("content/a.md", "X", 1)})
		if !errors.Is(err, ErrHostPerLanguage) {
			t.Errorf("a host per language, %s: %v", name, err)
		}
	}
	// The server does not start with a draft that Hugo cannot build.
	dir = newSite(t, map[string]string{"hugo.yaml": "", "layouts/all.html": "x", "content/a.md": "x\n"})
	broken := draftOf("content/a.md", "X", 1)
	broken.Text = append(broken.Text, "{{< nothing >}}"...)
	_, _, err = newPreview(t, dir).Serve(t.Context(), []Draft{broken})
	if !errors.Is(err, ErrRunning) || !strings.Contains(err.Error(), `shortcode "nothing" not found`) {
		t.Errorf("broken from the start: %v", err)
	}
}

// TestCacheInTheSite: a site can have Hugo's cache in its own folder.
func TestCacheInTheSite(t *testing.T) {
	needHugo(t)
	dir := newSite(t, map[string]string{"layouts/all.html": "{{ .Title }}{{ with resources.Get \"a.txt\" }}{{ (. | fingerprint).RelPermalink }}{{ end }}",
		"assets/a.txt": "x", "content/a.md": "x\n"})
	err := os.WriteFile(filepath.Join(dir, "hugo.yaml"), []byte("cacheDir: "+filepath.Join(dir, "cache")+"\nbuild: {buildStats: {enable: true}}\n"), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	// Hugo makes the folder even when it is only asked for the config.
	err = os.Mkdir(filepath.Join(dir, "cache"), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	before := tree(t, dir)
	s, _, err := newPreview(t, dir).Serve(t.Context(), []Draft{draftOf("content/a.md", "New", 1)})
	if err != nil {
		t.Fatal(err)
	}
	stop(t, s)
	if !maps.Equal(tree(t, dir), before) {
		t.Errorf("the site changed: %v", slices.Sorted(maps.Keys(tree(t, dir))))
	}
}
