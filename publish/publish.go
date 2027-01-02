// Package publish puts what was saved in a site online: it builds the site,
// asks about what the user may not expect, commits the files that Javert
// changed, and pushes them to the branch that the site is deployed from. A
// site can have a command of its own for the last step.
//
// Nothing is forced, merged or rebased, and changes that Javert did not make
// stay as they are.
package publish

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/sitecheck"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls/localhugo"
)

const (
	networkWait = 2 * time.Minute
	stopWait    = 5 * time.Second
)

// Step is a part of publishing.
type Step string

const (
	StepBuild  Step = "build"
	StepSearch Step = "search"
	StepBefore Step = "before"
	StepCommit Step = "commit"
	StepCheck  Step = "check"
	StepPush   Step = "push"
	StepDeploy Step = "deploy"
)

// LeftOut is a file that Javert changed and that was not published.
type LeftOut struct {
	Path   string
	Reason string
}

// Confirmation is what the user has agreed to.
type Confirmation struct {
	// Removed are the paths of pages that may disappear, and Commits the ids of
	// commits by others that may go online too.
	Removed, Commits []string
	// Problems are the ids of problems that the user publishes all the same.
	Problems []string
	// Incomplete is true if the user knows that there may be more such pages.
	Incomplete bool
	// PublicSource is true if the site's repository may get more though anybody can
	// read it, or nobody can tell.
	PublicSource bool
}

// Question is what the user has to agree to first. Nothing was committed or
// published.
type Question struct {
	Pages   []LostPage
	Commits []Commit
	// From is the branch checked out, and To the one that it would go to. They
	// are "" if they are the same, or if Javert does not push.
	From, To string
	// Problems are those that the changes cause.
	Problems []sitecheck.Problem
	// Incomplete is why there may be more pages than those, or "".
	Incomplete string
	// PublicSource is set if others can read the site's repository, or nobody can
	// tell, and the user did not agree to that yet. It is asked once.
	PublicSource *PublicSource
}

// PublicSource is a site's repository that is not known to be private.
type PublicSource struct {
	// Repository is its address, without a password.
	Repository string
	Visibility Visibility
	// Message explains it to the user.
	Message string
}

// Error implements error.
func (q *Question) Error() string {
	return fmt.Sprintf("this has to be confirmed first: %d pages would disappear, %d commits by others would be published too, and there are %d new problems",
		len(q.Pages), len(q.Commits), len(q.Problems))
}

// answered reports whether the user has agreed to exactly this.
func (q *Question) answered(c Confirmation) bool {
	same := func(want, got []string) bool {
		want, got = slices.Compact(slices.Sorted(slices.Values(want))), slices.Compact(slices.Sorted(slices.Values(got)))
		return len(want) == 0 || slices.Equal(want, got)
	}
	var paths, ids, problems []string
	for _, p := range q.Pages {
		paths = append(paths, p.Path)
	}
	for _, c := range q.Commits {
		ids = append(ids, c.ID)
	}
	for _, p := range q.Problems {
		problems = append(problems, p.ID)
	}
	return same(paths, c.Removed) && same(ids, c.Commits) && same(problems, c.Problems) && (q.Incomplete == "" || c.Incomplete) && (q.PublicSource == nil || c.PublicSource)
}

// Site is one that can be published.
type Site struct {
	// Dir is the root of the Hugo site, and Work a private folder for what can
	// be used again.
	Dir, Work dt.DirPath
	Settings  func(ctx context.Context) (engine.Settings, error)
	// Changed returns the files that Javert changed, with what it left in them.
	Changed func(ctx context.Context) (map[sitefiles.Path]sitefiles.Content, error)
	// Published returns the pages that were ever published. It is asked only
	// if there is no branch to compare with.
	Published func(ctx context.Context) (engine.Publications, error)
	// Alone calls do while nobody saves anything in the site.
	Alone func(ctx context.Context, do func() error) error
	// Browser looks whether the changes are online. If it is nil, nobody looks.
	Browser *http.Client
	// Staging returns a private folder for the staging site, which can be large
	// and need not be in Work. It is nil if there is no staging.
	Staging func() (dt.DirPath, error)
	// Confirmed reports whether the user confirmed on this computer that staging
	// may push to a repository. The settings are in the site, where others can
	// change them too. If it is nil, every repository is.
	Confirmed func(repository string) (bool, error)
	// StagingBrowser is as Browser, for the staging site.
	StagingBrowser *http.Client
	// Tools is a private folder for programs that Javert fetches.
	Tools dt.DirPath
	// SourceAgreed reports whether the user agreed that a repository for the source
	// may be public, and AgreeSource remembers that. Web finds out whether it is. If
	// SourceAgreed is nil, nobody is asked.
	SourceAgreed func(repository string) (bool, error)
	AgreeSource  func(repository string) error
	Web          *http.Client
	// look takes the place of Web in a test.
	look func(address string) Visibility
	// Hugo and Git are the programs to run, by default those in the PATH.
	Hugo, Git dt.Filepath
}

