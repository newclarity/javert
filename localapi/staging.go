package localapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/internal/owner"
	"github.com/newclarity/javert/pageedit"
	"github.com/newclarity/javert/publish"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitequery"
)

const (
	// maxRepository is how long an address may be that the user has to read.
	maxRepository = 300
	// newSettings is the version of settings that are not there yet.
	newSettings = "new"
)

// stagingReply is how the staging site is set up.
type stagingReply struct {
	// Ready is whether Missing is empty.
	Ready      bool     `json:"ready"`
	Missing    []string `json:"missing"`
	URL        *string  `json:"url"`
	Repository *string  `json:"repository"`
	Branch     *string  `json:"branch"`
	// Confirmed is whether the user confirmed the repository on this computer.
	Confirmed       bool                    `json:"confirmed"`
	Pages           []sitequery.Unpublished `json:"pages"`
	LastPublication *lastPublication        `json:"last_publication"`
}

type lastPublication struct {
	ID       string        `json:"id"`
	State    publish.State `json:"state"`
	Finished *time.Time    `json:"finished"`
}

type stagingSettingsRequest struct {
	URL        string `json:"url"`
	Repository string `json:"repository"`
}

type stagingRequest struct {
	Pages []string `json:"pages"`
}

type setupStep struct {
	Step    string         `json:"step"`
	Result  publish.Result `json:"result"`
	Message string         `json:"message"`
}

type setupReply struct {
	Steps []setupStep `json:"steps"`
}

// stagingVersion is the version of a site's settings file, for an ETag.
func stagingVersion(v sitefiles.Version) string {
	if v == sitefiles.NoFile {
		return newSettings
	}
	return string(v)
}

// describeStaging replies with the settings for staging and what can be picked.
func (s *Service) describeStaging(c *call, site *openSite) (reply stagingReply, err error) {
	var settings engine.StagingSettings
	var version sitefiles.Version
	var last *publish.Last

	err = site.use(func(from *engine.Site) (err error) {
		settings, version, err = from.Staging(c.Context())
		if err != nil {
			return err
		}
		return sitequery.Snapshot(c.Context(), from.DB(), func(q sitequery.Querier) (err error) {
			reply.Pages, err = sitequery.UnpublishedPages(c.Context(), q, time.Now())
			return err
		})
	})
	if err != nil {
		err = stagingProblem(site, err)
		goto end
	}
	reply.Missing = publish.MissingStaging(settings)
	reply.Ready = len(reply.Missing) == 0
	reply.URL, reply.Repository, reply.Branch = known(settings.URL), known(settings.Repository), known(settings.Branch)
	reply.Confirmed, err = s.shelf.staging.Confirmed(site.listed, settings.Repository)
	if err != nil {
		goto end
	}
	last, err = site.publisher.LastStaging()
	if err != nil {
		goto end
	}
	if last != nil {
		reply.LastPublication = &lastPublication{ID: last.ID, State: last.State, Finished: known(last.Finished)}
	}
	c.reply.Header().Set(etagHeader, etagOf(stagingVersion(version)))
end:
	return reply, err
}

func (s *Service) showStaging(c *call) (result any, err error) {
	site, err := s.site(c)
	if err == nil {
		result, err = s.describeStaging(c, site)
	}
	return result, err
}

// stagingProblem turns the errors of the settings for staging into problems.
func stagingProblem(site *openSite, err error) error {
	var refused *publish.Refused

	isRefused := errors.As(err, &refused)
	detail := ""
	if isRefused {
		detail = site.scrub.clean(refused.Message) + "."
	}
	switch {
	case errors.Is(err, publish.ErrStagingLive):
		err = newProblem(CodeStagingURLLive, detail, err)
	case errors.Is(err, publish.ErrRepositoryUsed):
		err = newProblem(CodeStagingRepositoryUsed, detail, err)
	case errors.Is(err, publish.ErrStagingURL):
		err = newProblem(CodeBadRequest, detail, err).with("key", "url")
	case errors.Is(err, publish.ErrStagingRepository):
		err = newProblem(CodeBadRequest, detail, err).with("key", "repository")
	case isRefused:
		err = newProblem(CodeConflict, detail, err)
	case errors.Is(err, engine.ErrInvalidSettings):
		err = newProblem(CodeConflict, "The site's .javert/config.yaml cannot be read.", err)
	case errors.Is(err, owner.ErrCannotAsk):
		err = newProblem(CodeCannotConfirm, "Run `javert staging set` or `javert staging publish` in a terminal on this computer.", err)
	case errors.Is(err, owner.ErrNotConfirmed):
		err = newProblem(CodeNotConfirmed, "Nothing was saved or published.", err)
	}
	return err
}

// confirmStaging has the system ask who is at the keyboard before a repository
// gets a copy of the site. Without that, somebody with the token of a pairing
// could have the site, drafts included, sent anywhere. What is asked is about the
// address, however it got into the settings.
func (s *Service) confirmStaging(c *call, site *openSite, repository string) (err error) {
	var confirmed bool

	confirmed, err = s.shelf.staging.Confirmed(site.listed, repository)
	if err != nil || confirmed {
		goto end
	}
	if !s.asking.TryLock() {
		err = newProblem(CodeNotConfirmed, "There is a question on the computer's screen already. Answer that first.", nil)
		goto end
	}
	defer s.asking.Unlock()
	err = patient(c)
	if err != nil {
		goto end
	}
	err = s.confirm(c.Context(), StagingQuestion(site.listed.Name, repository))
	if err == nil {
		err = s.shelf.staging.Confirm(site.listed, repository)
	}
	err = stagingProblem(site, err)
end:
	return err
}

