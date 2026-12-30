package localdir

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/newclarity/javert/sitefiles"
)

const (
	journalFile = StateDir + "/journal.json"
	stagedDir   = StateDir + "/staged"
	savedDir    = StateDir + "/saved"
	blockedDir  = StateDir + "/blocked"
	scratchFile = StateDir + "/scratch"
	settleFile  = StateDir + "/settle"

	// syncs is how many files are flushed to disk at once.
	syncs = 8
)

// journal is everything needed to take back a save that was cut off.
type journal struct {
	Batch sitefiles.Batch `json:"batch"`
	// Modes holds each edited file's permissions, in the order of the edits.
	Modes []fs.FileMode `json:"modes"`
	// NewDirs lists the folders the save makes, deepest first.
	NewDirs []string `json:"new_dirs,omitempty"`
}

func stagedFile(i int) string {
	return stagedDir + "/" + strconv.Itoa(i)
}

func savedFile(batchID string) string {
	return savedDir + "/" + sitefiles.VersionOf([]byte(batchID)).Short() + ".json"
}

// save carries out a batch. Whatever goes wrong, it leaves all of the batch's
// edits in place or none.
func (s *Store) save(ctx context.Context, batch sitefiles.Batch) (err error) {
	var j journal
	var begun bool
	var undoErr error

	j, err = s.prepare(ctx, batch)
	if err != nil {
		goto end
	}
	begun = true
	err = s.place(ctx, j)
	if err != nil {
		goto end
	}
	err = s.at("commit")
	if err != nil {
		goto end
	}
	err = s.root.Rename(journalFile, savedFile(batch.ID))
	if err != nil {
		goto end
	}
	begun = false
	// The save counts from here on, unless the rename cannot be made to last.
	err = errors.Join(s.flushDirs(StateDir, savedDir), s.settle())
	if err != nil && s.root.Rename(savedFile(batch.ID), journalFile) == nil {
		begun = true
	}
end:
	if begun {
		undoErr = s.rollBack()
	}
	switch {
	case undoErr != nil:
		err = errors.Join(undoErr, err)
	case err != nil:
		err = NewErr(ErrSaving, "batch", batch.ID, err)
	}
	return err
}

// prepare checks that the files are as the batch expects, then writes the new
// ones to the state folder, and the journal.
func (s *Store) prepare(ctx context.Context, batch sitefiles.Batch) (j journal, err error) {
	var now sitefiles.Content
	var mode fs.FileMode
	var data []byte
	var group sync.WaitGroup
	var errs = make([]error, len(batch.Edits))
	var slots = make(chan struct{}, syncs)

	j.Batch = batch
	for _, e := range batch.Edits {
		now, mode, err = s.content(e.Path)
		if err != nil {
			goto end
		}
		if now.Version() != e.Before.Version() {
			err = NewErr(sitefiles.ErrFileChanged, "path", e.Path)
			goto end
		}
		if !now.Exists && e.After.Mode != 0 {
			mode = e.After.Mode.Perm()
		}
		j.Modes = append(j.Modes, mode)
		for _, dir := range parents(e.Path) {
			_, err = s.root.Stat(dir)
			if errors.Is(err, fs.ErrNotExist) && e.After.Exists && !slices.Contains(j.NewDirs, dir) {
				j.NewDirs = append(j.NewDirs, dir)
			}
		}
	}
	slices.SortFunc(j.NewDirs, func(a, b string) int {
		return strings.Count(b, "/") - strings.Count(a, "/")
	})
	for _, dir := range []string{stagedDir, savedDir} {
		err = s.root.MkdirAll(dir, dirMode)
		if err != nil {
			goto end
		}
	}
	err = s.at("stage")
	if err != nil {
		goto end
	}
	for i, e := range batch.Edits {
		if !e.After.Exists {
			continue
		}
		slots <- struct{}{}
		group.Go(func() {
			errs[i] = s.write(stagedFile(i), e.After.Data, j.Modes[i])
			<-slots
		})
	}
	group.Wait()
	err = errors.Join(errs...)
	if err != nil {
		goto end
	}
	err = ctx.Err()
	if err != nil {
		goto end
	}
	data, err = json.Marshal(j)
	if err != nil {
		goto end
	}
	err = s.write(scratchFile, data, stateMode)
	if err != nil {
		goto end
	}
	err = errors.Join(s.flushDirs(stagedDir, StateDir), s.settle())
	if err != nil {
		goto end
	}
	err = s.at("journal")
	if err != nil {
		goto end
	}
	err = s.root.Rename(scratchFile, journalFile)
	if err != nil {
		goto end
	}
	err = errors.Join(s.flushDirs(StateDir), s.settle())
	if err != nil {
		err = errors.Join(err, s.root.Remove(journalFile))
	}
end:
	return j, err
}

