package engine

import (
	"context"
	"database/sql"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/sitefiles"
)

const (
	titleKey   = "title"
	aliasesKey = "aliases"
)

// term is a term as an edit finds it, or a new one, which has no id.
type term struct {
	id int64
	termKey
	// name is what readers see, and label how most pages write it.
	name, label string
	// page is the term's own file, or "".
	page sitefiles.Path
}

// draft is an edit being worked out. It holds the files it changes in memory.
type draft struct {
	store  sitefiles.Store
	tx     *sql.Tx
	config *hugoconf.Config
	now    *addresses
	// files holds what was read or changed, as it was and as it will be.
	files map[sitefiles.Path]*sitefiles.Edit

	terms map[termKey]*term
	byID  map[int64]*term
	// slugs says for each taxonomy, a key without a slug, how many more pages
	// write a term as its slug than as something else. Terms whose name is the
	// same as the slug say nothing about that.
	slugs map[termKey]int
	// heirs says which term takes the place of another one, and gets its
	// address. A term that is removed for good has a heir without a slug: the
	// taxonomy's own page.
	heirs   map[termKey]termKey
	leaving []termKey
	// swaps are the terms that others take the place of, or that get another
	// name.
	swaps   []swap
	pages   map[termKey]sitefiles.Path
	removal bool
	// lost are the addresses that the user is told nothing will be at.
	lost []string
	// settled says that the edit has dealt with addresses already, as an undo
	// has: everything goes back to what it was.
	settled  bool
	undoes   string
	keepURLs bool
	summary  string
	warnings []Warning
}

// take puts in the draft what a plan does.
func (d *draft) take(plan *Plan) (err error) {
	err = plan.err()
	for _, e := range plan.edits {
		d.files[e.Path] = &e
	}
	return err
}

func (d *draft) warn(code, message string, file sitefiles.Path) {
	w := Warning{Code: code, Message: message, Path: file}
	if !slices.Contains(d.warnings, w) {
		d.warnings = append(d.warnings, w)
	}
}

// readTerms loads every term there is, and how pages write them.
func (d *draft) readTerms(ctx context.Context) (err error) {
	d.terms, d.byID, d.pages = map[termKey]*term{}, map[int64]*term{}, map[termKey]sitefiles.Path{}
	d.slugs = map[termKey]int{}
	err = eachRow(ctx, d.tx, `
		SELECT v.id, v.language, v.taxonomy, v.slug, v.name, coalesce(t.label, v.name), coalesce(p.path, '')
		FROM v_terms v JOIN terms t ON t.id = v.id LEFT JOIN pages p ON p.id = t.page_id`, func(scan scanFunc) error {
		t := &term{}
		err := scan(&t.id, &t.language, &t.taxonomy, &t.slug, &t.name, &t.label, &t.page)
		d.terms[t.termKey], d.byID[t.id] = t, t
		if t.page != "" {
			d.pages[t.termKey] = t.page
		}
		return err
	})
	if err != nil {
		goto end
	}
	err = eachRow(ctx, d.tx, `
		SELECT v.language, v.taxonomy, sum(CASE WHEN pt.label = v.slug THEN 1 ELSE -1 END)
		FROM page_terms pt JOIN v_terms v ON v.id = pt.term_id WHERE v.name <> v.slug
		GROUP BY v.language, v.taxonomy`, func(scan scanFunc) error {
		var key termKey
		var more int
		err := scan(&key.language, &key.taxonomy, &more)
		d.slugs[key] = more
		return err
	})
end:
	return err
}

// pick returns the terms with these ids, which must belong together.
func (d *draft) pick(ids ...int64) (terms []*term, err error) {
	for i, id := range ids {
		t, exists := d.byID[id]
		if !exists {
			err = NewErr(ErrNoTerm, "term", id)
			goto end
		}
		if i > 0 && (t.language != terms[0].language || t.taxonomy != terms[0].taxonomy) {
			err = NewErr(ErrMixedTerms, "term", id, "other_term", terms[0].id)
			goto end
		}
		if !slices.Contains(terms, t) {
			terms = append(terms, t)
		}
	}
	if len(terms) == 0 {
		err = NewErr(ErrNoTerm)
	}
end:
	return terms, err
}

