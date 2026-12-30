package localhugo

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Once is a preview that runs Hugo anew for each refresh. It is slower than a
// Server, and does not notice changes to other files of the site by itself.
type Once struct {
	*layout
	files http.Handler
}

// Once lays drafts over the site, and builds them.
func (p Preview) Once(ctx context.Context, drafts []Draft) (o *Once, shown map[string]Shown, err error) {
	var l *layout

	p.Environment = previewEnvironment
	l, err = p.arrange(ctx, drafts)
	if err != nil {
		goto end
	}
	o = &Once{layout: l}
	o.files = http.StripPrefix(strings.TrimSuffix(l.base, "/"), http.FileServer(http.Dir(o.public())))
	shown, err = o.Refresh(ctx, drafts)
	if err != nil {
		err = errors.Join(err, o.Stop())
		o = nil
	}
end:
	return o, shown, err
}

func (o *Once) public() string {
	return filepath.Join(o.dir, "public")
}

// Refresh builds again with these drafts. If Hugo fails, the pages stay as
// they were.
func (o *Once) Refresh(ctx context.Context, drafts []Draft) (shown map[string]Shown, err error) {
	var data []byte

	for _, d := range drafts {
		err = o.write(d)
		if err != nil {
			goto end
		}
	}
	_, err = o.preview.run(ctx, append(o.args(), "--destination", o.public(), "--logLevel", "error")...)
	if err != nil {
		err = NewErr(ErrRunning, "message", o.explain(Message(err)))
		goto end
	}
	data, err = findList(o.public(), previewName)
	if err != nil {
		goto end
	}
	shown, err = o.readShown(data)
	if err == nil && !hasAll(shown, drafts) {
		err = NewErr(ErrNotShown)
	}
end:
	return shown, err
}

// Holds reports whether a file was among the drafts at the start. Only such a
// file can be refreshed.
func (o *Once) Holds(file string) bool { return o.holds(file) }

// Remove drops a draft; the site's own file shows from the next refresh.
func (o *Once) Remove(file string) error { return o.remove(file) }

// Builds is 0, as nothing is built except by Refresh.
func (o *Once) Builds() int { return 0 }

// Built is nil, as nothing is built except by Refresh.
func (o *Once) Built() <-chan struct{} { return nil }

// Done is nil: there is nothing that could end by itself.
func (o *Once) Done() <-chan struct{} { return nil }

// Stop removes the preview.
func (o *Once) Stop() error { return os.RemoveAll(o.dir) }

// ServeHTTP gives the pages, and no browser may keep them.
func (o *Once) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	o.files.ServeHTTP(w, r)
}
