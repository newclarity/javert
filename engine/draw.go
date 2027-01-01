package engine

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitefiles"
)

// quoted lists the names of terms for a summary.
func quoted(terms []*term) string {
	var names []string
	for _, t := range terms {
		names = append(names, strconv.Quote(t.name))
	}
	return strings.Join(names, ", ")
}

func (e RenameTerm) draw(ctx context.Context, d *draft) (err error) {
	var old []*term
	var heir *term

	old, err = d.pick(e.Term)
	if err != nil {
		goto end
	}
	heir, err = d.named(old[0].language, old[0].taxonomy, e.Name)
	if err != nil {
		goto end
	}
	d.summary = "Rename " + quoted(old) + " to " + strconv.Quote(strings.TrimSpace(e.Name)) + " in " + old[0].taxonomy
	err = d.rename(ctx, old[0], heir, strings.TrimSpace(e.Name))
end:
	return err
}

// rename puts heir, the term with the new name, in the place of a term.
func (d *draft) rename(ctx context.Context, old, heir *term, name string) (err error) {
	if heir == old {
		err = d.retitle(ctx, old, name)
		goto end
	}
	d.swapped(old, heir)
	err = d.replace(ctx, []*term{old}, func(pageRef) []*term { return []*term{heir} })
	if err != nil {
		goto end
	}
	err = d.succeed(ctx, heir, old)
end:
	return err
}

// retitle gives a term a name with the same slug. Pages that write the slug
// stay as they are.
func (d *draft) retitle(ctx context.Context, t *term, name string) (err error) {
	var renamed = &term{id: t.id, termKey: t.termKey, name: name, label: name, page: t.page}
	var pages []pageRef

	d.swapped(t, renamed)
	pages, err = d.pagesWith(ctx, []*term{t})
	if err != nil {
		goto end
	}
	for _, page := range pages {
		err = d.relabel(ctx, page.path, t.taxonomy, func(label, slug string) []string {
			if slug == t.slug && (label != t.slug || label == t.name) {
				label = name
			}
			return []string{label}
		})
		if err != nil {
			goto end
		}
	}
	if t.page == "" {
		// As a new term, so that its name is the new one, whatever Hugo shows
		// for it now.
		renamed.id = 0
		err = d.needPage(ctx, renamed)
		goto end
	}
	err = d.change(ctx, t.page, func(doc *frontmatter.Doc) error {
		return doc.Set(titleKey, frontmatter.StringValue(name))
	})
end:
	return err
}

func (e MergeTerms) draw(ctx context.Context, d *draft) (err error) {
	var heir *term
	var old []*term

	terms, err := d.pick(append([]int64{e.Into}, e.Terms...)...)
	if err != nil {
		goto end
	}
	heir, old = terms[0], terms[1:]
	if len(old) == 0 {
		err = NewErr(ErrNoTerm, "reason", "a merge needs a term besides the one that stays")
		goto end
	}
	d.summary = "Merge " + quoted(old) + " into " + quoted(terms[:1]) + " in " + heir.taxonomy
	err = d.replace(ctx, old, func(pageRef) []*term { return []*term{heir} })
	if err != nil {
		goto end
	}
	for _, t := range old {
		d.swapped(t, heir)
	}
	err = d.succeed(ctx, heir, old...)
end:
	return err
}

func (e SplitTerm) draw(ctx context.Context, d *draft) (err error) {
	var old, all []*term
	var heir *term
	var chosen = map[int64][]*term{}
	var pages []pageRef

	old, err = d.pick(e.Term)
	if err != nil {
		goto end
	}
	all, err = d.someOf(old[0], nil, e.Into)
	if err != nil {
		goto end
	}
	if len(all) < 2 {
		err = NewErr(ErrInvalidName, "reason", "a split needs at least two different names")
		goto end
	}
	heir = all[0]
	if e.RedirectTo != "" {
		var one []*term
		one, err = d.someOf(old[0], all, []string{e.RedirectTo})
		if err != nil {
			goto end
		}
		heir = one[0]
	}
	pages, err = d.pagesWith(ctx, old)
	if err != nil {
		goto end
	}
	for id, names := range e.Pages {
		if !slices.ContainsFunc(pages, func(p pageRef) bool { return p.id == id }) {
			err = NewErr(ErrNoPage, "page", id, "reason", "the page does not have the term")
			goto end
		}
		chosen[id], err = d.someOf(old[0], all, names)
		if err != nil {
			goto end
		}
	}
	d.summary = "Split " + quoted(old) + " into " + quoted(all) + " in " + old[0].taxonomy
	err = d.replace(ctx, old, func(page pageRef) []*term {
		terms, listed := chosen[page.id]
		if !listed {
			terms = all
		}
		return terms
	})
	if err != nil {
		goto end
	}
	d.swapped(old[0], all...)
	if !slices.Contains(all, old[0]) {
		err = d.succeed(ctx, heir, old...)
	}
	for _, t := range all {
		if err != nil {
			goto end
		}
		err = d.needPage(ctx, t)
	}
end:
	return err
}

