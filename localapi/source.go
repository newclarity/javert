package localapi

import (
	"context"
	"errors"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/sitequery"
	"github.com/newclarity/javert/siteurls"
	"github.com/newclarity/javert/webaddress"
)

const paramURL = "url"

// sourceKind says what is known about the page at an address.
type sourceKind string

const (
	// sourcePage means that it has a content file that can be edited.
	sourcePage sourceKind = "page"
	// sourceList means that Hugo makes it by itself, as a list of others.
	sourceList sourceKind = "list"
	// sourceGenerated means that a content adapter makes it.
	sourceGenerated sourceKind = "generated"
	// sourceElsewhere means that its content file is not one that Javert has,
	// such as one that comes from a theme.
	sourceElsewhere sourceKind = "elsewhere"
	// sourceFile means that nothing is known there, and that its name is not
	// that of a page.
	sourceFile sourceKind = "file"
	// sourceUnknown means that Hugo has no page there.
	sourceUnknown sourceKind = "unknown"
	// sourceOtherSite means that the address is not on this site.
	sourceOtherSite sourceKind = "other_site"
)

type sourceReply struct {
	Source sourceKind `json:"source"`
	// Pages are those at the address that Source is about. Mostly there is one.
	Pages []sitequery.HugoPage `json:"pages"`
}

// source tells which page is at the address that a browser shows.
func (s *Service) source(c *call) (result any, err error) {
	var site *openSite

	p := parameters{query: c.URL.Query()}
	address := p.text(paramURL)
	if address == "" {
		p.wrong(paramURL, "It must be the address of a page.")
	}
	if p.err != nil {
		err = p.err
		goto end
	}
	site, err = s.site(c)
	if err != nil {
		goto end
	}
	err = site.use(func(e *engine.Site) (err error) {
		var known webaddress.Site

		known, err = e.Address(c.Context())
		if err != nil {
			return newProblem(CodeSiteUnreadable, site.scrub.clean(err.Error()), err)
		}
		return sitequery.Snapshot(c.Context(), e.DB(), func(q sitequery.Querier) (err error) {
			result, err = findSource(c.Context(), q, known, address)
			return err
		})
	})
	if errors.Is(err, sitequery.ErrURLsUnknown) {
		err = newProblem(CodeURLsUnknown, "The site's `urls_error` says why.", err)
		err = site.asProblem(err)
	}
end:
	return result, err
}

func findSource(ctx context.Context, q sitequery.Querier, known webaddress.Site, address string) (reply sourceReply, err error) {
	var found []sitequery.HugoPage

	reply = sourceReply{Source: sourceOtherSite, Pages: []sitequery.HugoPage{}}
	place, ok := known.Find(address)
	if !ok {
		goto end
	}
	found, err = firstPages(ctx, q, place.Paths)
	if err == nil && len(found) == 0 {
		found, err = firstPages(ctx, q, place.ListPaths)
	}
	if err != nil {
		goto end
	}
	reply = judge(found)
	if reply.Source == sourceUnknown && place.IsFile {
		reply.Source = sourceFile
	}
end:
	return reply, err
}

// firstPages returns the pages at the first of the paths that has any.
func firstPages(ctx context.Context, q sitequery.Querier, paths []string) (pages []sitequery.HugoPage, err error) {
	for _, path := range paths {
		pages, err = sitequery.HugoPagesAt(ctx, q, path)
		if err != nil || len(pages) > 0 {
			break
		}
	}
	return pages, err
}

// judge says what can be done about pages that share an address. Those that
// can be edited come before all others.
func judge(found []sitequery.HugoPage) (reply sourceReply) {
	kinds := map[sourceKind][]sitequery.HugoPage{}
	for _, page := range found {
		kind := kindOf(page)
		kinds[kind] = append(kinds[kind], page)
	}
	reply = sourceReply{Source: sourceUnknown, Pages: []sitequery.HugoPage{}}
	for _, kind := range []sourceKind{sourcePage, sourceGenerated, sourceList, sourceElsewhere} {
		if len(kinds[kind]) > 0 {
			reply = sourceReply{Source: kind, Pages: kinds[kind]}
			break
		}
	}
	return reply
}

func kindOf(page sitequery.HugoPage) (kind sourceKind) {
	switch {
	case page.PageID != nil:
		kind = sourcePage
	case page.MadeFrom == siteurls.Generated:
		kind = sourceGenerated
	case page.MadeFrom == siteurls.Automatic:
		kind = sourceList
	default:
		kind = sourceElsewhere
	}
	return kind
}
