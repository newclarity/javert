package pageedit

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitequery"
)

// TestDraftIsWhatASaveWrites compares each draft with the file after the same
// change was saved.
func TestDraftIsWhatASaveWrites(t *testing.T) {
	const cream = "texts/ice/cream.md"
	for name, c := range map[string]Change{
		"a title":            {Fields: fieldsOf(t, `{"title": "Ice Cream"}`)},
		"another number":     {Fields: fieldsOf(t, `{"Rating": 4.5}`)},
		"new keys":           {Fields: fieldsOf(t, `{"date": "2024-01-02", "nested": {"b": 1, "a": [true, null]}, "draft": true}`)},
		"a key removed":      {Fields: fieldsOf(t, `{"rating": null}`)},
		"terms":              {Terms: map[string][]string{"flavours": {"Mint", "Dark Chocolate"}, "moods": {"Happy"}}},
		"a term spelled new": {Terms: map[string][]string{"Flavours": {"mint"}}},
		"no terms":           {Terms: map[string][]string{"flavours": {}}},
		"archived":           {Archived: new(true)},
		"not archived":       {Archived: new(false), Fields: fieldsOf(t, `{"title": "X"}`)},
		"the text":           {Body: new("Other.\n\n---\nno: matter\n---\n")},
		"no text":            {Body: new("")},
		"all of it": {Fields: fieldsOf(t, `{"title": "All", "rating": null}`), Terms: map[string][]string{"moods": {"Happy"}},
			Archived: new(true), Body: new("All.\n")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, 0)
			page := f.page(cream)
			file, draft, err := f.Draft(t.Context(), page.ID, c)
			if err != nil || string(file) != cream {
				t.Fatalf("%s, %v", file, err)
			}
			f.wantTree(nil)
			_, err = f.Change(t.Context(), page.ID, f.version(cream), c)
			if err != nil {
				t.Fatal(err)
			}
			saved, err := os.ReadFile(filepath.Join(f.dir, cream))
			if err != nil {
				t.Fatal(err)
			}
			if string(draft) != string(saved) {
				t.Errorf("the draft is\n%s\nbut the save wrote\n%s", draft, saved)
			}
		})
	}
}

func TestDraftsThatCannotBe(t *testing.T) {
	const cream = "texts/ice/cream.md"
	f := newFixture(t, 0)
	id := f.page(cream).ID
	_, text, err := f.Draft(t.Context(), id, Change{})
	if err != nil || string(text) != iceSite[cream] {
		t.Errorf("an empty change gives %s, %v", text, err)
	}
	for _, tt := range []struct {
		name string
		id   int64
		c    Change
		want error
	}{
		{"no such page", 9999, Change{}, sitequery.ErrNotFound},
		{"a taxonomy among the fields", id, Change{Fields: fieldsOf(t, `{"flavours": ["x"]}`)}, ErrInvalidField},
		{"no such taxonomy", id, Change{Terms: map[string][]string{"tags": {"x"}}}, ErrNoTaxonomy},
		{"a key that YAML cannot have so", id, Change{Fields: fieldsOf(t, `{"a: b": 1}`)}, frontmatter.ErrInvalidKey},
	} {
		_, _, err := f.Draft(t.Context(), tt.id, tt.c)
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: %v", tt.name, err)
		}
	}
	f.wantTree(nil)
}
