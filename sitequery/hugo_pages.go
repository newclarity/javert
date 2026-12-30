package sitequery

import (
	"context"

	"github.com/newclarity/javert/siteurls"
)

// HugoPage is a page that Hugo has, with or without a content file.
type HugoPage struct {
	Language string `json:"language"`
	// Kind is home, section, taxonomy, term or page.
	Kind string `json:"kind"`
	// URL is a path, or null if the page has none.
	URL      *string           `json:"url"`
	MadeFrom siteurls.MadeFrom `json:"made_from"`
	// File is the content file, from the site's root, or null if there is
	// none or it is outside the site's folder.
	File *string `json:"file"`
	// Unbuilt is why Hugo leaves the page out of the site, or "".
	Unbuilt siteurls.Unbuilt `json:"unbuilt"`
	// PageID is the page of the content file, for PageByID, or null.
	PageID *int64 `json:"page_id"`
	// TermID is set for the page of a term, for TermByID.
	TermID *int64 `json:"term_id"`
}

func scanHugoPage(scan scanFunc) (p HugoPage, err error) {
	err = scan(&p.Language, &p.Kind, &p.URL, &p.MadeFrom, &p.File, &p.Unbuilt, &p.PageID, &p.TermID)
	return p, err
}

// HugoPagesAt returns the pages at a URL, given as Hugo writes it: a path that
// starts at the host, escaped as in a link. None means that Hugo has no page
// there. There can be several: terms that are spelled alike, or languages that
// each have a host. If the URLs are unknown, the error is ErrURLsUnknown.
func HugoPagesAt(ctx context.Context, q Querier, url string) ([]HugoPage, error) {
	return hugoPages(ctx, q, "url = ?", url)
}

// HugoPagesOf returns what Hugo makes of a content file, given its id: a page
// for each language that has the file, mostly one. None means that the file
// is not a page to Hugo, as with a resource. If that is unknown, the error is
// ErrURLsUnknown.
func HugoPagesOf(ctx context.Context, q Querier, pageID int64) ([]HugoPage, error) {
	return hugoPages(ctx, q, "page_id = ?", pageID)
}

func hugoPages(ctx context.Context, q Querier, condition string, arg any) (pages []HugoPage, err error) {
	var reason string

	reason, err = one(ctx, q, scanText, `SELECT urls_error FROM site`)
	if err != nil {
		goto end
	}
	if reason != "" {
		err = NewErr(ErrURLsUnknown, "reason", reason)
		goto end
	}
	pages, err = all(ctx, q, scanHugoPage, `SELECT language, kind, url, made_from, file, unbuilt, page_id, term_id
		FROM hugo_pages WHERE `+condition+` ORDER BY url, language, kind, file, term_id`, arg)
end:
	return pages, err
}
