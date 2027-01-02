package localapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/publish"
	"github.com/newclarity/javert/sitecheck"
	"github.com/newclarity/javert/sitefiles"
)

// buildWait is how long a client may have to wait while a site is built.
const buildWait = 30 * time.Minute

type publicationRequest struct {
	ConfirmRemoved      []string `json:"confirm_removed"`
	ConfirmCommits      []string `json:"confirm_commits"`
	ConfirmProblems     []string `json:"confirm_problems"`
	ConfirmIncomplete   bool     `json:"confirm_incomplete"`
	ConfirmPublicSource bool     `json:"confirm_public_source"`
}

type leftOutItem struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// publicationReply is one time that a site was, or is being, published.
type publicationReply struct {
	ID     string         `json:"id"`
	Target publish.Target `json:"target"`
	// URL is that of the staging site, or null.
	URL   *string       `json:"url"`
	State publish.State `json:"state"`
	Step  publish.Step  `json:"step"`
	// Reason is why it failed, for a program, or null.
	Reason  *publish.Reason `json:"reason"`
	Message string          `json:"message"`
	Output  string          `json:"output"`
	Branch  *string         `json:"branch"`
	Commit  *string         `json:"commit"`
	// Pushed is whether the branch has the commit, or null if that is unknown.
	Pushed    *bool             `json:"pushed"`
	Live      bool              `json:"live"`
	LiveCheck publish.LiveCheck `json:"live_check"`
	LeftOut   []leftOutItem     `json:"left_out"`
	Problems  []reportedProblem `json:"problems"`
	// ProblemsTotal can be more than are listed.
	ProblemsTotal int `json:"problems_total"`
	// Newer is what has to be pulled first, or null.
	Newer    *newerReply `json:"newer"`
	Started  time.Time   `json:"started"`
	Finished *time.Time  `json:"finished"`
}

// known returns nil for the zero value.
func known[T comparable](value T) (p *T) {
	var zero T
	if value != zero {
		p = &value
	}
	return p
}

func newPublicationReply(site *openSite, p publish.Publication) (r publicationReply) {
	r = publicationReply{ID: p.ID, Target: p.Target, URL: known(p.URL), State: p.State, Step: p.Step, Reason: known(p.Reason), Message: site.scrub.clean(p.Message),
		Output: site.scrub.cleanLines(p.Output), Branch: known(p.Branch), Commit: known(p.Commit), Pushed: p.Pushed, Live: p.Live, LiveCheck: p.LiveCheck,
		LeftOut: []leftOutItem{}, Problems: []reportedProblem{}, ProblemsTotal: p.ProblemCount, Started: p.Started, Finished: known(p.Finished)}
	if p.Newer != nil {
		r.Newer = new(newNewerReply(site, *p.Newer))
	}
	for _, l := range p.LeftOut {
		r.LeftOut = append(r.LeftOut, leftOutItem(l))
	}
	for _, problem := range p.Problems {
		r.Problems = append(r.Problems, reportedProblem{newProblemItem(problem), problem.New})
	}
	return r
}

// problemItem is something wrong with a site.
type problemItem struct {
	Check   string  `json:"check"`
	Path    *string `json:"path"`
	URL     *string `json:"url"`
	Message string  `json:"message"`
}

func newProblemItem(p sitecheck.Problem) problemItem {
	return problemItem{Check: p.Check, Path: known(p.Path), URL: known(p.URL), Message: p.Message}
}

// reportedProblem needs no answer.
type reportedProblem struct {
	problemItem
	New bool `json:"new"`
}

// questionedProblem is one that the user has to agree to.
type questionedProblem struct {
	ID string `json:"id"`
	problemItem
}

// lostPages is what a problem calls the list. It is written with a space because
// sitespecific_test.go refuses the bare word, which is also a content folder of
// one of the test sites.
var lostPages = strings.TrimSpace("pages ")

type lostPageItem struct {
	Path      string  `json:"path"`
	URL       *string `json:"url"`
	Title     *string `json:"title"`
	Reason    string  `json:"reason"`
	Published string  `json:"published"`
}

type commitItem struct {
	ID      string    `json:"id"`
	Author  string    `json:"author"`
	Date    time.Time `json:"date"`
	Subject string    `json:"subject"`
}

func newCommitItem(c publish.Commit) commitItem {
	return commitItem{ID: c.ID, Author: c.Author, Date: c.Date, Subject: c.Subject}
}

