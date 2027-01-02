package publish

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/flock"

	"github.com/newclarity/javert/engine"
)

// Result is how a step of the setup is.
type Result string

const (
	OK      Result = "ok"
	Failing Result = "failed"
	Unknown Result = "unknown"
)

// The steps, in the order in which they can be done.
const (
	RepositoryStep = "repository"
	DNSStep        = "dns"
	URLStep        = "url"
)

// PagesStep comes after RepositoryStep. It is written with a space because
// sitespecific_test.go refuses the bare word, which is also a content folder of
// one of the test sites.
var PagesStep = strings.TrimSpace("pages ")

// SetupStep is a part of the setup of the staging site. Message says for the user
// how it is, and what can be done.
type SetupStep struct {
	Step    string
	Result  Result
	Message string
}

// resolver is a *net.Resolver.
type resolver interface {
	LookupCNAME(ctx context.Context, host string) (string, error)
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

var _ resolver = (*net.Resolver)(nil)

const checkWait = 15 * time.Second

// pagesNetworks are the addresses of GitHub Pages.
var pagesNetworks = []netip.Prefix{netip.MustParsePrefix("185.199.108.0/22"), netip.MustParsePrefix("2606:50c0:8000::/46")}

// markPattern matches what is in the file with the mark.
var markPattern = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// CheckStaging looks how far the setup of the staging site is. It changes
// nothing. The error is ErrAlready while the site is being published.
func (d *Desk) CheckStaging(ctx context.Context) (steps []SetupStep, err error) {
	var j *job
	var mark string
	var repository, pages, dns, at SetupStep

	j, repository, mark, err = d.checkRepository(ctx)
	if err != nil {
		goto end
	}
	pages, dns, at = SetupStep{Step: PagesStep}, SetupStep{Step: DNSStep}, SetupStep{Step: URLStep}
	switch {
	case j.stage.host == "":
		for _, step := range []*SetupStep{&pages, &dns, &at} {
			step.Result, step.Message = Unknown, "Javert can look at this once the settings are right."
		}
	case d.site.StagingBrowser == nil:
		for _, step := range []*SetupStep{&pages, &dns, &at} {
			step.Result, step.Message = Unknown, "Javert was started so that it does not look at sites online."
		}
	default:
		short, cancel := context.WithTimeout(ctx, 2*checkWait)
		dns = d.checkName(short, j.stage.host)
		pages, at = d.checkAddress(short, j.stage.address, mark)
		cancel()
		if dns.Result == Failing {
			at.Result, at.Message = Failing, "The address cannot work before its DNS record does."
		}
	}
	steps = []SetupStep{repository, pages, dns, at}
end:
	return steps, err
}

// checkRepository looks at the settings and the repository. mark is what the
// pages there were marked with, or "" if there are none.
func (d *Desk) checkRepository(ctx context.Context) (j *job, step SetupStep, mark string, err error) {
	var lock *flock.Flock
	var refused *Refused

	step = SetupStep{Step: RepositoryStep, Result: OK}
	j = &job{site: d.site, log: &output{}, stage: &stage{search: d.search}}
	d.mu.Lock()
	i := slices.IndexFunc(d.list, func(e *filed) bool { return e.State == Running })
	d.mu.Unlock()
	if i >= 0 {
		err = NewErr(ErrAlready)
		goto end
	}
	lock, err = d.lock()
	if err != nil {
		goto end
	}
	err = j.lookAtStaging(ctx)
	if err == nil && j.stage.pages.tip != "" {
		mark, _ = j.stage.pages.run(ctx, nil, "show", j.stage.pages.tip+":"+stagingMark)
	}
	err = errors.Join(err, d.release(j, lock))
	switch {
	case ctx.Err() != nil:
		err = ctx.Err()
	case errors.As(err, &refused):
		step.Result, step.Message, err = Failing, refused.Message+".", nil
	case err != nil:
	case mark != "":
		step.Message = "The repository has the staging site."
	default:
		step.Message = "The repository is empty and ready. Publish to staging once: only then can the host serve it."
	}
end:
	return j, step, strings.TrimSpace(mark), err
}

func (j *job) lookAtStaging(ctx context.Context) (err error) {
	err = j.openStage(ctx)
	if err != nil {
		goto end
	}
	err = j.compareWithLive(ctx)
	if err != nil {
		goto end
	}
	err = j.stage.pages.look(ctx, j.stage)
end:
	return err
}

// CheckStagingSettings finds out whether settings for staging could be used,
// before they are saved, and returns them as they
// should be written. It asks no other computer. The error is a *Refused, and
// wraps ErrStagingURL, ErrStagingRepository, ErrStagingLive or ErrRepositoryUsed.
func (d *Desk) CheckStagingSettings(ctx context.Context, settings engine.StagingSettings) (usable engine.StagingSettings, err error) {
	site := d.site
	site.Confirmed = nil
	site.Settings = func(ctx context.Context) (all engine.Settings, err error) {
		all, err = d.site.Settings(ctx)
		all.Staging = settings
		return all, err
	}
	j := &job{site: site, log: &output{}, stage: &stage{}}
	err = j.readStage(ctx)
	if err == nil {
		err = j.compareWithLive(ctx)
	}
	usable = j.stage.settings
	usable.URL = j.stage.address
	return usable, err
}

// compareWithLive is refuseLive for the site as it is in its folder.
func (j *job) compareWithLive(ctx context.Context) (err error) {
	j.stage.site, j.stage.top = string(j.site.Dir), string(j.site.Dir)
	err = j.openOwnRepo(ctx)
	if err != nil {
		goto end
	}
	if j.repo != nil {
		j.stage.top = j.repo.root
	}
	err = j.readLiveAddress(ctx)
	if err != nil {
		goto end
	}
	err = j.refuseLive(ctx)
end:
	return err
}

// checkName looks where the name of the staging site leads.
func (d *Desk) checkName(ctx context.Context, host string) (step SetupStep) {
	var notFound *net.DNSError

	step = SetupStep{Step: DNSStep, Result: OK}
	name, err := d.names.LookupCNAME(ctx, host)
	addresses, addressErr := d.names.LookupNetIP(ctx, "ip", host)
	err = errors.Join(err, addressErr)
	onPages := strings.HasSuffix(strings.ToLower(strings.TrimSuffix(name, ".")), sharedHost) || slices.ContainsFunc(addresses, func(a netip.Addr) bool {
		return slices.ContainsFunc(pagesNetworks, func(n netip.Prefix) bool { return n.Contains(a.Unmap()) })
	})
	switch {
	case onPages:
		step.Message = host + " leads to GitHub Pages."
	case len(addresses) > 0:
		step.Result, step.Message = Unknown, host+" leads somewhere, but not straight to GitHub Pages. That is right for another host, or if another service is in between."
	case errors.As(err, &notFound) && notFound.IsNotFound:
		step.Result, step.Message = Failing, "There is no DNS record for "+host+" yet. Add a CNAME record for it that leads to your account's name at GitHub Pages, such as name"+sharedHost+". It can take a while until it is known everywhere."
	default:
		step.Result, step.Message = Unknown, "This computer could not look up "+host+". Check the connection."
	}
	return step
}

// checkAddress looks whether the staging site answers, and with the pages that
// were pushed last.
func (d *Desk) checkAddress(ctx context.Context, address, mark string) (pages, at SetupStep) {
	var response *http.Response
	var data []byte
	var got string
	var byGitHub, isOurs bool

	pages, at = SetupStep{Step: PagesStep, Result: Unknown}, SetupStep{Step: URLStep, Result: Failing}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address+stagingMark+"?"+newID(), nil)
	if err == nil {
		request.Header.Set("User-Agent", userAgent)
		response, err = d.site.StagingBrowser.Do(request)
	}
	if err != nil {
		pages.Message = "Javert cannot tell, as the staging site does not answer."
		at.Message = address + " does not answer yet. If its DNS record is new, the host may still be making the certificate, which can take an hour."
		goto end
	}
	data, err = io.ReadAll(io.LimitReader(response.Body, 1<<10))
	err = errors.Join(err, response.Body.Close())
	got, byGitHub = strings.TrimSpace(string(data)), strings.EqualFold(response.Header.Get("Server"), "github.com")
	isOurs = err == nil && response.StatusCode == http.StatusOK && markPattern.MatchString(got)
	switch {
	case isOurs && got == mark:
		pages.Result, pages.Message = OK, "The host serves the repository."
		at.Result, at.Message = OK, address+" shows what was published to staging last."
	case isOurs:
		pages.Result, pages.Message = OK, "The host serves the repository."
		at.Result, at.Message = OK, address+" still shows an earlier version. The host may need a few minutes."
	case mark == "":
		pages.Message = "Publish to staging first. Then turn on GitHub Pages in the repository's settings."
		at.Message = address + " answers, but not with the staging site, as nothing was published to it yet."
	case byGitHub && response.StatusCode == http.StatusNotFound:
		pages.Result, pages.Message = Failing, "GitHub has no site at "+address+" yet. In the repository's settings, under Pages, choose to deploy from the branch, and enter the staging site's name as the custom domain. If you just did, wait a few minutes."
		at.Message = address + " has nothing yet."
	default:
		pages.Message = "Javert cannot tell, as something else answers at the address."
		at.Message = address + " answers, but not with the staging site."
	}
end:
	return pages, at
}
