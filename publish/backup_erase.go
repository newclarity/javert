package publish

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// computerPattern is what the names of computers look like. Nothing else on a
// remote is Javert's to change.
var computerPattern = regexp.MustCompile(`^[a-z0-9]{10,40}$`)

const eraseTries = 3

// Erase removes files from all snapshots, here and on the remote, those of the
// user's other computers too. It returns how many computers' snapshots had them.
// The snapshots without the files go to the remote under another name, and only
// once they are there the old ones are deleted, if they are still as they were. If
// that fails, the error says that the files are still in the backups.
//
// A Git host can keep what was deleted for a while.
func (b *Backups) Erase(ctx context.Context, wanted func(file string) bool) (found int, err error) {
	if !isFolder(b.storeDir()) {
		// A repository can have those of other computers all the same.
		_, statErr := b.readState()
		if statErr != nil {
			return 0, statErr
		}
	}
	err = b.locked(ctx, func() (err error) {
		source, remote, err := b.openSource(ctx)
		if err != nil {
			return b.eraseHere(ctx, wanted, &found, err)
		}
		// The same names are used again if something changes meanwhile.
		names := map[string]string{}
		for range eraseTries {
			var again bool
			again, err = b.eraseOnce(ctx, source, remote, wanted, names)
			if err != nil || !again {
				break
			}
		}
		found = len(names)
		return err
	})
	if err != nil {
		err = NewErr(ErrStillInBackups, err)
	}
	return found, err
}

// eraseHere is for a site without a remote, that had snapshots all the same.
func (b *Backups) eraseHere(ctx context.Context, wanted func(string) bool, found *int, cause error) (err error) {
	if !isFolder(b.storeDir()) {
		return nil
	}
	s, err := b.readState()
	if err != nil {
		return err
	}
	pushed, _ := b.store().run(ctx, nil, "for-each-ref", "--format=%(refname)", pushedRefs)
	if pushed != "" {
		// The remote has some, and cannot be asked.
		return cause
	}
	tip, _ := b.store().run(ctx, nil, "rev-parse", "--verify", "-q", backupRefs+s.ID)
	if tip == "" {
		return nil
	}
	clean, had, err := b.without(ctx, tip, wanted)
	if err == nil && had {
		*found = 1
		_, err = b.replaceOwn(ctx, s.ID, newID(), clean, false)
	}
	return err
}

// eraseOnce returns again if a ref changed meanwhile.
func (b *Backups) eraseOnce(ctx context.Context, source *repo, remote string, wanted func(string) bool, names map[string]string) (again bool, err error) {
	var there map[string]string
	var s BackupState
	var store = b.store()

	there, err = b.fetch(ctx, source, remote)
	if err != nil {
		goto end
	}
	s, err = b.readState()
	if err != nil {
		goto end
	}
	if s.ID != "" {
		// This computer can have snapshots that are not pushed.
		tip, _ := store.run(ctx, nil, "rev-parse", "--verify", "-q", backupRefs+s.ID)
		if tip != "" && there[s.ID] == "" {
			there[s.ID] = ""
		}
	}
	for computer, old := range there {
		var clean, arrived, tip string
		var had, changed bool

		tip = old
		if computer == s.ID {
			own, _ := store.run(ctx, nil, "rev-parse", "--verify", "-q", backupRefs+s.ID)
			if own != "" && (old == "" || store.is(ctx, "merge-base", "--is-ancestor", old, own)) {
				tip = own
			}
		}
		clean, had, err = b.without(ctx, tip, wanted)
		if err != nil {
			goto end
		}
		if !had {
			continue
		}
		if names[computer] == "" {
			names[computer] = newID()
		}
		if old != "" {
			if clean != "" {
				_, err = source.network(ctx, PushFailed, "push", "--quiet", "--no-verify", "--no-follow-tags", "--recurse-submodules=no", remote, clean+":"+backupRefs+names[computer])
				if err != nil {
					goto end
				}
				arrived, err = source.refAt(ctx, remote, backupRefs+names[computer])
				if err == nil && arrived != clean {
					err = refuse(PushFailed, "The remote does not have the snapshots without the files", nil)
				}
				if err != nil {
					goto end
				}
			}
			changed, err = b.deleteRef(ctx, source, remote, backupRefs+computer, old)
			if err != nil {
				goto end
			}
			if changed {
				again = true
				continue
			}
		}
		if computer == s.ID {
			_, err = b.replaceOwn(ctx, computer, names[computer], clean, old != "")
		} else {
			err = b.replaceOther(ctx, computer, names[computer], clean)
		}
		if err != nil {
			goto end
		}
	}
	if len(names) > 0 && !again {
		err = b.cleanStore(ctx)
	}
end:
	return again, err
}

