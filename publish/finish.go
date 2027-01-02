package publish

import (
	"context"
	"errors"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/newclarity/javert/hugoconf"
)

// finish commits, checks and publishes what was prepared. at says which step
// begins. The message tells the user what happened.
func (j *job) finish(ctx context.Context, at func(Step)) (message string, err error) {
	j.commit = j.head
	if j.settings.Before.Run != "" && (len(j.files) > 0 || j.head != j.remoted) {
		at(StepBefore)
		err = j.runBefore(ctx)
		if err != nil {
			goto end
		}
	}
	if len(j.files) > 0 {
		at(StepCommit)
		err = j.site.Alone(ctx, func() error { return j.makeCommit(ctx) })
		if err != nil {
			goto end
		}
	}
	if j.settings.Deploy == "" && j.commit == j.remoted {
		// No step after the build has begun, which is how a client can tell; see
		// the API document.
		j.pushed = new(true)
		message = "There is nothing to publish: the branch " + j.deploy + " on " + j.remote + " has everything already." + j.share(ctx)
		goto end
	}
	if j.settings.Check != "" {
		at(StepCheck)
		err = j.command(ctx, j.settings.Check, CheckFailed, "The site's own check failed, so nothing was published")
		if err != nil {
			goto end
		}
	}
	if j.settings.Deploy != "" {
		at(StepDeploy)
		message, err = j.runDeploy(ctx)
	} else {
		at(StepPush)
		message, err = j.push(ctx)
	}
	if err != nil {
		goto end
	}
	err = j.remember()
end:
	message += j.about()
	var refused *Refused
	if errors.As(err, &refused) && len(j.files) > 0 && j.commit != j.head {
		refused.Message += ". The changes are committed on this computer, in " + j.branch + ", and go out the next time that the site is published"
	}
	return message, err
}

// runBefore runs the site's own command that comes before the commit, and adds
// the files that it wrote.
func (j *job) runBefore(ctx context.Context) (err error) {
	var names []string
	var out string

	names, err = j.beforeFiles()
	if err != nil {
		goto end
	}
	err = j.command(ctx, j.settings.Before.Run, BeforeFailed, "The site's own command in publish.before failed, so nothing was published")
	if err != nil || len(names) == 0 {
		goto end
	}
	out, err = j.repo.run(ctx, &call{env: []string{"GIT_OPTIONAL_LOCKS=0"}}, append(strings.Fields("status --porcelain -z --no-renames --untracked-files=all --"), names...)...)
	if err != nil {
		goto end
	}
	for _, line := range zlines(out) {
		j.files = append(j.files, line[3:])
	}
	j.tree, err = j.repo.tree(ctx, j.head, j.files, j.path("index"))
end:
	return err
}

// hugoReads are the files and folders at the top of a site that it is made from.
var hugoReads = append([]string{"archetypes", "assets", "content", "data", "i18n", "layouts", "static", "themes"}, hugoconf.Names()...)

// beforeFiles returns the files to commit that the command writes, from the
// root of the repository. The site was built and checked already, so they may not
// be where Hugo looks.
func (j *job) beforeFiles() (names []string, err error) {
	if j.repo == nil || !j.commits() {
		goto end
	}
	for _, file := range j.settings.Before.Commit {
		name := path.Join(j.repo.prefix, filepath.ToSlash(file))
		inSite, isInSite := j.repo.inSite(name)
		first, _, _ := strings.Cut(inSite, "/")
		if path.IsAbs(file) || !filepath.IsLocal(name) || isInSite && slices.Contains(hugoReads, first) {
			names = nil
			err = refuse(BeforeFailed, "publish.before in .javert/config.yaml names "+file+", which has to be in the site's repository, and not in a folder that Hugo reads", nil)
			break
		}
		names = append(names, name)
	}
end:
	return names, err
}

// about says how many files were left out, and whether the site was checked.
func (j *job) about() (text string) {
	switch len(j.leftOut) {
	case 0:
	case 1:
		text = " One file that Javert changed was left out: " + j.leftOut[0].Path + "."
	default:
		text = " " + strconv.Itoa(len(j.leftOut)) + " files that Javert changed were left out."
	}
	if j.unchecked {
		text += " Its links and files were not checked, because Javert cannot do that yet for a site with a domain for each language."
	}
	return text
}

