package publish

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// stagingTrailer marks the commits that Javert makes in a staging repository, and
// says for which site.
const stagingTrailer = "Javert-Staging"

// stagingDepth is how far back Javert looks for a commit of its own. Only the
// host adds others.
const stagingDepth = "20"

// attributes keep Git from changing what Hugo made, whatever the pages or the
// user's settings say.
const attributes = "* -text -filter -ident -working-tree-encoding\n"

// stagingRepo is where the pages are committed, apart from the site's own
// repository.
type stagingRepo struct {
	*repo
	address, branch string
	// tip is the last commit in the staging repository, or "" if it is empty.
	tip string
}

// openStagingRepo opens the repository for a site's staging pages on this
// computer, making it if it is new. public is the folder to commit.
func openStagingRepo(ctx context.Context, git string, s *stage, public, index string, log io.Writer) (r *stagingRepo, err error) {
	if git == "" {
		git = "git"
	}
	dir := filepath.Join(s.folder, "pages.git")
	r = &stagingRepo{address: s.settings.Repository, repo: &repo{git: git, root: public, dir: dir, log: log}}
	_, err = r.run(ctx, nil, "init", "--quiet", "--bare", "--template=", dir)
	if err != nil {
		goto end
	}
	r.env = []string{
		"GIT_DIR=" + dir, "GIT_WORK_TREE=" + public, "GIT_INDEX_FILE=" + index,
		// Nothing but these, also if the user's settings turn one address into
		// another.
		"GIT_ALLOW_PROTOCOL=" + allowedTransports(os.LookupEnv("GIT_ALLOW_PROTOCOL")),
		// The repository is often public, so the user's name and address stay out.
		"GIT_AUTHOR_NAME=Javert", "GIT_AUTHOR_EMAIL=javert@javert.invalid", "GIT_COMMITTER_NAME=Javert", "GIT_COMMITTER_EMAIL=javert@javert.invalid",
		"GIT_CONFIG_COUNT=3", "GIT_CONFIG_KEY_0=core.hooksPath", "GIT_CONFIG_VALUE_0=" + os.DevNull,
		"GIT_CONFIG_KEY_1=core.autocrlf", "GIT_CONFIG_VALUE_1=false", "GIT_CONFIG_KEY_2=core.safecrlf", "GIT_CONFIG_VALUE_2=false",
	}
	err = os.MkdirAll(filepath.Join(dir, "info"), 0o700)
	if err != nil {
		goto end
	}
	err = os.WriteFile(filepath.Join(dir, "info", "attributes"), []byte(attributes), 0o600)
end:
	return r, err
}

// allowedTransports returns transports without those that the user, or a test,
// does not allow Git.
func allowedTransports(allowed string, limited bool) string {
	return strings.Join(slices.DeleteFunc(strings.Split(transports, ":"), func(name string) bool {
		return limited && !slices.Contains(strings.Split(allowed, ":"), name)
	}), ":")
}

// look finds out what the staging repository has, and refuses if that is not this
// site's staging.
func (r *stagingRepo) look(ctx context.Context, s *stage) (err error) {
	var empty, exists bool
	var out, live string

	r.branch = s.settings.Branch
	if r.branch == "" {
		r.branch, err = r.defaultBranch(ctx, r.address)
		if err != nil {
			goto end
		}
	}
	if r.branch == "" {
		r.branch = "main"
	}
	if strings.HasPrefix(r.branch, "-") || !r.is(ctx, "check-ref-format", "refs/heads/"+r.branch) {
		err = refuse(StagingNotSetUp, "The branch under staging in .javert/config.yaml cannot be the name of one", nil)
		goto end
	}
	out, err = r.network(ctx, Unreachable, "ls-remote", "--heads", r.address, "refs/heads/"+r.branch)
	if err != nil {
		goto end
	}
	r.tip, _, exists = strings.Cut(out, "\t")
	if !exists {
		r.tip = ""
		empty, err = r.isEmpty(ctx, r.address)
		if err == nil && !empty {
			err = refuse(StagingRefused, "The staging repository has no branch "+r.branch+", but others. "+useEmpty, nil)
		}
		goto end
	}
	_, err = r.network(ctx, Unreachable, "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--depth="+stagingDepth, r.address, "+refs/heads/"+r.branch+":refs/heads/"+r.branch)
	if err != nil {
		goto end
	}
	err = r.refuseOthers(ctx, s.identity())
	if err != nil {
		goto end
	}
	live, _ = r.run(ctx, nil, "show", r.tip+":"+hostFile)
	if s.liveHost != "" && bareHost(strings.TrimSpace(live)) == bareHost(s.liveHost) {
		err = refuse(StagingRefused, "The staging repository is for "+s.liveHost+", which is where the live site is", nil)
	}
end:
	return err
}

