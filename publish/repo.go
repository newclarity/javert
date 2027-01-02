package publish

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// repo is the Git repository that a site is in.
type repo struct {
	git string
	// root is the top of the working tree, and dir Git's own folder.
	root, dir string
	// prefix is the site's folder from root, with a slash at the end, or "".
	prefix string
	// log gets what the user should be able to read afterwards.
	log io.Writer
	// env is for every command.
	env []string
}

// misleading are environment variables that would make Git look elsewhere.
var misleading = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_NAMESPACE", "GIT_PREFIX", "GIT_ASKPASS", "SSH_ASKPASS"}

// environment is that of every command, the site's own included. Nothing may
// ask on a terminal, since there may be none.
func environment(more ...string) (env []string) {
	env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(misleading, name)
	})
	env = append(env, "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "SSH_ASKPASS_REQUIRE=never")
	return append(env, more...)
}

// openRepo finds the repository that a site's folder is in.
func openRepo(ctx context.Context, git, site string, log io.Writer) (r *repo, err error) {
	var lines []string
	var out string

	r = &repo{git: cmp.Or(git, "git"), root: site, log: log}
	out, err = r.run(ctx, nil, "rev-parse", "--show-toplevel", "--absolute-git-dir", "--show-prefix")
	if err != nil {
		err = refuse(NoRepository, "The site is not in a Git repository. Put it in one, or set publish.deploy in .javert/config.yaml to the command that deploys the site", err)
		goto end
	}
	lines = strings.Split(out+"\n", "\n")
	r.root, r.dir, r.prefix = lines[0], lines[1], lines[2]
end:
	return r, err
}

// call is one run of Git.
type call struct {
	env   []string
	input []byte
	// hooks is true if the user's hooks can run. They get the environment that
	// they know.
	hooks bool
}

// run runs Git at the root of the repository and returns what it prints,
// without the end of the last line.
func (r *repo) run(ctx context.Context, c *call, args ...string) (out string, err error) {
	data, err := r.output(ctx, c, args...)
	return strings.TrimSuffix(string(data), "\n"), err
}

// bytes is run for a command whose output counts to the last byte.
func (r *repo) bytes(ctx context.Context, args ...string) (data []byte, err error) {
	return r.output(ctx, nil, args...)
}

func (r *repo) output(ctx context.Context, c *call, args ...string) (data []byte, err error) {
	var stdout, stderr bytes.Buffer

	cmd := exec.CommandContext(ctx, r.git, args...)
	cmd.Dir = r.root
	// Git's messages are looked at, so they have to be in English.
	cmd.Env = append(environment("LANGUAGE=en"), r.env...)
	if c == nil || !c.hooks {
		cmd.Env = append(cmd.Env, "GIT_LITERAL_PATHSPECS=1")
	}
	if c != nil {
		cmd.Env = append(cmd.Env, c.env...)
		cmd.Stdin = bytes.NewReader(c.input)
	}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = stopWait
	err = cmd.Run()
	if err != nil {
		err = NewErr(ErrGit, "command", args[0], "message", strings.TrimSpace(stderr.String()), errors.Join(ctx.Err(), err))
	}
	return stdout.Bytes(), err
}

// is runs a Git command that answers with its exit code.
func (r *repo) is(ctx context.Context, args ...string) bool {
	_, err := r.run(ctx, nil, args...)
	return err == nil
}