// job is a publication on its way.
type job struct {
	site     Site
	settings engine.PublishSettings
	id       string
	log      *output
	// temp holds src, the site as it would be published, public, what Hugo made
	// of it, and more.
	temp string
	// repo is nil if the site is not in a repository, or its own command does
	// not need one. The next are about it: the branch checked out, its commit,
	// the remote, the branch to deploy from, and that one's commit there.
	repo                                  *repo
	branch, head, remote, deploy, remoted string
	// shared is the commit of the branch checked out on the remote, or "" if
	// that is the deploy branch, or not there.
	shared string
	// byWorkflow is true if a workflow says that this is the deploy branch, and
	// the remote has another default.
	byWorkflow bool
	// first is true if the remote has no branches yet, so everything is new.
	first bool
	// base is the path of the site's base URL.
	base string
	// files are those to commit, from the root of the repository, and all
	// every file that Javert changed. tree holds head with files.
	files, all []string
	tree       string
	leftOut    []LeftOut
	question   Question
	// problems are those that the user need not agree to.
	problems []sitecheck.Problem
	// expected is how to tell that the changes are online.
	expected []sign
	// warnings is what Hugo printed for the site, and oldWarnings for the one
	// that was published last.
	warnings, oldWarnings bytes.Buffer
	// config is what Hugo says about the site.
	config siteConfig
	// unchecked is true if the checks do not understand the site.
	unchecked bool
	// byHistory is true if question.Pages comes from the site's history.
	byHistory bool
	// commit is what is published.
	commit string
	pushed *bool
	// newer is what the remote has on the branch checked out, if that is why the
	// site cannot be published.
	newer *Newer
	// stage is nil if the live site is published.
	stage *stage
}

func newID() string { return strings.ToLower(rand.Text()) }

// commits reports whether Javert commits what it changed.
func (j *job) commits() bool {
	return j.settings.Commit == nil || *j.settings.Commit
}

func (j *job) path(name string) string { return filepath.Join(j.temp, name) }

// folder returns the site's folder in an exported tree.
func (j *job) folder(name string) dt.DirPath {
	if j.repo == nil {
		return j.site.Dir
	}
	return dt.DirPath(filepath.Join(j.temp, name, filepath.FromSlash(j.repo.prefix)))
}

// prepare builds the site as it would be published, and finds out what the
// user has to agree to. It changes nothing but the job, and refs that say what
// a remote has.
func (j *job) prepare(ctx context.Context) (err error) {
	var settings engine.Settings

	settings, err = j.site.Settings(ctx)
	if err != nil {
		goto end
	}
	j.settings = settings.Publish
	err = os.MkdirAll(string(j.site.Work), 0o700)
	if err != nil {
		goto end
	}
	j.temp, err = os.MkdirTemp("", "javert-publish-")
	if err != nil {
		goto end
	}
	j.temp, err = filepath.EvalSymlinks(j.temp)
	if err != nil {
		goto end
	}
	j.log.hide(j.temp)
	err = j.findRepo(ctx)
	if err != nil {
		goto end
	}
	if j.repo != nil {
		err = j.site.Alone(ctx, func() error { return j.choose(ctx) })
		if err != nil {
			goto end
		}
		err = j.findTarget(ctx)
		if err != nil {
			goto end
		}
	}
	err = j.build(ctx)
	if err != nil {
		goto end
	}
	err = j.ask(ctx)
end:
	return err
}