// makeCommit commits the files that were chosen, and no others. What the user
// has staged stays staged.
func (j *job) makeCommit(ctx context.Context) (err error) {
	var branch, head, tree, out string
	var fresh []string
	var there map[string]string

	list := &call{input: zjoin(literal(j.files)), hooks: true}
	branch, head, err = j.repo.ready(ctx)
	if err != nil {
		goto end
	}
	if branch == j.branch && head == j.head {
		tree, err = j.repo.tree(ctx, head, j.files, j.path("again"))
		if err != nil {
			goto end
		}
	}
	if tree != j.tree {
		err = refuse(ChangedMeanwhile, "The site changed while it was being built, so nothing was published. Publish again", nil)
		goto end
	}
	if !j.repo.is(ctx, "config", "--get", "user.email") {
		err = refuse(NoIdentity, "Git does not know who you are. Set it with `git config --global user.name` and `git config --global user.email`, and publish again", nil)
		goto end
	}
	// Git commits a new file only if its index has heard of it.
	there, err = j.repo.blobs(ctx, j.head, j.files)
	if err != nil {
		goto end
	}
	for _, name := range j.files {
		_, known := there[name]
		if !known {
			fresh = append(fresh, name)
		}
	}
	if len(fresh) > 0 {
		_, err = j.repo.run(ctx, &call{input: zjoin(fresh)}, "add", "--intent-to-add", "--pathspec-from-file=-", "--pathspec-file-nul")
		if err != nil {
			goto end
		}
	}
	j.log.line("Committing " + files(len(j.files)))
	out, err = j.repo.run(ctx, list, "commit", "--only", "--quiet", "--message", j.message(), "--message", trailer+": "+j.id,
		"--pathspec-from-file=-", "--pathspec-file-nul")
	j.log.line(out)
	if err != nil {
		text := said(err)
		j.log.line(text)
		err = refuse(CommitFailed, "Git could not commit the changes, so nothing was published. The output says why", err)
		if len(fresh) > 0 {
			// As if nothing had happened.
			_, undone := j.repo.run(context.WithoutCancel(ctx), &call{input: zjoin(fresh)}, "reset", "--quiet", "--pathspec-from-file=-", "--pathspec-file-nul")
			err = errors.Join(err, undone)
		}
		goto end
	}
	j.commit, err = j.repo.run(ctx, nil, "rev-parse", "HEAD")
	if err != nil {
		goto end
	}
	tree, err = j.repo.run(ctx, nil, "rev-parse", "HEAD^{tree}")
	if err == nil && tree != j.tree {
		err = refuse(CommitFailed, "A hook of the site's repository changed what was committed, so it is not what was built, and it was not published. Publish again", nil)
	}
end:
	return err
}

func files(n int) (text string) {
	text = strconv.Itoa(n) + " files"
	if n == 1 {
		text = "1 file"
	}
	return text
}

func (j *job) message() (text string) {
	text = "Publish " + files(len(j.files))
	if len(j.files) == 1 {
		text = "Publish " + j.files[0]
	}
	return text
}

// command runs a command from the site's settings in the site's folder.
func (j *job) command(ctx context.Context, command string, failed Reason, message string) (err error) {
	var exit *exec.ExitError

	j.log.line("$ " + command)
	words := shell(command)
	cmd := exec.CommandContext(ctx, words[0], words[1:]...)
	cmd.Dir = string(j.site.Dir)
	cmd.Env = environment("JAVERT_PUBLIC=" + j.path("public"))
	cmd.Stdout, cmd.Stderr = j.log, j.log
	cmd.WaitDelay = stopWait
	alone(cmd)
	err = cmd.Run()
	if err != nil {
		if errors.As(err, &exit) {
			j.log.line("It ended with " + exit.String() + ".")
		}
		err = refuse(failed, message+". The output says why", NewErr(ErrCommand, errors.Join(ctx.Err(), err)))
	}
	return err
}

// push moves the deploy branch forward to the commit, and then the one that is
// checked out.
func (j *job) push(ctx context.Context) (message string, err error) {
	var there string
	var exists bool

	j.log.line("Pushing to " + j.deploy + " on " + j.remote)
	_, err = j.repo.network(ctx, PushFailed, "push", "--quiet", "--no-follow-tags", "--recurse-submodules=no", j.remote, j.commit+":refs/heads/"+j.deploy)
	if err != nil {
		text := said(err)
		j.log.line(text)
		if containsAny(text, "non-fast-forward", "fetch first") {
			err = refuse(Behind, "The branch "+j.deploy+" on "+j.remote+" has got new commits meanwhile, so nothing was published. Get them with `git pull`, and publish again", err)
		}
		goto end
	}
	there, exists, err = j.repo.fetch(ctx, j.remote, j.deploy)
	if err != nil {
		goto end
	}
	j.pushed = new(exists && there == j.commit)
	if !*j.pushed {
		err = refuse(PushFailed, "Git reported no error, but the branch "+j.deploy+" on "+j.remote+" does not have the changes", nil)
		goto end
	}
	message = "Pushed to " + j.deploy + " on " + j.remote + ". The host is now building the site."
	if j.branch != j.deploy {
		message = "Published from " + j.branch + " to " + j.deploy + " on " + j.remote + ". The host is now building the site."
	}
	if j.byWorkflow {
		message += " Javert chose " + j.deploy + " because a workflow in .github/workflows deploys from it; publish.branch in .javert/config.yaml can name another branch."
	}
	message += j.share(ctx)
	err = j.follow(ctx)
end:
	return message, err
}

