package publish

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/sitefiles"
)

// settingsName is the site's own settings. Git ignores them where a .gitignore
// hides all of .javert, and not only the working files there.
const settingsName = string(engine.SettingsFile)

// unpublished is what a snapshot is made of. Paths are from the site's root.
type unpublished struct {
	files, gone []string
	executable  map[string]bool
	leftOut     []LeftOut
}

// snapshot makes one of the unpublished files. made is false if they are as in
// the last one, or if there are none. tip is the last snapshot, or "".
func (b *Backups) snapshot(ctx context.Context, source *repo, remote, id string) (tip string, made bool, err error) {
	var u unpublished
	var tree, was string
	var store = b.store()

	tip, _ = store.run(ctx, nil, "rev-parse", "--verify", "-q", backupRefs+id)
	err = b.site.Alone(ctx, func() (err error) {
		u, err = b.unpublished(ctx, source, remote)
		if err == nil && len(u.files)+len(u.gone) > 0 {
			tree, err = b.treeOf(ctx, store, u)
		}
		return err
	})
	if err == nil {
		err = b.change(func(s *BackupState) { s.LeftOut = u.leftOut })
	}
	if err != nil || tree == "" {
		goto end
	}
	{
		args := []string{"commit-tree", tree, "-m", "Backup"}
		if tip != "" {
			was, err = store.run(ctx, nil, "rev-parse", tip+"^{tree}")
			if err != nil || was == tree {
				goto end
			}
			args = append(args, "-p", tip)
		}
		tip, err = store.run(ctx, nil, args...)
	}
	if err != nil {
		goto end
	}
	_, err = store.run(ctx, nil, "update-ref", backupRefs+id, tip)
	made = err == nil
end:
	return tip, made, err
}

// unpublished finds the files that are not as in the last commit that the remote
// has.
func (b *Backups) unpublished(ctx context.Context, source *repo, remote string) (u unpublished, err error) {
	var base, out string
	var names []string
	var folders []sitefiles.Path
	var changed map[sitefiles.Path]sitefiles.Content

	u.executable = map[string]bool{}
	folders, err = b.site.Folders(ctx)
	if err != nil {
		goto end
	}
	changed, err = b.site.Changed(ctx)
	if err != nil {
		goto end
	}
	base, err = source.onRemote(ctx, remote)
	if err != nil {
		goto end
	}
	if base == "" {
		out, err = source.run(ctx, nil, "ls-files", "-z", "--cached")
	} else {
		out, err = source.run(ctx, nil, "diff", "-z", "--name-only", "--no-renames", "--no-ext-diff", "--ignore-submodules=all", base)
	}
	if err != nil {
		goto end
	}
	names = zlines(out)
	out, err = source.run(ctx, nil, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		goto end
	}
	names = append(names, zlines(out)...)
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		file, inside := source.inSite(name)
		if !inside || !inScope(file, folders, changed) {
			continue
		}
		info, statErr := os.Lstat(filepath.Join(source.root, filepath.FromSlash(name)))
		switch {
		case errors.Is(statErr, os.ErrNotExist) || isNotDir(statErr):
			u.gone = append(u.gone, file)
		case statErr != nil:
			err = statErr
			goto end
		case !info.Mode().IsRegular():
			if !info.IsDir() {
				u.leftOut = append(u.leftOut, LeftOut{Path: file, Reason: "it is a link, and not a file"})
			}
		case info.Size() > maxBackupFile:
			u.leftOut = append(u.leftOut, LeftOut{Path: file, Reason: "it is over 50 MB, which Git hosts refuse"})
		case strings.ContainsAny(file, "\n\""):
			u.leftOut = append(u.leftOut, LeftOut{Path: file, Reason: "its name has characters that cannot be backed up"})
		default:
			u.files = append(u.files, file)
			u.executable[file] = info.Mode().Perm()&0o100 != 0
		}
	}
	{
		_, statErr := os.Lstat(filepath.Join(source.root, filepath.FromSlash(source.prefix+settingsName)))
		if statErr == nil && source.ignores(ctx, source.prefix+settingsName) {
			u.leftOut = append(u.leftOut, LeftOut{Path: settingsName, Reason: "Git ignores it. If a .gitignore file has the line /.javert/, change that to /.javert/work/"})
		}
	}
end:
	return u, err
}

// onRemote returns the last commit before HEAD, or HEAD itself, that the remote
// has as far as this computer knows. It is "" if there is none.
func (r *repo) onRemote(ctx context.Context, remote string) (commit string, err error) {
	var out string

	head, headErr := r.run(ctx, nil, "rev-parse", "--verify", "-q", "HEAD^{commit}")
	if headErr != nil {
		err = ctx.Err()
		goto end
	}
	out, err = r.run(ctx, nil, "rev-list", "--boundary", head, "--not", "--remotes="+remote)
	if err != nil {
		goto end
	}
	if out == "" {
		commit = head
		goto end
	}
	for _, line := range strings.Split(out, "\n") {
		boundary, isBoundary := strings.CutPrefix(line, "-")
		if isBoundary {
			commit = boundary
			break
		}
	}
end:
	return commit, err
}

