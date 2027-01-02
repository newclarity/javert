package publish

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/sitefiles"
)

const (
	// backupRefs is where snapshots are, outside all branches, so that no host
	// takes them for a version of the site to show.
	backupRefs = "refs/javert/backup/"
	// pushedRefs says in the store which snapshot the remote has.
	pushedRefs = "refs/javert/pushed/"

	// snapshotFiles is the folder of a snapshot that the files are in, and
	// snapshotGone has the names of those that were deleted.
	snapshotFiles = "files/"
	snapshotGone  = "deleted.json"

	backupStateFile = "backup.json"
	backupLockFile  = "backup.lock"
	backupLockWait  = 30 * time.Second

	// maxBackupFile is the size of a file that GitHub warns about; it refuses one
	// twice as large, and all that is pushed with it.
	maxBackupFile = 50 << 20
)

// BackupSite is a site whose unpublished files are backed up.
type BackupSite struct {
	// Dir is the root of the Hugo site, and Work a private folder for the
	// snapshots, outside the site.
	Dir, Work dt.DirPath
	// Folders returns the folders with the site's content, images and data.
	Folders func(ctx context.Context) ([]sitefiles.Path, error)
	// Changed returns the files that Javert changed, which are backed up wherever
	// they are.
	Changed func(ctx context.Context) (map[sitefiles.Path]sitefiles.Content, error)
	// Alone calls do while nobody saves anything in the site.
	Alone func(ctx context.Context, do func() error) error
	// Agreed reports whether the user agreed that a repository gets unpublished
	// files though anybody can read it, or nobody can tell.
	Agreed func(repository string) (bool, error)
	// Web finds out who can read a repository.
	Web *http.Client
	Git dt.Filepath
}

// Backups makes and keeps the snapshots of one site. The service and a command can
// have one each at the same time.
type Backups struct {
	site BackupSite
	log  *slog.Logger

	mu      sync.Mutex
	running bool
	// turns counts the beginnings and ends.
	turns int
}

// NewBackups returns the Backups of a site.
func NewBackups(site BackupSite, log *slog.Logger) *Backups {
	return &Backups{site: site, log: log}
}

// Attempt is how the last try to back up went.
type Attempt struct {
	Time time.Time `json:"time"`
	// Failed is the reason if it did not work, or "".
	Failed  Reason `json:"failed,omitempty"`
	Message string `json:"message"`
}

// BackupState is what is known about the backups of a site without asking the
// remote.
type BackupState struct {
	// ID is the name of this computer's snapshots. It says nothing about it.
	ID string `json:"id,omitempty"`
	// Off is true if the user does not want backups.
	Off bool `json:"off,omitempty"`
	// Repository is the address that they go to, without a password in it.
	Repository string     `json:"repository,omitempty"`
	Visibility Visibility `json:"visibility,omitempty"`
	// Asks is true if the user has to agree first.
	Asks bool `json:"asks,omitempty"`
	// Unavailable says why there can be no backups, or is "". It is not kept.
	Unavailable string    `json:"-"`
	LastSuccess time.Time `json:"last_success,omitzero"`
	LastAttempt *Attempt  `json:"last_attempt,omitempty"`
	// Failures counts the tries since the last success.
	Failures int       `json:"failures,omitempty"`
	LeftOut  []LeftOut `json:"left_out,omitempty"`

	// Dismissed is the repository that the user does not want to be reminded of,
	// and IsDismissed whether that is the one that the site has.
	Dismissed   string `json:"dismissed,omitempty"`
	IsDismissed bool   `json:"-"`

	// Running and Waiting are not kept: whether a backup is being made, and
	// whether a snapshot is only on this computer.
	Running bool `json:"-"`
	Waiting bool `json:"-"`
}

// State returns how it is now. What it says about the remote is from the last time
// that it was asked, unless the site has another one since.
func (b *Backups) State(ctx context.Context) (s BackupState, err error) {
	for {
		var before, after int
		var running bool
		_, before = b.turn()
		s, err = b.stateNow(ctx)
		running, after = b.turn()
		s.Running = running
		if err != nil || before == after {
			break
		}
		// A backup began or ended meanwhile, so this can be a bit of both.
	}
	return s, err
}

// turn returns whether a backup is being made, and a number that is another one
// each time that one begins or ends.
func (b *Backups) turn() (running bool, number int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.running, b.turns
}

