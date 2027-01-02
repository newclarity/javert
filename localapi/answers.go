package localapi

import (
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	apiv1 "github.com/newclarity/javert/api/v1"
	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/pageedit"
	"github.com/newclarity/javert/pairing"
	"github.com/newclarity/javert/sitequery"
	"github.com/newclarity/javert/thumbnail"
)

// Names of parameters.
const (
	paramPairing   = "pairing"
	paramChallenge = "challenge"
	paramType      = "type"
	paramSection   = "section"
	paramKind      = "kind"
	paramLanguage  = "language"
	paramPath      = "path"
	paramTaxonomy  = "taxonomy"
	paramTerm      = "term"
	paramArchived  = "archived"
	paramDraft     = "draft"
	paramIsPost    = "is_post"
	paramWords     = "q"
	paramSort      = "sort"
	paramLimit     = "limit"
	paramOffset    = "offset"
	// paramThumbnails asks for pictures, which are only made for who wants them.
	paramThumbnails = "thumbnails"
)

const (
	defaultLimit = 50
	maxLimit     = 500

	defaultPageSort = "-date"
	defaultTermSort = "name"
)

var windowParams = []string{paramSort, paramLimit, paramOffset}

func (s *Service) routeList() []route {
	return []route{
		{method: http.MethodGet, path: "/openapi.yaml", public: true, answer: s.document},
		{method: http.MethodGet, path: "/identity", public: true, parameters: []string{paramPairing, paramChallenge}, answer: s.identity},
		{method: http.MethodPost, path: "/pairings", public: true, answer: s.pair},
		{method: http.MethodGet, path: "/pairings", answer: s.listPairings},
		{method: http.MethodDelete, path: "/pairings/{id}", answer: s.removePairing},
		{method: http.MethodPost, path: "/pairing-codes", answer: s.newGUICode},
		{method: http.MethodGet, path: "/sites", parameters: []string{paramThumbnails}, answer: s.listSites},
		{method: http.MethodPatch, path: "/sites/{site}", answer: s.changeSite},
		{method: http.MethodGet, path: "/display", answer: s.showDisplay},
		{method: http.MethodPatch, path: "/display", answer: s.changeDisplay},
		{method: http.MethodGet, path: "/sites/{site}", answer: s.showSite},
		{method: http.MethodGet, path: "/sites/{site}/thumbnail", answer: s.getThumbnail},
		{method: http.MethodGet, path: "/sites/{site}/version", answer: s.showVersion},
		{method: http.MethodPost, path: "/sites/{site}/load", answer: s.loadSite},
		{method: http.MethodGet, path: "/sites/{site}/pages", answer: s.listPages, parameters: slices.Concat(windowParams,
			[]string{paramType, paramSection, paramKind, paramLanguage, paramTerm, paramArchived, paramDraft, paramIsPost, paramPath, paramWords})},
		{method: http.MethodPost, path: "/sites/{site}/pages", answer: s.createPage, maxBody: maxPageBody},
		{method: http.MethodGet, path: "/sites/{site}/pages/{id}", answer: s.showPage},
		{method: http.MethodPatch, path: "/sites/{site}/pages/{id}", answer: s.changePage, maxBody: maxPageBody},
		{method: http.MethodDelete, path: "/sites/{site}/pages/{id}", answer: s.deletePage},
		{method: http.MethodGet, path: "/sites/{site}/pages/{id}/files", answer: s.listFiles, parameters: []string{paramLimit, paramOffset}},
		{method: http.MethodGet, path: "/sites/{site}/pages/{id}/files/{name}", answer: s.getFile},
		{method: http.MethodPut, path: "/sites/{site}/pages/{id}/files/{name}", answer: s.putFile, maxBody: pageedit.MaxFile},
		{method: http.MethodDelete, path: "/sites/{site}/pages/{id}/files/{name}", answer: s.removeFile},
		{method: http.MethodPut, path: "/sites/{site}/pages/{id}/draft", answer: s.putDraft, maxBody: maxPageBody},
		{method: http.MethodGet, path: "/sites/{site}/pages/{id}/draft", answer: s.showDraft},
		{method: http.MethodDelete, path: "/sites/{site}/pages/{id}/draft", answer: s.dropDraft},
		{method: http.MethodPost, path: "/sites/{site}/plans", answer: s.makePlan, maxBody: maxPlanBody},
		{method: http.MethodGet, path: "/sites/{site}/plans/{id}", answer: s.showPlan, parameters: []string{paramLimit, paramOffset}},
		{method: http.MethodGet, path: "/sites/{site}/changes", answer: s.listChanges, parameters: []string{paramLimit, paramOffset}},
		{method: http.MethodPost, path: "/sites/{site}/changes", answer: s.makeChange},
		{method: http.MethodPost, path: "/sites/{site}/publications", answer: s.startPublication, maxBody: maxPageBody},
		{method: http.MethodGet, path: "/sites/{site}/publications/{id}", answer: s.showPublication},
		{method: http.MethodGet, path: "/sites/{site}/source", parameters: []string{paramURL}, answer: s.source},
		{method: http.MethodGet, path: "/sites/{site}/dead-links", answer: s.listDeadLinks, parameters: []string{paramLimit, paramOffset}},
		{method: http.MethodPost, path: "/sites/{site}/check-links", answer: s.checkLinks},
		{method: http.MethodGet, path: "/sites/{site}/staging", answer: s.showStaging},
		{method: http.MethodPut, path: "/sites/{site}/staging", answer: s.setStaging},
		{method: http.MethodPost, path: "/sites/{site}/staging", answer: s.publishStaging},
		{method: http.MethodPost, path: "/sites/{site}/check-staging", answer: s.checkStaging},
		{method: http.MethodPost, path: "/sites/{site}/check-remote", answer: s.checkRemote},
		{method: http.MethodGet, path: "/sites/{site}/backup", answer: s.showBackup},
		{method: http.MethodPut, path: "/sites/{site}/backup", answer: s.setBackup},
		{method: http.MethodGet, path: "/sites/{site}/backups", answer: s.listBackups, parameters: []string{paramLimit, paramOffset}},
		{method: http.MethodPost, path: "/sites/{site}/backups", answer: s.backUpNow},
		{method: http.MethodPost, path: "/sites/{site}/check-backups", answer: s.checkBackups, parameters: []string{paramLimit, paramOffset}},
		{method: http.MethodGet, path: "/sites/{site}/backups/{id}", answer: s.showSnapshot, parameters: []string{paramLimit, paramOffset}},
		{method: http.MethodGet, path: "/sites/{site}/backups/{id}/files/{path}", answer: s.compareFile},
		{method: http.MethodPost, path: "/sites/{site}/backups/{id}/restore", answer: s.restore, maxBody: maxPlanBody},
		{method: http.MethodPost, path: "/sites/{site}/pull", answer: s.pull},
		{method: http.MethodGet, path: "/sites/{site}/types", answer: s.listTypes},
		{method: http.MethodGet, path: "/sites/{site}/sections", answer: s.listSections},
		{method: http.MethodGet, path: "/sites/{site}/taxonomies", answer: s.listTaxonomies},
		{method: http.MethodGet, path: "/sites/{site}/terms", answer: s.listTerms, parameters: slices.Concat(windowParams,
			[]string{paramTaxonomy, paramLanguage, paramWords})},
		{method: http.MethodGet, path: "/sites/{site}/terms/{id}", answer: s.showTerm},
	}
}

