package publish

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/sitecheck"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls"
	"github.com/newclarity/javert/siteurls/localhugo"
)

const (
	// stagingConfig is the environment that a site can have a config for. If it
	// has none, staging is built like the live site.
	stagingConfig = "staging"
	// buildPrefix is what the folders of builds are called, which are gone when
	// the build is done with, or else when the next one begins.
	buildPrefix = "build-"
)

// stage is what a job needs to publish to the staging site.
type stage struct {
	settings engine.StagingSettings
	// address is that of the staging site, and host its host.
	address, host string
	// live is where the live site is, without the scheme, and liveHost its host.
	// Both are "" if the site's config does not say.
	live, liveHost string
	// picks are the drafts and the future pages to include, as paths from the
	// site's root.
	picks  []string
	search pagefind
	// isFirst is true once the first pages are in the repository.
	isFirst bool
	// folder is for staging this site alone.
	folder string
	// site is the copy that is built, and top the repository's copy that it is in.
	site, top   string
	environment string
	config      liveConfig
	// pages is the repository with what was pushed before.
	pages *stagingRepo
}

// StartStaging builds the site for its staging address, and pushes the pages to
// the staging repository. picks are the drafts and pages with a future date to
// include, as paths from the site's root; others stay out. It returns at once,
// and everything happens in the background: ask Find about it. The site, its
// repository and the live site stay as they are.
//
// The error is ErrAlready as with Start.
func (d *Desk) StartStaging(picks []string) (p Publication, err error) {
	e, j, lock, err := d.begin(Staging)
	if err != nil {
		goto end
	}
	j.stage = &stage{picks: picks, search: d.search}
	p = d.of(e)
	d.tasks.Go(func() {
		message, err := j.publishStaging(d.life, func(step Step) { d.set(e, func(p *Publication) { p.Step = step }) })
		d.warn(d.release(j, lock))
		d.finish(e, j, message, err)
		d.warn(writeLast(string(d.site.Work), d.of(e)))
		if err == nil && d.looks(j) {
			d.looking.Go(func() { d.watch(e, j, stagingNews) })
		}
	})
end:
	return p, err
}

var stagingNews = news{
	seen: " The staging site shows it now.",
	unseen: " Javert has not seen it on the staging site yet. If the site is new, check that the host serves the pages of the repository, and that the name of the staging site leads to the host. " +
		"Otherwise the host may just be slow.",
}

func (j *job) publishStaging(ctx context.Context, at func(Step)) (message string, err error) {
	err = j.openStage(ctx)
	if err != nil {
		goto end
	}
	err = j.exportSite(ctx)
	if err != nil {
		goto end
	}
	err = j.readLiveAddress(ctx)
	if err != nil {
		goto end
	}
	err = j.refuseLive(ctx)
	if err != nil {
		goto end
	}
	// Before the build, which can take long.
	err = j.stage.pages.look(ctx, j.stage)
	if err != nil {
		goto end
	}
	err = j.buildStaging(ctx, func() error { return j.addSearch(ctx, at) })
	if err != nil {
		goto end
	}
	err = dress(j.path("public"), bannerFor(j.stage.liveHost), j.stage.host)
	if err != nil {
		goto end
	}
	at(StepPush)
	message, err = j.pushStaging(ctx)
end:
	return message + j.about(), err
}

// readStage reads the settings for staging, and makes sure that they can be used.
func (j *job) readStage(ctx context.Context) (err error) {
	var settings engine.Settings
	var missing []string
	var u *url.URL
	var confirmed bool
	var s = j.stage

	settings, err = j.site.Settings(ctx)
	if err != nil {
		goto end
	}
	j.settings, s.settings = settings.Publish, settings.Staging
	missing = MissingStaging(s.settings)
	if len(missing) > 0 || j.site.Staging == nil {
		err = refuse(StagingNotSetUp, "The staging site is not set up yet: .javert/config.yaml has no "+strings.Join(missing, " and no ")+" under staging", nil)
		goto end
	}
	u, err = StagingURL(s.settings.URL)
	if err == nil {
		err = CheckStagingRepository(s.settings.Repository)
	}
	if err != nil {
		err = refuse(StagingNotSetUp, stagingAdvice(err), err)
		goto end
	}
	s.address, s.host = u.String(), u.Hostname()
	if j.site.Confirmed != nil {
		confirmed, err = j.site.Confirmed(s.settings.Repository)
		if err != nil {
			goto end
		}
		if !confirmed {
			err = refuse(NotConfirmed, "The repository under staging in .javert/config.yaml is not one that you confirmed on this computer, so nothing was pushed there. Publish to staging again to confirm it", nil)
			goto end
		}
	}
	for _, live := range settings.LiveURLs {
		at, parseErr := url.Parse(live)
		if parseErr == nil && bareHost(at.Hostname()) == bareHost(s.host) {
			err = refuse(StagingRefused, liveAddress(s), ErrStagingLive)
			goto end
		}
	}
end:
	return err
}