// optional reports whether the site's own command can do without what is
// missing from its repository.
func (j *job) optional(err error) bool {
	var refused *Refused
	return j.settings.Deploy != "" && errors.As(err, &refused) && !slices.Contains([]Reason{SignInFailed, Unreachable, Behind, RepositoryBusy}, refused.Reason)
}

func (j *job) findRepo(ctx context.Context) (err error) {
	j.repo, err = openRepo(ctx, string(j.site.Git), string(j.site.Dir), j.log)
	if err == nil {
		j.branch, j.head, err = j.repo.ready(ctx)
	}
	if err != nil {
		j.repo = nil
		if j.optional(err) {
			err = nil
		}
	}
	return err
}

// choose works out which files to commit, and exports the site with them.
func (j *job) choose(ctx context.Context) (err error) {
	var out string
	var changed map[sitefiles.Path]sitefiles.Content
	var names []string
	var index = j.path("index")

	states := map[string]string{}
	args := strings.Fields("status --porcelain -z --no-renames --untracked-files=all")
	if j.repo.prefix != "" {
		args = append(args, "--", j.repo.prefix)
	}
	out, err = j.repo.run(ctx, &call{env: []string{"GIT_OPTIONAL_LOCKS=0"}}, args...)
	if err != nil {
		goto end
	}
	for _, line := range zlines(out) {
		states[line[3:]] = line[:2]
	}
	changed, err = j.site.Changed(ctx)
	if err != nil {
		goto end
	}
	for file := range changed {
		names = append(names, string(file))
	}
	slices.Sort(names)
	for _, file := range names {
		var why string
		name := j.repo.prefix + file
		j.all = append(j.all, name)
		state, dirty := states[name]
		why, err = j.unfit(ctx, name, state, dirty, changed[sitefiles.Path(file)])
		switch {
		case err != nil:
			goto end
		case why != "":
			j.leftOut = append(j.leftOut, LeftOut{Path: file, Reason: why})
		case dirty:
			j.files = append(j.files, name)
		}
	}
	if j.stage != nil {
		j.addPicks(slices.Sorted(maps.Keys(states)))
	}
	j.tree, err = j.repo.tree(ctx, j.head, j.files, index)
	if err != nil {
		goto end
	}
	err = j.repo.export(ctx, index, j.path("src"))
end:
	return err
}

// unfit returns why a file that Javert changed cannot be published, or "".
func (j *job) unfit(ctx context.Context, name, state string, dirty bool, left sitefiles.Content) (why string, err error) {
	var now sitefiles.Content

	now.Data, err = os.ReadFile(filepath.Join(j.repo.root, filepath.FromSlash(name)))
	now.Exists = err == nil
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	switch {
	case err != nil:
	case !dirty:
		if now.Exists && j.repo.ignores(ctx, name) {
			why = "a .gitignore file leaves it out of the repository"
		}
	case !j.commits():
		why = "it is not committed, and the site's settings say that Javert should not do that"
	case now.Version() != left.Version():
		why = "it was changed outside Javert since, and that is not committed"
	case state != "??" && state[0] != ' ' && state[1] != ' ':
		why = "another version of it is staged for a commit"
	}
	return why, err
}

// findTarget finds the branch to push to, and gets it from its remote.
func (j *job) findTarget(ctx context.Context) (err error) {
	var names []string
	var every, exists, empty bool
	var usual string

	j.remote, err = j.repo.remote(ctx, j.branch)
	if err != nil {
		goto end
	}
	j.deploy = j.settings.Branch
	if j.deploy == "" {
		names, every, err = deployBranches(j.path("src"))
		if err != nil {
			goto end
		}
		usual, err = j.repo.defaultBranch(ctx, j.remote)
		if err != nil {
			goto end
		}
		if usual == "" {
			empty, err = j.repo.isEmpty(ctx, j.remote)
			if err != nil {
				goto end
			}
		}
		if empty {
			// The first branch that it gets becomes its default.
			usual = j.branch
		}
		j.deploy, err = pickBranch(names, every, usual)
		if err != nil {
			goto end
		}
		j.byWorkflow = j.deploy != usual
	}
	j.remoted, exists, err = j.repo.fetch(ctx, j.remote, j.deploy)
	if err != nil {
		goto end
	}
	if !exists && j.settings.Deploy == "" {
		empty, err = j.repo.isEmpty(ctx, j.remote)
		if err != nil {
			goto end
		}
		if empty {
			j.first = true
			goto end
		}
	}
	if !exists {
		err = refuse(DeployBranchUnknown, "The remote "+j.remote+" has no branch "+j.deploy+". Push it once, or set publish.branch in .javert/config.yaml to the branch that the site is deployed from", nil)
		goto end
	}
	if j.settings.Deploy != "" {
		// What it does with the branches is its own affair.
		goto end
	}
	err = j.notBehind(ctx, j.remoted, j.deploy)
	if err != nil || j.branch == j.deploy {
		goto end
	}
	j.shared, exists, err = j.repo.fetch(ctx, j.remote, j.branch)
	if err == nil && exists {
		err = j.notBehind(ctx, j.shared, j.branch)
	}
end:
	if err != nil {
		j.remoted = ""
		if j.optional(err) {
			err = nil
		}
	}
	return err
}