func (b *Backups) stateNow(ctx context.Context) (s BackupState, err error) {
	var store *repo

	s, err = b.readState()
	if err != nil {
		goto end
	}
	err = b.compareRemote(ctx, &s)
	if err != nil {
		goto end
	}
	if s.ID != "" && isFolder(b.storeDir()) {
		store = b.store()
		tip, _ := store.run(ctx, nil, "rev-parse", "--verify", "-q", backupRefs+s.ID)
		pushed, _ := store.run(ctx, nil, "rev-parse", "--verify", "-q", pushedRefs+s.ID)
		s.Waiting = tip != pushed
	}
end:
	return s, err
}

func (b *Backups) compareRemote(ctx context.Context, s *BackupState) (err error) {
	var refused *Refused
	var branch, remote, out string
	var addresses []string

	source, err := openRepo(ctx, string(b.site.Git), string(b.site.Dir), &output{})
	if err == nil {
		branch, _ = source.run(ctx, nil, "symbolic-ref", "--short", "-q", "HEAD")
		remote, err = source.remote(ctx, branch)
	}
	if err == nil {
		out, err = source.run(ctx, nil, "remote", "get-url", "--push", "--all", remote)
	}
	s.Unavailable = ""
	if err != nil {
		s.Repository, s.Visibility, s.Asks = "", "", false
		if errors.As(err, &refused) && ctx.Err() == nil {
			s.Unavailable, err = refused.Message+".", nil
		}
		goto end
	}
	for _, address := range strings.Split(out, "\n") {
		addresses = append(addresses, withoutPassword(address))
	}
	if !slices.Contains(addresses, s.Repository) {
		s.Repository, s.Visibility, s.Asks = addresses[0], "", false
	}
	s.IsDismissed = s.Dismissed == s.Repository
end:
	return err
}

// Dismiss remembers that the user does not want to be reminded that they can agree
// to the repository that the site has now, or that they do.
func (b *Backups) Dismiss(ctx context.Context, yes bool) (err error) {
	s, err := b.State(ctx)
	if err != nil {
		return err
	}
	return b.locked(ctx, func() error {
		return b.change(func(kept *BackupState) {
			kept.Dismissed = ""
			if yes {
				kept.Dismissed = s.Repository
			}
		})
	})
}

// LookAgain finds out again who can read the repository, and whether the user has
// to agree to that.
func (b *Backups) LookAgain(ctx context.Context) (err error) {
	var refused *Refused

	err = b.locked(ctx, func() error {
		source, remote, err := b.openSource(ctx)
		if err == nil {
			err = b.allowed(ctx, source, remote)
		}
		return err
	})
	if errors.As(err, &refused) {
		// The state says so.
		err = nil
	}
	return err
}

// Prepare makes a snapshot, and finds out whether it may be pushed. waiting is
// true if Run has something to push. The error is a *Refused if it may not, or
// cannot, and ErrAlready if a backup is being made.
func (b *Backups) Prepare(ctx context.Context) (waiting bool, err error) {
	b.mu.Lock()
	running := b.running
	b.mu.Unlock()
	if running {
		return false, NewErr(ErrAlready)
	}
	err = b.locked(ctx, func() (err error) {
		var tip, pushed string
		var s BackupState

		source, remote, err := b.openSource(ctx)
		if err != nil {
			goto end
		}
		s, err = b.readState()
		if err == nil && s.ID == "" {
			s.ID, err = b.beginHere()
		}
		if err != nil {
			goto end
		}
		tip, _, err = b.snapshot(ctx, source, remote, s.ID)
		if err != nil {
			goto end
		}
		pushed, _ = b.store().run(ctx, nil, "rev-parse", "--verify", "-q", pushedRefs+s.ID)
		waiting = tip != pushed
		err = b.allowed(ctx, source, remote)
	end:
		return err
	})
	return waiting, err
}

// Turn turns backups on or off. Snapshots that exist stay.
func (b *Backups) Turn(ctx context.Context, on bool) error {
	return b.locked(ctx, func() error {
		return b.change(func(s *BackupState) { s.Off = !on })
	})
}

// Run makes a snapshot of the unpublished files, if they are not as in the last
// one, and pushes what the remote does not have. ErrAlready means that one is
// being made. Any other failure is in the state, for the user, and the error says
// the same.
func (b *Backups) Run(ctx context.Context) (err error) {
	run, err := b.Begin()
	if err == nil {
		err = run(ctx)
	}
	return err
}