// openStage reads the settings, and prepares the folder for staging.
func (j *job) openStage(ctx context.Context) (err error) {
	var old []string
	var folder dt.DirPath
	var s = j.stage

	err = j.readStage(ctx)
	if err != nil {
		goto end
	}
	folder, err = j.site.Staging()
	if err != nil {
		goto end
	}
	s.folder, err = j.ownFolder(string(folder))
	if err != nil {
		goto end
	}
	// The lock is held, so they are of a Javert that was stopped.
	old, err = filepath.Glob(filepath.Join(s.folder, buildPrefix+"*"))
	if err != nil {
		goto end
	}
	for _, dir := range old {
		err = errors.Join(err, os.RemoveAll(dir))
	}
	if err != nil {
		goto end
	}
	j.temp, err = os.MkdirTemp(s.folder, buildPrefix)
	if err != nil {
		goto end
	}
	j.log.hide(j.temp)
	err = os.Mkdir(j.path("public"), 0o700)
	if err != nil {
		goto end
	}
	s.pages, err = openStagingRepo(ctx, string(j.site.Git), s, j.path("public"), j.path("pages-index"), j.log)
end:
	return err
}

// stagingAdvice says what is wrong with a setting, in plain words.
func stagingAdvice(err error) (text string) {
	what := "url"
	if errors.Is(err, ErrStagingRepository) {
		what = "repository"
	}
	reason, _ := ErrValue[string](err, "reason")
	return "The " + what + " for staging cannot be used: " + reason
}

func liveAddress(s *stage) string {
	return s.host + " is where the live site is. Use another host for staging, such as staging." + bareHost(s.host)
}

// ownFolder makes the folder for staging, which may not be in the site: Hugo
// and Git would find it there.
func (j *job) ownFolder(dir string) (real string, err error) {
	var site, rel string

	err = os.MkdirAll(dir, 0o700)
	if err != nil {
		goto end
	}
	real, err = filepath.EvalSymlinks(dir)
	if err != nil {
		goto end
	}
	site, err = filepath.EvalSymlinks(string(j.site.Dir))
	if err != nil {
		goto end
	}
	rel, err = filepath.Rel(site, real)
	if err != nil {
		// They are on two drives.
		err = nil
		goto end
	}
	if rel == "." || filepath.IsLocal(rel) {
		err = refuse(StagingRefused, "The folder for staging is in the site's own folder. Choose one outside it", nil)
	}
end:
	return real, err
}

// exportSite copies the site as Publish would put it online, without a commit. A
// site that is in no repository yet, or has no commit, is copied as it is.
func (j *job) exportSite(ctx context.Context) (err error) {
	err = j.openOwnRepo(ctx)
	if err != nil {
		goto end
	}
	err = j.site.Alone(ctx, func() error {
		if j.repo != nil {
			return j.choose(ctx)
		}
		return copySite(string(j.site.Dir), j.path("src"))
	})
	j.stage.site, j.stage.top = j.path("src"), j.path("src")
	if j.repo != nil {
		j.stage.site = string(j.folder("src"))
	}
	j.log.hide(filepath.Clean(j.stage.site))
end:
	return err
}