// notBehind refuses if a branch on the remote has commits that the one checked
// out does not have.
func (j *job) notBehind(ctx context.Context, there, name string) (err error) {
	var count, message string

	if j.repo.is(ctx, "merge-base", "--is-ancestor", there, j.head) {
		goto end
	}
	count, err = j.repo.run(ctx, nil, "rev-list", "--count", j.head+".."+there)
	if err != nil {
		goto end
	}
	if count == "1" {
		count += " commit"
	} else {
		count += " commits"
	}
	message = "The branch " + name + " on " + j.remote + " has " + count + " that this computer does not have in " + j.branch + ". "
	if name == j.branch {
		j.newer, err = j.repo.newer(ctx, j.remote, j.branch, j.head, there)
		if err != nil {
			goto end
		}
		if j.newer.State == DivergedFromRemote {
			message += "Both have to be merged. Run `git pull`, and publish again"
		} else {
			message += "Pull them, and publish again"
		}
	} else {
		message += "Merge that branch into " + j.branch + ", and publish again"
	}
	err = refuse(Behind, message, nil)
end:
	return err
}

// siteConfig is the part of the Hugo config that matters here.
type siteConfig struct {
	BaseURL string `json:"baseurl"`
	GitInfo bool   `json:"enablegitinfo"`
}

func (j *job) hugo(ctx context.Context, dir dt.DirPath, more ...string) *exec.Cmd {
	program := string(j.site.Hugo)
	if program == "" {
		program = "hugo"
	}
	cmd := exec.CommandContext(ctx, program)
	cmd.Dir = string(dir)
	// What Hugo makes of images is kept for the next time, and nothing is
	// written to the site.
	cmd.Env = environment(append(more, "HUGO_RESOURCEDIR="+filepath.Join(string(j.site.Work), "resources"))...)
	cmd.WaitDelay = stopWait
	alone(cmd)
	return cmd
}

// build builds the site as it would be published, in full.
func (j *job) build(ctx context.Context) (err error) {
	var data []byte
	var cmd *exec.Cmd

	src := j.folder("src")
	j.log.hide(filepath.Clean(string(src)))
	cmd = j.hugo(ctx, src)
	cmd.Args = append(cmd.Args, "config", "--format", "json", "--environment", "production")
	data, err = cmd.Output()
	if err == nil {
		err = json.Unmarshal(data, &j.config)
	}
	if err != nil {
		// The build says what is wrong with the config.
		j.config = siteConfig{}
	}
	j.base = basePath(j.config.BaseURL)
	j.log.line("Building the site")
	err = j.buildTree(ctx, "src", "public", io.MultiWriter(j.log, &j.warnings))
	if err != nil {
		err = refuse(BuildFailed, "Hugo could not build the site, so nothing was published. The output says why", err)
	}
	return err
}

// buildTree builds one of the exported trees into a folder beside it.
func (j *job) buildTree(ctx context.Context, tree, public string, log io.Writer) (err error) {
	var env []string

	if j.config.GitInfo && j.repo != nil {
		env = []string{"GIT_DIR=" + j.repo.dir, "GIT_WORK_TREE=" + j.path(tree)}
	}
	cmd := j.hugo(ctx, j.folder(tree), env...)
	cmd.Args = append(cmd.Args, "--destination", j.path(public), "--environment", "production", "--noBuildLock")
	cmd.Stdout, cmd.Stderr = log, log
	err = cmd.Run()
	if err != nil {
		err = NewErr(ErrBuild, errors.Join(ctx.Err(), err))
	}
	return err
}

