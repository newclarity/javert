package localapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/newclarity/javert/deadlinks"
	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/sitequery"
)

// maxLinkPages is how many of the pages with a link are listed.
const maxLinkPages = 100

// lookEvery is how often the service looks whether a daily check is due.
const lookEvery = 30 * time.Minute

// askLocal lets the tests of this package ask this computer. It does nothing
// outside of tests.
var askLocal = false

// linksState is how far along the check of the links to other sites is.
type linksState struct {
	State deadlinks.State `json:"state"`
	// Finished is when the last check ended, or null.
	Finished *time.Time `json:"finished"`
	// Error is why the last check failed, or null.
	Error        *string `json:"error"`
	LinksTotal   int     `json:"links_total"`
	LinksChecked int     `json:"links_checked"`
}

func newLinksState(site *openSite, s deadlinks.Status) (r linksState) {
	r = linksState{State: s.State, LinksTotal: s.Links, LinksChecked: s.Checked}
	if !s.Finished.IsZero() {
		r.Finished = new(s.Finished.UTC().Truncate(time.Second))
	}
	if s.Err != nil {
		r.Error = new(site.scrub.clean(s.Err.Error()))
	}
	return r
}

type linkPage struct {
	ID    *int64  `json:"id"`
	Path  *string `json:"path"`
	URL   string  `json:"url"`
	Title *string `json:"title"`
}

type deadLinkItem struct {
	URL        string     `json:"url"`
	Reason     string     `json:"reason"`
	Since      time.Time  `json:"since"`
	Pages      []linkPage `json:"pages"`
	PagesTotal int        `json:"pages_total"`
}

type deadLinkList struct {
	linksState
	Total int            `json:"total"`
	Items []deadLinkItem `json:"items"`
}

func (s *Service) listDeadLinks(c *call) (result any, err error) {
	var site *openSite
	var status deadlinks.Status
	var list deadLinkList

	limit, offset, err := c.window()
	if err != nil {
		goto end
	}
	site, err = s.site(c)
	if err != nil {
		goto end
	}
	status, err = site.outside.Status()
	if err != nil {
		goto end
	}
	list = deadLinkList{linksState: newLinksState(site, status), Total: len(status.Dead), Items: []deadLinkItem{}}
	offset = min(offset, len(status.Dead))
	err = site.read(c.Context(), func(q sitequery.Querier) (err error) {
		for _, dead := range status.Dead[offset:min(offset+limit, len(status.Dead))] {
			item := deadLinkItem{URL: dead.URL, Reason: dead.Reason, Since: dead.Since.UTC().Truncate(time.Second), Pages: []linkPage{}, PagesTotal: len(dead.Pages)}
			for _, p := range dead.Pages[:min(maxLinkPages, len(dead.Pages))] {
				var name sitequery.PageName
				page := linkPage{URL: p.URL, Path: known(p.Path)}
				name, err = sitequery.NameByPath(c.Context(), q, p.Path)
				if err == nil {
					page.ID, page.Title = &name.ID, name.Title
				}
				if errors.Is(err, sitequery.ErrNotFound) {
					// The page has no file, or it is gone since.
					err = nil
				}
				if err != nil {
					return err
				}
				item.Pages = append(item.Pages, page)
			}
			list.Items = append(list.Items, item)
		}
		return nil
	})
	result = list
end:
	return result, err
}

// checkLinks starts a check, or tells about the one that is going on.
func (s *Service) checkLinks(c *call) (result any, err error) {
	var site *openSite
	var status deadlinks.Status

	site, err = s.site(c)
	if err != nil {
		goto end
	}
	err = site.use(func(*engine.Site) error { return nil })
	if err != nil {
		goto end
	}
	site.outside.Start()
	status, err = site.outside.Status()
	if err != nil {
		goto end
	}
	c.code = http.StatusAccepted
	result = newLinksState(site, status)
end:
	return result, err
}

// checkDaily starts a check once a day, if the site's settings ask for that.
func (s *openSite) checkDaily() {
	for {
		settings, err := s.settings(s.life)
		// Without an engine there are no settings yet.
		wait := lookEvery
		if err != nil {
			wait = time.Minute
		}
		if err == nil && !s.entry.Load().Archived && settings.ExternalLinks == engine.ExternalDaily && s.outside.Due() {
			s.outside.Start()
		}
		select {
		case <-time.After(wait):
		case <-s.life.Done():
			return
		}
	}
}