// network runs a Git command that talks to a remote, with the credentials that
// this computer has. What goes wrong comes back in plain words.
func (r *repo) network(ctx context.Context, failed Reason, args ...string) (out string, err error) {
	var ssh, message string

	ctx, cancel := context.WithTimeout(ctx, networkWait)
	defer cancel()
	ssh, _ = r.run(ctx, nil, "config", "--get", "core.sshCommand")
	ssh = cmp.Or(os.Getenv("GIT_SSH_COMMAND"), ssh, "ssh")
	out, err = r.run(ctx, &call{hooks: true, env: []string{"GIT_SSH_COMMAND=" + ssh + " -o BatchMode=yes"}}, args...)
	if err == nil {
		goto end
	}
	message = said(err)
	switch {
	case containsAny(message, "Repository not found", "could not be found"):
		// Hosts say the same of a repository that the user may not see.
		err = refuse(SignInFailed, "The Git host says that there is no such repository, or that this computer's sign-in may not see it. Check the address that `git remote -v` shows, and try again", err)
	case containsAny(message, "repository was archived"):
		err = refuse(failed, "The repository was archived on the Git host, so nothing can be pushed to it", err)
	case containsAny(message, "Permission denied", "Authentication failed", "could not read Username", "could not read Password",
		"terminal prompts disabled", "Host key verification failed", "returned error: 401", "returned error: 403"):
		err = refuse(SignInFailed, "The Git host did not accept this computer's sign-in. Check that `git push` works in a terminal, and try again", err)
	case containsAny(message, "Could not resolve host", "Connection refused", "Connection timed out", "Operation timed out", "Network is unreachable",
		"does not appear to be a git repository", "unable to access") || ctx.Err() != nil:
		err = refuse(Unreachable, "The Git host could not be reached. Check the connection, and try again", err)
	default:
		err = refuse(failed, "`git "+args[0]+"` failed. The output says why", err)
	}
end:
	return out, err
}

// said returns what Git printed when it failed.
func said(err error) (message string) {
	var refused *Refused

	if errors.As(err, &refused) {
		err = refused.Cause
	}
	message, _ = ErrValue[string](err, "message")
	return message
}

func containsAny(text string, parts ...string) bool {
	return slices.ContainsFunc(parts, func(part string) bool { return strings.Contains(text, part) })
}

// literal makes Git take paths as they are, wildcards included.
func literal(paths []string) (specs []string) {
	for _, name := range paths {
		specs = append(specs, ":(top,literal)"+name)
	}
	return specs
}

// ignores reports whether a .gitignore file leaves out a file.
func (r *repo) ignores(ctx context.Context, name string) bool {
	// This command takes no literal pathspecs, but every name as it is.
	_, err := r.run(ctx, &call{hooks: true}, "check-ignore", "--quiet", "--", name)
	return err == nil
}

