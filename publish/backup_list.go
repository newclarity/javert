package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/newclarity/javert/sitefiles"
)

// maxCompared is the size of the largest file that is shown as text.
const maxCompared = 1 << 20

// Snapshot is the unpublished files as they were at one time.
type Snapshot struct {
	ID   string
	Time time.Time
	// Computer is the name of the computer's snapshots.
	Computer string
	// Here is whether it was made on this computer, and Pushed whether the remote
	// has it.
	Here, Pushed bool
	FilesTotal   int
}

// Action is what restoring a file does.
type Action string

const (
	Create  Action = "create"
	Change  Action = "change"
	Delete  Action = "delete"
	Nothing Action = "none"
)

// SnapshotFile is a file of a snapshot, compared with the one in the site now.
type SnapshotFile struct {
	Path   sitefiles.Path
	Action Action
	// Version is that of the file in the site now.
	Version sitefiles.Version
}

// List returns the snapshots that this computer has, the newest first, and how
// many there are.
func (b *Backups) List(ctx context.Context, limit, offset int) (list []Snapshot, total int, err error) {
	var out string
	var s BackupState
	var store = b.store()

	s, err = b.readState()
	if err != nil || !isFolder(b.storeDir()) {
		goto end
	}
	out, err = store.run(ctx, nil, "for-each-ref", "--format=%(refname)", backupRefs)
	if err != nil {
		goto end
	}
	for _, ref := range strings.Fields(out) {
		computer := strings.TrimPrefix(ref, backupRefs)
		pushed, _ := store.run(ctx, nil, "rev-parse", "--verify", "-q", pushedRefs+computer)
		isPushed := false
		out, err = store.run(ctx, nil, "log", "--format=%H %cI", ref)
		if err != nil {
			goto end
		}
		for _, line := range strings.Split(out, "\n") {
			var at time.Time
			id, when, _ := strings.Cut(line, " ")
			at, err = time.Parse(time.RFC3339, when)
			if err != nil {
				goto end
			}
			isPushed = isPushed || id == pushed
			list = append(list, Snapshot{ID: id, Time: at.UTC(), Computer: computer, Here: computer == s.ID, Pushed: isPushed})
		}
	}
	slices.SortStableFunc(list, func(a, b Snapshot) int { return b.Time.Compare(a.Time) })
	total = len(list)
	list = list[min(offset, total):]
	list = list[:min(limit, len(list))]
	for i := range list {
		var files map[string]string
		var gone []string
		files, gone, err = b.contents(ctx, list[i].ID)
		if err != nil {
			goto end
		}
		list[i].FilesTotal = len(files) + len(gone)
	}
end:
	return list, total, err
}

// contents returns the files of a snapshot with their hashes, and the names of
// those that were deleted.
func (b *Backups) contents(ctx context.Context, id string) (files map[string]string, gone []string, err error) {
	var store = b.store()

	files = map[string]string{}
	out, err := store.run(ctx, nil, "ls-tree", "-r", "-z", id)
	if err != nil {
		goto end
	}
	for _, line := range zlines(out) {
		about, name, _ := strings.Cut(line, "\t")
		parts := strings.Fields(about)
		file, isFile := strings.CutPrefix(name, snapshotFiles)
		switch {
		case isFile && len(parts) == 3:
			files[file] = parts[2]
		case name == snapshotGone:
			out, err = store.run(ctx, nil, "cat-file", "blob", parts[2])
			if err == nil {
				err = json.Unmarshal([]byte(out), &gone)
			}
			if err != nil {
				goto end
			}
		}
	}
end:
	return files, gone, err
}

// known reports whether an id is that of a snapshot, and not of anything else.
func (b *Backups) known(ctx context.Context, id string) (err error) {
	var out string

	if !markPattern.MatchString(id) || !isFolder(b.storeDir()) {
		err = NewErr(ErrNoSnapshot, "id", id)
		goto end
	}
	out, err = b.store().run(ctx, nil, "for-each-ref", "--format=%(refname)", "--contains", id, backupRefs)
	if err != nil || out == "" {
		err = errors.Join(NewErr(ErrNoSnapshot, "id", id), ctx.Err())
	}
end:
	return err
}

