package localhugo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/siteurls"
)

// adapterName is what Hugo calls a content adapter. Hugo gives it as the file
// of each page that it makes.
const adapterName = "_content"

// contentTarget is where Hugo's file system has the content.
const contentTarget = "content"

// contentNames returns the content files as Hugo's GetPage takes them. Hugo
// lists no page that has `list: never`, but it finds it by that name.
func (s Source) contentNames(ctx context.Context, copies staged) (names []string, err error) {
	var data []byte
	var dec *json.Decoder

	names = []string{}
	data, err = s.run(ctx, "config", "mounts")
	if err != nil {
		goto end
	}
	// Hugo prints an object for each module, the site itself among them.
	dec = json.NewDecoder(bytes.NewReader(data))
	for {
		var module struct {
			Dir    string `json:"dir"`
			Mounts []struct {
				Source string `json:"source"`
				Target string `json:"target"`
			} `json:"mounts"`
		}
		err = dec.Decode(&module)
		if errors.Is(err, io.EOF) {
			err = nil
			break
		}
		if err != nil {
			goto end
		}
		for _, mount := range module.Mounts {
			target := path.Clean(filepath.ToSlash(mount.Target))
			if target != contentTarget && !strings.HasPrefix(target, contentTarget+"/") {
				continue
			}
			source := mount.Source
			if !filepath.IsAbs(source) {
				source = filepath.Join(module.Dir, source)
			}
			source = copies.of(source)
			names, err = appendNames(names, source, strings.TrimPrefix(target, contentTarget))
			if err != nil {
				goto end
			}
		}
	}
end:
	return names, err
}

// appendNames adds the content files of a folder, or the one file at source,
// that Hugo has at target. A mount whose source does not exist is not an error.
func appendNames(names []string, source, target string) (_ []string, err error) {
	err = filepath.WalkDir(source, func(name string, e fs.DirEntry, err error) error {
		var rel string

		if errors.Is(err, fs.ErrNotExist) {
			err = nil
			goto end
		}
		if err != nil || e.IsDir() || !hugoconf.IsContent(name) {
			goto end
		}
		rel, err = filepath.Rel(source, name)
		if err == nil {
			names = append(names, path.Join("/", target, filepath.ToSlash(rel)))
		}
	end:
		return err
	})
	return names, err
}

// listed is a page as the module lists it.
type listed struct {
	Language string `json:"language"`
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	Title    string `json:"title"`
	Home     string `json:"home"`
	URL      string `json:"url"`
	File     string `json:"file"`
	Render   string `json:"render"`
	Draft    bool   `json:"draft"`
	Future   bool   `json:"future"`
	Expired  bool   `json:"expired"`
	Taxonomy string `json:"taxonomy"`
	Term     string `json:"term"`
}

// readPages reads what the module published. site has the settings that say
// which pages Hugo builds.
func (s Source) readPages(data []byte, site config, copies staged) (pages []siteurls.Page, err error) {
	var roots []string

	type key struct{ language, path string }
	seen := map[key]bool{}
	dec := json.NewDecoder(bytes.NewReader(data))
	roots, err = s.roots()
	if err != nil {
		goto end
	}
	for {
		var l listed
		err = dec.Decode(&l)
		if errors.Is(err, io.EOF) {
			err = nil
			break
		}
		if err != nil {
			goto end
		}
		if seen[key{l.Language, l.Path}] {
			continue
		}
		seen[key{l.Language, l.Path}] = true
		page := siteurls.Page{Language: l.Language, Kind: l.Kind, Title: l.Title, Home: l.Home, URL: l.URL,
			Unbuilt: l.unbuilt(site), Taxonomy: l.Taxonomy, Term: l.Term}
		page.MadeFrom, page.File = madeFrom(copies.original(l.File), roots)
		pages = append(pages, page)
	}
end:
	return pages, err
}

// unbuilt works out why the page is left out. A page without a URL is never
// rendered, whatever else there is.
func (l listed) unbuilt(site config) (why siteurls.Unbuilt) {
	switch {
	case l.URL == "":
		why = siteurls.NeverRendered
	case l.Render == "link":
		why = siteurls.LinkOnly
	case l.Draft && !site.BuildDrafts:
		why = siteurls.Draft
	case l.Expired && !site.BuildExpired:
		why = siteurls.Expired
	case l.Future && !site.BuildFuture:
		why = siteurls.Future
	}
	return why
}

// roots returns the names that the site's folder has, one if there are no
// symbolic links in it.
func (s Source) roots() (roots []string, err error) {
	var dir, real string

	dir, err = filepath.Abs(string(s.Dir))
	if err != nil {
		goto end
	}
	real, err = filepath.EvalSymlinks(dir)
	if err != nil {
		goto end
	}
	roots = []string{dir, real}
end:
	return roots, err
}

func madeFrom(file string, roots []string) (madeFrom siteurls.MadeFrom, rel string) {
	base := filepath.Base(file)
	madeFrom = siteurls.FromFile
	switch {
	case file == "":
		madeFrom = siteurls.Automatic
		goto end
	case strings.HasPrefix(base, adapterName+".") && filepath.Ext(base) == ".gotmpl":
		madeFrom = siteurls.Generated
		goto end
	}
	for _, root := range roots {
		inside, found := strings.CutPrefix(file, root+string(os.PathSeparator))
		if found {
			rel = filepath.ToSlash(inside)
			break
		}
	}
end:
	return madeFrom, rel
}