// Begin is Run for the background: State says at once that a backup is being made,
// and run makes it. It has to be called.
func (b *Backups) Begin() (run func(ctx context.Context) error, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.running {
		err = NewErr(ErrAlready)
		goto end
	}
	b.running = true
	b.turns++
	run = b.make
end:
	return run, err
}

func (b *Backups) make(ctx context.Context) (err error) {
	var refused *Refused
	var message string

	err = b.locked(ctx, func() (err error) {
		message, err = b.backUp(ctx)
		if ctx.Err() != nil {
			// Nobody has to hear that Javert was stopped.
			return err
		}
		keepErr := b.change(func(s *BackupState) {
			s.LastAttempt = &Attempt{Time: time.Now().UTC().Truncate(time.Second), Message: message}
			if err == nil {
				s.LastSuccess, s.Failures = s.LastAttempt.Time, 0
				return
			}
			s.Failures++
			s.LastAttempt.Failed, s.LastAttempt.Message = Failed, "Something went wrong in Javert. Its log says what."
			if errors.As(err, &refused) {
				s.LastAttempt.Failed, s.LastAttempt.Message = refused.Reason, refused.Message+"."
			}
		})
		return errors.Join(err, keepErr)
	})
	b.mu.Lock()
	b.running = false
	b.turns++
	b.mu.Unlock()
	if err != nil && ctx.Err() == nil {
		b.log.Warn("no backup", "site", b.site.Dir, "error", err)
	}
	return err
}

func (b *Backups) backUp(ctx context.Context) (message string, err error) {
	var source *repo
	var remote string
	var s BackupState

	source, remote, err = b.openSource(ctx)
	if err != nil {
		goto end
	}
	s, err = b.readState()
	if err != nil {
		goto end
	}
	if s.ID == "" {
		s.ID, err = b.beginHere()
	}
	if err != nil {
		goto end
	}
	// The snapshot is made first, so that there is one whatever the remote says.
	_, _, err = b.snapshot(ctx, source, remote, s.ID)
	if err != nil {
		goto end
	}
	err = b.allowed(ctx, source, remote)
	if err != nil {
		goto end
	}
	message, err = b.push(ctx, source, remote, s.ID)
end:
	return message, err
}

// openSource opens the site's own repository for reading, and finds its remote.
// What Git writes goes to the store, and nothing may ask for a password.
func (b *Backups) openSource(ctx context.Context) (source *repo, remote string, err error) {
	var branch, format, objects string
	source, err = openRepo(ctx, string(b.site.Git), string(b.site.Dir), &output{})
	if err == nil {
		// Without a branch the remote is the only one, or the usual one.
		branch, _ = source.run(ctx, nil, "symbolic-ref", "--short", "-q", "HEAD")
		remote, err = source.remote(ctx, branch)
	}
	if err != nil {
		goto end
	}
	format, err = source.run(ctx, nil, "rev-parse", "--show-object-format")
	if err != nil {
		goto end
	}
	objects, err = source.run(ctx, nil, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		goto end
	}
	if !isFolder(b.storeDir()) {
		_, err = (&repo{git: source.git, root: string(b.site.Work), log: &output{}}).run(ctx, nil, "init", "--quiet", "--bare", "--template=", "--object-format="+format, b.storeDir())
		if err != nil {
			goto end
		}
	}
	source.env = []string{
		"GIT_OBJECT_DIRECTORY=" + filepath.Join(b.storeDir(), "objects"), "GIT_ALTERNATE_OBJECT_DIRECTORIES=" + objects,
		"GIT_ASKPASS=", "GIT_OPTIONAL_LOCKS=0",
		// Cleaning up is for the site's own objects, which are not here.
		"GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=gc.auto", "GIT_CONFIG_VALUE_0=0", "GIT_CONFIG_KEY_1=maintenance.auto", "GIT_CONFIG_VALUE_1=false",
	}
end:
	return source, remote, err
}

func (b *Backups) storeDir() string { return filepath.Join(string(b.site.Work), "snapshots.git") }

// store is the repository that only has snapshots.
func (b *Backups) store() *repo {
	git := cmp.Or(string(b.site.Git), "git")
	return &repo{git: git, root: string(b.site.Work), dir: b.storeDir(), log: &output{}, env: []string{"GIT_DIR=" + b.storeDir(),
		// Who the user is matters to nobody here.
		"GIT_AUTHOR_NAME=Javert", "GIT_AUTHOR_EMAIL=javert@javert.invalid", "GIT_COMMITTER_NAME=Javert", "GIT_COMMITTER_EMAIL=javert@javert.invalid"}}
}

