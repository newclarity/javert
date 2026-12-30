package sitequery

import (
	"context"
)

const termColumns = `t.id, t.language, t.taxonomy, t.slug, t.name, t.url, t.same_url, t.pages - t.archived_pages, t.archived_pages`

var termSorts = sorts{
	"name":           "t.name COLLATE NOCASE",
	"slug":           "t.slug",
	"current_pages":  "t.pages - t.archived_pages",
	"archived_pages": "t.archived_pages",
}

// Term is an entry of a taxonomy.
type Term struct {
	ID       int64  `json:"id"`
	Language string `json:"language"`
	Taxonomy string `json:"taxonomy"`
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	// URL is a path, or null if it is unknown or there is no page.
	URL *string `json:"url"`
	// SameURL is how many other terms have the same URL.
	SameURL       int `json:"same_url"`
	CurrentPages  int `json:"current_pages"`
	ArchivedPages int `json:"archived_pages"`
}

func (t *Term) dest() []any {
	return []any{&t.ID, &t.Language, &t.Taxonomy, &t.Slug, &t.Name, &t.URL, &t.SameURL, &t.CurrentPages, &t.ArchivedPages}
}

func scanTerm(scan scanFunc) (t Term, err error) {
	err = scan(t.dest()...)
	return t, err
}

// TermList is part of a list of terms.
type TermList = listed[Term]

// TermFilter says which terms are wanted. What is empty does not matter.
type TermFilter struct {
	Taxonomy, Language string
	// Name holds words that are all in the name.
	Name string
}

func (f TermFilter) conditions() (c conditions) {
	c.addText("t.taxonomy = ? COLLATE NOCASE", f.Taxonomy)
	c.addText("t.language = ?", f.Language)
	c.addWords("t.name", f.Name)
	return c
}

// Terms lists terms.
func Terms(ctx context.Context, q Querier, f TermFilter, w Window) (list TermList, err error) {
	var order string

	order, err = termSorts.orderBy(w.Sort, "t.taxonomy, t.slug, t.language")
	if err != nil {
		goto end
	}
	list, err = window(ctx, q, scanTerm, termColumns, "FROM v_terms t", f.conditions(), order, w)
end:
	return list, err
}

// TermDetail is all there is to know about a term.
type TermDetail struct {
	Term
	// PageID is the term's own content file, or null if it has none.
	PageID *int64 `json:"page_id"`
}

// TermByID returns one term, or ErrNotFound.
func TermByID(ctx context.Context, q Querier, id int64) (TermDetail, error) {
	return one(ctx, q, func(scan scanFunc) (d TermDetail, err error) {
		err = scan(append(d.dest(), &d.PageID)...)
		return d, err
	}, `SELECT `+termColumns+`, o.page_id FROM v_terms t JOIN terms o ON o.id = t.id WHERE t.id = ?`, id)
}

// Taxonomy is a way the site groups its pages, in one language.
type Taxonomy struct {
	Language string `json:"language"`
	Name     string `json:"name"`
	Singular string `json:"singular"`
	Terms    int    `json:"terms"`
}

// Taxonomies lists the site's taxonomies.
func Taxonomies(ctx context.Context, q Querier) ([]Taxonomy, error) {
	return all(ctx, q, func(scan scanFunc) (t Taxonomy, err error) {
		err = scan(&t.Language, &t.Name, &t.Singular, &t.Terms)
		return t, err
	}, `SELECT x.language, x.name, x.singular,
			(SELECT count(*) FROM terms t WHERE t.language = x.language AND t.taxonomy = x.name COLLATE NOCASE)
		FROM taxonomies x ORDER BY x.language, x.name`)
}
