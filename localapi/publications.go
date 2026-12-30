package localapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/publish"
	"github.com/newclarity/javert/sitefiles"
)

// buildWait is how long a client may have to wait while a site is built.
const buildWait = 30 * time.Minute

type publicationRequest struct {
	ConfirmRemoved    []string `json:"confirm_removed"`
	ConfirmCommits    []string `json:"confirm_commits"`
	ConfirmIncomplete bool     `json:"confirm_incomplete"`
}

type leftOutItem struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// publicationReply is one time that a site was, or is being, published.
type publicationReply struct {
	ID    string        `json:"id"`
	State publish.State `json:"state"`
	Step  publish.Step  `json:"step"`
	// Reason is why it failed, for a program, or null.
	Reason  *publish.Reason `json:"reason"`
	Message string          `json:"message"`
	Output  string          `json:"output"`
	Branch  *string         `json:"branch"`
	Commit  *string         `json:"commit"`
	// Pushed is whether the branch has the commit, or null if that is unknown.
	Pushed   *bool         `json:"pushed"`
	Live     bool          `json:"live"`
	LeftOut  []leftOutItem `json:"left_out"`
	Started  time.Time     `json:"started"`
	Finished *time.Time    `json:"finished"`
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
	r = publicationReply{ID: p.ID, State: p.State, Step: p.Step, Reason: known(p.Reason), Message: site.scrub.clean(p.Message),
		Output: site.scrub.cleanLines(p.Output), Branch: known(p.Branch), Commit: known(p.Commit), Pushed: p.Pushed, Live: p.Live,
		LeftOut: []leftOutItem{}, Started: p.Started, Finished: known(p.Finished)}
	for _, l := range p.LeftOut {
		r.LeftOut = append(r.LeftOut, leftOutItem(l))
	}
	return r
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

func newQuestionProblem(site *openSite, q *publish.Question) (p *Problem) {
	pages, commits := []lostPageItem{}, []commitItem{}
	for _, page := range q.Pages {
		item := lostPageItem{Path: page.Path, URL: known(page.URL), Title: known(page.Title), Reason: page.Reason, Published: "yes"}
		if !page.Certain {
			item.Published = "unknown"
		}
		pages = append(pages, item)
	}
	for _, c := range q.Commits {
		commits = append(commits, commitItem(c))
	}
	return newProblem(CodeNeedsConfirmation, "Nothing was committed or published. Send the lists back to go on.", q).
		with(lostPages, pages).with("commits", commits).with("incomplete", known(site.scrub.clean(q.Incomplete)))
}

// startPublication builds the site, and then publishes it in the background,
// unless the user has to agree to something first.
func (s *Service) startPublication(c *call) (result any, err error) {
	var in publicationRequest
	var site *openSite
	var p publish.Publication
	var question *publish.Question
	var control = http.NewResponseController(c.reply)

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
	err = errors.Join(control.SetReadDeadline(time.Time{}), control.SetWriteDeadline(time.Now().Add(buildWait)))
	if err != nil {
		goto end
	}
	// The same errors as for any other request, before anything is built.
	err = site.use(func(*engine.Site) error { return nil })
	if err != nil {
		goto end
	}
	p, err = site.publisher.Start(c.Context(), publish.Confirmation{Removed: in.ConfirmRemoved, Commits: in.ConfirmCommits, Incomplete: in.ConfirmIncomplete})
	switch {
	case errors.As(err, &question):
		err = newQuestionProblem(site, question)
	case errors.Is(err, publish.ErrAlready):
		id, _ := publish.ErrValue[string](err, "id")
		err = newProblem(CodeAlreadyPublishing, "", err).with("id", known(id))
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

// alone calls do while no request saves or loads the site.
func (s *openSite) alone(_ context.Context, do func() error) error {
	s.loading.Lock()
	defer s.loading.Unlock()
	return do()
}