// itemList is a list that is always given whole.
type itemList[T any] struct {
	Items []T `json:"items"`
}

// document describes the requests, for the version that is running. It is asked
// for without a pairing, so every origin that could be paired is right.
func (s *Service) document(c *call) (result any, err error) {
	origins := c.Header.Values(originHeader)
	for _, origin := range origins {
		if len(origins) > 1 || !pairing.ExtensionOrigin(origin) && origin != s.Origin() {
			err = newProblem(CodeOriginRefused, "", NewErr(ErrBadOrigin, "from", strings.Join(origins, " ")))
			goto end
		}
	}
	result = file{contentType: yamlType, data: apiv1.Document}
end:
	return result, err
}

// proof is the answer to a challenge.
type proof struct {
	Proof string `json:"proof"`
}

// identity proves that this is the program a pairing was made with. It needs
// no token, since the client should not send its token before it knows.
func (s *Service) identity(c *call) (result any, err error) {
	var p pairing.Pairing
	var proven string

	query := c.URL.Query()
	challenge := query.Get(paramChallenge)
	if !pairing.ValidChallenge(challenge) {
		err = badParameter(paramChallenge, "It must be 22 to 128 letters, digits, dashes and underscores.")
		goto end
	}
	p, err = s.findPairing(query.Get(paramPairing))
	if err != nil {
		goto end
	}
	err = checkOrigin(c.Request, p.Origin)
	if err != nil {
		goto end
	}
	proven, err = pairing.Proof(p.Secret, s.Port, challenge)
	if err != nil {
		goto end
	}
	result = proof{Proof: proven}
end:
	return result, err
}