// named returns the term with a name, which is a new one if there is none.
func (d *draft) named(language, taxonomy, name string) (t *term, err error) {
	var key termKey
	var exists bool

	name = strings.TrimSpace(name)
	key = termKey{language, taxonomy, TermSlug(name)}
	// The slug is also a path to the folder of the term's page.
	if name == "" || !sitefiles.Path(key.slug).Valid() || strings.ContainsFunc(name, unicode.IsControl) {
		err = NewErr(ErrInvalidName, "name", name)
		goto end
	}
	t, exists = d.terms[key]
	if !exists {
		t = &term{termKey: key, name: name, label: name}
	}
end:
	return t, err
}

// file returns a file as the draft has it.
func (d *draft) file(ctx context.Context, name sitefiles.Path) (e *sitefiles.Edit, err error) {
	var exists bool

	e, exists = d.files[name]
	if exists {
		goto end
	}
	e = &sitefiles.Edit{Path: name}
	e.Before, err = read(ctx, d.store, name)
	if err != nil {
		goto end
	}
	e.After = e.Before
	d.files[name] = e
end:
	return e, err
}

// change edits a content file with do. A file that does not exist is made.
func (d *draft) change(ctx context.Context, name sitefiles.Path, do func(doc *frontmatter.Doc) error) (err error) {
	var e *sitefiles.Edit
	var doc *frontmatter.Doc

	e, err = d.file(ctx, name)
	if err != nil {
		goto end
	}
	doc, err = frontmatter.Parse(e.After.Data)
	if err != nil {
		goto end
	}
	err = do(doc)
	if err != nil {
		goto end
	}
	e.After = sitefiles.FileContent(doc.Bytes())
end:
	if err != nil {
		err = WithErr(err, "path", name)
	}
	return err
}

// create makes a new content file. Something that the engine did not load may
// be there already, and then the edit is refused.
func (d *draft) create(ctx context.Context, name sitefiles.Path, content sitefiles.Content) (err error) {
	var e *sitefiles.Edit

	e, err = d.file(ctx, name)
	if err != nil {
		goto end
	}
	if e.After.Exists {
		err = NewErr(ErrFileInTheWay, "path", name)
		goto end
	}
	e.After = content
end:
	return err
}

func (d *draft) remove(ctx context.Context, name sitefiles.Path) (err error) {
	var e *sitefiles.Edit

	e, err = d.file(ctx, name)
	if err == nil {
		e.After = sitefiles.Content{}
	}
	return err
}

// edits returns what the draft changes, by path.
func (d *draft) edits() (edits []sitefiles.Edit) {
	for _, e := range d.files {
		if e.Before.Version() != e.After.Version() {
			edits = append(edits, *e)
		}
	}
	slices.SortFunc(edits, func(a, b sitefiles.Edit) int { return strings.Compare(string(a.Path), string(b.Path)) })
	return edits
}

// pageRef is a page that has some term.
type pageRef struct {
	id       int64
	path     sitefiles.Path
	language string
}

// pagesWith returns the pages that have one of the terms.
func (d *draft) pagesWith(ctx context.Context, terms []*term) (pages []pageRef, err error) {
	seen := map[int64]bool{}
	for _, t := range terms {
		err = eachRow(ctx, d.tx, `SELECT p.id, p.path, p.language FROM page_terms pt JOIN pages p ON p.id = pt.page_id WHERE pt.term_id = ? ORDER BY p.path`, func(scan scanFunc) error {
			var p pageRef
			err := scan(&p.id, &p.path, &p.language)
			if !seen[p.id] {
				seen[p.id] = true
				pages = append(pages, p)
			}
			return err
		}, t.id)
		if err != nil {
			break
		}
	}
	return pages, err
}

// relabel changes the terms that a page has in one taxonomy. do gets each
// label with its slug, and returns what to put in its place.
func (d *draft) relabel(ctx context.Context, page sitefiles.Path, taxonomy string, do func(label, slug string) []string) error {
	return d.change(ctx, page, func(doc *frontmatter.Doc) error {
		var labels []string
		now := doc.Get(taxonomy)
		old, _ := termLabels(now)
		for _, label := range old {
			for _, wanted := range do(label, TermSlug(label)) {
				labels = addLabel(labels, wanted)
			}
		}
		if slices.Equal(labels, old) {
			return nil
		}
		return doc.Set(taxonomy, writeTerms(labels, now))
	})
}

// addLabel adds a label unless the list has the term already.
func addLabel(labels []string, label string) []string {
	if slices.ContainsFunc(labels, func(l string) bool { return TermSlug(l) == TermSlug(label) }) {
		return labels
	}
	return append(labels, label)
}

