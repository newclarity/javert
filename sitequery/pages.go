package sitequery

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/newclarity/javert/engine"
)

// typeColumn is a page's type as Hugo has it: what the front matter says, or
// else the section, or else "page".
const typeColumn = `coalesce(
	(SELECT nullif(value ->> '$', '') FROM fields WHERE page_id = p.id AND key = 'type'), nullif(p.section, ''), 'page')`

// isPost tells posts from pages, going by the type alone. So files at the top and
// in a folder named pages are pages, unless their front matter has another type.
const isPost = typeColumn + ` NOT IN ('page', 'pages')`

const pageColumns = `p.id, p.path, p.language, p.kind, p.section, ` + typeColumn + `, p.slug,
	p.title, p.date, p.lastmod, p.description, p.draft, p.archived`

// Dates are compared as moments, since each can have its own time zone.
var pageSorts = sorts{
	"title":   "p.title COLLATE NOCASE",
	"date":    "julianday(p.date)",
	"lastmod": "julianday(p.lastmod)",
	"path":    "p.path",
}

// Page is a content file, without its text.
type Page struct {
	ID       int64  `json:"id"`
	Path     string `json:"path"`
	Language string `json:"language"`
	Kind     string `json:"kind"`
	Section  string `json:"section"`
	Type     string `json:"type"`
	Slug     string `json:"slug"`
	// Title, and the others that can be null, are as the front matter has
	// them.
	Title       *string `json:"title"`
	Date        *string `json:"date"`
	Lastmod     *string `json:"lastmod"`
	Description *string `json:"description"`
	Draft       bool    `json:"draft"`
	Archived    bool    `json:"archived"`
}

func (p *Page) dest() []any {
	return []any{&p.ID, &p.Path, &p.Language, &p.Kind, &p.Section, &p.Type, &p.Slug,
		&p.Title, &p.Date, &p.Lastmod, &p.Description, &p.Draft, &p.Archived}
}

func scanPage(scan scanFunc) (p Page, err error) {
	err = scan(p.dest()...)
	return p, err
}

// PageList is part of a list of pages.
type PageList = listed[Page]

// PageFilter says which pages are wanted. What is empty or nil does not
// matter.
type PageFilter struct {
	Type, Section, Kind, Language string
	// Path is the whole path of the page's file.
	Path string
	// Term is the id of a term that the page has.
	Term            *int64
	Archived, Draft *bool
	// Post asks for posts only, or if it is false for pages only.
	Post *bool
	// Title holds words that are all in the title.
	Title string
}

func (f PageFilter) conditions() (c conditions) {
	c.addText(typeColumn+" = ?", f.Type)
	c.addText("p.section = ?", f.Section)
	c.addText("p.kind = ?", f.Kind)
	c.addText("p.language = ?", f.Language)
	c.addText("p.path = ?", f.Path)
	if f.Term != nil {
		c.add("EXISTS (SELECT 1 FROM page_terms WHERE page_id = p.id AND term_id = ?)", *f.Term)
	}
	if f.Archived != nil {
		c.add("p.archived = ?", *f.Archived)
	}
	if f.Draft != nil {
		c.add("p.draft = ?", *f.Draft)
	}
	if f.Post != nil {
		c.add("("+isPost+") = ?", *f.Post)
	}
	c.addWords("p.title", f.Title)
	return c
}

// Pages lists pages.
func Pages(ctx context.Context, q Querier, f PageFilter, w Window) (list PageList, err error) {
	var order string

	order, err = pageSorts.orderBy(w.Sort, "p.path")
	if err != nil {
		goto end
	}
	list, err = window(ctx, q, scanPage, pageColumns, "FROM v_pages p", f.conditions(), order, w)
end:
	return list, err
}

// Field is a key of the front matter.
type Field struct {
	Key string
	// Value is JSON.
	Value json.RawMessage
}

// Fields are the keys of the front matter in the order of the file. In JSON
// they are one object, in that order.
type Fields []Field

// MarshalJSON implements json.Marshaler.
func (f Fields) MarshalJSON() (data []byte, err error) {
	var out bytes.Buffer
	var key []byte

	out.WriteByte('{')
	for i, field := range f {
		if i > 0 {
			out.WriteByte(',')
		}
		key, err = json.Marshal(field.Key)
		if err != nil {
			goto end
		}
		out.Write(key)
		out.WriteByte(':')
		out.Write(field.Value)
	}
	out.WriteByte('}')
	data = out.Bytes()
end:
	return data, err
}

