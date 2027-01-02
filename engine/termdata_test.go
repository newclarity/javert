package engine

import (
	"errors"
	"maps"
	"strings"
	"testing"
)

const dataLists = `term_lists:
  - {file: data/show.yaml, key: current, taxonomy: topics, holds: slugs}
  - {file: data/names.json, key: topics, taxonomy: topics, holds: slugs, values: names}
  - {file: data/people.yaml, key: '*.likes', taxonomy: topics, holds: names}
`

var dataSite = map[string]string{
	"hugo.yaml":           "baseURL: https://data.test/\ndisableKinds: [rss]\ntaxonomies: {tag: tags, topic: topics}\nlanguages: {en: {weight: 1}, de: {weight: 2}}\n",
	"layouts/all.html":    "x",
	".javert/config.yaml": dataLists,
	"data/show.yaml":      "# In this order\ncurrent:\n  - life-lessons # mine\n  - work\n  - play\n",
	"data/names.json":     "{\n \"topics\": {\n  \"life-lessons\": \"Life Lessons\",\n  \"work\": \"Work\"\n },\n \"tags\": {\n  \"life-lessons\": \"Life Lessons\"\n }\n}\n",
	"data/people.yaml":    "ann:\n  likes: Life Lessons\nbob:\n  likes: Work\n",
	"data/more.toml":      "x = 'life-lessons'\ny = 'about life-lessons'\n",
	"content/a.md":        "---\ntitle: A\ntopics: [Life Lessons, Work]\n---\n",
	"content/b.md":        "---\ntitle: B\ntopics: [Work, Play]\n---\n",
	"content/c.de.md":     "---\ntitle: C\ntopics: [Life Lessons]\n---\n",
}

// left is the warning about the files that no setting names.
const left = `It still has "life-lessons" or "Life Lessons" in `

func TestTermsInData(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		edit  func(life, work, play int64) Edit
		want  map[string][2]string
		codes int
	}{
		"rename": {func(life, _, _ int64) Edit { return RenameTerm{Term: life, Name: "Lessons: Mine"} }, map[string][2]string{
			"data/show.yaml":   {"- life-lessons #", "- lessons:-mine #"},
			"data/names.json":  {"{\n  \"life-lessons\": \"Life Lessons\"", "{\n  \"lessons:-mine\": \"Lessons: Mine\""},
			"data/people.yaml": {"Life Lessons", "\"Lessons: Mine\""}}, 2},
		"another way to write it": {func(life, _, _ int64) Edit { return RenameTerm{Term: life, Name: "LIFE Lessons"} }, map[string][2]string{
			"data/names.json":  {"{\n  \"life-lessons\": \"Life Lessons\"", "{\n  \"life-lessons\": \"LIFE Lessons\""},
			"data/people.yaml": {"Life Lessons", "LIFE Lessons"}}, 1},
		"merge": {func(life, work, _ int64) Edit { return MergeTerms{Terms: []int64{life}, Into: work} }, map[string][2]string{
			"data/show.yaml":   {"  - life-lessons # mine\n", ""},
			"data/names.json":  {"{\n  \"life-lessons\": \"Life Lessons\",\n  \"work", "{\n  \"work"},
			"data/people.yaml": {"Life Lessons", "Work"}}, 2},
		"split": {func(life, _, _ int64) Edit { return SplitTerm{Term: life, Into: []string{"Life", "Lessons"}} }, map[string][2]string{
			"data/show.yaml":  {"  - life-lessons # mine\n", "  - life # mine\n  - lessons # mine\n"},
			"data/names.json": {"{\n  \"life-lessons\": \"Life Lessons\",", "{\n  \"life\": \"Life\",\n  \"lessons\": \"Lessons\","}}, 4},
		"remove": {func(life, _, _ int64) Edit { return RemoveTerm{Term: life} }, map[string][2]string{
			"data/show.yaml":  {"  - life-lessons # mine\n", ""},
			"data/names.json": {"{\n  \"life-lessons\": \"Life Lessons\",\n  \"work", "{\n  \"work"}}, 4},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ts := openWithHugo(t, dataSite)
			p := ts.propose(tt.edit(ts.term("en", "topics", "life-lessons"), ts.term("en", "topics", "work"), ts.term("en", "topics", "play")), ProposeOptions{})
			for file, text := range dataSite {
				if !strings.HasPrefix(file, "data/") {
					continue
				}
				if change, changes := tt.want[file]; changes {
					text = strings.Replace(text, change[0], change[1], 1)
				}
				if got := ts.read(file); got != text {
					t.Errorf("%s is\n%s\nwant\n%s", file, got, text)
				}
			}
			codes := 0
			for _, w := range p.Warnings {
				if w.Code == WarnTermInData || w.Code == WarnTermListFailed {
					codes++
				}
			}
			if codes != tt.codes {
				t.Errorf("warnings are %+v", p.Warnings)
			}
			if name == "rename" {
				for _, want := range []Warning{{WarnTermInData, left + "line 1.", "data/more.toml"}, {WarnTermInData, left + "line 7.", "data/names.json"}} {
					found := false
					for _, w := range p.Warnings {
						found = found || w.Code == want.Code && w.Path == want.Path && strings.HasPrefix(w.Message, want.Message)
					}
					if !found {
						t.Errorf("no warning %+v in %+v", want, p.Warnings)
					}
				}
			}
		})
	}
}