// place moves the new files over the old ones and removes the deleted ones.
func (s *Store) place(ctx context.Context, j journal) (err error) {
	var now sitefiles.Content
	var touched []string

	for i, e := range j.Batch.Edits {
		err = errors.Join(ctx.Err(), s.at("edit "+strconv.Itoa(i)))
		if err != nil {
			goto end
		}
		// Look again: someone may have saved the file in an editor.
		now, _, err = s.content(e.Path)
		if err != nil {
			goto end
		}
		if now.Version() != e.Before.Version() {
			err = NewErr(sitefiles.ErrFileChanged, "path", e.Path)
			goto end
		}
		if e.After.Exists {
			err = s.move(stagedFile(i), e.Path)
			if err != nil {
				goto end
			}
			touched = append(touched, path.Dir(string(e.Path)))
			continue
		}
		if !e.Before.Exists {
			continue
		}
		err = s.root.Remove(string(e.Path))
		if err != nil {
			goto end
		}
		touched = append(touched, s.prune(e.Path))
	}
	// A folder can be gone by now, if a later edit removed its last file. That
	// edit has put the folder above it in the list.
	touched = slices.DeleteFunc(touched, func(dir string) bool { return !s.isDir(dir) })
	slices.Sort(touched)
	err = errors.Join(s.flushDirs(slices.Compact(touched)...), s.settle())
end:
	return err
}

// move puts a finished file in place, making the folders above it.
func (s *Store) move(from string, to sitefiles.Path) (err error) {
	err = s.root.MkdirAll(path.Dir(string(to)), dirMode)
	if err != nil {
		goto end
	}
	err = s.root.Rename(from, string(to))
end:
	return err
}

// prune removes the folders a deleted file leaves empty, except those at the
// site's root, and returns the deepest one still there.
func (s *Store) prune(file sitefiles.Path) (kept string) {
	kept = "."
	for _, dir := range parents(file) {
		// Removing a folder that is not empty fails, which ends the search.
		if path.Dir(dir) == "." || s.root.Remove(dir) != nil {
			kept = dir
			break
		}
	}
	return kept
}

