// Package testgit makes throwaway Git repositories for tests. They take
// nothing from the user's own Git settings.
package testgit

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Repo is a repository in a temporary folder.
type Repo struct {
	t   *testing.T
	Dir string
}

// New makes a repository in dir, which may have files already.
func New(t *testing.T, dir string) (r Repo) {
	t.Helper()
	r = Repo{t: t, Dir: dir}
	r.Git("init", "-q", "-b", "main")
	r.Git("config", "user.name", "Ann Author")
	r.Git("config", "user.email", "ann@example.test")
	return r
}

// NewBare makes a repository without files, to push to.
func NewBare(t *testing.T) (r Repo) {
	t.Helper()
	r = Repo{t: t, Dir: filepath.Join(t.TempDir(), "remote.git")}
	run(t, "", nil, "init", "-q", "--bare", "-b", "main", r.Dir)
	return r
}

// Clone copies a repository, with all of its history, and forgets where it
// came from.
func Clone(t *testing.T, from string, args ...string) (r Repo) {
	t.Helper()
	r = Repo{t: t, Dir: filepath.Join(t.TempDir(), "clone")}
	run(t, "", nil, append(append([]string{"clone", "-q", "--no-hardlinks", "-o", "source"}, args...), from, r.Dir)...)
	r.Git("config", "user.name", "Ann Author")
	r.Git("config", "user.email", "ann@example.test")
	r.Git("remote", "remove", "source")
	return r
}

// Git runs Git in the repository.
func (r Repo) Git(args ...string) (out string) {
	r.t.Helper()
	return run(r.t, r.Dir, nil, args...)
}

// Write writes a file.
func (r Repo) Write(name, text string) {
	r.t.Helper()
	name = filepath.Join(r.Dir, name)
	err := os.MkdirAll(filepath.Dir(name), 0o755)
	if err == nil {
		err = os.WriteFile(name, []byte(text), 0o644)
	}
	if err != nil {
		r.t.Fatal(err)
	}
}

// Commit commits everything in the folder as if it were made some time ago.
func (r Repo) Commit(ago time.Duration) {
	r.t.Helper()
	r.Git("add", "-A")
	r.CommitStaged(ago)
}

// CommitStaged is Commit for only what is staged.
func (r Repo) CommitStaged(ago time.Duration) {
	r.t.Helper()
	at := time.Now().Add(-ago).UTC().Format(time.RFC3339)
	run(r.t, r.Dir, []string{"GIT_COMMITTER_DATE=" + at, "GIT_AUTHOR_DATE=" + at}, "commit", "-q", "--allow-empty", "-m", "Commit")
}

func run(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1"), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}