func (s *Service) findPairing(id string) (p pairing.Pairing, err error) {
	p, err = s.desk.Find(id)
	return p, asNotFound(err, pairing.ErrNoPairing, "There is no such pairing.")
}

// asNotFound turns one error into a 404.
func asNotFound(err, missing error, detail string) error {
	if errors.Is(err, missing) {
		err = newProblem(CodeNotFound, detail, err)
	}
	return err
}

type pairRequest struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type pairReply struct {
	ID     string `json:"id"`
	Token  string `json:"token"`
	Secret string `json:"secret"`
}

// pair trades a code for a token.
func (s *Service) pair(c *call) (result any, err error) {
	var in pairRequest
	var granted pairing.Granted
	var origins = c.Header.Values(originHeader)

	if len(origins) != 1 {
		err = newProblem(CodeOriginRefused, "", NewErr(ErrBadOrigin, "origins", len(origins)))
		goto end
	}
	err = c.decode(&in)
	if err != nil {
		goto end
	}
	granted, err = s.desk.Pair(in.Code, in.Name, origins[0])
	switch {
	case errors.Is(err, pairing.ErrInvalidOrigin):
		err = newProblem(CodeOriginRefused, "", err)
	case errors.Is(err, pairing.ErrRefused):
		err = newProblem(CodePairingRefused, "Ask for a new one with `javert pair`.", err)
	case errors.Is(err, pairing.ErrInvalidName):
		err = newProblem(CodeBadRequest, "The name must be 1 to 100 characters, without control characters.", nil).with("member", "name")
	}
	if err != nil {
		goto end
	}
	c.code = http.StatusCreated
	result = pairReply(granted)
end:
	return result, err
}

// pairingItem is what others may know about a pairing.
type pairingItem struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Origin    string    `json:"origin"`
	Created   time.Time `json:"created"`
	Used      bool      `json:"used"`
	Temporary bool      `json:"temporary"`
	// You is true for the pairing that asks.
	You bool `json:"you"`
}

func (s *Service) listPairings(c *call) (result any, err error) {
	var pairings []pairing.Pairing

	list := itemList[pairingItem]{Items: []pairingItem{}}
	pairings, err = s.desk.Pairings()
	for _, p := range pairings {
		list.Items = append(list.Items, pairingItem{ID: p.ID, Name: p.Name, Origin: p.Origin, Created: p.Created,
			Used: p.Used, Temporary: p.Temporary(), You: p.ID == c.by.ID})
	}
	return list, err
}

func (s *Service) removePairing(c *call) (result any, err error) {
	_, err = s.desk.Remove(c.PathValue("id"))
	c.code = http.StatusNoContent
	return nil, asNotFound(err, pairing.ErrNoPairing, "There is no such pairing.")
}

type codeReply struct {
	Code    string    `json:"code"`
	Expires time.Time `json:"expires"`
}

func (s *Service) newGUICode(c *call) (result any, err error) {
	code := s.desk.NewGUICode(s.Place, c.by)
	c.code = http.StatusCreated
	return codeReply{Code: code.Text, Expires: code.Expires}, nil
}

// site returns the site that the path names, if it is in the list right now.
func (s *Service) site(c *call) (site *openSite, err error) {
	s.syncSites()
	site, err = s.shelf.find(c.PathValue("site"))
	if err == nil {
		site.asked.Store(time.Now().UnixNano())
	}
	return site, err
}

