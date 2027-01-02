package publish

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"gopkg.in/yaml.v3"

	"github.com/newclarity/javert/engine"
)

// Ahead says what the remote has on the branch that is checked out.
type Ahead string

const (
	UpToDate Ahead = "up_to_date"
	// BehindRemote means that the newer commits can be pulled, and Blocked that
	// changed files on this computer are in their way.
	BehindRemote Ahead = "behind"
	Blocked      Ahead = "blocked"
	// DivergedFromRemote means that both sides have commits of their own.
	DivergedFromRemote Ahead = "diverged"
	// AheadUnknown means that the remote could not be asked, or has no such
	// branch.
	AheadUnknown Ahead = "unknown"
)

const (
	// maxNewer is how many commits are listed, and how many files.
	maxNewer = 200
	// remoteWait is how long a look at the remote may take.
	remoteWait = 20 * time.Second
)

// Newer is what the remote has that this computer does not.
type Newer struct {
	State          Ahead
	Branch, Remote string
	// To is the last commit on the remote, which Pull wants to hear again.
	To string
	// Commits are the newest ones, and CommitsTotal says how many there are. They
	// include those that Javert made on another computer.
	Commits      []Commit
	CommitsTotal int
	// Files are those that change, as paths from the site's folder. One outside it
	// starts with ../
	Files      []string
	FilesTotal int
	// InTheWay are changed files on this computer that would be overwritten.
	InTheWay []string
	// SettingsChanged are the settings in .javert/config.yaml that change, by the names at
	// the top. They can have commands that run when the site is published.
	SettingsChanged []string
	// Message says it in plain words.
	Message string
}

// change is a file that differs between two commits.
type change struct {
	name string
	// status is A, M, D or T, as Git has it.
	status string
	// isModule is true for another repository inside this one.
	isModule bool
}

// CheckRemote gets what the remote has on the branch that is checked out, and
// changes no file and no branch on this computer. That the remote cannot be asked
// is no error. The error is ErrAlready while the site is being published.
func (d *Desk) CheckRemote(ctx context.Context) (n Newer, err error) {
	var lock *flock.Flock
	var refused *Refused

	short, cancel := context.WithTimeout(ctx, remoteWait)
	defer cancel()
	lock, err = d.lockIdle()
	if err != nil {
		goto end
	}
	n, _, err = d.lookAtRemote(short)
	err = errors.Join(err, lock.Close())
	if ctx.Err() != nil {
		err = ctx.Err()
		goto end
	}
	switch {
	case err != nil && short.Err() != nil:
		n.State, n.Message, err = AheadUnknown, "The Git host did not answer in time. Try again later.", nil
	case errors.As(err, &refused):
		n.State, n.Message, err = AheadUnknown, refused.Message+".", nil
	}
end:
	return n, err
}

// lockIdle is lock if this Desk is not publishing either.
func (d *Desk) lockIdle() (lock *flock.Flock, err error) {
	d.mu.Lock()
	i := slices.IndexFunc(d.list, func(e *filed) bool { return e.State == Running })
	d.mu.Unlock()
	if i >= 0 {
		err = NewErr(ErrAlready)
		goto end
	}
	lock, err = d.lock()
end:
	return lock, err
}

func (d *Desk) lookAtRemote(ctx context.Context) (n Newer, r *repo, err error) {
	var head, there string
	var exists bool
	var found *Newer

	r, err = openRepo(ctx, string(d.site.Git), string(d.site.Dir), &output{})
	if err != nil {
		goto end
	}
	// Empty means that no program may ask for a password either.
	r.env = []string{"GIT_ASKPASS="}
	n.Branch, head, err = r.ready(ctx)
	if err != nil {
		goto end
	}
	n.Remote, err = r.remote(ctx, n.Branch)
	if err != nil {
		goto end
	}
	there, exists, err = r.fetch(ctx, n.Remote, n.Branch)
	if err != nil {
		goto end
	}
	if !exists {
		err = refuse(NoBranch, "There is no branch "+n.Branch+" on "+n.Remote, nil)
		goto end
	}
	found, err = r.newer(ctx, n.Remote, n.Branch, head, there)
	if err == nil {
		n = *found
	}
end:
	return n, r, err
}

