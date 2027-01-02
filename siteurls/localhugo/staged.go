package localhugo

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/sitefiles"
)

// edited makes a copy of the site's folder in temp, with the edits in it, and
// returns a Source for that. A template can read a file by its name, so it is
// not enough to have Hugo find the edits in the place of the content.
//
// The folders around the site are linked, as a config can lead to them, as in
// ../themes, and Git has its own folder there. Nothing may be written to those.
func (s Source) edited(temp string, edits []sitefiles.Edit) (copied Source, err error) {
	var real, to string
	var entries []fs.DirEntry

	copied = s
	real, err = filepath.Abs(string(s.Dir))
	if err != nil {
		goto end
	}
	real = realName(real)
	to = filepath.Join(realName(temp), "around", strings.TrimPrefix(real, filepath.VolumeName(real)))
	err = os.MkdirAll(to, 0o700)
	if err != nil {
		goto end
	}
	linkAround(real, to)
	entries, err = os.ReadDir(real)
	if err != nil {
		goto end
	}
	for _, e := range entries {
		err = copyEntry(filepath.Join(real, e.Name()), filepath.Join(to, e.Name()))
		if err != nil {
			goto end
		}
	}
	err = makeEdits(to, edits)
	copied.Dir = dt.DirPath(to)
end:
	if err != nil {
		err = NewErr(ErrStaging, err)
	}
	return copied, err
}

// linkAround links what is beside the site, and beside each folder above it.
// What cannot be listed or linked is left out; if the site needs it, Hugo says
// that it is missing.
func linkAround(from, to string) {
	for filepath.Dir(from) != from {
		name := filepath.Base(from)
		from, to = filepath.Dir(from), filepath.Dir(to)
		entries, err := os.ReadDir(from)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.Name() == name {
				continue
			}
			err = os.Symlink(filepath.Join(from, e.Name()), filepath.Join(to, e.Name()))
			if err != nil {
				break
			}
		}
	}
}

// linked are folders that Hugo makes or that other tools read, which can be very
// large. Hugo's functions for files do not see through a link, so all others
// must really be there.
var linked = []string{"node_modules", "public", "resources"}

// ownDir has Javert's settings for the site and its working files. Hugo reads
// nothing there, so it is left out, and an edit in it has no link to go through.
const ownDir = ".javert"

// copyEntry copies or links something at the top of the site.
func copyEntry(from, to string) (err error) {
	var info fs.FileInfo
	var done bool
	var name = filepath.Base(from)

	info, err = os.Stat(from)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// It is a link to nothing.
		err = nil
	case err != nil:
	case name == ownDir:
	case info.Mode().IsRegular():
		err = copyFile(from, to)
	case !info.IsDir():
		// Hugo reads no such thing.
	case strings.HasPrefix(name, ".") || slices.Contains(linked, name):
		err = os.Symlink(from, to)
	default:
		done, err = clone(realName(from), to)
		if err == nil && !done {
			err = copyFolder(realName(from), to)
		}
	}
	return err
}

// realName returns a name without symbolic links. The system's folder for
// temporary files can be behind one.
func realName(name string) string {
	real, err := filepath.EvalSymlinks(name)
	if err != nil {
		real = name
	}
	return real
}

// copyFolder copies the plain files in a folder. Hugo reads no others there.
func copyFolder(from, to string) error {
	return filepath.WalkDir(from, func(name string, e fs.DirEntry, err error) error {
		var rel string

		if err != nil {
			goto end
		}
		rel, err = filepath.Rel(from, name)
		switch {
		case err != nil:
		case e.IsDir():
			err = os.MkdirAll(filepath.Join(to, rel), 0o700)
		case e.Type().IsRegular():
			err = copyFile(name, filepath.Join(to, rel))
		}
	end:
		return err
	})
}

// copyFile copies a file and its time, which Hugo can take for a page's date.
func copyFile(from, to string) (err error) {
	var in, out *os.File
	var info fs.FileInfo

	in, err = os.Open(from)
	if err != nil {
		goto end
	}
	out, err = os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		_, err = io.Copy(out, in)
		err = CombineErrs([]error{err, out.Close()})
	}
	if err == nil {
		info, err = in.Stat()
	}
	if err == nil {
		err = os.Chtimes(to, info.ModTime(), info.ModTime())
	}
	err = CombineErrs([]error{err, in.Close()})
end:
	return err
}

// makeEdits makes the edits in a copy of the site. A link in the copy can lead
// to the site itself, so nothing is written through one.
func makeEdits(dir string, edits []sitefiles.Edit) (err error) {
	for _, e := range edits {
		name := filepath.Join(dir, filepath.FromSlash(string(e.Path)))
		if throughLink(dir, name) {
			err = NewErr(ErrLinked, "path", e.Path)
		}
		if err == nil && e.After.Exists {
			err = os.MkdirAll(filepath.Dir(name), 0o700)
		}
		if err == nil {
			err = os.Remove(name)
		}
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		if err == nil && e.After.Exists {
			err = os.WriteFile(name, e.After.Data, 0o600)
		}
		if err != nil {
			break
		}
	}
	return err
}

// throughLink reports whether a folder between dir and a file in it is a link.
func throughLink(dir, name string) (is bool) {
	for folder := filepath.Dir(name); !is && len(folder) > len(dir); folder = filepath.Dir(folder) {
		info, err := os.Lstat(folder)
		is = err == nil && info.Mode()&fs.ModeSymlink != 0
	}
	return is
}

// BuildAfter builds the whole site, as it would be published after some edits,
// into the folder public. It writes nothing to the site. What Hugo makes of
// images is kept in the folder work for the next time.
func (s Source) BuildAfter(ctx context.Context, edits []sitefiles.Edit, public, work dt.DirPath) (err error) {
	var temp string
	var copied Source
	var site config
	var env []string

	temp, err = os.MkdirTemp("", "javert-hugo-")
	if err != nil {
		goto end
	}
	copied, err = s.edited(temp, edits)
	if err != nil {
		goto end
	}
	site, err = copied.readConfig(ctx)
	if err != nil {
		goto end
	}
	env = []string{"HUGO_RESOURCEDIR=" + filepath.Join(string(work), "resources")}
	if within(string(copied.Dir), site.CacheDir) || within(string(s.Dir), site.CacheDir) {
		env = append(env, "HUGO_CACHEDIR="+filepath.Join(string(work), "cache"))
	}
	_, err = copied.runWith(ctx, env, "--destination", string(public), "--noBuildLock", "--logLevel", "error")
end:
	if temp != "" {
		err = CombineErrs([]error{err, os.RemoveAll(temp)})
	}
	return err
}
