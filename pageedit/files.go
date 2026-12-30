package pageedit

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitequery"
)

const (
	// MaxFile is how large a page's file may be.
	MaxFile = 50 << 20
	// maxFolder is how much can be deleted at once. The history keeps all of
	// it, to undo it with.
	maxFolder = 256 << 20
)

// File is a file in a page's own folder, such as a picture.
type File struct {
	// Name is its path from the page's folder.
	Name string `json:"name"`
	Size int    `json:"size"`
	// Version identifies its content.
	Version sitefiles.Version `json:"version"`
}

// Files lists the files that belong to a page. The page's own file is not one,
// and neither are its translations. A page that is a single file has none.
func (e Editor) Files(ctx context.Context, id int64) (files []File, err error) {
	var page sitequery.PageDetail
	var names []string
	var data []byte

	files = []File{}
	page, err = e.Page(ctx, id)
	if err != nil || !hasFolder(page) {
		goto end
	}
	names, _, err = e.folder(ctx, page)
	if err != nil {
		goto end
	}
	for _, name := range names {
		data, err = e.Store.Read(ctx, inFolder(page, name))
		if err != nil {
			goto end
		}
		files = append(files, File{Name: name, Size: len(data), Version: sitefiles.VersionOf(data)})
	}
end:
	return files, err
}

// ReadFile returns one of the page's files.
func (e Editor) ReadFile(ctx context.Context, id int64, name string) (f File, data []byte, err error) {
	var page sitequery.PageDetail

	page, err = e.Page(ctx, id)
	if err != nil {
		goto end
	}
	_, err = e.find(ctx, page, name)
	if err != nil {
		goto end
	}
	data, err = e.Store.Read(ctx, inFolder(page, name))
	f = File{Name: name, Size: len(data), Version: sitefiles.VersionOf(data)}
end:
	return f, data, err
}

// PutFile puts a file in the page's folder, or replaces it. If version is not
// nil, the file must be at that version now; NoFile means that there must be
// none. created reports whether the file is new.
func (e Editor) PutFile(ctx context.Context, id int64, name string, data []byte, version *sitefiles.Version) (change int64, created bool, err error) {
	var page sitequery.PageDetail
	var before sitefiles.Content

	page, err = e.Page(ctx, id)
	if err != nil {
		goto end
	}
	err = checkFileName(page, name)
	if err != nil {
		goto end
	}
	if len(data) > MaxFile {
		err = NewErr(ErrTooLarge, "limit", MaxFile)
		goto end
	}
	before, err = e.now(ctx, page, name)
	if err != nil {
		goto end
	}
	created = !before.Exists
	change, err = e.saveFile(ctx, page, name, before, sitefiles.FileContent(data), version)
end:
	return change, created, err
}

// RemoveFile deletes one of the page's files. version is as in PutFile.
func (e Editor) RemoveFile(ctx context.Context, id int64, name string, version *sitefiles.Version) (change int64, err error) {
	var page sitequery.PageDetail
	var data []byte

	page, err = e.Page(ctx, id)
	if err != nil {
		goto end
	}
	_, err = e.find(ctx, page, name)
	if err != nil {
		goto end
	}
	data, err = e.Store.Read(ctx, inFolder(page, name))
	if err != nil {
		goto end
	}
	change, err = e.saveFile(ctx, page, name, sitefiles.FileContent(data), sitefiles.Content{}, version)
end:
	return change, err
}

// saveFile makes one change to a page's files.
func (e Editor) saveFile(ctx context.Context, page sitequery.PageDetail, name string, before, after sitefiles.Content, version *sitefiles.Version) (change int64, err error) {
	var saved engine.Saved
	var word = "Replace"

	if version != nil && *version != before.Version() {
		err = NewErr(engine.ErrStale, "path", inFolder(page, name), "started_from", *version, "now", before.Version())
		goto end
	}
	switch {
	case !before.Exists:
		word = "Add"
	case !after.Exists:
		word = "Delete"
	}
	saved, err = e.Site.Save(ctx, engine.Request{
		By: e.By, Message: word + " " + string(inFolder(page, name)),
		Base:  engine.Base{Files: map[sitefiles.Path]sitefiles.Version{sitefiles.Path(page.Path): sitefiles.Version(page.Version)}},
		Files: []sitefiles.Edit{{Path: inFolder(page, name), Before: before, After: after}},
	})
	change = saved.ID
end:
	return change, err
}

// now returns what a file holds, whether or not it exists. A file whose name
// differs only in case is refused, since some computers take it for the same.
func (e Editor) now(ctx context.Context, page sitequery.PageDetail, name string) (c sitefiles.Content, err error) {
	var names []string

	names, _, err = e.folder(ctx, page)
	if err != nil {
		goto end
	}
	for _, other := range names {
		if other == name {
			c.Data, err = e.Store.Read(ctx, inFolder(page, name))
			c.Exists = err == nil
			goto end
		}
		if strings.EqualFold(other, name) {
			err = NewErr(ErrExists, "name", other)
			goto end
		}
	}
	// It is not in the list, but there can be a link.
	_, err = e.Store.Mode(ctx, inFolder(page, name))
	if errors.Is(err, sitefiles.ErrNotFound) {
		err = nil
	}
end:
	return c, err
}

// find checks that a page has a file of that name. Only what the folder lists
// counts, and that has no links in it.
func (e Editor) find(ctx context.Context, page sitequery.PageDetail, name string) (names []string, err error) {
	err = checkFileName(page, name)
	if err != nil {
		goto end
	}
	names, _, err = e.folder(ctx, page)
	if err == nil && !slices.Contains(names, name) {
		err = NewErr(ErrNoFile, "name", name)
	}
end:
	return names, err
}

func checkFileName(page sitequery.PageDetail, name string) (err error) {
	switch {
	case !hasFolder(page):
		err = NewErr(ErrNoFolder, "path", page.Path)
	case engine.IsIndex(sitefiles.Path(name)):
		err = NewErr(ErrPageFile, "name", name)
	default:
		err = checkName(name)
	}
	return err
}

// hasFolder reports whether a page has a folder that is only its own.
func hasFolder(page sitequery.PageDetail) bool {
	return page.Kind == engine.KindPage && engine.IsLeafIndex(sitefiles.Path(page.Path)) && path.Dir(page.Path) != "."
}

func inFolder(page sitequery.PageDetail, name string) sitefiles.Path {
	return sitefiles.Path(path.Join(path.Dir(page.Path), name))
}

// folder returns the names of the files in a page's folder, and of the files
// that hold the same page in another language.
func (e Editor) folder(ctx context.Context, page sitequery.PageDetail) (names, translations []string, err error) {
	var files []sitefiles.Path

	files, err = e.Store.List(ctx, sitefiles.Path(path.Dir(page.Path)))
	if err != nil {
		goto end
	}
	for _, file := range files {
		name := strings.TrimPrefix(string(file), path.Dir(page.Path)+"/")
		switch {
		case string(file) == page.Path:
		case engine.IsLeafIndex(file) && !strings.Contains(name, "/"):
			translations = append(translations, name)
		default:
			names = append(names, name)
		}
	}
end:
	return names, translations, err
}