// newer compares the branch that is checked out, at head, with there, the same
// branch on the remote.
func (r *repo) newer(ctx context.Context, remote, branch, head, there string) (n *Newer, err error) {
	var changes []change
	var settings string

	n = &Newer{State: UpToDate, Branch: branch, Remote: remote, To: there}
	if r.is(ctx, "merge-base", "--is-ancestor", there, head) {
		n.Message = branch + " has everything that is on " + remote + "."
		goto end
	}
	n.Commits, err = r.commits(ctx, head, there)
	if err != nil {
		goto end
	}
	n.CommitsTotal = len(n.Commits)
	n.Commits = n.Commits[:min(maxNewer, len(n.Commits))]
	if !r.is(ctx, "merge-base", "--is-ancestor", head, there) {
		n.State = DivergedFromRemote
		n.Message = "Both " + branch + " on " + remote + " and this computer have commits that the other does not have, so they have to be merged, which Javert does not do. Use `git pull` in a terminal, or your editor."
		goto end
	}
	changes, err = r.changes(ctx, head, there)
	if err != nil {
		goto end
	}
	n.InTheWay, err = r.inTheWay(ctx, changes)
	if err != nil {
		goto end
	}
	settings = r.prefix + string(engine.SettingsFile)
	if slices.ContainsFunc(changes, func(c change) bool { return c.name == settings }) {
		n.SettingsChanged = r.changedSettings(ctx, settings, head, there)
	}
	n.State, n.Message = BehindRemote, commitCount(n.CommitsTotal)+" on "+remote+" can be pulled."
	for _, c := range changes {
		n.Files = append(n.Files, r.fromSite(c.name))
	}
	n.FilesTotal = len(n.Files)
	n.Files = n.Files[:min(maxNewer, len(n.Files))]
	if len(n.InTheWay) > 0 {
		n.State = Blocked
		n.Message = commitCount(n.CommitsTotal) + " on " + remote + " cannot be pulled yet, because files on this computer that are not committed are in the way, such as " + n.InTheWay[0] + ". Commit them or move them away first."
	}
	if slices.Contains(n.SettingsChanged, "publish") {
		n.Message += " They change the settings for publishing in " + string(engine.SettingsFile) + ", which can have commands that run on this computer."
	}
	if slices.ContainsFunc(changes, func(c change) bool { return c.isModule }) {
		n.Message += " They also use another version of a repository inside this one, such as a theme: run `git submodule update` afterwards."
	}
end:
	return n, err
}