// openOwnRepo opens the site's repository. j.repo is nil if there is none, or
// nothing in it.
func (j *job) openOwnRepo(ctx context.Context) (err error) {
	var refused *Refused
	var head string

	j.repo, err = openRepo(ctx, string(j.site.Git), string(j.site.Dir), j.log)
	if err != nil {
		j.repo = nil
		if errors.As(err, &refused) && refused.Reason == NoRepository && ctx.Err() == nil {
			err = nil
		}
		goto end
	}
	// The branch does not matter, nor whether there is one.
	head, err = j.repo.run(ctx, nil, "rev-parse", "--verify", "-q", "HEAD^{commit}")
	if err != nil && ctx.Err() == nil {
		j.repo, err = nil, nil
	}
	j.head = head
end:
	return err
}

// copySite copies a site that is in no repository.
func copySite(from, to string) (err error) {
	var entries []os.DirEntry

	entries, err = os.ReadDir(from)
	if err != nil {
		goto end
	}
	err = os.MkdirAll(to, 0o700)
	for _, e := range entries {
		var data []byte
		if err != nil {
			goto end
		}
		source, target := filepath.Join(from, e.Name()), filepath.Join(to, e.Name())
		switch {
		case e.Name() == ".git", e.Name() == "public":
		case e.Name() == nodeModules:
			err = os.Symlink(source, target)
		case e.IsDir():
			err = copyFolder(source, target)
		case e.Type().IsRegular():
			data, err = os.ReadFile(source)
			if err == nil {
				err = os.WriteFile(target, data, 0o600)
			}
		}
	}
end:
	return err
}

// addPicks takes along what the repository does not have yet of the pages that
// the user picked, as they are in the site's folder now. changed are the files
// that differ from the last commit.
func (j *job) addPicks(changed []string) {
	for _, pick := range j.stage.picks {
		name := j.repo.prefix + pick
		bundle := ""
		if strings.HasPrefix(path.Base(pick), "index.") {
			bundle = path.Dir(name) + "/"
		}
		for _, file := range changed {
			if file != name && (bundle == "" || !strings.HasPrefix(file, bundle)) {
				continue
			}
			if !slices.Contains(j.files, file) {
				j.files = append(j.files, file)
			}
			j.leftOut = slices.DeleteFunc(j.leftOut, func(l LeftOut) bool { return j.repo.prefix+l.Path == file })
		}
	}
}

// liveConfig is the part of the live site's config that matters for
// staging.
type liveConfig struct {
	siteConfig
	BuildDrafts bool `json:"builddrafts"`
	BuildFuture bool `json:"buildfuture"`
}

// readLiveAddress finds out where the live site is.
func (j *job) readLiveAddress(ctx context.Context) (err error) {
	var u *url.URL

	err = j.askConfig(ctx)
	if err != nil {
		goto end
	}
	j.config = j.stage.config.siteConfig
	u, err = url.Parse(j.config.BaseURL)
	if err != nil {
		// Such a site can be built, for staging at least.
		err = nil
		goto end
	}
	j.stage.liveHost = strings.ToLower(u.Hostname())
	j.stage.live = strings.TrimSuffix(strings.ToLower(u.Host)+u.Path, "/")
end:
	return err
}

func (j *job) askConfig(ctx context.Context) (err error) {
	var data []byte
	var stderr strings.Builder

	cmd := j.hugo(ctx, dt.DirPath(j.stage.site))
	cmd.Args = append(cmd.Args, "config", "--format", "json", "--environment", hugoconf.Production)
	cmd.Stderr = &stderr
	data, err = cmd.Output()
	if err == nil {
		err = json.Unmarshal(data, &j.stage.config)
	}
	if err != nil {
		j.log.line(strings.TrimSpace(stderr.String()))
		err = refuse(BuildFailed, stagingBuildFailed, errors.Join(ctx.Err(), err))
	}
	return err
}

const stagingBuildFailed = "Hugo could not build the site, so nothing was pushed to the staging site. The output says why"

