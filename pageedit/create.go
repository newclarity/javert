package pageedit

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitequery"
)

// empty is a content file without fields, in each format.
var empty = map[frontmatter.Format]string{
	frontmatter.YAML: "---\n---\n",
	frontmatter.TOML: "+++\n+++\n",
	frontmatter.JSON: "{}\n",
}

// New describes a page to make.
type New struct {
	// Path is the file, from the site's root. If it is "", the next four make
	// up the path.
	Path sitefiles.Path
	// Section is a folder such as a or a/b, or "" for the top.
	Section string
	// Slug is the name of the file or folder. If it is "", the title makes it.
	Slug string
	// Language is one of the site's, or "" for the main one.
	Language string
	// Single makes the page one file, without a folder for its pictures.
	Single bool
	// Format is that of the front matter, by default YAML.
	Format frontmatter.Format
	// Fields is the front matter. Without a draft in it, the page is a draft.
	Fields Fields
	// Terms holds the page's terms by taxonomy, as they are to be written.
	Terms    map[string][]string
	Archived bool
	Body     string
}

// Create makes a page.
func (e Editor) Create(ctx context.Context, n New) (d Done, err error) {
	var file sitefiles.Path
	var place engine.Place
	var data []byte
	var revision engine.Revision
	var saved engine.Saved

	file, err = e.newPath(ctx, n)
	if err != nil {
		goto end
	}
	place, err = e.Site.PlaceOf(ctx, file)
	if err != nil {
		goto end
	}
	if place.Kind != engine.KindPage {
		err = NewErr(ErrInvalidName, "path", file, "reason", "the file would not be a page of its own, but a "+place.Kind)
		goto end
	}
	err = e.checkFree(ctx, file, place)
	if err != nil {
		goto end
	}
	data, err = e.render(ctx, n, place.Language)
	if err != nil {
		goto end
	}
	revision, err = e.Site.Revision(ctx)
	if err != nil {
		goto end
	}
	saved, err = e.Site.Save(ctx, engine.Request{
		By: e.By, Message: "Create " + string(file), Base: engine.Base{Revision: revision},
		Files: []sitefiles.Edit{{Path: file, After: sitefiles.FileContent(data)}},
	})
	if err != nil {
		goto end
	}
	d, err = e.done(ctx, saved, file)
end:
	return d, err
}

// newPath returns the path that a new page asks for.
func (e Editor) newPath(ctx context.Context, n New) (file sitefiles.Path, err error) {
	var parts []string

	file = n.Path
	if file != "" {
		if n.Section != "" || n.Slug != "" || n.Language != "" || n.Single {
			err = NewErr(ErrInvalidName, "path", file, "reason", "with a path, there can be no section, slug, language or single")
			goto end
		}
		err = checkName(string(file))
		goto end
	}
	if n.Slug == "" {
		n.Slug = slugOf(titleOf(n.Fields))
	}
	parts = []string{n.Slug}
	if n.Section != "" {
		parts = append(parts, strings.Split(n.Section, "/")...)
	}
	if n.Slug == "" {
		err = NewErr(ErrInvalidName, "reason", "the page needs a slug, or a title to make one from")
		goto end
	}
	if strings.Contains(n.Slug, "/") || engine.IsIndex(sitefiles.Path(n.Slug+".md")) {
		err = NewErr(ErrInvalidName, "slug", n.Slug, "reason", "it is not the name of one page")
		goto end
	}
	for _, part := range parts {
		err = checkName(part)
		if err != nil {
			goto end
		}
	}
	file, err = e.Site.PathOf(ctx, engine.PageName{Section: n.Section, Slug: n.Slug, Language: n.Language, Folder: !n.Single})
end:
	return file, err
}

// checkName refuses paths that are not inside the site, or that computers or
// Hugo treat in a special way.
func checkName(name string) (err error) {
	bad := !sitefiles.Path(name).Valid() || strings.ContainsFunc(name, isControl) || strings.ContainsAny(name, `\:*?"<>|`)
	for part := range strings.SplitSeq(name, "/") {
		bad = bad || strings.HasPrefix(part, ".") || strings.HasPrefix(part, "#") || strings.HasSuffix(part, "~") ||
			strings.HasSuffix(part, ".") || strings.TrimSpace(part) != part || len(part) > 200
	}
	if bad {
		err = NewErr(ErrInvalidName, "name", name)
	}
	return err
}

func titleOf(fields Fields) (title string) {
	for _, field := range fields {
		if strings.EqualFold(field.Key, "title") {
			title, _ = frontmatter.Value(field.Value).Text()
		}
	}
	return title
}