// rollBack puts every file back as it was before a save that did not finish.
// Without one it does nothing. A file changed by hand since stops it before
// it touches anything.
func (s *Store) rollBack() (err error) {
	var data []byte
	var j journal
	var todo []int
	var blocked []error
	var touched []string

	data, err = s.root.ReadFile(journalFile)
	if errors.Is(err, fs.ErrNotExist) {
		// What was written for a save that never began.
		err = errors.Join(s.root.RemoveAll(stagedDir), s.root.RemoveAll(scratchFile))
		goto end
	}
	if err != nil {
		goto end
	}
	err = json.Unmarshal(data, &j)
	if err != nil {
		goto end
	}
	for i, e := range j.Batch.Edits {
		var needed bool
		needed, err = s.needsRestore(i, e)
		if errors.Is(err, ErrFileInTheWay) {
			blocked = append(blocked, err)
			continue
		}
		if err != nil {
			goto end
		}
		if needed {
			todo = append(todo, i)
		}
	}
	err = CombineErrs(blocked)
	if err != nil {
		goto end
	}
	for _, i := range todo {
		e := j.Batch.Edits[i]
		err = s.at("restore " + strconv.Itoa(i))
		if err != nil {
			goto end
		}
		err = s.restore(e, j.Modes[i])
		if err != nil {
			goto end
		}
		if e.Before.Exists {
			touched = append(touched, path.Dir(string(e.Path)))
		}
	}
	for _, dir := range j.NewDirs {
		err = s.root.Remove(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !s.isDir(dir) {
			goto end
		}
	}
	slices.Sort(touched)
	err = errors.Join(s.flushDirs(slices.Compact(touched)...), s.settle())
	if err != nil {
		goto end
	}
	err = errors.Join(s.root.RemoveAll(blockedDir), s.root.Remove(journalFile), s.root.RemoveAll(stagedDir))
end:
	if err != nil {
		err = NewErr(ErrRollingBack, "site", s.dir, err)
	}
	return err
}

func (s *Store) isDir(dir string) bool {
	info, err := s.root.Stat(dir)
	return err == nil && info.IsDir()
}

// needsRestore reports whether the save changed a file and it must be put
// back.
func (s *Store) needsRestore(i int, e sitefiles.Edit) (needed bool, err error) {
	var now sitefiles.Content
	var name string

	if e.After.Exists {
		_, err = s.root.Stat(stagedFile(i))
		if err == nil {
			// The new file never left the state folder, so any change to the
			// old one is somebody's own.
			goto end
		}
		if !errors.Is(err, fs.ErrNotExist) {
			goto end
		}
	}
	now, _, err = s.content(e.Path)
	if err != nil {
		goto end
	}
	switch now.Version() {
	case e.Before.Version():
	case e.After.Version():
		needed = true
	default:
		for suffix, c := range map[string]sitefiles.Content{".before": e.Before, ".after": e.After} {
			if !c.Exists {
				continue
			}
			name = path.Join(blockedDir, string(e.Path)+suffix)
			err = s.root.MkdirAll(path.Dir(name), dirMode)
			if err != nil {
				goto end
			}
			err = s.write(name, c.Data, fileMode)
			if err != nil {
				goto end
			}
		}
		err = NewErr(ErrFileInTheWay, "path", e.Path, "copies", path.Join(blockedDir, string(e.Path))+".*")
	}
end:
	return needed, err
}

func (s *Store) restore(e sitefiles.Edit, mode fs.FileMode) (err error) {
	if !e.Before.Exists {
		err = s.root.Remove(string(e.Path))
		goto end
	}
	err = s.write(scratchFile, e.Before.Data, mode)
	if err != nil {
		goto end
	}
	err = s.move(scratchFile, e.Path)
end:
	return err
}

// saved returns the batches that were saved but not confirmed.
func (s *Store) saved() (batches []sitefiles.Batch, err error) {
	var entries []fs.DirEntry
	var data []byte

	entries, err = fs.ReadDir(s.root.FS(), savedDir)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
		goto end
	}
	if err != nil {
		goto end
	}
	for _, entry := range entries {
		var j journal
		data, err = s.root.ReadFile(savedDir + "/" + entry.Name())
		if err != nil {
			goto end
		}
		err = json.Unmarshal(data, &j)
		if err != nil {
			goto end
		}
		batches = append(batches, j.Batch)
	}
	slices.SortFunc(batches, func(a, b sitefiles.Batch) int {
		return a.Time.Compare(b.Time)
	})
end:
	if err != nil {
		err = NewErr(ErrJournal, "site", s.dir, err)
	}
	return batches, err
}

func (s *Store) forget(batchID string) (err error) {
	err = s.root.Remove(savedFile(batchID))
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		err = NewErr(ErrJournal, "batch", batchID, err)
	}
	return err
}

// write creates or replaces a file and flushes it.
func (s *Store) write(name string, data []byte, mode fs.FileMode) (err error) {
	var f *os.File

	f, err = s.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		goto end
	}
	_, err = f.Write(data)
	if err == nil {
		err = flush(f)
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		goto end
	}
	// The mode given to OpenFile is cut down by the umask.
	err = s.root.Chmod(name, mode)
end:
	return err
}

// flushDirs flushes the renames and removals in the folders.
func (s *Store) flushDirs(dirs ...string) (err error) {
	var f *os.File

	if !canFlushDirs {
		goto end
	}
	for _, dir := range dirs {
		f, err = s.root.Open(dir)
		if err != nil {
			goto end
		}
		err = errors.Join(flush(f), f.Close())
		if err != nil {
			goto end
		}
	}
end:
	return err
}

// settle waits until everything flushed so far is on disk for good. A save
// does this between its stages, so that a power cut cannot leave a later
// stage on disk without an earlier one.
func (s *Store) settle() (err error) {
	var f *os.File

	f, err = s.root.OpenFile(settleFile, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, stateMode)
	if err != nil {
		goto end
	}
	_, err = f.WriteString("\n")
	err = errors.Join(err, f.Sync(), f.Close())
end:
	return err
}