// someOf returns the terms with these names, each once. If allowed is given,
// they must be among those.
func (d *draft) someOf(old *term, allowed []*term, names []string) (terms []*term, err error) {
	var t *term

	for _, name := range names {
		t, err = d.named(old.language, old.taxonomy, name)
		if err != nil {
			goto end
		}
		same := func(other *term) bool { return other.termKey == t.termKey }
		if allowed != nil {
			i := slices.IndexFunc(allowed, same)
			if i < 0 {
				err = NewErr(ErrInvalidName, "name", name, "reason", "it is not one of the names that the term is split into")
				goto end
			}
			t = allowed[i]
		}
		if !slices.ContainsFunc(terms, same) {
			terms = append(terms, t)
		}
	}
end:
	return terms, err
}

func (e RemoveTerm) draw(ctx context.Context, d *draft) (err error) {
	var old, both []*term
	var all termKey

	old, err = d.pick(e.Term)
	if err != nil {
		goto end
	}
	d.removal = true
	d.swapped(old[0])
	d.summary = "Remove " + quoted(old) + " from " + old[0].taxonomy
	err = d.replace(ctx, old, func(pageRef) []*term { return nil })
	if err != nil {
		goto end
	}
	if e.RedirectTo != 0 {
		both, err = d.pick(e.Term, e.RedirectTo)
		if err == nil && len(both) < 2 {
			err = NewErr(ErrNoTerm, "term", e.RedirectTo, "reason", "a term cannot redirect to itself")
		}
		if err != nil {
			goto end
		}
		err = d.needPage(ctx, both[1])
		if err != nil {
			goto end
		}
		err = d.succeed(ctx, both[1], old...)
		goto end
	}
	all = termKey{language: old[0].language, taxonomy: old[0].taxonomy}
	d.heirs[old[0].termKey] = all
	d.leaving = append(d.leaving, old[0].termKey)
	if old[0].page != "" {
		err = d.dropPage(ctx, old[0])
	}
end:
	return err
}

// taxonomyPage finds or makes the page of a whole taxonomy.
func (d *draft) taxonomyPage(ctx context.Context, key termKey) (err error) {
	var file sitefiles.Path
	var ok bool
	var name = key.taxonomy

	err = eachRow(ctx, d.tx, `SELECT path FROM pages WHERE kind = ? AND language = ? AND section = ? COLLATE NOCASE`, func(scan scanFunc) error {
		return scan(&file)
	}, KindTaxonomy, key.language, key.taxonomy)
	if err != nil || file != "" {
		goto end
	}
	file, ok = d.newPage(key)
	if !ok {
		file = ""
		goto end
	}
	if d.now != nil && d.now.taxonomies[key].Title != "" {
		name = d.now.taxonomies[key].Title
	}
	err = d.create(ctx, file, sitefiles.Content{})
	if err != nil {
		goto end
	}
	err = d.change(ctx, file, func(doc *frontmatter.Doc) error {
		return doc.Set(titleKey, frontmatter.StringValue(name))
	})
end:
	if file != "" {
		d.pages[key] = file
	}
	return err
}

func (e MoveTerms) draw(ctx context.Context, d *draft) (err error) {
	var old []*term
	var pages []pageRef
	var language = strings.ToLower(e.Language)

	from, fromExists := d.config.Taxonomy(language, e.From)
	to, toExists := d.config.Taxonomy(language, e.To)
	switch {
	case !fromExists:
		err = NewErr(ErrNoTaxonomy, "taxonomy", e.From, "language", language)
	case !toExists:
		err = NewErr(ErrNoTaxonomy, "taxonomy", e.To, "language", language)
	case from.Name == to.Name:
		err = NewErr(ErrInvalidEdit, "reason", "both taxonomies are the same")
	}
	if err != nil {
		goto end
	}
	old, err = d.toMove(e.Terms, language, from.Name)
	if err != nil {
		goto end
	}
	d.summary = "Move " + quoted(old) + " from " + from.Name + " to " + to.Name
	if len(old) > 3 {
		d.summary = "Move " + strconv.Itoa(len(old)) + " terms from " + from.Name + " to " + to.Name
	}
	pages, err = d.pagesWith(ctx, old)
	if err != nil {
		goto end
	}
	for _, page := range pages {
		err = d.moveOnPage(ctx, page, old, to.Name)
		if err != nil {
			goto end
		}
	}
	for _, t := range old {
		d.swapped(t)
		err = d.succeed(ctx, d.moved(t, to.Name), t)
		if err != nil {
			goto end
		}
	}
end:
	return err
}