// labelFor returns how a page should write a term that takes the place of one
// that it wrote as label. A page that wrote the slug rather than the name goes
// on doing so. If they are the same, the page does as others do.
func (d *draft) labelFor(t, old *term, label string) (written string) {
	written = t.label
	if t.id == 0 && label == old.slug && (label != old.name || d.writesSlugs(t.termKey)) {
		written = t.slug
	}
	return written
}

// newLabel returns how a page should write a term that is added to it.
func (d *draft) newLabel(t *term) (written string) {
	written = t.label
	if t.id == 0 && d.writesSlugs(t.termKey) {
		written = t.slug
	}
	return written
}

// writesSlugs reports whether pages mostly write the slug of a term in this
// taxonomy, and leave its name to the term's own page.
func (d *draft) writesSlugs(key termKey) bool {
	key.slug = ""
	return d.slugs[key] > 0
}

// replace puts other terms in the place of some, on every page. choose says
// which ones a page gets.
func (d *draft) replace(ctx context.Context, old []*term, choose func(page pageRef) []*term) (err error) {
	var pages []pageRef

	pages, err = d.pagesWith(ctx, old)
	if err != nil {
		goto end
	}
	for _, page := range pages {
		err = d.relabel(ctx, page.path, old[0].taxonomy, func(label, slug string) (labels []string) {
			i := slices.IndexFunc(old, func(t *term) bool { return t.slug == slug })
			if i < 0 {
				return []string{label}
			}
			for _, t := range choose(page) {
				if t == old[i] {
					labels = append(labels, label)
					continue
				}
				labels = append(labels, d.labelFor(t, old[i], label))
			}
			return labels
		})
		if err != nil {
			goto end
		}
	}
end:
	return err
}

// succeed has heir take over from terms that go away: their addresses, and
// if it has no page of its own, the page of the first one that does.
func (d *draft) succeed(ctx context.Context, heir *term, old ...*term) (err error) {
	for _, t := range old {
		if t.termKey == heir.termKey {
			continue
		}
		d.heirs[t.termKey] = heir.termKey
		d.leaving = append(d.leaving, t.termKey)
		if t.page == "" {
			continue
		}
		if d.pages[heir.termKey] == "" {
			err = d.movePage(ctx, t, heir)
		} else {
			err = d.dropPage(ctx, t)
		}
		if err != nil {
			goto end
		}
	}
	err = d.needPage(ctx, heir)
end:
	return err
}

// needPage makes sure that a term has a page of its own, with its name.
func (d *draft) needPage(ctx context.Context, t *term) (err error) {
	var file sitefiles.Path
	var ok bool

	if d.pages[t.termKey] != "" {
		goto end
	}
	file, ok = d.newPage(t.termKey)
	if !ok {
		d.warn(WarnNoTermPage, "Hugo ignores the folder "+strconv.Quote(t.slug)+", so the term cannot have a page of its own. Hugo shows its name as pages write it.", "")
		goto end
	}
	err = d.create(ctx, file, sitefiles.Content{})
	if err != nil {
		goto end
	}
	err = d.change(ctx, file, func(doc *frontmatter.Doc) error {
		return doc.Set(titleKey, frontmatter.StringValue(d.shownName(t)))
	})
	d.pages[t.termKey] = file
end:
	return err
}

// shownName returns the name that Hugo shows for a term, which for one without
// a page can differ from how pages write it.
func (d *draft) shownName(t *term) (name string) {
	name = t.name
	if t.id != 0 && t.page == "" && d.now != nil && d.now.terms[t.termKey].Title != "" {
		name = d.now.terms[t.termKey].Title
	}
	return name
}

// newPage returns where the page of a term, or of a whole taxonomy, belongs.
// It is not ok if Hugo would not read it there.
func (d *draft) newPage(key termKey) (file sitefiles.Path, ok bool) {
	var root hugoconf.Root

	for _, r := range d.config.Roots {
		if r.Target == "" && (!ok || r.Language == key.language && root.Language != key.language) {
			root, ok = r, true
		}
	}
	name := branchName + ".md"
	if root.Language != key.language {
		name = branchName + "." + key.language + ".md"
	}
	rel := path.Join(key.taxonomy, key.slug, name)
	ok = ok && d.config.Holds(root, rel)
	return sitefiles.Path(path.Join(string(root.Source), rel)), ok
}

