// Package localdir keeps a site's files in a folder on this computer.
//
// A save writes every new file beside the site first, then a journal of what
// it is about to do, then moves the files into place, and last renames the
// journal. That rename is the moment the save counts. If the program or the
// computer stops before it, the next Recover or Apply uses the journal to put
// every file back; if after it, the save is complete.
package localdir

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
	"time"

	"github.com/gofrs/flock"
	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/sitefiles"
)

// StateDir is the folder, at the site's root, that holds the journal. It is
// made by the first save and tells Git to ignore it.
const StateDir = ".javert/work"

const (
	gitDir     = ".git"
	lockFile   = StateDir + "/lock"
	ignoreFile = StateDir + "/.gitignore"

	// oldIgnoreFile hid all of .javert from Git when the working files were
	// right in it.
	oldIgnoreFile = ".javert/.gitignore"
	oldIgnored    = "/.gitignore\n/blocked/\n/journal.json\n/lock\n/saved/\n/scratch\n/settle\n/staged/\n"

	dirMode   fs.FileMode = 0o755
	fileMode  fs.FileMode = 0o644
	stateMode fs.FileMode = 0o600

	lockRetry = 50 * time.Millisecond
)

// Store is a site in a local folder. It is safe for use by several goroutines
// and several programs at once.
type Store struct {
	dir  dt.DirPath
	root *os.Root
	// step is called before each thing a save does, so that tests can make
	// it fail there. It is nil otherwise.
	step func(name string) error
}

var _ sitefiles.Store = (*Store)(nil)

// Open returns the site in dir. It changes nothing on disk.
func Open(dir dt.DirPath) (s *Store, err error) {
	var root *os.Root

	root, err = os.OpenRoot(string(dir))
	if err != nil {
		err = NewErr(ErrOpening, dir.ErrKV(), err)
		goto end
	}
	s = &Store{dir: dir, root: root}
end:
	return s, err
}

// Close releases the folder.
func (s *Store) Close() error {
	return s.root.Close()
}

// List implements sitefiles.Store. Links are not followed or listed.
func (s *Store) List(ctx context.Context, dir sitefiles.Path) (files []sitefiles.Path, err error) {
	if dir != "." && !dir.Valid() {
		err = NewErr(sitefiles.ErrInvalidPath, "path", dir)
		goto end
	}
	err = fs.WalkDir(s.root.FS(), string(dir), func(name string, e fs.DirEntry, err error) error {
		switch {
		case err != nil:
		case ctx.Err() != nil:
			err = ctx.Err()
		case e.IsDir() && (e.Name() == gitDir || name == StateDir):
			err = fs.SkipDir
		case e.Type().IsRegular():
			files = append(files, sitefiles.Path(name))
		}
		return err
	})
	if errors.Is(err, fs.ErrNotExist) && len(files) == 0 {
		err = nil
	}
	if err != nil {
		err = NewErr(sitefiles.ErrReading, "dir", dir, err)
		goto end
	}
	slices.Sort(files)
end:
	return files, err
}

// Read implements sitefiles.Store.
func (s *Store) Read(ctx context.Context, file sitefiles.Path) (data []byte, err error) {
	if !file.Valid() {
		err = NewErr(sitefiles.ErrInvalidPath, "path", file)
		goto end
	}
	err = ctx.Err()
	if err != nil {
		goto end
	}
	data, err = s.root.ReadFile(string(file))
	if errors.Is(err, fs.ErrNotExist) {
		err = NewErr(sitefiles.ErrNotFound, "path", file)
		goto end
	}
	if err != nil {
		err = NewErr(sitefiles.ErrReading, "path", file, err)
	}
end:
	return data, err
}

// Mode implements sitefiles.Store. Like a save, it refuses links.
func (s *Store) Mode(ctx context.Context, file sitefiles.Path) (mode fs.FileMode, err error) {
	var info fs.FileInfo

	if !file.Valid() {
		err = NewErr(sitefiles.ErrInvalidPath, "path", file)
		goto end
	}
	info, err = s.regular(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		err = NewErr(sitefiles.ErrNotFound, "path", file)
	case errors.Is(err, ErrNotRegular):
	case err != nil:
		err = NewErr(sitefiles.ErrReading, "path", file, err)
	default:
		mode = info.Mode().Perm()
	}
end:
	return mode, err
}