// siteItem is a site in the list.
type siteItem struct {
	Name     string `json:"name"`
	Archived bool   `json:"archived"`
	State    State  `json:"state"`
	// Title and BaseURL are null until the site is loaded, but a site that is
	// asleep still has the title it had.
	Title   *string `json:"title"`
	BaseURL *string `json:"base_url"`
	// Posts and Pages are null too until then.
	Posts *int `json:"posts"`
	Pages *int `json:"pages"`
	// Problems is how many things about the site need a look.
	Problems  int            `json:"problems"`
	Thumbnail *thumbnailItem `json:"thumbnail,omitempty"`
}

// thumbnailItem says whether there is a picture of the home page.
type thumbnailItem struct {
	State thumbnail.State `json:"state"`
	// Version is null if there is no picture. It is also the picture's ETag.
	Version *string `json:"version"`
}

func newThumbnailItem(status thumbnail.Status) (item *thumbnailItem) {
	item = &thumbnailItem{State: status.State}
	if status.Version != "" {
		item.Version = &status.Version
	}
	return item
}

func (s *Service) getThumbnail(c *call) (result any, err error) {
	var site *openSite
	var picture []byte
	var version string

	// Looking at the picture does not open the site.
	s.syncSites()
	site, err = s.shelf.look(c.PathValue("site"))
	if err != nil {
		goto end
	}
	picture, version, err = site.thumbnail.Picture()
	if errors.Is(err, fs.ErrNotExist) {
		err = newProblem(CodeNotFound, "There is no picture of the home page.", nil)
	}
	if err != nil {
		goto end
	}
	c.reply.Header().Set(etagHeader, etagOf(version))
	result = file{contentType: pngType, data: picture}
end:
	return result, err
}

const pngType = "image/png"

func (s *Service) listSites(c *call) (result any, err error) {
	var pictures *bool

	p := parameters{query: c.URL.Query()}
	pictures = p.yesNo(paramThumbnails)
	if p.err != nil {
		return nil, p.err
	}

	list := itemList[siteItem]{Items: []siteItem{}}
	s.syncSites()
	for _, site := range s.shelf.sites() {
		var item siteItem
		item, err = summarize(c, site)
		if err != nil {
			goto end
		}
		switch {
		case pictures == nil || !*pictures:
		case item.Archived:
			item.Thumbnail = newThumbnailItem(site.thumbnail.Last())
		default:
			item.Thumbnail = newThumbnailItem(site.thumbnail.Want())
		}
		list.Items = append(list.Items, item)
	}
	result = list
end:
	return result, err
}

// summarize returns a site as the list has it, without a picture.
func summarize(c *call, site *openSite) (item siteItem, err error) {
	var detail siteReply

	entry := site.entry.Load()
	detail, err = describe(c, site)
	if err != nil {
		goto end
	}
	item = siteItem{Name: detail.Name, Archived: entry.Archived, State: detail.State}
	if entry.Title != "" {
		item.Title = &entry.Title
	}
	if detail.SiteDetail != nil {
		item.Title, item.BaseURL = &detail.Title, &detail.BaseURL
		item.Problems = len(detail.Warnings) + len(detail.Problems)
		err = item.count(c, site)
	}
	if detail.LoadError != "" {
		item.Problems++
	}
end:
	return item, err
}

// count counts the site's current posts and pages.
func (i *siteItem) count(c *call, site *openSite) (err error) {
	var count sitequery.PostCount

	err = site.read(c.Context(), func(q sitequery.Querier) (err error) {
		count, err = sitequery.Posts(c.Context(), q)
		return err
	})
	if err == nil {
		i.Posts, i.Pages = &count.Posts, &count.Pages
	}
	return err
}

// siteReply is all about a site. Without a database it has only the first few
// members.
type siteReply struct {
	Name  string `json:"name"`
	State State  `json:"state"`
	// LoadError is why the last load failed, or "". What was loaded before
	// it can still be used if the state is ready.
	LoadError string `json:"load_error"`
	// UnsavedEdits reports whether the last load was refused because the
	// database held edits that are not in the files yet.
	UnsavedEdits bool `json:"unsaved_edits"`
	*sitequery.SiteDetail
}

