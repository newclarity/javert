package engine

import (
	"context"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/newclarity/javert/datafile"
	"github.com/newclarity/javert/sitefiles"
)

// TermList says that a place in a data file has terms, so that Javert changes
// them together with the pages.
type TermList struct {
	// File is the path of a YAML or JSON file, from the site's root.
	File sitefiles.Path `yaml:"file"`
	// Key leads to the place, with dots between its parts, such as menu.topics
	// or authors.*.topic, in which * stands for each item. Without it, the
	// place is the whole file. There is a list of terms, a map that has them as
	// its keys, or one term.
	Key      string `yaml:"key"`
	Taxonomy string `yaml:"taxonomy"`
	// Language is that of the terms, by default the site's main one.
	Language string `yaml:"language"`
	// Holds is how the terms are written: HoldsSlugs or HoldsNames.
	Holds string `yaml:"holds"`
	// Values is HoldsNames if the values of a map are the names of its keys.
	Values string `yaml:"values"`
}

const (
	HoldsSlugs = "slugs"
	HoldsNames = "names"
)

// check returns what is wrong with the setting.
func (l TermList) check() (err error) {
	var reason string

	switch {
	case !l.File.Valid() || l.File == SettingsFile || !datafile.CanChange(string(l.File)):
		reason = "file must be a YAML or JSON file in the site"
	case l.Taxonomy == "":
		reason = "taxonomy is missing"
	case l.Holds != HoldsSlugs && l.Holds != HoldsNames:
		reason = "holds must be " + HoldsSlugs + " or " + HoldsNames
	case l.Values != "" && l.Values != HoldsNames:
		reason = "values can only be " + HoldsNames
	}
	if reason != "" {
		err = NewErr(ErrInvalidSettings, "term_lists", l.File, "reason", reason)
	}
	return err
}

// swap is what an edit does with a term. into is empty if it is taken away.
type swap struct {
	old  *term
	into []*term
}

func (d *draft) swapped(old *term, into ...*term) {
	d.swaps = append(d.swaps, swap{old: old, into: into})
}

// changeData changes the terms in the data files that the settings describe,
// and says which other ones have them.
func (d *draft) changeData(ctx context.Context) (err error) {
	var settings Settings

	if len(d.swaps) == 0 {
		goto end
	}
	settings, err = loadSettings(ctx, d.store)
	if err != nil {
		goto end
	}
	for _, list := range settings.TermLists {
		err = d.changeList(ctx, list)
		if err != nil {
			goto end
		}
	}
	err = d.findInData(ctx)
end:
	return err
}

func (d *draft) changeList(ctx context.Context, list TermList) (err error) {
	var e *sitefiles.Edit

	language := strings.ToLower(list.Language)
	if language == "" {
		language = d.config.DefaultLanguage
	}
	for _, s := range d.swaps {
		var data []byte
		var changeErr error
		if s.old.language != language || !strings.EqualFold(s.old.taxonomy, list.Taxonomy) {
			continue
		}
		e, err = d.file(ctx, list.File)
		if err != nil {
			goto end
		}
		if !e.After.Exists {
			d.warn(WarnTermListFailed, "The file is in term_lists in "+string(SettingsFile)+", but it does not exist.", list.File)
			goto end
		}
		data, changeErr = datafile.Apply(e.After.Data, list.change(s))
		if changeErr != nil {
			what := "the whole file"
			if list.Key != "" {
				what = strconv.Quote(list.Key)
			}
			d.warn(WarnTermListFailed, "The terms in "+what+", which term_lists in "+string(SettingsFile)+" names, were not changed: "+firstLine(changeErr)+".", list.File)
			continue
		}
		after := sitefiles.FileContent(data)
		if after.Version() != e.After.Version() {
			e.After = after
		}
	}
end:
	return err
}

// firstLine returns what an error says first, without its details.
func firstLine(err error) (text string) {
	errs := Errors(err)
	text = err.Error()
	if len(errs) > 0 {
		text = errs[0].Error()
	}
	text, _, _ = strings.Cut(text, "\n")
	return text
}

// change returns what a swap does to the list.
func (l TermList) change(s swap) (c datafile.Change) {
	c = datafile.Change{Key: l.Key, Values: l.Values == HoldsNames,
		Is:   func(text string) bool { return TermSlug(text) == s.old.slug },
		Same: func(a, b string) bool { return TermSlug(a) == TermSlug(b) }}
	for _, t := range s.into {
		entry := datafile.Entry{Text: t.slug, Value: t.name}
		if l.Holds == HoldsNames {
			entry.Text = t.name
		}
		c.Into = append(c.Into, entry)
	}
	return c
}

// findInData says where data files still have the slug or name of a term that
// it no longer has. Nobody can tell whether that is about the term.
func (d *draft) findInData(ctx context.Context) (err error) {
	var texts []string
	var files []sitefiles.Path

	for _, s := range d.swaps {
		for _, text := range []string{s.old.slug, s.old.name, s.old.label} {
			stays := slices.ContainsFunc(s.into, func(t *term) bool { return text == t.slug || text == t.name || text == t.label })
			if !stays && text != "" && !slices.Contains(texts, text) {
				texts = append(texts, text)
			}
		}
	}
	if len(texts) == 0 || d.config.DataDir == "" {
		goto end
	}
	files, err = d.store.List(ctx, d.config.DataDir)
	if err != nil {
		goto end
	}
	for _, file := range files {
		var now sitefiles.Content
		if !isDataFile(file) || file == sitefiles.Path(path.Join(string(d.config.DataDir), movedList)) {
			continue
		}
		e, drafted := d.files[file]
		if drafted {
			now = e.After
		} else {
			now, err = read(ctx, d.store, file)
		}
		if err != nil {
			goto end
		}
		lines := datafile.Lines(string(file), now.Data, texts)
		if len(lines) > 0 {
			d.warn(WarnTermInData, "It still has "+quotedTexts(texts)+" in "+inLines(lines)+". If that is the term, change it, or have Javert do so with term_lists in "+string(SettingsFile)+".", file)
		}
	}
end:
	return err
}

// isDataFile goes by the kinds of files that Hugo reads as data.
func isDataFile(file sitefiles.Path) bool {
	return slices.Contains([]string{".yaml", ".yml", ".json", ".toml", ".csv", ".xml"}, strings.ToLower(path.Ext(string(file))))
}

// maxTexts and maxLines limit how many are named in a warning.
const (
	maxTexts = 3
	maxLines = 5
)

func quotedTexts(texts []string) string {
	var quoted []string
	for _, text := range texts[:min(len(texts), maxTexts)] {
		quoted = append(quoted, strconv.Quote(text))
	}
	if len(texts) > maxTexts {
		quoted = append(quoted, "others")
	}
	return strings.Join(quoted, " or ")
}

func inLines(lines []int) (text string) {
	var numbers []string

	for _, line := range lines[:min(len(lines), maxLines)] {
		numbers = append(numbers, strconv.Itoa(line))
	}
	text = "line " + numbers[0]
	switch {
	case len(lines) > maxLines:
		text = "lines " + strings.Join(numbers, ", ") + " and " + strconv.Itoa(len(lines)-maxLines) + " more"
	case len(lines) > 1:
		text = "lines " + strings.Join(numbers[:len(numbers)-1], ", ") + " and " + numbers[len(numbers)-1]
	}
	return text
}
