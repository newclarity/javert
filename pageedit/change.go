package pageedit

import (
	"context"
	"database/sql"
	"maps"
	"slices"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitequery"
)

// Change says what to change in a page. What is nil or empty stays.
type Change struct {
	// Fields holds the front matter keys to set. One that is null is removed.
	Fields Fields
	// Terms has, by taxonomy, all the terms that the page is to have there.
	Terms    map[string][]string
	Archived *bool
	Body     *string
	// Redirect has the old URL lead to the new one wherever the change moves a
	// published page.
	Redirect bool
	Permission
}

// Permission is what the command line gives to take down a page that was
// published too long ago. The user must have shown who they are.
type Permission struct {
	Reason   string
	Override bool
	// Pages are other pages that the change takes down too.
	Pages []sitefiles.Path
}

func (p Permission) override(file sitefiles.Path) (o *engine.Override) {
	if p.Override {
		o = &engine.Override{Pages: append([]sitefiles.Path{file}, p.Pages...)}
	}
	return o
}

// Change saves a change to a page, if the page's file still is as it was at
// version. If not, the error is engine.ErrStale.
func (e Editor) Change(ctx context.Context, id int64, version sitefiles.Version, c Change) (d Done, err error) {
	var request engine.Request
	var saved engine.Saved
	var file sitefiles.Path

	request, file, err = e.request(ctx, id, version, c)
	if err != nil {
		goto end
	}
	saved, err = e.Site.Save(ctx, request)
	if err != nil {
		goto end
	}
	d, err = e.done(ctx, saved, file)
end:
	return d, err
}

// URLs tells what Change would do to the URLs of published pages.
func (e Editor) URLs(ctx context.Context, id int64, version sitefiles.Version, c Change) (changes []engine.URLChange, err error) {
	var request engine.Request

	request, _, err = e.request(ctx, id, version, c)
	if err == nil {
		changes, err = e.Site.PreviewURLs(ctx, request)
	}
	return changes, err
}

// request checks a change and turns it into one for the engine.
func (e Editor) request(ctx context.Context, id int64, version sitefiles.Version, c Change) (request engine.Request, file sitefiles.Path, err error) {
	var page sitequery.PageDetail
	var taxonomies []string
	var terms map[string][]string

	if len(c.Fields) == 0 && len(c.Terms) == 0 && c.Archived == nil && c.Body == nil {
		err = NewErr(ErrNothingToSave)
		goto end
	}
	page, err = e.Page(ctx, id)
	if err != nil {
		goto end
	}
	file = sitefiles.Path(page.Path)
	taxonomies, err = e.taxonomies(ctx, page.Language)
	if err != nil {
		goto end
	}
	err = checkFields(c.Fields, taxonomies)
	if err != nil {
		goto end
	}
	terms, err = checkTerms(c.Terms, taxonomies)
	if err != nil {
		goto end
	}
	request = engine.Request{
		By: e.By, Message: c.message() + " " + page.Path, Reason: c.Reason,
		Base:     exactly(file, version),
		KeepURLs: c.Redirect,
		Override: c.override(file),
		Edit: func(ctx context.Context, tx *sql.Tx) (err error) {
			err = setFields(ctx, tx, id, c.Fields)
			if err != nil {
				goto end
			}
			for _, taxonomy := range slices.Sorted(maps.Keys(terms)) {
				err = setTerms(ctx, tx, id, page.Language, taxonomy, terms[taxonomy])
				if err != nil {
					goto end
				}
			}
			if c.Archived != nil {
				_, err = tx.ExecContext(ctx, `UPDATE pages SET archived = ? WHERE id = ?`, *c.Archived, id)
				if err != nil {
					goto end
				}
			}
			if c.Body != nil {
				_, err = tx.ExecContext(ctx, `UPDATE pages SET body = ? WHERE id = ?`, *c.Body, id)
			}
		end:
			return err
		},
	}
end:
	return request, file, err
}

// exactly is the base of a change to one file, which must not have changed.
func exactly(file sitefiles.Path, version sitefiles.Version) engine.Base {
	return engine.Base{Files: map[sitefiles.Path]sitefiles.Version{file: version}, Exact: true}
}

// message says in a few words what is done.
func (c Change) message() (message string) {
	message = "Edit"
	if c.Archived != nil && len(c.Fields) == 0 && len(c.Terms) == 0 && c.Body == nil {
		message = "Take out of the archived pages:"
		if *c.Archived {
			message = "Mark as archived:"
		}
	}
	return message
}

func setFields(ctx context.Context, tx *sql.Tx, id int64, fields Fields) (err error) {
	for _, field := range fields {
		if isNull(field) {
			_, err = tx.ExecContext(ctx, `DELETE FROM fields WHERE page_id = ? AND key = ?`, id, field.Key)
			if err != nil {
				break
			}
			continue
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO fields (page_id, key, value) VALUES (?, ?, ?)
			ON CONFLICT (page_id, key) DO UPDATE SET value = excluded.value`, id, field.Key, string(field.Value))
		if err != nil {
			break
		}
	}
	return err
}

// setTerms gives a page these terms in one taxonomy, making those that are new
// to the site.
func setTerms(ctx context.Context, tx *sql.Tx, id int64, language, taxonomy string, labels []string) (err error) {
	// What was there may not have been a list of terms.
	_, err = tx.ExecContext(ctx, `DELETE FROM fields WHERE page_id = ? AND key = ?`, id, taxonomy)
	if err != nil {
		goto end
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM page_terms WHERE page_id = ? AND term_id IN
		(SELECT id FROM terms WHERE taxonomy = ? COLLATE NOCASE)`, id, taxonomy)
	if err != nil {
		goto end
	}
	for i, label := range labels {
		slug := engine.TermSlug(label)
		_, err = tx.ExecContext(ctx, `INSERT INTO terms (language, taxonomy, slug, label) VALUES (?, ?, ?, ?)
			ON CONFLICT (language, taxonomy, slug) DO NOTHING`, language, taxonomy, slug, label)
		if err != nil {
			goto end
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO page_terms (page_id, term_id, label, ord)
			SELECT ?, id, ?, ? FROM terms WHERE language = ? AND taxonomy = ? AND slug = ?`, id, label, i, language, taxonomy, slug)
		if err != nil {
			goto end
		}
	}
end:
	return err
}