// treeOf writes the files to the store just as they are, whatever the site's Git
// settings say about them.
func (b *Backups) treeOf(ctx context.Context, store *repo, u unpublished) (tree string, err error) {
	var out string
	var gone []byte
	var entries, paths strings.Builder

	if len(u.files) > 0 {
		for _, file := range u.files {
			paths.WriteString(filepath.Join(string(b.site.Dir), filepath.FromSlash(file)) + "\n")
		}
		out, err = store.run(ctx, &call{input: []byte(paths.String())}, "hash-object", "-w", "--no-filters", "--stdin-paths")
		if err != nil {
			goto end
		}
		hashes := strings.Split(out, "\n")
		if len(hashes) != len(u.files) {
			err = NewErr(ErrGit, "command", "hash-object")
			goto end
		}
		for i, file := range u.files {
			mode := "100644"
			if u.executable[file] {
				mode = "100755"
			}
			entries.WriteString(mode + " " + hashes[i] + "\t" + snapshotFiles + file + "\x00")
		}
	}
	if len(u.gone) > 0 {
		gone, err = json.Marshal(u.gone)
		if err == nil {
			out, err = store.run(ctx, &call{input: gone}, "hash-object", "-w", "--stdin")
		}
		if err != nil {
			goto end
		}
		entries.WriteString("100644 " + out + "\t" + snapshotGone + "\x00")
	}
	tree, err = b.writeTree(ctx, store, entries.String())
end:
	return tree, err
}

// writeTree makes a tree of entries as Git lists them, by way of an index of its
// own.
func (b *Backups) writeTree(ctx context.Context, store *repo, entries string) (tree string, err error) {
	var index string

	dir, err := os.MkdirTemp(string(b.site.Work), "index-*")
	if err != nil {
		goto end
	}
	index = "GIT_INDEX_FILE=" + filepath.Join(dir, "index")
	_, err = store.run(ctx, &call{env: []string{index}, input: []byte(entries)}, "update-index", "-z", "--add", "--index-info")
	if err == nil {
		tree, err = store.run(ctx, &call{env: []string{index}}, "write-tree")
	}
	err = errors.Join(err, os.RemoveAll(dir))
end:
	return tree, err
}

// push brings the remote's ref up to the last snapshot.
func (b *Backups) push(ctx context.Context, source *repo, remote, id string) (message string, err error) {
	var tip, pushed, there, text string
	var store = b.store()

	tip, _ = store.run(ctx, nil, "rev-parse", "--verify", "-q", backupRefs+id)
	if tip == "" {
		message = "There is nothing to back up."
		goto end
	}
	pushed, _ = store.run(ctx, nil, "rev-parse", "--verify", "-q", pushedRefs+id)
	there, err = source.refAt(ctx, remote, backupRefs+id)
	if err != nil {
		goto end
	}
	switch {
	case there == tip:
		message = "There was nothing new to back up."
		goto pushed
	case there == "" && pushed != "":
		// Something was erased from the snapshots on another computer. Those here
		// still have it, so this computer begins anew.
		id, err = b.beginAnew(ctx, id, "")
		if err == nil {
			tip, _, err = b.snapshot(ctx, source, remote, id)
		}
	case there != "" && !store.is(ctx, "merge-base", "--is-ancestor", there, tip):
		// Two computers have the same name, as after one was copied to the other.
		id, err = b.beginAnew(ctx, id, tip)
	}
	if err != nil || tip == "" {
		goto end
	}
	_, err = source.network(ctx, PushFailed, "push", "--quiet", "--no-verify", "--no-follow-tags", "--recurse-submodules=no", remote, tip+":"+backupRefs+id)
	if err != nil {
		text = said(err)
		if containsAny(text, "non-fast-forward", "fetch first") {
			err = refuse(PushFailed, "The backups on the remote changed meanwhile. Javert tries again later", err)
		}
		goto end
	}
	message = "Backed up."
pushed:
	_, err = store.run(ctx, nil, "update-ref", pushedRefs+id, tip)
end:
	return message, err
}

// refAt returns the commit that a ref on a remote has, or "".
func (r *repo) refAt(ctx context.Context, remote, ref string) (commit string, err error) {
	out, err := r.network(ctx, Unreachable, "ls-remote", remote, ref)
	for line := range strings.Lines(out) {
		id, name, _ := strings.Cut(strings.TrimSpace(line), "\t")
		if name == ref {
			commit = id
		}
	}
	return commit, err
}

// beginAnew gives this computer's snapshots another name. Without a tip, those
// that there are go.
func (b *Backups) beginAnew(ctx context.Context, old, tip string) (id string, err error) {
	var store = b.store()

	id = newID()
	err = b.change(func(s *BackupState) { s.ID = id })
	if err == nil && tip != "" {
		_, err = store.run(ctx, nil, "update-ref", backupRefs+id, tip)
	}
	for _, ref := range []string{backupRefs + old, pushedRefs + old} {
		if err == nil {
			_, err = store.run(ctx, nil, "update-ref", "-d", ref)
		}
	}
	if err == nil && tip == "" {
		err = b.cleanStore(ctx)
	}
	return id, err
}

// cleanStore deletes what no snapshot has any more.
func (b *Backups) cleanStore(ctx context.Context) (err error) {
	_, err = b.store().run(ctx, nil, "gc", "--quiet", "--prune=now")
	return err
}