// allowed finds out who can read the repository, and refuses if the user has to
// agree to that first. A repository can become public, so it looks each time.
func (b *Backups) allowed(ctx context.Context, source *repo, remote string) (err error) {
	shown, worst, agreed, err := source.readers(ctx, func(address string) Visibility { return visibilityOf(ctx, b.site.Web, address) }, remote, b.site.Agreed)
	if err != nil {
		goto end
	}
	if !agreed {
		err = refuse(NeedsConsent, publicSourceText(worst), nil)
	}
	err = errors.Join(err, b.change(func(s *BackupState) {
		s.Repository, s.Visibility, s.Asks = shown, worst, err != nil
	}))
end:
	return err
}

// readers finds out who can read the repository that a remote pushes to. If it has
// several addresses, it is the first that the user has to agree to, or else the
// first. agreed is true if the user need not be asked.
func (r *repo) readers(ctx context.Context, look func(address string) Visibility, remote string, agreedTo func(string) (bool, error)) (address string, v Visibility, agreed bool, err error) {
	var out string

	v, agreed = Private, true
	out, err = r.run(ctx, nil, "remote", "get-url", "--push", "--all", remote)
	if err != nil {
		goto end
	}
	for i, each := range strings.Split(out, "\n") {
		if i == 0 {
			address = withoutPassword(each)
		}
		seen := look(each)
		if seen == Private {
			continue
		}
		v = seen
		agreed, err = agreedTo(withoutPassword(each))
		if err != nil || !agreed {
			address = withoutPassword(each)
			break
		}
	}
end:
	return address, v, agreed, err
}

// withoutPassword returns an address that can be shown.
func withoutPassword(address string) string {
	return signIn.ReplaceAllString(address, "$1")
}

// publicSourceText says what it means that others can read the source, and what
// is better.
func publicSourceText(v Visibility) (text string) {
	text = "Anybody can read the site's repository, and so the drafts and old versions in it. "
	if v != Public {
		text = "Javert cannot tell who can read the site's repository. If it is public, anybody can read the drafts and old versions in it. "
	}
	return text + "We recommend a private repository for the source, and a separate public one for the finished pages: then drafts and old versions stay private"
}

// locked does something while no other program makes or changes snapshots of the
// site.
func (b *Backups) locked(ctx context.Context, do func() error) (err error) {
	var free bool
	var lock *flock.Flock

	waiting, cancel := context.WithTimeout(ctx, backupLockWait)
	defer cancel()
	err = os.MkdirAll(string(b.site.Work), 0o700)
	if err != nil {
		goto end
	}
	lock = flock.New(filepath.Join(string(b.site.Work), backupLockFile), flock.SetPermissions(0o600))
	free, err = lock.TryLockContext(waiting, lockRetry)
	if !free && ctx.Err() == nil && waiting.Err() != nil {
		err = NewErr(ErrAlready)
	}
	if err == nil {
		err = do()
	}
	err = errors.Join(err, lock.Close())
end:
	return err
}

func (b *Backups) readState() (s BackupState, err error) {
	data, err := os.ReadFile(filepath.Join(string(b.site.Work), backupStateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &s)
	}
	return s, err
}

// change changes what is kept. Call it only while locked.
func (b *Backups) change(do func(s *BackupState)) (err error) {
	var data []byte

	s, err := b.readState()
	if err != nil {
		goto end
	}
	do(&s)
	data, err = json.Marshal(s)
	if err == nil {
		err = putFile(filepath.Join(string(b.site.Work), backupStateFile), data, 0o600)
	}
end:
	return err
}

func isFolder(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.IsDir()
}

// inScope reports whether a file is backed up, by its path from the site's root.
// The settings are, whoever changed them, but not the working files beside them.
func inScope(file string, folders []sitefiles.Path, changed map[sitefiles.Path]sitefiles.Content) bool {
	_, isOurs := changed[sitefiles.Path(file)]
	return isOurs || file == string(engine.SettingsFile) || slices.ContainsFunc(folders, func(dir sitefiles.Path) bool { return strings.HasPrefix(file, string(dir)+"/") })
}
