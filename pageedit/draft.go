package pageedit

import (
	"context"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitequery"
)

// Draft returns what a page's file would be after a change, without saving
// it. What the change leaves out is as in the file when it was loaded. An
// empty change is allowed, and gives the file as it is.
func (e Editor) Draft(ctx context.Context, id int64, c Change) (file sitefiles.Path, text []byte, err error) {
	var page sitequery.PageDetail
	var taxonomies []string
	var edit engine.TextEdit
	var loaded []byte

	page, err = e.Page(ctx, id)
	if err != nil {
		goto end
	}
	taxonomies, err = e.taxonomies(ctx, page.Language)
	if err != nil {
		goto end
	}
	err = checkFields(c.Fields, taxonomies)
	if err != nil {
		goto end
	}
	edit = engine.TextEdit{Archived: c.Archived, Body: c.Body}
	edit.Terms, err = checkTerms(c.Terms, taxonomies)
	if err != nil {
		goto end
	}
	for _, field := range c.Fields {
		value := frontmatter.Value(field.Value)
		if isNull(field) {
			value = frontmatter.Absent
		}
		edit.Fields = append(edit.Fields, engine.TextField{Key: field.Key, Value: value})
	}
	file = sitefiles.Path(page.Path)
	err = e.Site.DB().QueryRowContext(ctx, `SELECT content FROM files WHERE path = ?`, page.Path).Scan(&loaded)
	if err != nil {
		err = NewErr(engine.ErrDatabase, "path", file, err)
		goto end
	}
	text, err = engine.EditText(loaded, edit)
	if err != nil {
		err = NewErr(engine.ErrEditing, "path", file, err)
	}
end:
	return file, text, err
}