// deleteRef deletes one of Javert's refs on the remote, if it is still at a
// commit. changed is true if it is not.
func (b *Backups) deleteRef(ctx context.Context, source *repo, remote, ref, at string) (changed bool, err error) {
	var now string

	computer, isBackup := strings.CutPrefix(ref, backupRefs)
	if !isBackup || !computerPattern.MatchString(computer) {
		err = NewErr(ErrNotBackup, "ref", ref)
		goto end
	}
	// The lease makes the host compare. Nothing is overwritten.
	_, err = source.network(ctx, PushFailed, "push", "--quiet", "--no-verify", "--force-with-lease="+ref+":"+at, remote, ":"+ref)
	if err == nil {
		goto end
	}
	now, _ = source.refAt(ctx, remote, ref)
	if now != at && ctx.Err() == nil {
		changed, err = now != "", nil
	}
end:
	return changed, err
}

// replaceOwn gives this computer's snapshots another name and history. clean is ""
// if none are left.
func (b *Backups) replaceOwn(ctx context.Context, old, id, clean string, pushed bool) (name string, err error) {
	var store = b.store()

	err = b.change(func(s *BackupState) { s.ID = id })
	if err == nil && clean != "" {
		_, err = store.run(ctx, nil, "update-ref", backupRefs+id, clean)
	}
	if err == nil && clean != "" && pushed {
		_, err = store.run(ctx, nil, "update-ref", pushedRefs+id, clean)
	}
	for _, ref := range []string{backupRefs + old, pushedRefs + old} {
		if err == nil {
			_, err = store.run(ctx, nil, "update-ref", "-d", ref)
		}
	}
	return id, err
}

func (b *Backups) replaceOther(ctx context.Context, old, id, clean string) (err error) {
	for _, refs := range []string{backupRefs, pushedRefs} {
		if err == nil && clean != "" {
			_, err = b.store().run(ctx, nil, "update-ref", refs+id, clean)
		}
		if err == nil {
			_, err = b.store().run(ctx, nil, "update-ref", "-d", refs+old)
		}
	}
	return err
}

// without makes the snapshots up to tip again without some files, with the same
// times, so that the same ones come out if it is done twice. had is false if none
// of them has such a file. Snapshots that have nothing left are left out.
func (b *Backups) without(ctx context.Context, tip string, wanted func(string) bool) (clean string, had bool, err error) {
	var commits []string
	var last string
	var store = b.store()

	out, err := store.run(ctx, nil, "rev-list", "--reverse", "--first-parent", tip)
	if err != nil {
		goto end
	}
	commits = strings.Fields(out)
	for _, commit := range commits {
		var files map[string]string
		var gone []string
		files, gone, err = b.contents(ctx, commit)
		if err != nil {
			goto end
		}
		had = had || slices.ContainsFunc(gone, wanted)
		for file := range files {
			had = had || wanted(file)
		}
	}
	if !had {
		goto end
	}
	for _, commit := range commits {
		var tree, date string
		tree, err = b.treeWithout(ctx, commit, wanted)
		if err != nil {
			goto end
		}
		if tree == "" || tree == last {
			continue
		}
		date, err = store.run(ctx, nil, "show", "-s", "--format=%cI", commit)
		if err != nil {
			goto end
		}
		args := []string{"commit-tree", tree, "-m", "Backup"}
		if clean != "" {
			args = append(args, "-p", clean)
		}
		clean, err = store.run(ctx, &call{env: []string{"GIT_AUTHOR_DATE=" + date, "GIT_COMMITTER_DATE=" + date}}, args...)
		if err != nil {
			goto end
		}
		last = tree
	}
end:
	return clean, had, err
}

// treeWithout returns the tree of a snapshot without some files, or "" if nothing
// is left.
func (b *Backups) treeWithout(ctx context.Context, commit string, wanted func(string) bool) (tree string, err error) {
	var entries strings.Builder
	var gone, left []string
	var data []byte
	var hash string
	var store = b.store()

	out, err := store.run(ctx, nil, "ls-tree", "-r", "-z", commit)
	if err != nil {
		goto end
	}
	for _, line := range zlines(out) {
		about, name, _ := strings.Cut(line, "\t")
		parts := strings.Fields(about)
		file, isFile := strings.CutPrefix(name, snapshotFiles)
		if isFile && len(parts) == 3 && !wanted(file) {
			entries.WriteString(parts[0] + " " + parts[2] + "\t" + name + "\x00")
		}
	}
	_, gone, err = b.contents(ctx, commit)
	if err != nil {
		goto end
	}
	for _, file := range gone {
		if !wanted(file) {
			left = append(left, file)
		}
	}
	if len(left) > 0 {
		data, err = json.Marshal(left)
		if err == nil {
			hash, err = store.run(ctx, &call{input: data}, "hash-object", "-w", "--stdin")
		}
		if err != nil {
			goto end
		}
		entries.WriteString("100644 " + hash + "\t" + snapshotGone + "\x00")
	}
	if entries.Len() > 0 {
		tree, err = b.writeTree(ctx, store, entries.String())
	}
end:
	return tree, err
}