// Find returns one snapshot with its files by path.
func (b *Backups) Find(ctx context.Context, id string) (s Snapshot, files []SnapshotFile, err error) {
	var all []Snapshot
	var hashes map[string]string
	var gone []string

	err = b.known(ctx, id)
	if err != nil {
		goto end
	}
	all, _, err = b.List(ctx, 1<<30, 0)
	if err != nil {
		goto end
	}
	s = all[slices.IndexFunc(all, func(s Snapshot) bool { return s.ID == id })]
	hashes, gone, err = b.contents(ctx, id)
	if err != nil {
		goto end
	}
	for name := range hashes {
		var f SnapshotFile
		f, err = b.compare(ctx, id, name, false)
		if err != nil {
			goto end
		}
		files = append(files, f)
	}
	for _, name := range gone {
		var f SnapshotFile
		f, err = b.compare(ctx, id, name, true)
		if err != nil {
			goto end
		}
		files = append(files, f)
	}
	slices.SortFunc(files, func(a, b SnapshotFile) int { return strings.Compare(string(a.Path), string(b.Path)) })
end:
	return s, files, err
}

func (b *Backups) compare(ctx context.Context, id, name string, isGone bool) (f SnapshotFile, err error) {
	var now, then sitefiles.Content

	now, err = b.now(name)
	if err != nil {
		goto end
	}
	if !isGone {
		then, err = b.then(ctx, id, name)
		if err != nil {
			goto end
		}
	}
	f = SnapshotFile{Path: sitefiles.Path(name), Version: now.Version(), Action: actionFrom(now, then)}
end:
	return f, err
}

func actionFrom(now, then sitefiles.Content) Action {
	switch {
	case now.Version() == then.Version():
		return Nothing
	case !now.Exists:
		return Create
	case !then.Exists:
		return Delete
	}
	return Change
}

// now returns a file of the site as it is.
func (b *Backups) now(name string) (c sitefiles.Content, err error) {
	if !sitefiles.Path(name).Valid() {
		err = NewErr(sitefiles.ErrInvalidPath, "path", name)
		goto end
	}
	c.Data, err = os.ReadFile(filepath.Join(string(b.site.Dir), filepath.FromSlash(name)))
	c.Exists = err == nil
	if errors.Is(err, os.ErrNotExist) || isNotDir(err) {
		err = nil
	}
end:
	return c, err
}

// then returns a file of a snapshot.
func (b *Backups) then(ctx context.Context, id, name string) (c sitefiles.Content, err error) {
	out, err := b.store().bytes(ctx, "cat-file", "blob", id+":"+snapshotFiles+name)
	if err == nil {
		c = sitefiles.FileContent(out)
	}
	return c, err
}

// Side is a file as it is now, or as it was in a snapshot.
type Side struct {
	Exists bool
	Size   int
	// Type is the media type.
	Type string
	// Text is nil if it is not text, or too large to compare.
	Text *string
}

func newSide(name string, c sitefiles.Content) (s Side) {
	s.Exists, s.Size = c.Exists, len(c.Data)
	if !c.Exists {
		return s
	}
	s.Type = mime.TypeByExtension(path.Ext(name))
	if s.Type == "" {
		s.Type = http.DetectContentType(c.Data)
	}
	if len(c.Data) <= maxCompared && utf8.Valid(c.Data) && !bytes.ContainsRune(c.Data, 0) {
		s.Text = new(string(c.Data))
	}
	return s
}

// File returns a file of a snapshot, and the one in the site now. The error is
// ErrNoSnapshot if the snapshot says nothing about it.
func (b *Backups) File(ctx context.Context, id, name string) (now, then Side, err error) {
	var c sitefiles.Content
	var files map[string]string
	var gone []string

	err = b.known(ctx, id)
	if err != nil {
		goto end
	}
	files, gone, err = b.contents(ctx, id)
	if err != nil {
		goto end
	}
	if files[name] == "" && !slices.Contains(gone, name) {
		err = NewErr(ErrNoSnapshot, "id", id, "path", name)
		goto end
	}
	c, err = b.now(name)
	if err != nil {
		goto end
	}
	now = newSide(name, c)
	if files[name] != "" {
		c, err = b.then(ctx, id, name)
		then = newSide(name, c)
	}
end:
	return now, then, err
}