// toMove returns the terms to move: those asked for, or all of a taxonomy.
func (d *draft) toMove(ids []int64, language, taxonomy string) (terms []*term, err error) {
	if len(ids) > 0 {
		terms, err = d.pick(ids...)
		if err == nil && (terms[0].language != language || terms[0].taxonomy != taxonomy) {
			err = NewErr(ErrMixedTerms, "term", terms[0].id, "taxonomy", taxonomy, "language", language)
		}
		goto end
	}
	for _, t := range d.terms {
		if t.language == language && t.taxonomy == taxonomy {
			terms = append(terms, t)
		}
	}
	slices.SortFunc(terms, func(a, b *term) int { return strings.Compare(a.slug, b.slug) })
	if len(terms) == 0 {
		err = NewErr(ErrNothingToChange)
	}
end:
	return terms, err
}

// moved returns the term that one becomes in another taxonomy.
func (d *draft) moved(t *term, taxonomy string) (heir *term) {
	var exists bool

	key := termKey{t.language, taxonomy, t.slug}
	heir, exists = d.terms[key]
	if !exists {
		heir = &term{termKey: key, name: d.shownName(t), label: t.label}
	}
	return heir
}

func (d *draft) moveOnPage(ctx context.Context, page pageRef, old []*term, taxonomy string) (err error) {
	var leaving []string

	err = d.relabel(ctx, page.path, old[0].taxonomy, func(label, slug string) []string {
		if !slices.ContainsFunc(old, func(t *term) bool { return t.slug == slug }) {
			return []string{label}
		}
		heir, exists := d.terms[termKey{page.language, taxonomy, slug}]
		if exists {
			label = heir.label
		}
		leaving = append(leaving, label)
		return nil
	})
	if err != nil {
		goto end
	}
	err = d.addTerms(ctx, page.path, taxonomy, leaving)
end:
	return err
}

// addTerms adds labels at the end of a page's list.
func (d *draft) addTerms(ctx context.Context, page sitefiles.Path, taxonomy string, more []string) error {
	return d.change(ctx, page, func(doc *frontmatter.Doc) error {
		now := doc.Get(taxonomy)
		old, isTerms := termLabels(now)
		if !isTerms {
			return NewErr(ErrInvalidEdit, "reason", "what the page has there is not a list of terms", "key", taxonomy)
		}
		labels := old
		for _, label := range more {
			labels = addLabel(labels, label)
		}
		if len(labels) == len(old) {
			return nil
		}
		return doc.Set(taxonomy, writeTerms(labels, listOf(now)))
	})
}

// listOf returns a lone term as a list, since one is added to it. An absent
// key becomes a list too.
func listOf(v frontmatter.Value) frontmatter.Value {
	_, isList := v.Items()
	if !isList {
		v = "[" + v + "]"
	}
	if v == frontmatter.Absent {
		v = "[]"
	}
	return v
}

// movingKeys are the front matter keys that the address of a page can depend
// on, whatever the site.
var movingKeys = []string{"url", "slug", "date"}

func (e EditPages) draw(ctx context.Context, d *draft) (err error) {
	var removed []*term
	var page pageRef

	for _, id := range e.RemoveTerms {
		var one []*term
		one, err = d.pick(id)
		if err != nil {
			goto end
		}
		removed = append(removed, one[0])
	}
	for i, id := range e.Pages {
		if slices.Contains(e.Pages[:i], id) {
			continue
		}
		page, err = d.page(ctx, id)
		if err != nil {
			goto end
		}
		err = e.drawPage(ctx, d, page, removed)
		if err != nil {
			err = WithErr(err, "path", page.path)
			goto end
		}
	}
	d.summary = "Edit " + strconv.Itoa(len(d.edits())) + " files"
end:
	return err
}

func (d *draft) page(ctx context.Context, id int64) (page pageRef, err error) {
	err = eachRow(ctx, d.tx, `SELECT id, path, language FROM pages WHERE id = ?`, func(scan scanFunc) error {
		return scan(&page.id, &page.path, &page.language)
	}, id)
	if err == nil && page.id == 0 {
		err = NewErr(ErrNoPage, "page", id)
	}
	return page, err
}

