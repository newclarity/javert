package localapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitequery"
)

// maxPlanBody leaves room for a plan that lists hundreds of pages.
const maxPlanBody = 1 << 20

// planRequest is a request for a plan. Each kind has one.
type planRequest interface {
	// edit returns what to plan. It can look things up in the site.
	edit(ctx context.Context, site *engine.Site) (engine.Edit, error)
}

// planCommon holds the members that every kind has.
type planCommon struct {
	Kind string `json:"kind"`
}

// redirecting holds the member of those kinds that move addresses.
type redirecting struct {
	planCommon
	Redirects *bool `json:"redirects"`
}

type renameTerm struct {
	redirecting
	Term int64  `json:"term"`
	Name string `json:"name"`
}

type mergeTerms struct {
	redirecting
	Terms []int64 `json:"terms"`
	Into  int64   `json:"into"`
}

type splitTerm struct {
	redirecting
	Term  int64    `json:"term"`
	Into  []string `json:"into"`
	Pages []struct {
		Page int64    `json:"page"`
		Into []string `json:"into"`
	} `json:"pages"`
	RedirectTo string `json:"redirect_to"`
}

type removeTerm struct {
	redirecting
	Term       int64  `json:"term"`
	RedirectTo *int64 `json:"redirect_to"`
}

type moveTerms struct {
	redirecting
	Language string  `json:"language"`
	From     string  `json:"from"`
	To       string  `json:"to"`
	Terms    []int64 `json:"terms"`
}

type editPages struct {
	redirecting
	Pages       pageChoice                 `json:"pages"`
	Set         map[string]json.RawMessage `json:"set"`
	Unset       []string                   `json:"unset"`
	Archived    *bool                      `json:"archived"`
	AddTerms    map[string][]string        `json:"add_terms"`
	RemoveTerms []int64                    `json:"remove_terms"`
}

// pageChoice says which pages: some by id, or all that a filter lets through.
type pageChoice struct {
	IDs    []int64     `json:"ids"`
	Filter *pageFilter `json:"filter"`
}

// pageFilter is the filter of the list of pages.
type pageFilter struct {
	Type     string `json:"type"`
	Section  string `json:"section"`
	Kind     string `json:"kind"`
	Language string `json:"language"`
	Term     *int64 `json:"term"`
	Archived *bool  `json:"archived"`
	Draft    *bool  `json:"draft"`
	Post     *bool  `json:"is_post"`
	Words    string `json:"q"`
}

type databaseEdits struct {
	redirecting
}

type undoChange struct {
	planCommon
	Change   int64 `json:"change"`
	Redirect bool  `json:"redirect"`
}

// planKinds makes an empty request of each kind.
var planKinds = map[string]func() planRequest{
	engine.RenameTerm{}.Kind():    func() planRequest { return &renameTerm{} },
	engine.MergeTerms{}.Kind():    func() planRequest { return &mergeTerms{} },
	engine.SplitTerm{}.Kind():     func() planRequest { return &splitTerm{} },
	engine.RemoveTerm{}.Kind():    func() planRequest { return &removeTerm{} },
	engine.MoveTerms{}.Kind():     func() planRequest { return &moveTerms{} },
	engine.EditPages{}.Kind():     func() planRequest { return &editPages{} },
	engine.DatabaseEdits{}.Kind(): func() planRequest { return &databaseEdits{} },
	engine.UndoChange{}.Kind():    func() planRequest { return &undoChange{} },
}

func (r *redirecting) noRedirects() bool {
	return r.Redirects != nil && !*r.Redirects
}

func (r *renameTerm) edit(context.Context, *engine.Site) (engine.Edit, error) {
	return engine.RenameTerm{Term: r.Term, Name: r.Name}, nil
}

func (r *mergeTerms) edit(context.Context, *engine.Site) (engine.Edit, error) {
	return engine.MergeTerms{Terms: r.Terms, Into: r.Into}, nil
}

func (r *splitTerm) edit(context.Context, *engine.Site) (e engine.Edit, err error) {
	pages := map[int64][]string{}
	for _, p := range r.Pages {
		_, twice := pages[p.Page]
		if twice {
			err = newProblem(CodeBadRequest, "A page is listed twice.", nil).with("page", p.Page)
			goto end
		}
		pages[p.Page] = p.Into
	}
	e = engine.SplitTerm{Term: r.Term, Into: r.Into, Pages: pages, RedirectTo: r.RedirectTo}
end:
	return e, err
}