func (s *Service) showSite(c *call) (result any, err error) {
	var site *openSite

	site, err = s.site(c)
	if err == nil {
		result, err = describe(c, site)
	}
	return result, err
}

func describe(c *call, site *openSite) (reply siteReply, err error) {
	var detail sitequery.SiteDetail
	var notReady *Problem

	state, failure := site.status()
	reply = siteReply{Name: site.listed.Name, State: state, UnsavedEdits: errors.Is(failure, engine.ErrUnsavedEdits)}
	if failure != nil {
		reply.LoadError = site.scrub.clean(failure.Error())
	}
	err = site.read(c.Context(), func(q sitequery.Querier) (err error) {
		detail, err = sitequery.Site(c.Context(), q)
		return err
	})
	if errors.As(err, &notReady) {
		err = nil
		goto end
	}
	if err != nil {
		goto end
	}
	detail.URLsError = site.scrub.clean(detail.URLsError)
	for i := range detail.Warnings {
		detail.Warnings[i] = site.scrub.clean(detail.Warnings[i])
	}
	for i := range detail.Problems {
		detail.Problems[i].Message = site.scrub.clean(detail.Problems[i].Message)
	}
	reply.SiteDetail = &detail
end:
	return reply, err
}

// loadSite reads the site's files again.
func (s *Service) loadSite(c *call) (result any, err error) {
	var site *openSite
	var p *Problem

	site, err = s.site(c)
	if err != nil {
		goto end
	}
	err = site.asProblem(site.load())
	if err != nil && !errors.As(err, &p) {
		err = newProblem(CodeSiteUnreadable, site.scrub.clean(err.Error()), err)
	}
	if err != nil {
		goto end
	}
	result, err = describe(c, site)
end:
	return result, err
}

// ask answers a question about a site from its database.
func ask[T any](s *Service, c *call, question func(q sitequery.Querier) (T, error)) (answer T, err error) {
	var site *openSite

	site, err = s.site(c)
	if err != nil {
		goto end
	}
	err = site.read(c.Context(), func(q sitequery.Querier) (err error) {
		answer, err = question(q)
		return err
	})
	switch {
	case errors.Is(err, sitequery.ErrNotFound):
		err = newProblem(CodeNotFound, "The site has nothing with that id.", err)
	case errors.Is(err, sitequery.ErrInvalidSort):
		allowed, _ := sitequery.ErrValue[string](err, "allowed")
		err = badParameter(paramSort, "It must be one of the allowed names, with a dash in front for the reverse.").
			with("allowed", strings.Split(allowed, ", "))
	}
end:
	return answer, err
}

func (s *Service) listPages(c *call) (result any, err error) {
	var filter sitequery.PageFilter
	var window sitequery.Window

	p := parameters{query: c.URL.Query()}
	filter = sitequery.PageFilter{
		Type:     p.text(paramType),
		Section:  p.text(paramSection),
		Kind:     p.oneOf(paramKind, engine.KindHome, engine.KindSection, engine.KindTaxonomy, engine.KindTerm, engine.KindPage, engine.KindResource),
		Language: p.text(paramLanguage),
		Term:     p.id(paramTerm),
		Archived: p.yesNo(paramArchived),
		Draft:    p.yesNo(paramDraft),
		Post:     p.yesNo(paramIsPost),
		Path:     p.text(paramPath),
		Title:    p.text(paramWords),
	}
	window = p.window(defaultPageSort)
	if p.err != nil {
		err = p.err
		goto end
	}
	result, err = ask(s, c, func(q sitequery.Querier) (sitequery.PageList, error) {
		return sitequery.Pages(c.Context(), q, filter, window)
	})
end:
	return result, err
}