func (e EditPages) drawPage(ctx context.Context, d *draft, page pageRef, removed []*term) (err error) {
	for _, taxonomy := range slices.Sorted(maps.Keys(e.AddTerms)) {
		var labels []string
		found, exists := d.config.Taxonomy(page.language, taxonomy)
		if !exists {
			err = NewErr(ErrNoTaxonomy, "taxonomy", taxonomy, "language", page.language)
			goto end
		}
		for _, name := range e.AddTerms[taxonomy] {
			var t *term
			t, err = d.named(page.language, found.Name, name)
			if err != nil {
				goto end
			}
			if t.id == 0 {
				err = d.needPage(ctx, t)
			}
			if err != nil {
				goto end
			}
			labels = append(labels, d.newLabel(t))
		}
		err = d.addTerms(ctx, page.path, found.Name, labels)
		if err != nil {
			goto end
		}
	}
	for _, t := range removed {
		if t.language != page.language {
			continue
		}
		err = d.relabel(ctx, page.path, t.taxonomy, func(label, slug string) (labels []string) {
			if slug != t.slug {
				labels = []string{label}
			}
			return labels
		})
		if err != nil {
			goto end
		}
	}
	err = d.change(ctx, page.path, func(doc *frontmatter.Doc) error { return e.setKeys(d, page, doc) })
end:
	return err
}

func (e EditPages) setKeys(d *draft, page pageRef, doc *frontmatter.Doc) (err error) {
	set := maps.Clone(e.Set)
	if set == nil {
		set = map[string]frontmatter.Value{}
	}
	for _, key := range e.Unset {
		set[key] = frontmatter.Absent
	}
	for _, key := range slices.Sorted(maps.Keys(set)) {
		_, isTaxonomy := d.config.Taxonomy(page.language, key)
		if isTaxonomy || strings.EqualFold(key, archivedKey) {
			err = NewErr(ErrInvalidEdit, "key", key, "reason", "terms and archived are set in their own way")
			goto end
		}
		if containsFold(movingKeys, key) && !doc.Get(key).Equal(set[key]) {
			d.warn(WarnPageMayMove, "The address of the page can depend on "+strings.ToLower(key)+", and Hugo could not be asked. No redirect is made.", page.path)
		}
		err = doc.Set(key, set[key])
		if err != nil {
			goto end
		}
	}
	if e.Archived == nil {
		goto end
	}
	switch {
	case *e.Archived:
		err = doc.Set(archivedKey, yes)
	case doc.Get(archivedKey).Equal(yes):
		err = doc.Set(archivedKey, frontmatter.Absent)
	}
end:
	return err
}

func (DatabaseEdits) draw(ctx context.Context, d *draft) (err error) {
	var plan *Plan
	var t, heir *term
	var labels []relabeled

	plan, err = makePlan(ctx, d.store, d.tx)
	if err != nil {
		goto end
	}
	err = d.take(plan)
	if err != nil {
		goto end
	}
	labels = plan.relabeled
	for _, r := range labels {
		// The database has the new label, and this is about the old one.
		t = d.terms[r.termKey]
		if t.page == "" {
			t.name = cmp.Or(r.was, t.slug)
		}
		t.label = cmp.Or(r.was, t.name)
	}
	for _, r := range labels {
		t = d.terms[r.termKey]
		heir, err = d.named(r.language, r.taxonomy, r.label)
		if err != nil {
			goto end
		}
		if slices.ContainsFunc(labels, func(o relabeled) bool { return o.termKey == heir.termKey && heir != t }) {
			err = NewErr(ErrInvalidEdit, "term", t.slug, "reason", "it gets the name of a term that is renamed itself; do one after the other")
			goto end
		}
		err = d.rename(ctx, t, heir, r.label)
		if err != nil {
			goto end
		}
	}
	for _, key := range plan.inserted {
		err = d.needPage(ctx, d.terms[key])
		if err != nil {
			goto end
		}
	}
	d.summary = "Save the edits made in the database, in " + strconv.Itoa(len(d.edits())) + " files"
end:
	return err
}

func (e UndoChange) draw(ctx context.Context, d *draft) (err error) {
	var p *planner
	var batch sitefiles.Batch

	p, batch, err = planUndo(ctx, d.store, d.config, d.tx, e.Change, UndoRequest{})
	if err != nil {
		goto end
	}
	err = d.take(p.plan)
	d.settled, d.summary, d.undoes, d.keepURLs = true, batch.Message, batch.Undoes, e.KeepURLs
end:
	return err
}
