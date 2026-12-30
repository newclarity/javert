// Package localgit asks the Git installed on this computer about the
// repository that a site's folder is in. Asking changes nothing there, and
// never uses the network.
package localgit

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/mikeschinkel/go-dt"
)

// Source is a sitehistory.Source.
type Source struct {
	// Dir is the root of the Hugo site. It can be a folder in a repository.
	Dir dt.DirPath
	// Git is the program to run, by default the git in the PATH.
	Git dt.Filepath
	// Cache makes asking again faster, if it is not nil.
	Cache *Cache
}

// misleading are the environment variables that would make Git look at
// another repository than the one Dir is in, as in a Git hook.
var misleading = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_PREFIX"}

func environment() (env []string) {
	env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(misleading, name)
	})
	return append(env, "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
}

// run runs Git in the site's folder and returns what it prints.
func (s Source) run(ctx context.Context, input io.Reader, args ...string) (out []byte, err error) {
	var failed *exec.ExitError
	var message string

	cmd := exec.CommandContext(ctx, cmp.Or(string(s.Git), "git"), args...)
	cmd.Dir = string(s.Dir)
	cmd.Env = environment()
	cmd.Stdin = input
	out, err = cmd.Output()
	if errors.As(err, &failed) {
		message = strings.TrimSpace(string(failed.Stderr))
	}
	if err != nil {
		err = NewErr(ErrRunning, "command", args[0], "message", message, errors.Join(ctx.Err(), err))
	}
	return out, err
}

// lines runs Git and returns what it prints by line.
func (s Source) lines(ctx context.Context, args ...string) (lines []string, err error) {
	var out []byte

	out, err = s.run(ctx, nil, args...)
	for line := range bytes.Lines(out) {
		lines = append(lines, strings.TrimRight(string(line), "\r\n"))
	}
	return lines, err
}