func (s *Service) listTerms(c *call) (result any, err error) {
	var filter sitequery.TermFilter
	var window sitequery.Window

	p := parameters{query: c.URL.Query()}
	filter = sitequery.TermFilter{Taxonomy: p.text(paramTaxonomy), Language: p.text(paramLanguage), Name: p.text(paramWords)}
	window = p.window(defaultTermSort)
	if p.err != nil {
		err = p.err
		goto end
	}
	result, err = ask(s, c, func(q sitequery.Querier) (sitequery.TermList, error) {
		return sitequery.Terms(c.Context(), q, filter, window)
	})
end:
	return result, err
}

func (s *Service) showTerm(c *call) (result any, err error) {
	var id int64

	id, err = pathID(c)
	if err != nil {
		goto end
	}
	result, err = ask(s, c, func(q sitequery.Querier) (sitequery.TermDetail, error) {
		return sitequery.TermByID(c.Context(), q, id)
	})
end:
	return result, err
}

func (s *Service) listTypes(c *call) (any, error) {
	return ask(s, c, func(q sitequery.Querier) (list itemList[sitequery.TypeCount], err error) {
		list.Items, err = sitequery.Types(c.Context(), q)
		return list, err
	})
}

func (s *Service) listSections(c *call) (any, error) {
	return ask(s, c, func(q sitequery.Querier) (list itemList[sitequery.SectionCount], err error) {
		list.Items, err = sitequery.Sections(c.Context(), q)
		return list, err
	})
}

func (s *Service) listTaxonomies(c *call) (any, error) {
	return ask(s, c, func(q sitequery.Querier) (list itemList[sitequery.Taxonomy], err error) {
		list.Items, err = sitequery.Taxonomies(c.Context(), q)
		return list, err
	})
}

func pathID(c *call) (id int64, err error) {
	id, err = strconv.ParseInt(c.PathValue("id"), 10, 64)
	if err != nil {
		err = newProblem(CodeNotFound, "An id is a whole number.", err)
	}
	return id, err
}

// parameters reads the query, and remembers the first thing that is wrong
// with it.
type parameters struct {
	query url.Values
	err   error
}

func parseQuery(r *http.Request) (query url.Values, err error) {
	query, err = url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		// The cause could quote a secret, so it is not even logged.
		err = newProblem(CodeBadRequest, "The query cannot be read.", nil)
	}
	return query, err
}

func (p *parameters) wrong(name, detail string) {
	if p.err == nil {
		p.err = badParameter(name, detail)
	}
}

// text returns a parameter, or "" if it is not there. An empty one is most
// likely a mistake, and is refused.
func (p *parameters) text(name string) (value string) {
	value = p.query.Get(name)
	if p.query.Has(name) && strings.TrimSpace(value) == "" {
		p.wrong(name, "It is empty.")
	}
	return value
}

func (p *parameters) oneOf(name string, allowed ...string) (value string) {
	value = p.text(name)
	if value != "" && !slices.Contains(allowed, value) {
		p.wrong(name, "It must be one of: "+strings.Join(allowed, ", ")+".")
	}
	return value
}

func (p *parameters) yesNo(name string) (value *bool) {
	switch p.oneOf(name, "true", "false") {
	case "true":
		value = new(true)
	case "false":
		value = new(false)
	}
	return value
}

func (p *parameters) id(name string) (value *int64) {
	var id int64
	var err error

	text := p.text(name)
	if text == "" {
		goto end
	}
	id, err = strconv.ParseInt(text, 10, 64)
	if err != nil {
		p.wrong(name, "It must be the id of a term.")
		goto end
	}
	value = &id
end:
	return value
}

func (p *parameters) number(name string, usual, least, most int) (value int) {
	var err error

	value = usual
	text := p.text(name)
	if text == "" {
		goto end
	}
	value, err = strconv.Atoi(text)
	if err != nil || value < least || value > most {
		p.wrong(name, "It must be a whole number from "+strconv.Itoa(least)+" to "+strconv.Itoa(most)+".")
	}
end:
	return value
}

func (p *parameters) window(usualSort string) (w sitequery.Window) {
	w = sitequery.Window{
		Sort:   p.text(paramSort),
		Limit:  p.number(paramLimit, defaultLimit, 1, maxLimit),
		Offset: p.number(paramOffset, 0, 0, 1<<31-1),
	}
	if w.Sort == "" {
		w.Sort = usualSort
	}
	return w
}