// Pick is a file to restore, as the user saw it in the site.
type Pick struct {
	Path    sitefiles.Path
	Version sitefiles.Version
}

// Restore gives save the changes that bring files back as they were in a
// snapshot. Before that it makes a snapshot of the files as they are, and returns
// its id, or that of the last one if it has them. The error is
// sitefiles.ErrFileChanged if a file is not as the user saw it.
func (b *Backups) Restore(ctx context.Context, id string, picks []Pick, save func(edits []sitefiles.Edit) error) (safety string, err error) {
	var edits []sitefiles.Edit
	var files map[string]string
	var gone []string

	err = b.known(ctx, id)
	if err != nil {
		goto end
	}
	files, gone, err = b.contents(ctx, id)
	if err != nil {
		goto end
	}
	for _, pick := range picks {
		var e sitefiles.Edit
		name := string(pick.Path)
		if files[name] == "" && !slices.Contains(gone, name) {
			err = NewErr(ErrNoSnapshot, "id", id, "path", name)
			goto end
		}
		e.Path = pick.Path
		e.Before, err = b.now(name)
		if err == nil && e.Before.Version() != pick.Version {
			err = NewErr(sitefiles.ErrFileChanged, "path", name)
		}
		if err == nil && files[name] != "" {
			e.After, err = b.then(ctx, id, name)
		}
		if err != nil {
			goto end
		}
		if actionFrom(e.Before, e.After) != Nothing {
			edits = append(edits, e)
		}
	}
	err = b.locked(ctx, func() (err error) {
		var source *repo
		var remote string
		var s BackupState

		source, remote, err = b.openSource(ctx)
		if err != nil {
			return err
		}
		s, err = b.readState()
		if err == nil && s.ID == "" {
			s.ID, err = b.beginHere()
		}
		if err == nil {
			safety, _, err = b.snapshot(ctx, source, remote, s.ID)
		}
		return err
	})
	if err == nil && len(edits) > 0 {
		err = save(edits)
	}
end:
	return safety, err
}

// beginHere gives this computer's snapshots a name.
func (b *Backups) beginHere() (id string, err error) {
	id = newID()
	err = b.change(func(s *BackupState) { s.ID = id })
	return id, err
}

// Fetch gets the snapshots that the user's other computers pushed, and forgets
// those that are gone from the remote.
func (b *Backups) Fetch(ctx context.Context) error {
	return b.locked(ctx, func() (err error) {
		source, remote, err := b.openSource(ctx)
		if err == nil {
			_, err = b.fetch(ctx, source, remote)
		}
		return err
	})
}

// fetch returns what every ref for backups on the remote has, this computer's
// included.
func (b *Backups) fetch(ctx context.Context, source *repo, remote string) (there map[string]string, err error) {
	var s BackupState
	var out string
	var known []string
	var args = []string{"fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", remote}
	var store = b.store()

	there = map[string]string{}
	s, err = b.readState()
	if err != nil {
		goto end
	}
	out, err = source.network(ctx, Unreachable, "ls-remote", remote, backupRefs+"*")
	if err != nil {
		goto end
	}
	for line := range strings.Lines(out) {
		commit, ref, _ := strings.Cut(strings.TrimSpace(line), "\t")
		computer, isBackup := strings.CutPrefix(ref, backupRefs)
		if isBackup && computerPattern.MatchString(computer) {
			there[computer] = commit
			args = append(args, ref)
		}
	}
	if len(there) > 0 {
		_, err = source.network(ctx, Unreachable, args...)
		if err != nil {
			goto end
		}
	}
	for computer, commit := range there {
		if computer == s.ID {
			continue
		}
		for _, ref := range []string{backupRefs, pushedRefs} {
			_, err = store.run(ctx, nil, "update-ref", ref+computer, commit)
			if err != nil {
				goto end
			}
		}
	}
	out, err = store.run(ctx, nil, "for-each-ref", "--format=%(refname)", backupRefs, pushedRefs)
	if err != nil {
		goto end
	}
	known = strings.Fields(out)
	for _, ref := range known {
		computer := path.Base(ref)
		if computer == s.ID || there[computer] != "" {
			continue
		}
		_, err = store.run(ctx, nil, "update-ref", "-d", ref)
		if err != nil {
			goto end
		}
	}
end:
	return there, err
}