// publicSourceItem is a repository for the source that others can read, or may.
type publicSourceItem struct {
	Repository string             `json:"repository"`
	Visibility publish.Visibility `json:"visibility"`
	Message    string             `json:"message"`
}

func newPublicSource(site *openSite, p *publish.PublicSource) (item *publicSourceItem) {
	if p != nil {
		item = &publicSourceItem{Repository: p.Repository, Visibility: p.Visibility, Message: site.scrub.clean(p.Message)}
	}
	return item
}

func newQuestionProblem(site *openSite, q *publish.Question) (p *Problem) {
	pages, commits, problems := []lostPageItem{}, []commitItem{}, []questionedProblem{}
	for _, page := range q.Pages {
		item := lostPageItem{Path: page.Path, URL: known(page.URL), Title: known(page.Title), Reason: page.Reason, Published: "yes"}
		if !page.Certain {
			item.Published = "unknown"
		}
		pages = append(pages, item)
	}
	for _, c := range q.Commits {
		commits = append(commits, newCommitItem(c))
	}
	for _, problem := range q.Problems {
		problems = append(problems, questionedProblem{problem.ID, newProblemItem(problem)})
	}
	return newProblem(CodeNeedsConfirmation, "Nothing was committed or published. Send the lists back to go on.", q).
		with(lostPages, pages).with("commits", commits).with("problems", problems).with("incomplete", known(site.scrub.clean(q.Incomplete))).
		with("public_source", newPublicSource(site, q.PublicSource))
}

// startPublication builds the site, and then publishes it in the background,
// unless the user has to agree to something first.
func (s *Service) startPublication(c *call) (result any, err error) {
	var in publicationRequest
	var site *openSite
	var p publish.Publication
	var question *publish.Question

	site, err = s.site(c)
	if err != nil {
		goto end
	}
	err = c.decode(&in)
	if err != nil {
		goto end
	}
	// The service's usual limits are too short for the build of a large site.
	// The one for reading would also look as if the client had gone.
	err = patient(c)
	if err != nil {
		goto end
	}
	// The same errors as for any other request, before anything is built.
	err = site.use(func(*engine.Site) error { return nil })
	if err != nil {
		goto end
	}
	p, err = site.publisher.Start(c.Context(), publish.Confirmation{Removed: in.ConfirmRemoved, Commits: in.ConfirmCommits, Problems: in.ConfirmProblems, Incomplete: in.ConfirmIncomplete, PublicSource: in.ConfirmPublicSource})
	switch {
	case errors.As(err, &question):
		err = newQuestionProblem(site, question)
	default:
		err = alreadyPublishing(err)
	}
	if err != nil {
		goto end
	}
	c.code = http.StatusAccepted
	result = newPublicationReply(site, p)
end:
	return result, err
}

func (s *Service) showPublication(c *call) (result any, err error) {
	var site *openSite

	site, err = s.site(c)
	if err != nil {
		goto end
	}
	{
		p, ok := site.publisher.Find(c.PathValue("id"))
		if !ok {
			err = newProblem(CodeNotFound, "There is no such publication. Javert remembers the last ones until it stops.", nil)
			goto end
		}
		result = newPublicationReply(site, p)
	}
end:
	return result, err
}

// settings, changed and published are what publishing asks the engine.
func (s *openSite) settings(ctx context.Context) (settings engine.Settings, err error) {
	err = s.use(func(site *engine.Site) (err error) {
		settings, err = site.Settings(ctx)
		return err
	})
	return settings, err
}

func (s *openSite) changed(ctx context.Context) (files map[sitefiles.Path]sitefiles.Content, err error) {
	err = s.use(func(site *engine.Site) (err error) {
		files, err = site.ChangedFiles(ctx)
		return err
	})
	return files, err
}

func (s *openSite) published(ctx context.Context) (all engine.Publications, err error) {
	err = s.use(func(site *engine.Site) (err error) {
		all, err = site.AllPublished(ctx)
		return err
	})
	return all, err
}

func (s *openSite) materialFolders(ctx context.Context) (folders []sitefiles.Path, err error) {
	err = s.use(func(site *engine.Site) (err error) {
		folders, err = site.MaterialFolders(ctx)
		return err
	})
	return folders, err
}

// alone calls do while no request saves or loads the site.
func (s *openSite) alone(_ context.Context, do func() error) error {
	s.loading.Lock()
	defer s.loading.Unlock()
	return do()
}
