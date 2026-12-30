package engine

import (
	"maps"
	"slices"

	"github.com/newclarity/javert/frontmatter"
)

// TextEdit is what to change in the text of one page. What is nil stays.
type TextEdit struct {
	// Fields holds front matter keys to set. Absent removes one.
	Fields []TextField
	// Terms has, by taxonomy, all the terms that the page is to have there.
	Terms    map[string][]string
	Archived *bool
	Body     *string
}

// TextField is a front matter key and its value.
type TextField struct {
	Key   string
	Value frontmatter.Value
}

// EditText returns the text of a page's file after an edit, as a save would
// write it. It saves nothing, and does not look at the database.
func EditText(text []byte, edit TextEdit) (edited []byte, err error) {
	var doc *frontmatter.Doc

	doc, err = frontmatter.Parse(text)
	if err != nil {
		goto end
	}
	for _, field := range edit.Fields {
		err = doc.Set(field.Key, field.Value)
		if err != nil {
			goto end
		}
	}
	for _, taxonomy := range slices.Sorted(maps.Keys(edit.Terms)) {
		now := doc.Get(taxonomy)
		labels, isTerms := termLabels(now)
		if isTerms && slices.Equal(labels, edit.Terms[taxonomy]) {
			continue
		}
		err = doc.Set(taxonomy, writeTerms(edit.Terms[taxonomy], now))
		if err != nil {
			goto end
		}
	}
	if edit.Archived != nil && *edit.Archived != doc.Get(archivedKey).Equal(yes) {
		archived := frontmatter.Absent
		if *edit.Archived {
			archived = yes
		}
		err = doc.Set(archivedKey, archived)
		if err != nil {
			goto end
		}
	}
	if edit.Body != nil && *edit.Body != doc.Body() {
		doc.SetBody(*edit.Body)
	}
	edited = doc.Bytes()
end:
	return edited, err
}