// TestTermListsOfALanguage: a list is about one language.
func TestTermListsOfALanguage(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, dataSite)
	ts.propose(RenameTerm{Term: ts.term("de", "topics", "life-lessons"), Name: "Leben"}, ProposeOptions{})
	if got := ts.read("data/show.yaml"); got != dataSite["data/show.yaml"] {
		t.Errorf("the list is now %s", got)
	}
}

// TestUndoTermsInData: other lines of a data file can have changed since.
func TestUndoTermsInData(t *testing.T) {
	t.Parallel()
	ts := openWithHugo(t, dataSite)
	start := ts.tree()
	first := ts.edit(RenameTerm{Term: ts.term("en", "topics", "life-lessons"), Name: "Lessons"})
	second := ts.edit(RenameTerm{Term: ts.term("en", "topics", "play"), Name: "Fun"})
	undo := func(id int64) {
		t.Helper()
		_, err := ts.Undo(t.Context(), id, UndoRequest{By: bob})
		if err != nil {
			t.Fatal(err)
		}
	}
	undo(first)
	if got := ts.read("data/show.yaml"); got != strings.Replace(dataSite["data/show.yaml"], "play", "fun", 1) {
		t.Errorf("after one undo the list is %s", got)
	}
	undo(second)
	if !maps.Equal(ts.tree(), start) {
		t.Error("not all is as it was")
	}
}

func TestTermListsThatAreWrong(t *testing.T) {
	t.Parallel()
	for name, list := range map[string]string{
		"no taxonomy":  "{file: data/a.yaml, holds: slugs}",
		"no holds":     "{file: data/a.yaml, taxonomy: topics}",
		"toml":         "{file: data/a.toml, taxonomy: topics, holds: slugs}",
		"outside":      "{file: ../a.yaml, taxonomy: topics, holds: slugs}",
		"other values": "{file: data/a.yaml, taxonomy: topics, holds: slugs, values: slugs}",
		"misspelled":   "{file: data/a.yaml, taxonomy: topics, hold: slugs}",
	} {
		ts := newTestSite(t, map[string]string{"hugo.yaml": ""})
		ts.write(".javert/config.yaml", "term_lists:\n  - "+list+"\n")
		_, err := ts.Settings(t.Context())
		if !errors.Is(err, ErrInvalidSettings) {
			t.Errorf("%s: %v", name, err)
		}
	}
	files := maps.Clone(dataSite)
	files[".javert/config.yaml"] = "term_lists:\n  - {file: data/none.yaml, taxonomy: topics, holds: slugs}\n  - {file: data/show.yaml, key: nothing, taxonomy: topics, holds: slugs}\n"
	ts := openWithHugo(t, files)
	p := ts.propose(RenameTerm{Term: ts.term("en", "topics", "life-lessons"), Name: "Lessons"}, ProposeOptions{})
	failed := 0
	for _, w := range p.Warnings {
		if w.Code == WarnTermListFailed {
			failed++
		}
	}
	if failed != 2 {
		t.Errorf("warnings are %+v", p.Warnings)
	}
}