// PageTerm is a term as a page has it.
type PageTerm struct {
	ID   int64  `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
	// Label is how the page writes it.
	Label string `json:"label"`
}

// PageDetail is a content file, whole.
type PageDetail struct {
	Page
	// Format is the language of the front matter, or "" if there is none.
	Format string `json:"format"`
	// Version identifies the content of the file as it was loaded.
	Version string `json:"version"`
	// Fields is the front matter except the terms and `archived: true`.
	Fields Fields `json:"fields"`
	// Terms has every taxonomy of the page's language, with the page's terms
	// in the page's order.
	Terms map[string][]PageTerm `json:"terms"`
	Body  string                `json:"body"`
}

// PageByID returns one page, or ErrNotFound.
func PageByID(ctx context.Context, q Querier, id int64) (d PageDetail, err error) {
	var taxonomies []string

	d, err = one(ctx, q, func(scan scanFunc) (d PageDetail, err error) {
		err = scan(append(d.dest(), &d.Format, &d.Body, &d.Version)...)
		return d, err
	}, `SELECT `+pageColumns+`, f.format, f.body, files.version
		FROM v_pages p JOIN pages f ON f.id = p.id JOIN files ON files.path = p.path WHERE p.id = ?`, id)
	if err != nil {
		goto end
	}
	d.Fields, err = all(ctx, q, func(scan scanFunc) (f Field, err error) {
		var value string
		err = scan(&f.Key, &value)
		f.Value = json.RawMessage(value)
		return f, err
	}, `SELECT key, value FROM fields WHERE page_id = ? ORDER BY ord, rowid`, id)
	if err != nil {
		goto end
	}
	taxonomies, err = all(ctx, q, scanText, `SELECT name FROM taxonomies WHERE language = ? ORDER BY name`, d.Language)
	if err != nil {
		goto end
	}
	d.Terms = map[string][]PageTerm{}
	for _, taxonomy := range taxonomies {
		d.Terms[taxonomy], err = all(ctx, q, func(scan scanFunc) (t PageTerm, err error) {
			err = scan(&t.ID, &t.Slug, &t.Name, &t.Label)
			return t, err
		}, `SELECT t.id, t.slug, v.name, coalesce(pt.label, t.label, t.slug)
			FROM page_terms pt JOIN terms t ON t.id = pt.term_id JOIN v_terms v ON v.id = t.id
			WHERE pt.page_id = ? AND t.taxonomy = ? ORDER BY pt.ord, pt.rowid`, id, taxonomy)
		if err != nil {
			goto end
		}
	}
end:
	return d, err
}

func scanText(scan scanFunc) (text string, err error) {
	err = scan(&text)
	return text, err
}

// TypeCount is a type and how many pages have it.
type TypeCount struct {
	Type          string `json:"type"`
	CurrentPages  int    `json:"current_pages"`
	ArchivedPages int    `json:"archived_pages"`
}

// Types lists the types of the site's regular pages. The pages of sections
// and terms are not counted.
func Types(ctx context.Context, q Querier) ([]TypeCount, error) {
	return all(ctx, q, func(scan scanFunc) (t TypeCount, err error) {
		err = scan(&t.Type, &t.CurrentPages, &t.ArchivedPages)
		return t, err
	}, `SELECT `+typeColumn+` AS type, sum(NOT p.archived), sum(p.archived)
		FROM pages p WHERE p.kind = ? GROUP BY 1 ORDER BY 1`, engine.KindPage)
}

// PostCount is how many posts and pages a site has, without the archived ones.
type PostCount struct {
	Posts, Pages int
}

// Posts counts the site's posts and pages.
func Posts(ctx context.Context, q Querier) (PostCount, error) {
	return one(ctx, q, func(scan scanFunc) (c PostCount, err error) {
		err = scan(&c.Posts, &c.Pages)
		return c, err
	}, `SELECT count(*) FILTER (WHERE `+isPost+`), count(*) FILTER (WHERE NOT (`+isPost+`))
		FROM pages p WHERE p.kind = ? AND NOT p.archived`, engine.KindPage)
}

// SectionCount is a section and how many pages it has.
type SectionCount struct {
	// Section is the first folder, or "" for pages at the top.
	Section       string `json:"section"`
	CurrentPages  int    `json:"current_pages"`
	ArchivedPages int    `json:"archived_pages"`
}

// Sections lists the sections that have regular pages, and counts only those.
func Sections(ctx context.Context, q Querier) ([]SectionCount, error) {
	return all(ctx, q, func(scan scanFunc) (s SectionCount, err error) {
		err = scan(&s.Section, &s.CurrentPages, &s.ArchivedPages)
		return s, err
	}, `SELECT p.section, sum(NOT p.archived), sum(p.archived)
		FROM pages p WHERE p.kind = ? GROUP BY 1 ORDER BY 1`, engine.KindPage)
}

// PageName says which page a content file is.
type PageName struct {
	ID    int64
	Title *string
}

// NameByPath returns what a content file is called, or ErrNotFound.
func NameByPath(ctx context.Context, q Querier, path string) (PageName, error) {
	return one(ctx, q, func(scan scanFunc) (n PageName, err error) {
		err = scan(&n.ID, &n.Title)
		return n, err
	}, `SELECT id, title FROM v_pages WHERE path = ?`, path)
}