// refuseLive refuses if the staging settings are those of the live site.
func (j *job) refuseLive(ctx context.Context) (err error) {
	var s = j.stage
	var names, others string

	if s.liveHost != "" && bareHost(s.liveHost) == bareHost(s.host) {
		err = refuse(StagingRefused, liveAddress(s), ErrStagingLive)
		goto end
	}
	if j.repo == nil {
		goto end
	}
	if sameRepository(s.settings.Repository, j.repo.root) || sameRepository(s.settings.Repository, j.repo.dir) {
		err = refuse(StagingRefused, ownRepository, ErrRepositoryUsed)
		goto end
	}
	names, err = j.repo.run(ctx, nil, "remote")
	if err != nil {
		goto end
	}
	for _, name := range strings.Fields(names) {
		for _, more := range [][]string{{"--all"}, {"--push", "--all"}} {
			others, err = j.repo.run(ctx, nil, append(append([]string{"remote", "get-url"}, more...), name)...)
			if err != nil {
				goto end
			}
			for _, other := range strings.Split(others, "\n") {
				if sameRepository(s.settings.Repository, other) {
					err = refuse(StagingRefused, ownRepository, ErrRepositoryUsed)
					goto end
				}
			}
		}
	}
	err = j.refuseWebsite()
end:
	return err
}

const ownRepository = "The repository for staging is the site's own. Staging needs one for itself, as it holds only finished pages"

// refuseWebsite refuses if a workflow of the site names the staging repository:
// it can push the live site's pages to another repository.
func (j *job) refuseWebsite() (err error) {
	var found []string

	_, name, _ := strings.Cut(placeOf(j.stage.settings.Repository), "/")
	if name == "" || filepath.IsAbs(j.stage.settings.Repository) {
		goto end
	}
	found, err = workflowFiles(j.stage.top)
	if err != nil {
		goto end
	}
	for _, file := range found {
		var data []byte
		data, err = os.ReadFile(file)
		if err != nil {
			goto end
		}
		if names(strings.ToLower(string(data)), name) {
			err = refuse(StagingRefused, "The workflow "+filepath.Base(file)+" of the site uses the repository that staging is set to. Staging needs one for itself", ErrRepositoryUsed)
			goto end
		}
	}
end:
	return err
}

// names reports whether a text has a repository's name as a whole.
func names(text, name string) bool {
	isPart := func(b byte) bool {
		return b == '-' || b == '_' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9'
	}
	for {
		i := strings.Index(text, name)
		if i < 0 {
			return false
		}
		end := i + len(name)
		if (i == 0 || !isPart(text[i-1])) && (end == len(text) || !isPart(text[end])) {
			return true
		}
		text = text[end:]
	}
}

// addSearch makes the search index, if the site uses one. That comes before the
// banner, so that nobody finds its words on every page.
func (j *job) addSearch(ctx context.Context, at func(Step)) (err error) {
	var uses bool

	uses, err = usesPagefind(j.path("public"))
	if err != nil || !uses {
		goto end
	}
	at(StepSearch)
	j.log.line("Making the search index with Pagefind " + pagefindVersion)
	err = j.stage.search.makeIndex(ctx, j.stage.site, j.path("public"), string(j.site.Tools), j.log)
end:
	return err
}

// buildStaging builds the site for the staging address, has more add to that, and
// checks it.
func (j *job) buildStaging(ctx context.Context, more func() error) (err error) {
	var all []siteurls.Page
	var env, mentions []string
	var built *sitecheck.Site
	var s = j.stage

	s.environment = hugoconf.Production
	_, statErr := os.Stat(filepath.Join(s.site, hugoconf.ConfigDir, stagingConfig))
	if statErr == nil {
		s.environment = stagingConfig
	}
	all, err = j.includePicks(ctx)
	if err != nil {
		goto end
	}
	if hostPerLanguage(all) {
		err = refuse(StagingRefused, "The site has a domain for each language, and Javert cannot do staging for that yet", nil)
		goto end
	}
	if j.config.GitInfo && j.repo != nil {
		env = []string{"GIT_DIR=" + j.repo.dir, "GIT_WORK_TREE=" + j.path("src")}
	}
	j.log.line("Building the site for " + s.address)
	{
		cmd := j.hugo(ctx, dt.DirPath(s.site), env...)
		// What the live site has of drafts and the future is there too, whatever
		// the config for staging says. Only what was picked comes on top.
		cmd.Args = append(cmd.Args, "--destination", j.path("public"), "--environment", s.environment, "--baseURL", s.address,
			"--buildDrafts="+strconv.FormatBool(j.stage.config.BuildDrafts), "--buildFuture="+strconv.FormatBool(j.stage.config.BuildFuture), "--noBuildLock")
		cmd.Stdout, cmd.Stderr = j.log, j.log
		err = cmd.Run()
	}
	if err != nil {
		err = refuse(BuildFailed, stagingBuildFailed, NewErr(ErrBuild, errors.Join(ctx.Err(), err)))
		goto end
	}
	err = more()
	if err != nil {
		goto end
	}
	mentions, err = mentionsIn(s.site)
	if err != nil {
		goto end
	}
	built, err = sitecheck.Open(sitecheck.Build{Public: j.path("public"), Base: s.address, Files: filesOf(all), Mentions: mentions})
	if err != nil {
		goto end
	}
	j.problems = sitecheck.Compare(nil, built)
	sitecheck.Sort(j.problems)
end:
	return err
}