func (r *removeTerm) edit(context.Context, *engine.Site) (engine.Edit, error) {
	e := engine.RemoveTerm{Term: r.Term}
	if r.RedirectTo != nil {
		e.RedirectTo = *r.RedirectTo
	}
	return e, nil
}

func (r *moveTerms) edit(context.Context, *engine.Site) (engine.Edit, error) {
	return engine.MoveTerms{Language: r.Language, From: r.From, To: r.To, Terms: r.Terms}, nil
}

func (r *editPages) edit(ctx context.Context, site *engine.Site) (e engine.Edit, err error) {
	var ids []int64
	var set = map[string]frontmatter.Value{}

	if (r.Pages.Filter == nil) == (len(r.Pages.IDs) == 0) {
		err = newProblem(CodeBadRequest, "Pages must have either ids or a filter.", nil).with("member", "pages.ids")
		goto end
	}
	ids = r.Pages.IDs
	if r.Pages.Filter != nil {
		ids, err = r.Pages.Filter.pages(ctx, site)
	}
	if err != nil {
		goto end
	}
	for key, value := range r.Set {
		set[key] = frontmatter.Value(value)
	}
	e = engine.EditPages{Pages: ids, Set: set, Unset: r.Unset, Archived: r.Archived, AddTerms: r.AddTerms, RemoveTerms: r.RemoveTerms}
end:
	return e, err
}

// pages returns the ids of the pages that the filter lets through.
func (f *pageFilter) pages(ctx context.Context, site *engine.Site) (ids []int64, err error) {
	filter := sitequery.PageFilter{Type: f.Type, Section: f.Section, Kind: f.Kind, Language: f.Language, Term: f.Term,
		Archived: f.Archived, Draft: f.Draft, Post: f.Post, Title: f.Words}
	err = sitequery.Snapshot(ctx, site.DB(), func(q sitequery.Querier) error {
		list, err := sitequery.Pages(ctx, q, filter, sitequery.Window{Sort: "path", Limit: math.MaxInt32})
		for _, page := range list.Items {
			ids = append(ids, page.ID)
		}
		return err
	})
	return ids, err
}

func (r *databaseEdits) edit(context.Context, *engine.Site) (engine.Edit, error) {
	return engine.DatabaseEdits{}, nil
}

func (r *undoChange) edit(context.Context, *engine.Site) (engine.Edit, error) {
	return engine.UndoChange{Change: r.Change, KeepURLs: r.Redirect}, nil
}

// decodePlan reads a request for a plan. Its kind says which members it can
// have.
func (c *call) decodePlan() (in planRequest, err error) {
	var raw json.RawMessage
	var common planCommon
	var known bool
	var newRequest func() planRequest
	var decoder *json.Decoder

	err = c.decode(&raw)
	if err != nil {
		goto end
	}
	err = json.Unmarshal(raw, &common)
	newRequest, known = planKinds[common.Kind]
	if err != nil || !known {
		kinds := []string{}
		for kind := range planKinds {
			kinds = append(kinds, kind)
		}
		slices.Sort(kinds)
		err = newProblem(CodeBadRequest, "It must be one of: "+strings.Join(kinds, ", ")+".", nil).with("member", "kind")
		goto end
	}
	in = newRequest()
	decoder = json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	err = decoder.Decode(in)
	if err != nil {
		err = newProblem(CodeBadRequest, "The body must have only the members that are described for this kind.", nil)
	}
end:
	return in, err
}