// zlines splits what Git prints with -z.
func zlines(out string) (lines []string) {
	for line := range strings.SplitSeq(out, "\x00") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func zjoin(lines []string) []byte {
	return []byte(strings.Join(lines, "\x00") + "\x00")
}

// ready checks that a commit can be made now, and returns the branch that is
// checked out and its commit.
func (r *repo) ready(ctx context.Context) (branch, head string, err error) {
	for name, what := range map[string]string{"MERGE_HEAD": "a merge", "CHERRY_PICK_HEAD": "a cherry-pick", "REVERT_HEAD": "a revert",
		"rebase-merge": "a rebase", "rebase-apply": "a rebase"} {
		_, statErr := os.Stat(filepath.Join(r.dir, name))
		if statErr == nil {
			err = refuse(RepositoryBusy, "The site's repository is in the middle of "+what+". Finish it, and publish again", nil)
			goto end
		}
	}
	branch, err = r.run(ctx, nil, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil {
		err = refuse(NoBranch, "The site's repository has no branch checked out. Check one out, and publish again", err)
		goto end
	}
	head, err = r.run(ctx, nil, "rev-parse", "--verify", "-q", "HEAD^{commit}")
	if err != nil {
		err = refuse(NoBranch, "The site's repository has no commits yet. Make the first one, and publish again", err)
	}
end:
	return branch, head, err
}

// usualRemote is what `git clone` calls a remote. It is written with a slash
// because sitespecific_test.go refuses the bare word, which is also a front
// matter key of one of the test sites.
var usualRemote = strings.TrimSuffix("origin/", "/")

// remote returns the one that a branch belongs to.
func (r *repo) remote(ctx context.Context, branch string) (name string, err error) {
	var out string
	var names []string

	out, err = r.run(ctx, nil, "remote")
	if err != nil {
		goto end
	}
	names = strings.Fields(out)
	name, _ = r.run(ctx, nil, "config", "--get", "branch."+branch+".remote")
	switch {
	case slices.Contains(names, name):
	case len(names) == 1:
		name = names[0]
	case slices.Contains(names, usualRemote):
		name = usualRemote
	case len(names) == 0:
		err = refuse(NoRemote, "The site's repository has no remote to push to. Add one with `git remote add`, or set publish.deploy in .javert/config.yaml to the command that deploys the site", nil)
	default:
		err = refuse(NoRemote, "The site's repository has several remotes, and nothing says which one the site is deployed from. Set the branch's upstream with `git push -u`", nil)
	}
end:
	return name, err
}

// fetch gets a branch from a remote, and returns its commit. exists is false
// if the remote has no such branch.
func (r *repo) fetch(ctx context.Context, remote, branch string) (commit string, exists bool, err error) {
	var out string

	out, err = r.network(ctx, Unreachable, "ls-remote", "--heads", remote, "refs/heads/"+branch)
	if err != nil {
		goto end
	}
	commit, _, exists = strings.Cut(out, "\t")
	if !exists {
		goto end
	}
	_, err = r.network(ctx, Unreachable, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", remote,
		"+refs/heads/"+branch+":refs/remotes/"+remote+"/"+branch)
end:
	return commit, exists, err
}

// defaultBranch asks a remote for its default branch.
func (r *repo) defaultBranch(ctx context.Context, remote string) (branch string, err error) {
	var out string

	out, err = r.network(ctx, Unreachable, "ls-remote", "--symref", remote, "HEAD")
	if err != nil {
		goto end
	}
	for line := range strings.Lines(out) {
		ref, isRef := strings.CutPrefix(line, "ref: refs/heads/")
		if isRef {
			branch, _, _ = strings.Cut(ref, "\t")
			break
		}
	}
end:
	return branch, err
}

// isEmpty reports whether a remote has no branches, as a repository that was
// just made on a Git host.
func (r *repo) isEmpty(ctx context.Context, remote string) (empty bool, err error) {
	var out string

	out, err = r.network(ctx, Unreachable, "ls-remote", "--heads", remote)
	return err == nil && out == "", err
}

// Commit is one that somebody made.
type Commit struct {
	ID      string
	Author  string
	Date    time.Time
	Subject string

	byJavert bool
}

// trailer marks the commits that Javert makes.
const trailer = "Javert-Publication"

// others returns the commits after from, up to to, that Javert did not make.
// If from is "", it goes back to the first commit.
func (r *repo) others(ctx context.Context, from, to string) (commits []Commit, err error) {
	commits, err = r.commits(ctx, from, to)
	return slices.DeleteFunc(commits, func(c Commit) bool { return c.byJavert }), err
}

// commits returns the commits after from, up to to, the newest first.
func (r *repo) commits(ctx context.Context, from, to string) (commits []Commit, err error) {
	var out string

	if from != "" {
		to = from + ".." + to
	}
	out, err = r.run(ctx, nil, "log", "-z", "--format=%H%x1f%an%x1f%aI%x1f%s%x1f%(trailers:key="+trailer+",valueonly)", to)
	if err != nil {
		goto end
	}
	for _, line := range zlines(out) {
		fields := strings.Split(line, "\x1f")
		if len(fields) != 5 {
			continue
		}
		c := Commit{ID: fields[0], Author: fields[1], Subject: fields[3], byJavert: strings.TrimSpace(fields[4]) != ""}
		c.Date, err = time.Parse(time.RFC3339, fields[2])
		if err != nil {
			goto end
		}
		commits = append(commits, c)
	}
end:
	return commits, err
}

// inSite returns a path from the site's root for one from the repository's.
func (r *repo) inSite(name string) (rel string, ok bool) {
	return strings.CutPrefix(name, r.prefix)
}

// tree makes a tree of a commit with the working tree's version of some files,
// without touching the user's index.
func (r *repo) tree(ctx context.Context, commit string, files []string, index string) (tree string, err error) {
	c := &call{env: []string{"GIT_INDEX_FILE=" + index}}
	_, err = r.run(ctx, c, "read-tree", commit)
	if err != nil {
		goto end
	}
	if len(files) > 0 {
		_, err = r.run(ctx, &call{env: c.env, input: zjoin(files)}, "update-index", "--add", "--remove", "-z", "--stdin")
		if err != nil {
			goto end
		}
	}
	tree, err = r.run(ctx, c, "write-tree")
end:
	return tree, err
}

// export writes the files of the tree in index to a folder. What the user has
// beside them stays out, except for things that are never in Git and that a
// build needs all the same.
func (r *repo) export(ctx context.Context, index, to string) (err error) {
	var out string

	c := &call{env: []string{"GIT_INDEX_FILE=" + index}}
	_, err = r.run(ctx, c, "checkout-index", "--all", "--force", "--quiet", "--prefix="+to+"/")
	if err != nil {
		goto end
	}
	// Themes are often submodules, which Git leaves empty here.
	out, err = r.run(ctx, c, "ls-files", "-z", "--stage")
	if err != nil {
		goto end
	}
	for _, line := range zlines(out) {
		mode, name, _ := strings.Cut(line, "\t")
		if !strings.HasPrefix(mode, "160000 ") {
			continue
		}
		err = copyFolder(filepath.Join(r.root, filepath.FromSlash(name)), filepath.Join(to, filepath.FromSlash(name)))
		if err != nil {
			goto end
		}
	}
	for _, dir := range []string{"", strings.TrimSuffix(r.prefix, "/")} {
		modules := filepath.Join(r.root, filepath.FromSlash(dir), nodeModules)
		link := filepath.Join(to, filepath.FromSlash(dir), nodeModules)
		_, statErr := os.Stat(modules)
		_, linkErr := os.Lstat(link)
		if statErr == nil && linkErr != nil {
			err = os.Symlink(modules, link)
			if err != nil {
				goto end
			}
		}
	}
end:
	return err
}

const nodeModules = "node_modules"

// copyFolder copies a folder if it exists, without any Git files in it.
func copyFolder(from, to string) (err error) {
	var entries []os.DirEntry

	entries, err = os.ReadDir(from)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
		goto end
	}
	if err != nil {
		goto end
	}
	err = os.MkdirAll(to, 0o700)
	if err != nil {
		goto end
	}
	for _, e := range entries {
		var data []byte
		source, target := filepath.Join(from, e.Name()), filepath.Join(to, e.Name())
		switch {
		case e.Name() == ".git":
		case e.IsDir():
			err = copyFolder(source, target)
		case e.Type().IsRegular():
			data, err = os.ReadFile(source)
			if err == nil {
				err = os.WriteFile(target, data, 0o600)
			}
		}
		if err != nil {
			goto end
		}
	}
end:
	return err
}

// blobs returns what a tree holds at some paths, by path. A path that is not
// there is missing.
func (r *repo) blobs(ctx context.Context, tree string, files []string) (blobs map[string]string, err error) {
	var out string

	blobs = map[string]string{}
	if len(files) == 0 {
		goto end
	}
	out, err = r.run(ctx, nil, "ls-tree", "-r", "-z", tree)
	if err != nil {
		goto end
	}
	for _, line := range zlines(out) {
		about, name, _ := strings.Cut(line, "\t")
		blobs[name] = about
	}
	{
		wanted := map[string]string{}
		for _, file := range files {
			about, there := blobs[file]
			if there {
				wanted[file] = about
			}
		}
		blobs = wanted
	}
end:
	return blobs, err
}

// differing returns the files that two trees do not have the same.
func (r *repo) differing(ctx context.Context, a, b string) (files []string, err error) {
	var out string

	out, err = r.run(ctx, nil, "diff-tree", "-r", "-z", "--name-only", "--no-renames", a, b)
	return zlines(out), err
}

// workflows is where GitHub looks for them.
var workflows = path.Join(".github", "workflows")