const useEmpty = "Javert does not overwrite what it did not put there. Use a new repository without any files, not even a README"

// identity tells sites apart. The address of the live site is the same on all of
// the user's computers.
func (s *stage) identity() string {
	if s.live == "" {
		return s.host
	}
	return s.live
}

// refuseOthers refuses if the repository holds something that Javert did not put
// there for this site. The host may change one file: GitHub does that when the
// user enters the name of the staging site there.
func (r *stagingRepo) refuseOthers(ctx context.Context, identity string) (err error) {
	var out string
	var files []string
	var last, owner string

	out, err = r.run(ctx, nil, "log", "-z", "--first-parent", "--format=%H%x1f%(trailers:key="+stagingTrailer+",valueonly)", r.tip)
	if err != nil {
		goto end
	}
	for _, line := range zlines(out) {
		commit, text, _ := strings.Cut(line, "\x1f")
		owner = strings.TrimSpace(text)
		if owner != "" {
			last = commit
			break
		}
	}
	if last == "" {
		out, err = r.run(ctx, nil, "ls-tree", "-r", "-z", "--name-only", r.tip)
		files = zlines(out)
	} else {
		files, err = r.differing(ctx, last, r.tip)
	}
	if err != nil {
		goto end
	}
	if len(files) > 1 || len(files) == 1 && files[0] != hostFile {
		err = refuse(StagingRefused, "The staging repository has files that Javert did not put there, such as "+files[0]+". "+useEmpty, nil)
		goto end
	}
	if last != "" && owner != identity {
		err = refuse(StagingRefused, "The staging repository is that of another site, "+owner+". Use one for each site", nil)
	}
end:
	return err
}

// pushStaging commits the pages and pushes them.
func (j *job) pushStaging(ctx context.Context) (message string, err error) {
	var tree, mark, was, there string
	var parents []string
	var s, r = j.stage, j.stage.pages

	j.deploy = r.branch
	// The mark is the same as long as the pages are.
	mark, err = r.commitTree(ctx)
	if err != nil {
		goto end
	}
	err = os.WriteFile(j.path(filepath.Join("public", stagingMark)), []byte(mark+"\n"), 0o600)
	if err != nil {
		goto end
	}
	tree, err = r.commitTree(ctx)
	if err != nil {
		goto end
	}
	j.expected = []sign{{url: s.address + stagingMark + "?" + mark, there: []string{mark}}}
	if r.tip != "" {
		was, err = r.run(ctx, nil, "rev-parse", r.tip+"^{tree}")
		if err != nil {
			goto end
		}
		parents = []string{"-p", r.tip}
	}
	if was == tree {
		j.commit, j.pushed = r.tip, new(true)
		message = "There is nothing new: the staging repository has everything already."
		goto end
	}
	j.commit, err = r.run(ctx, nil, append(append([]string{"commit-tree", tree}, parents...), "-m", "Update the staging site", "-m", stagingTrailer+": "+s.identity())...)
	if err != nil {
		goto end
	}
	j.log.line("Pushing to " + r.branch + " of the staging repository")
	_, err = r.network(ctx, PushFailed, "push", "--quiet", "--no-verify", "--no-follow-tags", r.address, j.commit+":refs/heads/"+r.branch)
	if err != nil {
		text := said(err)
		j.log.line(text)
		if containsAny(text, "non-fast-forward", "fetch first") {
			err = refuse(Behind, "The staging repository has got new commits meanwhile, so nothing was pushed. Try again", err)
		}
		goto end
	}
	there, err = r.network(ctx, Unreachable, "ls-remote", "--heads", r.address, "refs/heads/"+r.branch)
	if err != nil {
		goto end
	}
	j.pushed = new(strings.HasPrefix(there, j.commit))
	if !*j.pushed {
		err = refuse(PushFailed, "Git reported no error, but the staging repository does not have the pages", nil)
		goto end
	}
	message = "Pushed to the staging repository. It takes the host a moment to show it at " + s.address + "."
	if r.tip == "" {
		s.isFirst = true
		message = "Pushed to the staging repository for the first time. Now have the host serve its branch " + r.branch + " at " + s.address + ". That is set up at the host, and then where the domain is managed."
	}
end:
	return message, err
}

// commitTree makes a tree of everything in the folder with the pages.
func (r *stagingRepo) commitTree(ctx context.Context) (tree string, err error) {
	_, err = r.run(ctx, nil, "add", "--all", "--force", ".")
	if err == nil {
		tree, err = r.run(ctx, nil, "write-tree")
	}
	return tree, err
}
