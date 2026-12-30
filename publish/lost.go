package publish

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/siteurls"
	"github.com/newclarity/javert/siteurls/localhugo"
)

// LostPage is a page that may be live now, and that nothing would take the
// place of at its URL.
type LostPage struct {
	// Path is the content file, from the site's root.
	Path string
	// URL and Title are "" if they are not known.
	URL, Title string
	// Reason is Deleted, Moved, or why Hugo leaves the page out.
	Reason string
	// Certain is false if it is not known whether the page was published.
	Certain bool
}

const (
	Deleted = "deleted"
	Moved   = "moved"
)

// lostFrom compares the site as it is on the deploy branch with the one that
// was built. changed are the site's files that are not the same in both.
func lostFrom(ctx context.Context, hugo localhugo.Source, live, now dt.DirPath, public, base string, changed []string) (lost []LostPage, err error) {
	var before, after []siteurls.Page
	var at map[string]siteurls.Page

	changed = slices.DeleteFunc(changed, func(file string) bool { return !hugoconf.IsContent(file) })
	if len(changed) == 0 {
		goto end
	}
	hugo.Dir = live
	before, err = hugo.Pages(ctx)
	if err != nil {
		goto end
	}
	hugo.Dir = now
	after, err = hugo.Pages(ctx)
	if err != nil {
		goto end
	}
	at = map[string]siteurls.Page{}
	for _, p := range after {
		if p.File != "" {
			at[p.Language+" "+p.File] = p
		}
	}
	for _, p := range before {
		if p.File == "" || p.URL == "" || p.Unbuilt != siteurls.Built || !slices.Contains(changed, p.File) || answers(public, base, p) {
			continue
		}
		l := LostPage{Path: p.File, URL: p.URL, Title: p.Title, Reason: Deleted, Certain: true}
		page, exists := at[p.Language+" "+p.File]
		if exists {
			l.Reason = Moved
			if page.Unbuilt != siteurls.Built {
				l.Reason = string(page.Unbuilt)
			}
		}
		lost = append(lost, l)
	}
	sortLost(lost)
end:
	return lost, err
}

func sortLost(lost []LostPage) {
	slices.SortFunc(lost, func(a, b LostPage) int { return strings.Compare(a.Path+" "+a.URL, b.Path+" "+b.URL) })
}

// answers reports whether the built site has anything at the URL of a page. A
// redirect that Hugo makes counts. base is the path of the site's base URL.
func answers(public, base string, p siteurls.Page) (found bool) {
	name, err := url.PathUnescape(p.URL)
	if err != nil {
		return false
	}
	// If each language has a host, it also has a folder in what Hugo builds.
	for _, place := range []struct{ start, root string }{{base, public}, {p.Home, filepath.Join(public, p.Language)}} {
		rest, inside := strings.CutPrefix(name, place.start)
		if !inside {
			continue
		}
		file := filepath.Join(place.root, filepath.FromSlash(rest))
		if rest == "" || strings.HasSuffix(rest, "/") {
			file = filepath.Join(file, "index.html")
		}
		info, err := os.Stat(file)
		found = found || err == nil && info.Mode().IsRegular()
	}
	return found
}

// lostOf is lostFrom for a site without a deploy branch to compare with. It
// goes by the pages that were ever published, so what the user has confirmed
// once is not asked again.
func lostOf(ctx context.Context, hugo localhugo.Source, all engine.Publications, known remembered) (lost []LostPage, incomplete string, err error) {
	var after []siteurls.Page

	at := map[string]siteurls.Page{}
	after, err = hugo.Pages(ctx)
	if err != nil {
		goto end
	}
	for _, p := range after {
		if p.File != "" {
			at[p.File] = p
		}
	}
	for file, publication := range all.Pages {
		page, exists := at[string(file)]
		if publication.State == engine.NeverPublished || exists && page.Unbuilt == siteurls.Built || slices.Contains(known.Removed, string(file)) {
			continue
		}
		l := LostPage{Path: string(file), Reason: Deleted, Certain: publication.State == engine.PublishedOnce}
		if exists {
			l.URL, l.Title, l.Reason = page.URL, page.Title, string(page.Unbuilt)
		}
		lost = append(lost, l)
	}
	sortLost(lost)
	if all.Incomplete != known.Incomplete {
		incomplete = all.Incomplete
	}
end:
	return lost, incomplete, err
}

// remembered is what the user has confirmed before.
type remembered struct {
	Removed    []string `json:"removed"`
	Incomplete string   `json:"incomplete"`
}

const rememberedFile = "confirmed.json"

func readRemembered(work string) (r remembered, err error) {
	var data []byte

	data, err = os.ReadFile(filepath.Join(work, rememberedFile))
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
		goto end
	}
	if err == nil {
		err = json.Unmarshal(data, &r)
	}
end:
	return r, err
}

func (r remembered) write(work string) (err error) {
	var data []byte

	data, err = json.Marshal(r)
	if err != nil {
		goto end
	}
	err = os.WriteFile(filepath.Join(work, rememberedFile), data, 0o600)
end:
	return err
}
