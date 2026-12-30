// Package pageedit makes the changes to pages that a user can ask for. The
// service and the commands both use it, so that the same rules hold for both.
package pageedit

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitequery"
)

const (
	archivedKey = "archived"
	draftKey    = "draft"
	aliasesKey  = "aliases"

	yes = "true"
)

// Editor changes the pages of one site on behalf of someone.
type Editor struct {
	Site  *engine.Site
	Store sitefiles.Store
	By    engine.By
}

// Done is a change that was made.
type Done struct {
	// Change is its id in the history, to undo it with, or 0 if there was
	// nothing to change.
	Change int64
	// Page is the page after it, or nil if it is gone.
	Page *sitequery.PageDetail
	// Redirects are those that were asked for.
	Redirects []engine.Redirect
}

// Fields are keys of the front matter to set, in order.
type Fields []sitequery.Field

// UnmarshalJSON implements json.Unmarshaler. It keeps the order, and refuses a
// key that is there twice.
func (f *Fields) UnmarshalJSON(data []byte) (err error) {
	var token json.Token
	var seen = map[string]bool{}

	*f = Fields{}
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err = decoder.Token()
	if err != nil {
		goto end
	}
	if token != json.Delim('{') {
		err = NewErr(ErrInvalidField, "reason", "the fields must be an object")
		goto end
	}
	for decoder.More() {
		var field sitequery.Field
		token, err = decoder.Token()
		if err != nil {
			goto end
		}
		// The key of an object is always a string.
		field.Key, _ = token.(string)
		err = decoder.Decode(&field.Value)
		if err != nil {
			goto end
		}
		if seen[strings.ToLower(field.Key)] {
			err = NewErr(ErrInvalidField, "key", field.Key, "reason", "it is there twice")
			goto end
		}
		seen[strings.ToLower(field.Key)] = true
		*f = append(*f, field)
	}
end:
	return err
}

func (f Fields) has(key string) bool {
	return slices.ContainsFunc(f, func(field sitequery.Field) bool { return strings.EqualFold(field.Key, key) })
}

// isNull reports whether a field is to be removed.
func isNull(field sitequery.Field) bool {
	return string(bytes.TrimSpace(field.Value)) == "null"
}

// Page returns a page as it was loaded.
func (e Editor) Page(ctx context.Context, id int64) (page sitequery.PageDetail, err error) {
	err = sitequery.Snapshot(ctx, e.Site.DB(), func(q sitequery.Querier) (err error) {
		page, err = sitequery.PageByID(ctx, q, id)
		return err
	})
	return page, err
}

// pageAt returns the page that is at a path.
func (e Editor) pageAt(ctx context.Context, file sitefiles.Path) (page sitequery.PageDetail, err error) {
	var id int64

	err = e.Site.DB().QueryRowContext(ctx, `SELECT id FROM pages WHERE path = ?`, string(file)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = NewErr(sitequery.ErrNotFound, "path", file)
	}
	if err != nil {
		goto end
	}
	page, err = e.Page(ctx, id)
end:
	return page, err
}

// done describes a save, and the page after it.
func (e Editor) done(ctx context.Context, saved engine.Saved, file sitefiles.Path) (d Done, err error) {
	var page sitequery.PageDetail

	d.Change, d.Redirects = saved.ID, saved.Redirects
	// The change is made, even if whoever asked has gone.
	page, err = e.pageAt(context.WithoutCancel(ctx), file)
	if err == nil {
		d.Page = &page
	}
	return d, err
}

// checkFields refuses keys that have a place of their own.
func checkFields(fields Fields, taxonomies []string) (err error) {
	for _, field := range fields {
		switch {
		case slices.ContainsFunc(taxonomies, func(name string) bool { return strings.EqualFold(name, field.Key) }):
			err = NewErr(ErrInvalidField, "key", field.Key, "reason", "it is a taxonomy, so it goes with the terms")
		case strings.EqualFold(field.Key, archivedKey):
			err = NewErr(ErrInvalidField, "key", field.Key, "reason", "it is not one of the fields, but has a place of its own")
		case strings.TrimSpace(field.Key) == "":
			err = NewErr(ErrInvalidField, "key", field.Key, "reason", "it is empty")
		case !frontmatter.Value(field.Value).Valid():
			err = NewErr(ErrInvalidField, "key", field.Key, "reason", "its value cannot be read")
		}
		if err != nil {
			break
		}
	}
	return err
}

// checkTerms returns the terms by the name that the site has for the taxonomy,
// each term once.
func checkTerms(terms map[string][]string, taxonomies []string) (checked map[string][]string, err error) {
	checked = map[string][]string{}
	for name, labels := range terms {
		i := slices.IndexFunc(taxonomies, func(other string) bool { return strings.EqualFold(name, other) })
		if i < 0 {
			err = NewErr(ErrNoTaxonomy, "taxonomy", name, "allowed", strings.Join(taxonomies, ", "))
			goto end
		}
		_, twice := checked[taxonomies[i]]
		if twice {
			err = NewErr(ErrInvalidField, "key", name, "reason", "it is there twice")
			goto end
		}
		checked[taxonomies[i]] = []string{}
		for _, label := range labels {
			if strings.TrimSpace(label) == "" || strings.ContainsFunc(label, isControl) {
				err = NewErr(ErrInvalidField, "key", name, "reason", "a term is empty or has control characters")
				goto end
			}
			same := func(other string) bool { return engine.TermSlug(other) == engine.TermSlug(label) }
			if !slices.ContainsFunc(checked[taxonomies[i]], same) {
				checked[taxonomies[i]] = append(checked[taxonomies[i]], label)
			}
		}
	}
end:
	return checked, err
}

func (e Editor) taxonomies(ctx context.Context, language string) (names []string, err error) {
	err = sitequery.Snapshot(ctx, e.Site.DB(), func(q sitequery.Querier) (err error) {
		var all []sitequery.Taxonomy
		all, err = sitequery.Taxonomies(ctx, q)
		for _, t := range all {
			if t.Language == language {
				names = append(names, t.Name)
			}
		}
		return err
	})
	return names, err
}

func isControl(r rune) bool {
	return r < ' ' || r == 0x7f
}