// share moves the branch that is checked out forward on the remote too, so that
// the user's other computers can get it. The deploy branch has the commit by
// then, so nothing goes out that is not online. The site is published whether
// this works or not, so there is no error; the message says how it went.
//
// It takes the branch of the same name, as `git push` does, and not the
// upstream: that of a new branch is often the one that it was made from.
func (j *job) share(ctx context.Context) (message string) {
	var err error
	var text string

	if j.branch == j.deploy || j.shared == j.commit {
		goto end
	}
	if j.shared == "" {
		message = " Your branch " + j.branch + " is not on " + j.remote + ", so it was not pushed."
		goto end
	}
	j.log.line("Pushing to " + j.branch + " on " + j.remote)
	_, err = j.repo.network(ctx, PushFailed, "push", "--quiet", "--no-follow-tags", "--recurse-submodules=no", j.remote, j.commit+":refs/heads/"+j.branch)
	if err == nil {
		message = " Your branch " + j.branch + " is up to date there too."
		goto end
	}
	text = said(err)
	j.log.line(text)
	message = " But your branch " + j.branch + " could not be updated there"
	if containsAny(text, "non-fast-forward", "fetch first") {
		message += ", because it has got new commits meanwhile. Get them with `git pull`."
		goto end
	}
	message += ". The output says why."
end:
	return message
}

// follow moves the deploy branch on this computer forward too, if the user
// works on another one. If it has commits of its own, or is checked out
// somewhere, it stays.
func (j *job) follow(ctx context.Context) (err error) {
	var here, trees string

	ref := "refs/heads/" + j.deploy
	if j.branch == j.deploy || !j.repo.is(ctx, "merge-base", "--is-ancestor", ref, j.commit) {
		goto end
	}
	trees, err = j.repo.run(ctx, nil, "worktree", "list", "--porcelain")
	if err != nil || slices.Contains(strings.Split(trees, "\n"), "branch "+ref) {
		goto end
	}
	here, err = j.repo.run(ctx, nil, "rev-parse", ref)
	if err != nil {
		goto end
	}
	_, err = j.repo.run(ctx, nil, "update-ref", ref, j.commit, here)
end:
	return err
}

// runDeploy runs the site's own command, and then looks whether the changes
// are on the branch that the site is deployed from. A command can succeed
// without having published them.
func (j *job) runDeploy(ctx context.Context) (message string, err error) {
	var there string
	var exists bool

	err = j.command(ctx, j.settings.Deploy, DeployFailed, "The site's own deploy command failed")
	if err != nil {
		goto end
	}
	message = "The site's deploy command ended without an error."
	if j.repo == nil || j.remoted == "" {
		message += " Javert cannot tell whether the changes are online."
		goto end
	}
	there, exists, err = j.repo.fetch(ctx, j.remote, j.deploy)
	if err != nil {
		// The command did its work. Only this is unknown.
		j.log.line(err.Error())
		message += " Javert could not look whether the changes are online."
		err = nil
		goto end
	}
	if !j.commits() {
		message += " Javert cannot tell whether the changes are online."
		goto end
	}
	j.pushed = new(exists && j.repo.is(ctx, "merge-base", "--is-ancestor", j.commit, there))
	if *j.pushed {
		message += " The branch " + j.deploy + " on " + j.remote + " has the changes."
		goto end
	}
	message += " But the branch " + j.deploy + " on " + j.remote + " does not have the changes, so they may not be online."
end:
	return message, err
}

// remember keeps what was confirmed, where the same would be asked each time.
func (j *job) remember() (err error) {
	var known remembered

	if !j.byHistory {
		goto end
	}
	known, err = readRemembered(string(j.site.Work))
	if err != nil {
		goto end
	}
	for _, p := range j.question.Pages {
		known.Removed = append(known.Removed, p.Path)
	}
	if j.question.Incomplete != "" {
		known.Incomplete = j.question.Incomplete
	}
	err = known.write(string(j.site.Work))
end:
	return err
}