func basePath(base string) (dir string) {
	dir = "/"
	u, err := url.Parse(base)
	if err == nil && strings.Trim(u.Path, "/") != "" {
		dir = path.Join("/", u.Path) + "/"
	}
	return dir
}

// ask finds out what the user has to agree to.
func (j *job) ask(ctx context.Context) (err error) {
	var differ []string
	var c = comparison{public: j.path("public"), live: j.path(liveFolder), base: j.base}
	var known bool

	if j.settings.Deploy == "" && j.branch != j.deploy {
		j.question.From, j.question.To = j.branch, j.deploy
	}
	hugo := localhugo.Source{Hugo: j.site.Hugo, Dir: j.folder("src")}
	c.after, err = hugo.Pages(ctx)
	if err != nil {
		goto end
	}
	if j.remoted != "" || j.first {
		j.question.Commits, err = j.repo.others(ctx, j.remoted, j.head)
		if err != nil {
			goto end
		}
	}
	if j.remoted != "" {
		differ, err = j.repo.differing(ctx, j.remoted, j.tree)
		if err != nil {
			goto end
		}
		for _, name := range differ {
			file, ok := j.repo.inSite(name)
			if ok {
				c.changed = append(c.changed, file)
			}
		}
		known, err = j.readLive(ctx, &c)
		if err != nil {
			goto end
		}
	}
	err = j.check(&c, known)
	if err != nil {
		goto end
	}
	if known {
		j.expected = j.signs(&c)
		j.question.Pages = c.lost()
	} else {
		err = j.askHistory(ctx, hugo)
	}
	j.sortProblems()
	if err == nil {
		err = j.askPublic(ctx)
	}
end:
	return err
}

// askPublic asks about a source that others can read, before the first push to it.
func (j *job) askPublic(ctx context.Context) (err error) {
	var p PublicSource
	var agreed bool
	var look = j.site.look

	nothing := len(j.files) == 0 && j.head == j.remoted && (j.branch == j.deploy || j.shared == j.head)
	if j.site.SourceAgreed == nil || j.settings.Deploy != "" || j.repo == nil || nothing {
		goto end
	}
	if look == nil {
		look = func(address string) Visibility { return visibilityOf(ctx, j.site.Web, address) }
	}
	p.Repository, p.Visibility, agreed, err = j.repo.readers(ctx, look, j.remote, j.site.SourceAgreed)
	if err == nil && !agreed {
		p.Message = publicSourceText(p.Visibility) + "."
		j.question.PublicSource = &p
	}
end:
	return err
}

// readLive builds the site as it is on the deploy branch. known is false if
// Hugo cannot do that any more, which must not keep the user from publishing
// something better.
func (j *job) readLive(ctx context.Context, c *comparison) (known bool, err error) {
	if len(c.changed) == 0 {
		// It is the site that was built.
		c.before, known = c.after, true
		goto end
	}
	_, err = j.repo.tree(ctx, j.remoted, nil, j.path("live-index"))
	if err != nil {
		goto end
	}
	err = j.repo.export(ctx, j.path("live-index"), j.path("live"))
	if err != nil {
		goto end
	}
	err = j.buildTree(ctx, "live", liveFolder, &j.oldWarnings)
	if err == nil {
		c.before, err = localhugo.Source{Hugo: j.site.Hugo, Dir: j.folder("live")}.Pages(ctx)
	}
	known = err == nil
	if err != nil && ctx.Err() == nil {
		j.log.line("Hugo cannot build the site as it was published last, so new problems cannot be told from old ones, and the pages that were ever published are compared instead")
		err = nil
	}
end:
	return known, err
}

// liveFolder is what Hugo makes of the site as it was published last.
const liveFolder = "live-public"

// askHistory goes by the pages that were ever published.
func (j *job) askHistory(ctx context.Context, hugo localhugo.Source) (err error) {
	var all engine.Publications
	var known remembered

	all, err = j.site.Published(ctx)
	if err != nil {
		goto end
	}
	known, err = readRemembered(string(j.site.Work))
	if err != nil {
		goto end
	}
	j.question.Pages, j.question.Incomplete, err = lostOf(ctx, hugo, all, known)
	j.byHistory = err == nil
end:
	return err
}