// planReply is a plan, with part of the files it changes.
type planReply struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	Summary string    `json:"summary"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	// Change is null until the plan is carried out.
	Change    *int64         `json:"change"`
	Files     planFiles      `json:"files"`
	Redirects []planRedirect `json:"redirects"`
	Warnings  []planWarning  `json:"warnings"`
}

type planFiles struct {
	Total int        `json:"total"`
	Items []planFile `json:"items"`
}

type planFile struct {
	Path   string `json:"path"`
	Action string `json:"action"`
	// Page and Term are left out if the file does not belong to one that
	// exists.
	Page        int64     `json:"page,omitempty"`
	Term        int64     `json:"term,omitempty"`
	Keys        []planKey `json:"keys"`
	TextChanged bool      `json:"text_changed"`
}

// planKey is a front matter key. A side where the key is not there is left
// out, since null is a value too.
type planKey struct {
	Key    string          `json:"key"`
	Before json.RawMessage `json:"before,omitempty"`
	After  json.RawMessage `json:"after,omitempty"`
}

type planRedirect struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type planWarning struct {
	Code    string  `json:"code"`
	Message string  `json:"message"`
	Path    *string `json:"path"`
}

func newRedirects(from []engine.Redirect) (list []planRedirect) {
	list = []planRedirect{}
	for _, r := range from {
		list = append(list, planRedirect(r))
	}
	return list
}

func newPlanReply(plan engine.StoredPlan, limit, offset int) (r planReply) {
	r = planReply{ID: plan.ID, Kind: plan.Kind, Summary: plan.Summary, Created: plan.Created, Expires: plan.Expires,
		Change: newChange(plan.Change).Change, Files: planFiles{Total: len(plan.Files), Items: []planFile{}},
		Warnings: []planWarning{}}
	for _, f := range plan.Files[min(offset, len(plan.Files)):min(offset+limit, len(plan.Files))] {
		item := planFile{Path: string(f.Path), Action: f.Action, Page: f.Page, Term: f.Term,
			Keys: []planKey{}, TextChanged: f.TextChanged}
		for _, k := range f.Keys {
			item.Keys = append(item.Keys, planKey{Key: k.Key, Before: json.RawMessage(k.Before), After: json.RawMessage(k.After)})
		}
		r.Files.Items = append(r.Files.Items, item)
	}
	r.Redirects = newRedirects(plan.Redirects)
	for _, w := range plan.Warnings {
		item := planWarning{Code: w.Code, Message: w.Message}
		if w.Path != "" {
			item.Path = new(string(w.Path))
		}
		r.Warnings = append(r.Warnings, item)
	}
	return r
}

func (s *Service) makePlan(c *call) (result any, err error) {
	var in planRequest
	var site *openSite
	var plan engine.StoredPlan

	site, err = s.site(c)
	if err != nil {
		goto end
	}
	in, err = c.decodePlan()
	if err != nil {
		goto end
	}
	err = site.write(c.Context(), func(ctx context.Context, from *engine.Site) (reloaded bool, err error) {
		plan, reloaded, err = site.plan(ctx, c, from, in)
		return reloaded, planProblem(err)
	})
	if err != nil {
		goto end
	}
	c.code = http.StatusCreated
	c.reply.Header().Set("Location", fmt.Sprintf("%s/sites/%s/plans/%s", basePath, site.listed.Name, plan.ID))
	result = newPlanReply(plan, defaultLimit, 0)
end:
	return result, err
}

// planTries is how often a plan is worked out again because the site changed
// meanwhile.
const planTries = 3

// plan works out a plan. reloaded reports whether the engine had to load the
// site again first.
func (s *openSite) plan(ctx context.Context, c *call, from *engine.Site, in planRequest) (plan engine.StoredPlan, reloaded bool, err error) {
	var before, after engine.Revision
	var opts engine.ProposeOptions
	var edit engine.Edit

	opts.By, err = author(ctx, c, s)
	if err != nil {
		goto end
	}
	if r, ok := in.(interface{ noRedirects() bool }); ok {
		opts.NoRedirects = r.noRedirects()
	}
	select {
	case s.hugo <- struct{}{}:
		defer func() { <-s.hugo }()
	case <-ctx.Done():
		err = ctx.Err()
		goto end
	}
	for range planTries {
		before, err = from.Revision(ctx)
		if err != nil {
			goto end
		}
		edit, err = in.edit(ctx, from)
		if err != nil {
			goto end
		}
		plan, err = from.MakePlan(ctx, edit, opts)
		if err != nil && !errors.Is(err, engine.ErrStale) {
			goto end
		}
		after, _ = from.Revision(ctx)
		reloaded = reloaded || before != after
		if err == nil && before == after {
			break
		}
		// The files were not what the database had, so a filter may let other
		// pages through now.
	}
end:
	return plan, reloaded, err
}

func (s *Service) showPlan(c *call) (result any, err error) {
	var site *openSite
	var plan engine.StoredPlan

	limit, offset, err := c.window()
	if err != nil {
		goto end
	}
	site, err = s.site(c)
	if err != nil {
		goto end
	}
	err = site.use(func(from *engine.Site) (err error) {
		plan, err = from.PlanByID(c.Context(), c.PathValue("id"))
		return err
	})
	if err != nil {
		err = site.asProblem(planProblem(err))
		goto end
	}
	result = newPlanReply(plan, limit, offset)
end:
	return result, err
}

// window reads the parameters of a list that cannot be sorted.
func (c *call) window() (limit, offset int, err error) {
	p := parameters{query: c.URL.Query()}
	limit, offset = p.number(paramLimit, defaultLimit, 1, maxLimit), p.number(paramOffset, 0, 0, 1<<31-1)
	return limit, offset, p.err
}

// changeItem is a change in the history.
type changeItem struct {
	ID     int64  `json:"id"`
	Author string `json:"author"`
	// Source is null for changes from before it was recorded.
	Source  *changeSource `json:"source"`
	Message string        `json:"message"`
	Reason  string        `json:"reason"`
	Time    time.Time     `json:"time"`
	Files   []string      `json:"files"`
	Undoes  *int64        `json:"undoes"`
	Undone  bool          `json:"undone"`
	Erased  bool          `json:"erased"`
}

type changeSource struct {
	Kind string `json:"kind"`
	// Name is that of the browser's pairing, or "".
	Name string `json:"name"`
}

func newChangeItem(from engine.Change) (item changeItem) {
	item = changeItem{ID: from.ID, Author: from.By.Author, Message: from.Message, Reason: from.Reason, Time: from.Time.UTC(),
		Files: []string{}, Undoes: newChange(from.Undoes).Change, Undone: from.Undone, Erased: from.Erased}
	if from.By.Source.Kind != engine.SourceUnknown {
		item.Source = &changeSource{Kind: string(from.By.Source.Kind), Name: from.By.Source.Name}
	}
	for _, file := range from.Files {
		item.Files = append(item.Files, string(file))
	}
	return item
}

type changeList struct {
	Total int          `json:"total"`
	Items []changeItem `json:"items"`
}

func (s *Service) listChanges(c *call) (result any, err error) {
	var site *openSite
	var changes []engine.Change
	var list = changeList{Items: []changeItem{}}

	limit, offset, err := c.window()
	if err != nil {
		goto end
	}
	site, err = s.site(c)
	if err != nil {
		goto end
	}
	err = site.use(func(from *engine.Site) (err error) {
		changes, list.Total, err = from.HistoryPart(c.Context(), limit, offset)
		return err
	})
	if err != nil {
		goto end
	}
	for _, change := range changes {
		list.Items = append(list.Items, newChangeItem(change))
	}
	result = list
end:
	return result, err
}

// madeChange asks for a change: to carry out a plan, or to undo an earlier
// change.
type madeChange struct {
	Plan   *string `json:"plan"`
	Undo   *int64  `json:"undo"`
	Reason string  `json:"reason"`
	// Redirect goes with an undo only.
	Redirect *bool `json:"redirect"`
}

func (s *Service) makeChange(c *call) (result any, err error) {
	var in madeChange
	var site *openSite
	var change engine.Change
	var again bool

	site, err = s.site(c)
	if err != nil {
		goto end
	}
	err = c.decode(&in)
	if err != nil {
		goto end
	}
	if (in.Plan == nil) == (in.Undo == nil) {
		err = newProblem(CodeBadRequest, "There must be either a plan or an undo.", nil)
		goto end
	}
	if in.Plan != nil && in.Redirect != nil {
		err = newProblem(CodeBadRequest, "Whether there are redirects was settled when the plan was made.", nil).with("member", "redirect")
		goto end
	}
	err = site.write(c.Context(), func(ctx context.Context, from *engine.Site) (reloaded bool, err error) {
		change, again, err = in.do(ctx, c, site, from)
		return err == nil && !again, planProblem(err)
	})
	if err != nil {
		goto end
	}
	if !again {
		c.code = http.StatusCreated
	}
	result = newChangeItem(change)
end:
	return result, err
}

// do makes the change. again is true if the plan had been carried out already.
func (in madeChange) do(ctx context.Context, c *call, site *openSite, from *engine.Site) (change engine.Change, again bool, err error) {
	var by engine.By
	var saved engine.Saved

	by, err = author(ctx, c, site)
	if err != nil {
		goto end
	}
	if in.Plan != nil {
		saved, err = from.CarryOut(ctx, *in.Plan, engine.CarryOutRequest{By: by, Reason: in.Reason})
		// What was done is only known when it is done now.
		again = err == nil && saved.Plan == nil
	} else {
		saved, err = from.Undo(ctx, *in.Undo, engine.UndoRequest{By: by, Reason: in.Reason, KeepURLs: in.Redirect != nil && *in.Redirect})
	}
	if err != nil {
		goto end
	}
	change, err = from.ChangeByID(context.WithoutCancel(ctx), saved.ID)
end:
	return change, again, err
}

// conflicting is something that changed in two places.
type conflicting struct {
	Path string `json:"path"`
	// Key is a front matter key, or `(body)` or `(file)`.
	Key string `json:"key"`
}

// badPlans are the errors that are about what was asked for.
var badPlans = []error{engine.ErrInvalidEdit, engine.ErrInvalidName, engine.ErrNoTerm, engine.ErrNoPage, engine.ErrMixedTerms,
	frontmatter.ErrInvalidKey, frontmatter.ErrInvalidValue, frontmatter.ErrNullUnwritten, frontmatter.ErrRendering}

// planProblem turns the errors of plans and changes into problems, and leaves
// others as they are.
func planProblem(err error) error {
	var conflict *engine.ConflictError

	switch {
	case err == nil:
	case errors.Is(err, engine.ErrNoPlan):
		err = newProblem(CodeNotFound, "There is no such plan, or it is too old. Make it again.", err)
	case errors.Is(err, engine.ErrNoChange):
		err = newProblem(CodeNotFound, "The history has no such change.", err)
	case errors.Is(err, engine.ErrStale):
		err = newProblem(CodePlanStale, "Nothing was changed. Make the plan again.", err)
	case errors.Is(err, engine.ErrAlreadyUndone):
		err = newProblem(CodeAlreadyUndone, "", err)
	case errors.Is(err, engine.ErrErased):
		err = newProblem(CodeErased, "", err)
	case errors.Is(err, engine.ErrNothingToChange), errors.Is(err, engine.ErrNothingToUndo):
		err = newProblem(CodeNothingToChange, "", err)
	case errors.Is(err, engine.ErrURLTaken):
		err = takenProblem(err)
	case errors.Is(err, engine.ErrURLsUnknown):
		err = newProblem(CodeURLsUnknown, "Without redirects, the plan can be made all the same.", err)
	case errors.Is(err, engine.ErrNoRedirect):
		p := newProblem(CodeNoRedirect, "Hugo reads no page for the term that takes over, so nothing can lead there.", err)
		if address, ok := engine.ErrValue[string](err, "address"); ok {
			p.with("url", address)
		}
		err = p
	case errors.Is(err, engine.ErrNoTaxonomy):
		p := newProblem(CodeNoTaxonomy, "It has to be added there first.", err)
		if name, ok := engine.ErrValue[string](err, "taxonomy"); ok {
			p.with("taxonomy", name)
		}
		err = p
	case errors.Is(err, engine.ErrFileInTheWay):
		p := newProblem(CodeAlreadyExists, "The file was not loaded, so it is left alone.", err)
		if name, ok := engine.ErrValue[sitefiles.Path](err, "path"); ok {
			p.with("path", name)
		}
		err = p
	case errors.As(err, &conflict):
		list := []conflicting{}
		for _, c := range conflict.Conflicts {
			list = append(list, conflicting{Path: string(c.Path), Key: c.Key})
		}
		err = newProblem(CodeConflict, "Nothing was saved.", err).with("conflicting", list)
	case errors.Is(err, frontmatter.ErrUnsafeEdit), errors.Is(err, frontmatter.ErrTooComplex):
		err = newProblem(CodeConflict, "Nothing was saved.", err)
	default:
		for _, bad := range badPlans {
			if errors.Is(err, bad) {
				err = badPlan(bad, err)
				break
			}
		}
	}
	return err
}

// badPlan says what is wrong with a request, and with which part of it.
func badPlan(bad, err error) error {
	detail := sentence(bad.Error())
	reason, ok := engine.ErrValue[string](err, "reason")
	if ok {
		detail += " " + sentence(reason)
	}
	p := newProblem(CodeBadRequest, detail, err)
	key, ok := engine.ErrValue[string](err, "key")
	if ok {
		p.with("key", key)
	}
	for _, name := range []string{"term", "page"} {
		id, ok := engine.ErrValue[int64](err, name)
		if ok {
			p.with(name, id)
		}
	}
	return p
}