// patient gives a request more time than others have.
func patient(c *call) error {
	control := http.NewResponseController(c.reply)
	return errors.Join(control.SetReadDeadline(time.Time{}), control.SetWriteDeadline(time.Now().Add(buildWait)))
}

// setStaging saves where staging goes.
func (s *Service) setStaging(c *call) (result any, err error) {
	var in stagingSettingsRequest
	var site *openSite
	var version *sitefiles.Version
	var now sitefiles.Version
	var want engine.StagingSettings

	site, err = s.site(c)
	if err != nil {
		goto end
	}
	version, err = c.version(false)
	if err != nil {
		goto end
	}
	err = c.decode(&in)
	if err != nil {
		goto end
	}
	if strings.TrimSpace(in.URL) == "" || strings.TrimSpace(in.Repository) == "" {
		missing := publish.MissingStaging(engine.StagingSettings{URL: strings.TrimSpace(in.URL), Repository: strings.TrimSpace(in.Repository)})
		err = newProblem(CodeBadRequest, "Say both the address and the repository.", nil).with("key", missing[0])
		goto end
	}
	if len(in.Repository) > maxRepository {
		err = newProblem(CodeBadRequest, "The address of the repository is too long.", nil).with("key", "repository")
		goto end
	}
	want = engine.StagingSettings{URL: strings.TrimSpace(in.URL), Repository: strings.TrimSpace(in.Repository)}
	// What is wrong is said before the user is asked for a password.
	err = site.use(func(from *engine.Site) (err error) {
		_, now, err = from.Staging(c.Context())
		return err
	})
	if err != nil {
		err = stagingProblem(site, err)
		goto end
	}
	if stagingVersion(now) != string(*version) {
		err = newProblem(CodeFileChanged, "", nil).with("current_etag", etagOf(stagingVersion(now)))
		goto end
	}
	want, err = site.publisher.CheckStagingSettings(c.Context(), want)
	if err != nil {
		err = stagingProblem(site, err)
		goto end
	}
	err = s.confirmStaging(c, site, want.Repository)
	if err != nil {
		goto end
	}
	err = s.edit(c, site, func(ctx context.Context, editor pageedit.Editor) (err error) {
		_, err = editor.Site.SetStaging(ctx, editor.By, want, now)
		return err
	})
	if err != nil {
		err = settingsChanged(c, site, err)
		goto end
	}
	result, err = s.describeStaging(c, site)
end:
	return result, err
}

// settingsChanged says that it was the settings that changed, and not a page.
func settingsChanged(c *call, site *openSite, err error) error {
	var p *Problem

	if errors.As(err, &p) && p.Code == CodePageChanged {
		p = newProblem(CodeFileChanged, "", p.cause)
		useErr := site.use(func(from *engine.Site) error {
			_, now, err := from.Staging(c.Context())
			p.with("current_etag", etagOf(stagingVersion(now)))
			return err
		})
		err = p.because(useErr)
	}
	return err
}

// publishStaging puts the site on its staging site, in the background.
func (s *Service) publishStaging(c *call) (result any, err error) {
	var in stagingRequest
	var site *openSite
	var now stagingReply
	var p publish.Publication

	site, err = s.site(c)
	if err != nil {
		goto end
	}
	err = c.decode(&in)
	if err != nil {
		goto end
	}
	now, err = s.describeStaging(c, site)
	if err != nil {
		goto end
	}
	for _, pick := range in.Pages {
		if !slices.ContainsFunc(now.Pages, func(p sitequery.Unpublished) bool { return p.Path == pick }) {
			err = newProblem(CodeBadRequest, "Only drafts and pages with a date in the future can be picked. All others are included anyway.", nil).with("path", pick)
			goto end
		}
	}
	if now.Repository != nil && publish.CheckStagingRepository(*now.Repository) == nil && len(*now.Repository) <= maxRepository {
		err = s.confirmStaging(c, site, *now.Repository)
		if err != nil {
			goto end
		}
	}
	// It has the reasons to refuse that are left.
	p, err = site.publisher.StartStaging(in.Pages)
	if err != nil {
		err = alreadyPublishing(err)
		goto end
	}
	c.code = http.StatusAccepted
	result = newPublicationReply(site, p)
end:
	return result, err
}

func alreadyPublishing(err error) error {
	if errors.Is(err, publish.ErrAlready) {
		id, _ := publish.ErrValue[string](err, "id")
		err = newProblem(CodeAlreadyPublishing, "", err).with("id", known(id))
	}
	return err
}

// checkStaging looks how far the setup is.
func (s *Service) checkStaging(c *call) (result any, err error) {
	var site *openSite
	var steps []publish.SetupStep
	var reply = setupReply{Steps: []setupStep{}}

	site, err = s.site(c)
	if err != nil {
		goto end
	}
	err = patient(c)
	if err != nil {
		goto end
	}
	err = site.use(func(*engine.Site) error { return nil })
	if err != nil {
		goto end
	}
	steps, err = site.publisher.CheckStaging(c.Context())
	if err != nil {
		err = alreadyPublishing(err)
		goto end
	}
	for _, step := range steps {
		reply.Steps = append(reply.Steps, setupStep{Step: step.Step, Result: step.Result, Message: site.scrub.clean(step.Message)})
	}
	result = reply
end:
	return result, err
}
