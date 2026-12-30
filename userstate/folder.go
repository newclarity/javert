// Package userstate keeps Javert's own files in one private folder. The
// commands and the service share the files, so changes are locked, and a file
// is replaced whole: a reader sees it as it was or as it is, never between.
package userstate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"runtime"
	"time"

	"github.com/gofrs/flock"
	"github.com/mikeschinkel/go-dt"
)

const (
	dirMode  fs.FileMode = 0o700
	fileMode fs.FileMode = 0o600

	// lockFile is held during each change, and only that long.
	lockFile  = dt.Filename("state.lock")
	lockRetry = 20 * time.Millisecond
	lockWait  = 10 * time.Second
)

// Folder is the folder of one user's state.
type Folder struct {
	dir dt.DirPath
}

// Open returns the state folder dir, making it if there is none.
func Open(dir dt.DirPath) (f *Folder, err error) {
	var info fs.FileInfo

	dir, err = dir.Abs()
	if err != nil {
		goto end
	}
	err = dir.MkdirAll(dirMode)
	if err != nil {
		goto end
	}
	info, err = dir.Stat()
	if err != nil {
		goto end
	}
	// Its mode is not changed here: it could be a folder given by mistake.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		err = NewErr(ErrNotPrivate, "mode", info.Mode().Perm().String())
		goto end
	}
	f = &Folder{dir: dir}
end:
	if err != nil {
		err = NewErr(ErrFolder, dir.ErrKV(), err)
	}
	return f, err
}

// Dir returns the folder's path.
func (f *Folder) Dir() dt.DirPath {
	return f.dir
}

// Private returns the path of a file in a subfolder, having made both if they
// are new, so that another library that opens the file does not choose its
// permissions.
func (f *Folder) Private(sub dt.PathSegment, name dt.Filename) (file dt.Filepath, err error) {
	var opened *os.File

	dir := dt.DirPathJoin(f.dir, sub)
	file = dt.FilepathJoin(dir, name)
	err = dir.MkdirAll(dirMode)
	if err != nil {
		goto end
	}
	opened, err = file.OpenFile(os.O_CREATE|os.O_RDWR, fileMode)
	if err != nil {
		goto end
	}
	err = opened.Close()
end:
	if err != nil {
		err = NewErr(ErrWriting, file.ErrKV(), err)
	}
	return file, err
}

// Read fills v from a JSON file. If there is no such file, v stays as it is.
func (f *Folder) Read(name dt.Filename, v any) (err error) {
	_, err = f.read(name, v)
	return err
}

func (f *Folder) read(name dt.Filename, v any) (data []byte, err error) {
	file := dt.FilepathJoin(f.dir, name)
	data, err = file.ReadFile()
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
		goto end
	}
	if err == nil {
		err = json.Unmarshal(data, v)
	}
	if err != nil {
		err = NewErr(ErrReading, file.ErrKV(), err)
	}
end:
	return data, err
}

// Update reads a JSON file into v, calls change, and writes v back. No other
// Update runs meanwhile, in any program. If change fails, nothing is written.
func (f *Folder) Update(name dt.Filename, v any, change func() error) (err error) {
	var before, after []byte
	var unlock func() error

	unlock, err = f.lock()
	if err != nil {
		goto end
	}
	defer func() {
		err = CombineErrs([]error{err, unlock()})
	}()
	before, err = f.read(name, v)
	if err != nil {
		goto end
	}
	err = change()
	if err != nil {
		goto end
	}
	after, err = json.MarshalIndent(v, "", "  ")
	if err != nil {
		err = NewErr(ErrWriting, "file", name, err)
		goto end
	}
	after = append(after, '\n')
	if bytes.Equal(before, after) {
		goto end
	}
	err = f.replace(name, after)
end:
	return err
}

// Remove deletes a file, if it exists.
func (f *Folder) Remove(name dt.Filename) (err error) {
	file := dt.FilepathJoin(f.dir, name)
	err = file.Remove()
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		err = NewErr(ErrWriting, file.ErrKV(), err)
	}
	return err
}

// Hold locks a file for as long as this program runs, or until release is
// called. It does not wait: held is false if another program has the lock.
func (f *Folder) Hold(name dt.Filename) (release func() error, held bool, err error) {
	file := dt.FilepathJoin(f.dir, name)
	lock := flock.New(string(file), flock.SetPermissions(fileMode))
	held, err = lock.TryLock()
	if !held {
		err = CombineErrs([]error{err, lock.Close()})
	}
	if err != nil {
		err = NewErr(ErrLocking, file.ErrKV(), err)
	}
	return lock.Close, held, err
}

func (f *Folder) lock() (unlock func() error, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), lockWait)
	defer cancel()
	file := dt.FilepathJoin(f.dir, lockFile)
	lock := flock.New(string(file), flock.SetPermissions(fileMode))
	_, err = lock.TryLockContext(ctx, lockRetry)
	if err != nil {
		err = NewErr(ErrLocking, file.ErrKV(), err)
	}
	return lock.Close, err
}

// replace writes a new file beside the old one and moves it into its place.
func (f *Folder) replace(name dt.Filename, data []byte) (err error) {
	var temp *os.File
	var written dt.Filepath

	// CreateTemp gives its files mode 0600.
	temp, err = dt.CreateTemp(f.dir, string(name)+".*.tmp")
	if err != nil {
		goto end
	}
	written = dt.Filepath(temp.Name())
	_, err = temp.Write(data)
	if err == nil {
		err = temp.Sync()
	}
	err = CombineErrs([]error{err, temp.Close()})
	if err == nil {
		err = written.Rename(dt.FilepathJoin(f.dir, name))
	}
	if err != nil {
		err = CombineErrs([]error{err, written.Remove()})
	}
end:
	if err != nil {
		err = NewErr(ErrWriting, "file", name, err)
	}
	return err
}
