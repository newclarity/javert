package localhugo

import (
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/newclarity/javert/sitefiles"
)

// staged says where the copies of the site's content folders are. The zero
// value is for a site that Hugo reads as it is.
type staged struct {
	// mounts are the site's, with the copies in the place of the content.
	mounts []map[string]any
	copies []copied
}

// copied is a folder and its copy, both as full names.
type copied struct {
	from, to string
}

// of returns the copy of a folder, or the folder itself if there is none.
func (s staged) of(dir string) string {
	i := slices.IndexFunc(s.copies, func(c copied) bool { return c.from == filepath.Clean(dir) })
	if i >= 0 {
		dir = s.copies[i].to
	}
	return dir
}

// original returns the site's own file for one in a copy.
func (s staged) original(file string) string {
	for _, c := range s.copies {
		for _, dir := range []string{c.to, realName(c.to)} {
			rel, inside := strings.CutPrefix(file, dir+string(os.PathSeparator))
			if inside {
				return filepath.Join(c.from, rel)
			}
		}
	}
	return file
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

// stage copies the site's content folders to temp and makes the edits there.
func (s Source) stage(temp string, mounts []map[string]any, edits []sitefiles.Edit) (copies staged, err error) {
	for i, mount := range mounts {
		source, _ := mount["source"].(string)
		target, _ := mount["target"].(string)
		target = path.Clean(filepath.ToSlash(target))
		isContent := target == contentTarget || strings.HasPrefix(target, contentTarget+"/")
		changed := map[string]any{}
		for name, value := range mount {
			changed[name] = value
		}
		copies.mounts = append(copies.mounts, changed)
		// A folder outside the site is not the site's own, so no edit is in it.
		if !isContent || !sitefiles.Path(path.Clean(filepath.ToSlash(source))).Valid() {
			continue
		}
		c := copied{from: filepath.Join(string(s.Dir), source), to: filepath.Join(temp, "content"+strconv.Itoa(i))}
		if !isDir(c.from) {
			continue
		}
		err = copyFolder(c.from, c.to)
		if err != nil {
			goto end
		}
		err = editFolder(c.to, path.Clean(filepath.ToSlash(source)), edits)
		if err != nil {
			goto end
		}
		changed["source"] = c.to
		copies.copies = append(copies.copies, c)
	}
end:
	if err != nil {
		err = NewErr(ErrStaging, err)
	}
	return copies, err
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

func copyFile(from, to string) (err error) {
	var in, out *os.File

	in, err = os.Open(from)
	if err != nil {
		goto end
	}
	out, err = os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		_, err = io.Copy(out, in)
		err = CombineErrs([]error{err, out.Close()})
	}
	err = CombineErrs([]error{err, in.Close()})
end:
	return err
}

// editFolder makes the edits that are in one of the site's folders in its
// copy.
func editFolder(to, folder string, edits []sitefiles.Edit) (err error) {
	for _, e := range edits {
		rel, inside := strings.CutPrefix(string(e.Path), folder+"/")
		if !inside {
			continue
		}
		name := filepath.Join(to, filepath.FromSlash(rel))
		if !e.After.Exists {
			err = os.Remove(name)
		} else {
			err = os.MkdirAll(filepath.Dir(name), 0o700)
			if err == nil {
				err = os.WriteFile(name, e.After.Data, 0o600)
			}
		}
		if err != nil {
			break
		}
	}
	return err
}