// regular looks at a file. It refuses links and folders, which a save would
// replace with a plain file, and files that are only there through a link to
// another folder, which could lead a change to files that it is not about. A
// link in the site's root can be how its content folder got there.
func (s *Store) regular(file sitefiles.Path) (info fs.FileInfo, err error) {
	for _, dir := range parents(file) {
		if path.Dir(dir) == "." {
			continue
		}
		info, err = s.root.Lstat(dir)
		if err == nil && info.Mode()&fs.ModeSymlink != 0 {
			err = NewErr(ErrNotRegular, "path", dir)
			goto end
		}
	}
	info, err = s.root.Lstat(string(file))
	if err == nil && !info.Mode().IsRegular() {
		err = NewErr(ErrNotRegular, "path", file)
	}
end:
	return info, err
}

// content returns what a file holds now, and its permissions.
func (s *Store) content(file sitefiles.Path) (c sitefiles.Content, mode fs.FileMode, err error) {
	var info fs.FileInfo

	mode = fileMode
	info, err = s.regular(file)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
		goto end
	}
	if err != nil {
		goto end
	}
	mode = info.Mode().Perm()
	c.Exists = true
	c.Data, err = s.root.ReadFile(string(file))
end:
	return c, mode, err
}

// Apply implements sitefiles.Store.
func (s *Store) Apply(ctx context.Context, batch sitefiles.Batch) (err error) {
	var unlock func() error

	err = batch.Validate()
	if err != nil {
		goto end
	}
	unlock, err = s.lock(ctx)
	if err != nil {
		goto end
	}
	err = s.rollBack()
	if err == nil {
		err = s.save(ctx, batch)
	}
	err = errors.Join(err, unlock())
end:
	return err
}

// Recover implements sitefiles.Store.
func (s *Store) Recover(ctx context.Context) (saved []sitefiles.Batch, err error) {
	var unlock func() error

	err = s.showSettings()
	if err != nil {
		goto end
	}
	_, err = s.root.Stat(StateDir)
	if errors.Is(err, fs.ErrNotExist) {
		// Nothing was ever saved.
		err = nil
		goto end
	}
	unlock, err = s.lock(ctx)
	if err != nil {
		goto end
	}
	err = s.rollBack()
	if err == nil {
		saved, err = s.saved()
	}
	err = errors.Join(err, unlock())
end:
	return saved, err
}

// showSettings has Git see the settings of a site that an earlier Javert saved
// to. Only the working files from then stay hidden. It writes to no other site.
func (s *Store) showSettings() (err error) {
	data, err := s.root.ReadFile(oldIgnoreFile)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
		goto end
	}
	if err == nil && string(data) == "*\n" {
		err = s.root.WriteFile(oldIgnoreFile, []byte(oldIgnored), fileMode)
	}
	if err != nil {
		err = NewErr(ErrOpening, s.dir.ErrKV(), err)
	}
end:
	return err
}

// Confirm implements sitefiles.Store.
func (s *Store) Confirm(ctx context.Context, batchID string) (err error) {
	var unlock func() error

	unlock, err = s.lock(ctx)
	if err != nil {
		goto end
	}
	err = s.forget(batchID)
	err = errors.Join(err, unlock())
end:
	return err
}

// lock keeps other saves out, from this program or another, making the state
// folder if need be. The system drops the lock if the program dies.
func (s *Store) lock(ctx context.Context) (unlock func() error, err error) {
	var l *flock.Flock

	err = s.root.MkdirAll(StateDir, dirMode)
	if err != nil {
		goto end
	}
	l = flock.New(string(dt.FilepathJoin(s.dir, dt.RelFilepath(lockFile))))
	_, err = l.TryLockContext(ctx, lockRetry)
	if err != nil {
		goto end
	}
	unlock = l.Unlock
	_, err = s.root.Stat(ignoreFile)
	if errors.Is(err, fs.ErrNotExist) {
		err = s.root.WriteFile(ignoreFile, []byte("*\n"), fileMode)
	}
	if err != nil {
		err = errors.Join(err, l.Unlock())
	}
end:
	if err != nil {
		err = NewErr(ErrLocking, s.dir.ErrKV(), err)
	}
	return unlock, err
}

// at runs the test hook, if there is one.
func (s *Store) at(name string) (err error) {
	if s.step != nil {
		err = s.step(name)
	}
	return err
}

// parents returns the folders above file, deepest first, without the root.
func parents(file sitefiles.Path) (dirs []string) {
	for dir := path.Dir(string(file)); dir != "."; dir = path.Dir(dir) {
		dirs = append(dirs, dir)
	}
	return dirs
}
