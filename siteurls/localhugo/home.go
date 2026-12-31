package localhugo

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// staticTarget is where Hugo mounts files that it publishes as they are.
const staticTarget = "static"

// staticMount is a folder of such files that is served from where it is.
type staticMount struct {
	files http.Dir
	// at is the start of the files' URLs, with a slash at the end.
	at string
}

// Home is a site's home page, built alone, as visitors see it.
type Home struct {
	*layout
	files http.Handler
}

// Home builds the home page. The site's own static files can be large, so they
// are not copied.
func (p Preview) Home(ctx context.Context) (h *Home, err error) {
	var l *layout

	p.home, p.Environment = true, previewEnvironment
	l, err = p.arrange(ctx, nil)
	if err != nil {
		goto end
	}
	h = &Home{layout: l}
	h.files = http.StripPrefix(strings.TrimSuffix(l.base, "/"), http.FileServer(http.Dir(h.public())))
	_, err = p.run(ctx, append(l.args(), "--destination", h.public(), "--logLevel", "error")...)
	if err != nil {
		err = errors.Join(NewErr(ErrRunning, "message", Message(err)), h.Stop())
		h = nil
	}
end:
	return h, err
}

// leaveStatic puts an empty folder in place of the site's static ones, and
// remembers where they are.
func (l *layout) leaveStatic(site *config) (err error) {
	var empty = filepath.Join(l.dir, "empty")

	mounts := []map[string]any{{"source": empty, "target": staticTarget}}
	for _, mount := range site.Module.Mounts {
		source, _ := mount["source"].(string)
		target, _ := mount["target"].(string)
		target = path.Clean(filepath.ToSlash(target))
		if target != staticTarget && !strings.HasPrefix(target, staticTarget+"/") {
			mounts = append(mounts, mount)
			continue
		}
		if !filepath.IsAbs(source) {
			source = filepath.Join(string(l.preview.Dir), source)
		}
		l.static = append(l.static, staticMount{files: http.Dir(source), at: strings.TrimSuffix(path.Join("/", strings.TrimPrefix(target, staticTarget)), "/") + "/"})
	}
	site.Module.Mounts = mounts
	return os.MkdirAll(empty, 0o700)
}

// Path returns the path of the home page, which a site can have in the folder
// of its main language. Then there is only a redirect at the top. ok is false if the site has none.
func (h *Home) Path() (name string, ok bool) {
	for _, folder := range []string{h.language, ""} {
		_, err := os.Stat(filepath.Join(h.public(), folder, "index.html"))
		if err == nil {
			name, ok = h.base, true
			if folder != "" {
				name += folder + "/"
			}
			break
		}
	}
	return name, ok
}

// ServeHTTP gives what Hugo made, and otherwise the site's static files.
func (h *Home) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := path.Join("/", strings.TrimPrefix(r.URL.Path, strings.TrimSuffix(h.base, "/")))
	if exists(http.Dir(h.public()), name) {
		h.files.ServeHTTP(w, r)
		return
	}
	for _, m := range h.static {
		rest, inside := strings.CutPrefix(name, m.at)
		if !inside || !exists(m.files, "/"+rest) {
			continue
		}
		http.StripPrefix(strings.TrimSuffix(r.URL.Path, "/"+rest), http.FileServer(m.files)).ServeHTTP(w, r)
		return
	}
	http.NotFound(w, r)
}

func exists(files http.Dir, name string) (yes bool) {
	f, err := files.Open(name)
	if err == nil {
		yes = f.Close() == nil
	}
	return yes
}

// Stop removes what was built.
func (h *Home) Stop() error { return os.RemoveAll(h.dir) }

func (h *Home) public() string { return filepath.Join(h.dir, "public") }