// movePage gives a term's page to its heir. Pictures and other files in the
// folder go along, unless the term's page in another language needs them too;
// then the heir gets copies.
func (d *draft) movePage(ctx context.Context, from, heir *term) (err error) {
	var target sitefiles.Path
	var e *sitefiles.Edit
	var files []sitefiles.Path
	var shared, ok bool
	var dir = path.Dir(string(from.page))

	target, ok = d.newPage(heir.termKey)
	if !ok {
		// needPage says why.
		err = d.dropPage(ctx, from)
		goto end
	}
	// The same root and name as before, whichever way the site has it.
	target = sitefiles.Path(path.Join(strings.TrimSuffix(string(from.page), path.Join(from.taxonomyDir(), from.dirBelow(), path.Base(string(from.page)))),
		heir.taxonomy, heir.slug, path.Base(string(from.page))))
	files, shared, err = d.besides(ctx, from)
	if err != nil {
		goto end
	}
	for _, file := range append(files, from.page) {
		e, err = d.file(ctx, file)
		if err != nil {
			goto end
		}
		err = d.create(ctx, sitefiles.Path(path.Join(path.Dir(string(target)), strings.TrimPrefix(string(file), dir+"/"))), e.After)
		if err != nil {
			goto end
		}
		if shared && file != from.page {
			continue
		}
		err = d.remove(ctx, file)
		if err != nil {
			goto end
		}
	}
	d.pages[heir.termKey] = target
	delete(d.pages, from.termKey)
	if heir.taxonomy != from.taxonomy && heir.id == 0 {
		// Only the taxonomy changes, not the name.
		goto end
	}
	err = d.change(ctx, target, func(doc *frontmatter.Doc) error {
		return doc.Set(titleKey, frontmatter.StringValue(d.shownName(heir)))
	})
end:
	return err
}

// dirBelow and taxonomyDir return the folders of the term's page as they are
// named, which can differ from the slug in case.
func (t *term) dirBelow() string {
	parts := strings.Split(path.Dir(string(t.page)), "/")
	return path.Join(parts[len(parts)-strings.Count(t.slug, "/")-1:]...)
}

func (t *term) taxonomyDir() string {
	parts := strings.Split(path.Dir(string(t.page)), "/")
	return parts[len(parts)-strings.Count(t.slug, "/")-2]
}

// dropPage deletes the page of a term that goes away.
func (d *draft) dropPage(ctx context.Context, t *term) (err error) {
	var e *sitefiles.Edit
	var doc *frontmatter.Doc
	var files []sitefiles.Path
	var shared bool

	e, err = d.file(ctx, t.page)
	if err != nil {
		goto end
	}
	doc, err = frontmatter.Parse(e.After.Data)
	if err != nil {
		goto end
	}
	if strings.TrimSpace(doc.Body()) != "" || slices.ContainsFunc(doc.Keys(), func(key string) bool {
		return !strings.EqualFold(key, titleKey) && !strings.EqualFold(key, aliasesKey)
	}) {
		d.warn(WarnTextDropped, "The page of the term is deleted, and it has more than a title.", t.page)
	}
	files, shared, err = d.besides(ctx, t)
	if err != nil {
		goto end
	}
	if len(files) > 0 && !shared {
		d.warn(WarnFilesLeft, "Other files in the folder of the term stay there.", files[0])
	}
	err = d.remove(ctx, t.page)
	delete(d.pages, t.termKey)
end:
	return err
}

// besides returns the files that belong to a term's page, other than itself.
// shared reports whether the term has a page there in another language.
func (d *draft) besides(ctx context.Context, t *term) (files []sitefiles.Path, shared bool, err error) {
	var all []sitefiles.Path
	var nested []string
	var dir = path.Dir(string(t.page))

	all, err = d.store.List(ctx, sitefiles.Path(dir))
	if err != nil {
		goto end
	}
	for _, file := range all {
		name, _ := splitName(d.config, string(file))
		if name != branchName || !isContent(file) || file == t.page {
			continue
		}
		shared = shared || path.Dir(string(file)) == dir
		if path.Dir(string(file)) != dir {
			// Another term, such as TCP/IP below TCP.
			nested = append(nested, path.Dir(string(file))+"/")
		}
	}
	for _, file := range all {
		name, _ := splitName(d.config, string(file))
		isIndex := name == branchName && isContent(file)
		if !isIndex && !slices.ContainsFunc(nested, func(dir string) bool { return strings.HasPrefix(string(file), dir) }) {
			files = append(files, file)
		}
	}
end:
	return files, shared, err
}
