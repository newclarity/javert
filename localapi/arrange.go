package localapi

import (
	"encoding/json"
	"errors"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/sitelist"
)

// place is the member that says where a site goes. It is nil if it was not
// sent, and "" if it is null, which stands for the end.
type place struct {
	before *string
}

// UnmarshalJSON implements json.Unmarshaler.
func (p *place) UnmarshalJSON(data []byte) (err error) {
	var name *string

	err = json.Unmarshal(data, &name)
	if err != nil {
		goto end
	}
	if name != nil && *name == "" {
		err = NewErr(ErrNoName)
		goto end
	}
	p.before = new("")
	if name != nil {
		p.before = name
	}
end:
	return err
}

type siteChange struct {
	Archived *bool `json:"archived"`
	Before   place `json:"before"`
}

// changeSite archives a site, or puts it in another place in the list. Nothing
// in the site's folder changes, and what goes on with the site goes on.
func (s *Service) changeSite(c *call) (result any, err error) {
	var in siteChange
	var site *openSite
	var item siteItem

	move := sitelist.Move{}
	err = c.decode(&in)
	if err != nil {
		goto end
	}
	s.syncSites()
	site, err = s.shelf.look(c.PathValue("site"))
	if err != nil {
		goto end
	}
	item, err = summarize(c, site)
	if err != nil {
		goto end
	}
	if item.Title != nil {
		move.Title = *item.Title
	}
	move.Archived, move.Before = in.Archived, in.Before.before
	_, err = s.shelf.list.Move(item.Name, move)
	if errors.Is(err, sitelist.ErrNoPlace) {
		err = newProblem(CodeBadRequest, "There is no site to put it before.", err).with("member", "before")
	}
	err = asNotFound(err, sitelist.ErrNoSite, "No site has that name.")
	if err != nil {
		goto end
	}
	err = s.shelf.sync()
	if err != nil {
		goto end
	}
	result, err = summarize(c, site)
end:
	return result, err
}

// displayFile has what the user chose about how the GUI looks. It is kept here
// and not in a browser, so that it holds in all of them.
const displayFile = dt.Filename("display.json")

// display is how the GUI shows things.
type display struct {
	// SitesView is sitesList or sitesCards.
	SitesView string `json:"sites_view"`
	// ActiveOpen and ArchivedOpen say which parts of the list of sites are
	// unfolded.
	ActiveOpen   bool `json:"active_open"`
	ArchivedOpen bool `json:"archived_open"`
}

const (
	sitesList  = "list"
	sitesCards = "cards"
)

func newDisplay() display {
	return display{SitesView: sitesList, ActiveOpen: true}
}

func (s *Service) showDisplay(*call) (result any, err error) {
	shown := newDisplay()
	err = s.folder.Read(displayFile, &shown)
	return shown, err
}

type displayChange struct {
	SitesView    *string `json:"sites_view"`
	ActiveOpen   *bool   `json:"active_open"`
	ArchivedOpen *bool   `json:"archived_open"`
}

// changeDisplay changes only what is sent, so that two tabs do not undo what
// the other one chose.
func (s *Service) changeDisplay(c *call) (result any, err error) {
	var in displayChange

	shown := newDisplay()
	err = c.decode(&in)
	if err != nil {
		goto end
	}
	if in.SitesView != nil && *in.SitesView != sitesList && *in.SitesView != sitesCards {
		err = newProblem(CodeBadRequest, "It must be one of: cards, list.", nil).with("member", "sites_view")
		goto end
	}
	err = s.folder.Update(displayFile, &shown, func() error {
		if in.SitesView != nil {
			shown.SitesView = *in.SitesView
		}
		if in.ActiveOpen != nil {
			shown.ActiveOpen = *in.ActiveOpen
		}
		if in.ArchivedOpen != nil {
			shown.ArchivedOpen = *in.ArchivedOpen
		}
		return nil
	})
	result = shown
end:
	return result, err
}