// slugOf makes a name for a file out of a title: its letters and digits in
// lowercase, with a dash for everything between them.
func slugOf(title string) string {
	words := strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) && r != '\'' && r != '’'
	})
	slug := strings.NewReplacer("'", "", "’", "").Replace(strings.Join(words, "-"))
	for len(slug) > 100 {
		// Only whole words, or else whole letters.
		at := strings.LastIndex(slug, "-")
		if at <= 0 {
			slug = strings.ToValidUTF8(slug[:100], "")
			break
		}
		slug = slug[:at]
	}
	return strings.Trim(slug, "-")
}

// checkFree refuses a path if the site has a page of that name already, even
// if it is another file: a.md and a/index.md are at one URL.
func (e Editor) checkFree(ctx context.Context, file sitefiles.Path, place engine.Place) (err error) {
	var files []sitefiles.Path
	var other engine.Place
	var folder = path.Dir(string(file))
	var name = pageName(file, place)
	var isPage bool
	var inTheWay sitefiles.Path

	files, err = e.Store.List(ctx, sitefiles.Path(path.Dir(name)))
	if err != nil {
		goto end
	}
	for _, f := range files {
		if strings.EqualFold(string(f), string(file)) {
			err = NewErr(ErrExists, "path", f)
			goto end
		}
		if engine.IsLeafIndex(file) && strings.HasPrefix(strings.ToLower(string(f)), strings.ToLower(folder)+"/") {
			below := string(f)[len(folder)+1:]
			if engine.IsLeafIndex(f) && !strings.Contains(below, "/") {
				isPage = true
				continue
			}
			inTheWay = f
			continue
		}
		if !strings.HasPrefix(strings.ToLower(string(f)), strings.ToLower(name)) {
			continue
		}
		other, err = e.Site.PlaceOf(ctx, f)
		if err != nil {
			err = nil
			continue
		}
		if other.Kind == engine.KindPage && other.Language == place.Language && strings.EqualFold(pageName(f, other), name) {
			err = NewErr(ErrExists, "path", f)
			goto end
		}
	}
	if inTheWay != "" && !isPage {
		// These files would turn into files of the new page. If the folder is
		// a page already, in another language, they are its files now.
		err = NewErr(ErrExists, "path", inTheWay, "reason", "the folder has other files")
	}
end:
	return err
}

// pageName returns the path of a page without what tells its file from others
// of the same page: a/b for a/b.md, a/b.fr.md and a/b/index.md.
func pageName(file sitefiles.Path, place engine.Place) string {
	dir, base := path.Split(string(file))
	if engine.IsLeafIndex(file) {
		return strings.TrimSuffix(dir, "/")
	}
	base = strings.TrimSuffix(base, path.Ext(base))
	return dir + strings.TrimSuffix(base, "."+place.Language)
}

// render writes the page's file.
func (e Editor) render(ctx context.Context, n New, language string) (data []byte, err error) {
	var taxonomies []string
	var terms map[string][]string
	var doc *frontmatter.Doc
	var start string
	var known bool

	taxonomies, err = e.taxonomies(ctx, language)
	if err != nil {
		goto end
	}
	err = checkFields(n.Fields, taxonomies)
	if err != nil {
		goto end
	}
	terms, err = checkTerms(n.Terms, taxonomies)
	if err != nil {
		goto end
	}
	start, known = empty[cmp.Or(n.Format, frontmatter.YAML)]
	if !known {
		err = NewErr(ErrInvalidField, "key", "format", "reason", "it must be yaml, toml or json")
		goto end
	}
	doc, err = frontmatter.Parse([]byte(start))
	if err != nil {
		goto end
	}
	if !n.Fields.has(draftKey) {
		n.Fields = append(slices.Clone(n.Fields), sitequery.Field{Key: draftKey, Value: []byte(yes)})
	}
	for _, field := range n.Fields {
		if isNull(field) {
			continue
		}
		err = doc.Set(field.Key, frontmatter.Value(field.Value))
		if err != nil {
			err = NewErr(ErrInvalidField, "key", field.Key, err)
			goto end
		}
	}
	for _, taxonomy := range taxonomies {
		if len(terms[taxonomy]) == 0 {
			continue
		}
		err = doc.Set(taxonomy, frontmatter.ListValue(terms[taxonomy]))
		if err != nil {
			goto end
		}
	}
	if n.Archived {
		err = doc.Set(archivedKey, yes)
		if err != nil {
			goto end
		}
	}
	doc.SetBody(n.Body)
	data = doc.Bytes()
end:
	return data, err
}