// includePicks changes the copy so that Hugo builds the pages that the user
// picked, and returns all pages.
func (j *job) includePicks(ctx context.Context) (all []siteurls.Page, err error) {
	var s = j.stage
	var unbuilt map[string]siteurls.Unbuilt

	hugo := localhugo.Source{Hugo: j.site.Hugo, Dir: dt.DirPath(s.site), Environment: s.environment, Base: s.address}
	picks := slices.DeleteFunc(slices.Clone(s.picks), func(pick string) bool { return !j.change(pick, "draft", "false") })
	all, err = hugo.Pages(ctx)
	if err != nil {
		goto failed
	}
	unbuilt = reasons(all)
	{
		changed := false
		for _, pick := range picks {
			if unbuilt[pick] == siteurls.Future {
				changed = j.change(pick, "publishDate", j.pastDate(pick)) || changed
			}
		}
		if changed {
			all, err = hugo.Pages(ctx)
			if err != nil {
				goto failed
			}
			unbuilt = reasons(all)
		}
	}
	for _, pick := range picks {
		why, known := unbuilt[pick]
		already := slices.ContainsFunc(j.leftOut, func(l LeftOut) bool { return l.Path == pick })
		if !already && (!known || why != siteurls.Built) {
			j.leftOut = append(j.leftOut, LeftOut{Path: pick, Reason: "Hugo leaves it out all the same (" + string(why) + ")"})
		}
	}
	goto end
failed:
	err = refuse(BuildFailed, stagingBuildFailed, err)
	j.log.line(localhugo.Message(err))
end:
	return all, err
}

// pastDate returns a date for a page whose own is in the future, so that Hugo
// builds it: when its file last changed. It has to stay the same as long as the
// page does, since feeds have it, and the site would otherwise look new each
// time. Having Hugo build the future instead would also show what nobody picked.
func (j *job) pastDate(file string) frontmatter.Value {
	date := time.Unix(0, 0)
	info, err := os.Stat(filepath.Join(string(j.site.Dir), filepath.FromSlash(file)))
	if err == nil && info.ModTime().Before(time.Now()) {
		date = info.ModTime()
	}
	return frontmatter.StringValue(date.UTC().Format(time.RFC3339))
}

func reasons(all []siteurls.Page) (unbuilt map[string]siteurls.Unbuilt) {
	unbuilt = map[string]siteurls.Unbuilt{}
	for _, p := range all {
		if p.File != "" {
			unbuilt[p.File] = p.Unbuilt
		}
	}
	return unbuilt
}

// change sets a key of the front matter in the copy of a page. If it cannot, the
// page is listed as left out.
func (j *job) change(file, key string, value frontmatter.Value) (ok bool) {
	var data []byte
	var doc *frontmatter.Doc
	var err error = sitefiles.ErrNotFound

	name := filepath.Join(j.stage.site, filepath.FromSlash(file))
	if filepath.IsLocal(filepath.FromSlash(file)) {
		data, err = os.ReadFile(name)
	}
	if err != nil {
		j.leftOut = append(j.leftOut, LeftOut{Path: file, Reason: "the site has no such file"})
		goto end
	}
	doc, err = frontmatter.Parse(data)
	if err == nil {
		err = doc.Set(key, value)
	}
	if err == nil {
		err = os.WriteFile(name, doc.Bytes(), 0o600)
	}
	if err != nil {
		j.leftOut = append(j.leftOut, LeftOut{Path: file, Reason: "its front matter cannot be changed safely"})
		goto end
	}
	ok = true
end:
	return ok
}