// changedSettings returns the names at the top of a settings file whose values
// differ between two commits. If one of them cannot be read, all in the other are
// named.
func (r *repo) changedSettings(ctx context.Context, file, from, to string) (names []string) {
	var before, after map[string]any

	for commit, into := range map[string]*map[string]any{from: &before, to: &after} {
		// A commit need not have the file.
		text, _ := r.run(ctx, nil, "show", commit+":"+file)
		if yaml.Unmarshal([]byte(text), into) != nil {
			*into = nil
		}
	}
	for name, value := range after {
		old, existed := before[name]
		if !existed || !reflect.DeepEqual(old, value) {
			names = append(names, name)
		}
	}
	for name := range before {
		_, stays := after[name]
		if !stays {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func commitCount(n int) string {
	if n == 1 {
		return "1 newer commit"
	}
	return strconv.Itoa(n) + " newer commits"
}

// fromSite returns a path from the site's folder for one from the repository's.
func (r *repo) fromSite(name string) string {
	rel, inside := r.inSite(name)
	if !inside {
		rel = strings.Repeat("../", strings.Count(r.prefix, "/")) + name
	}
	return rel
}

// changes returns the files that differ between two commits.
func (r *repo) changes(ctx context.Context, from, to string) (changes []change, err error) {
	out, err := r.run(ctx, nil, "diff-tree", "-r", "-z", "--raw", "--no-renames", from, to)
	if err != nil {
		goto end
	}
	{
		parts := zlines(out)
		for i := 0; i+1 < len(parts); i += 2 {
			about := strings.Fields(parts[i])
			if len(about) == 5 {
				changes = append(changes, change{name: parts[i+1], status: about[4], isModule: about[0] == ":160000" || about[1] == "160000"})
			}
		}
	}
end:
	return changes, err
}

// inTheWay returns the files on this computer that the changes would overwrite
// and that are in no commit, as paths from the site's folder. Git itself refuses
// most of them, but not those that a .gitignore leaves out.
func (r *repo) inTheWay(ctx context.Context, changes []change) (files []string, err error) {
	var out string
	var dirty = map[string]bool{}
	var tracked = map[string]bool{}
	var gone = map[string]bool{}

	out, err = r.run(ctx, &call{env: []string{"GIT_OPTIONAL_LOCKS=0"}}, strings.Fields("status --porcelain -z --no-renames --untracked-files=all")...)
	if err != nil {
		goto end
	}
	for _, line := range zlines(out) {
		dirty[line[3:]] = true
	}
	out, err = r.run(ctx, nil, "ls-files", "-z")
	if err != nil {
		goto end
	}
	for _, name := range zlines(out) {
		tracked[name] = true
	}
	for _, c := range changes {
		if c.status == "D" {
			// On a disk that does not tell capitals apart, a new name can look as if
			// it were taken.
			gone[strings.ToLower(c.name)] = true
		}
	}
	for _, c := range changes {
		var found []string

		switch {
		case dirty[c.name]:
			found = []string{c.name}
		case c.status == "A" && !tracked[c.name] && !gone[strings.ToLower(c.name)]:
			found, err = r.untrackedAt(c.name, tracked)
		}
		if err != nil {
			goto end
		}
		for _, name := range found {
			name = r.fromSite(name)
			if !slices.Contains(files, name) {
				files = append(files, name)
			}
		}
	}
	slices.Sort(files)
end:
	return files, err
}

// untrackedAt returns files that Git does not know where a new file would go: at
// its place, in a folder there, or at the place of one of its folders.
func (r *repo) untrackedAt(name string, tracked map[string]bool) (files []string, err error) {
	var info fs.FileInfo

	for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
		info, err = os.Lstat(filepath.Join(r.root, filepath.FromSlash(dir)))
		if err == nil && !info.IsDir() && !tracked[dir] {
			files = append(files, dir)
		}
	}
	err = filepath.WalkDir(filepath.Join(r.root, filepath.FromSlash(name)), func(at string, e fs.DirEntry, err error) error {
		var rel string

		if errors.Is(err, fs.ErrNotExist) || isNotDir(err) {
			return nil
		}
		if err != nil || e.IsDir() {
			return err
		}
		rel, err = filepath.Rel(r.root, at)
		if err == nil && !tracked[filepath.ToSlash(rel)] {
			files = append(files, filepath.ToSlash(rel))
		}
		return err
	})
	return files, err
}

// Pull moves the branch that is checked out, and the files, forward to a commit
// on the remote: the To of a Newer that the user agreed to. It never merges, and
// overwrites nothing that is not committed. Save calls do while nobody saves
// anything in the site. The error is ErrAlready while the site is being published,
// or a *Refused, and then nothing changed.
func (d *Desk) Pull(ctx context.Context, to string, save func(do func() error) error) (n Newer, err error) {
	var lock *flock.Flock
	var r *repo

	lock, err = d.lockIdle()
	if err != nil {
		goto end
	}
	n, r, err = d.lookAtRemote(ctx)
	if err == nil {
		err = n.refusal(to)
	}
	if err == nil {
		err = save(func() error { return r.forward(ctx, &n) })
	}
	err = errors.Join(err, lock.Close())
end:
	return n, err
}

// refusal says why a commit cannot be pulled, or returns nil.
func (n Newer) refusal(to string) (err error) {
	message := strings.TrimSuffix(n.Message, ".")
	switch {
	case n.To != to:
		err = refuse(RemoteChanged, "The branch "+n.Branch+" on "+n.Remote+" is not as it was when you looked, so nothing was pulled. Look again", nil)
	case n.State == DivergedFromRemote:
		err = refuse(Diverged, message, nil)
	case n.State == Blocked:
		err = refuse(LocalChanges, message, nil)
	}
	return err
}

// forward does what newer says, if all is still as it was.
func (r *repo) forward(ctx context.Context, n *Newer) (err error) {
	var branch, head, now string
	var again *Newer

	if n.State == UpToDate {
		goto end
	}
	branch, head, err = r.ready(ctx)
	if err != nil {
		goto end
	}
	again, err = r.newer(ctx, n.Remote, n.Branch, head, n.To)
	if err != nil {
		goto end
	}
	if branch != n.Branch {
		err = refuse(ChangedMeanwhile, "Another branch was checked out meanwhile, so nothing was pulled. Look again", nil)
		goto end
	}
	*n = *again
	err = n.refusal(n.To)
	if err != nil || n.State == UpToDate {
		goto end
	}
	// Git must not be stopped halfway through the files. The user's hooks run, as
	// after any pull.
	_, err = r.run(context.WithoutCancel(ctx), &call{hooks: true}, "merge", "--ff-only", "--no-autostash", "--quiet", n.To)
	now, _ = r.run(context.WithoutCancel(ctx), nil, "rev-parse", "HEAD")
	if err != nil || now != n.To {
		err = refuse(PullFailed, "Git could not pull the commits: "+strings.TrimSuffix(cmp.Or(said(err), "it did not say why"), "."), err)
	}
end:
	return err
}
