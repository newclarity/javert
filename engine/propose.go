package engine

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/internal/glob"
	"github.com/newclarity/javert/pagelinks"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls"
)

// addresses holds Hugo's answer.
type addresses struct {
	terms, taxonomies map[termKey]siteurls.Page
	// pages counts the pages at each address.
	pages map[string]int
	homes map[string]string
	all   []siteurls.Page
}

// pagesAfter asks Hugo what pages there are after some edits.
func (s *Site) pagesAfter(ctx context.Context, edits []sitefiles.Edit) (pages []siteurls.Page, err error) {
	if s.urls == nil {
		err = NewErr(siteurls.ErrUnknown, "reason", "the site was opened without a way to ask Hugo")
		goto end
	}
	pages, err = s.urls.PagesAfter(ctx, edits)
end:
	return pages, err
}

func (s *Site) addressesAfter(ctx context.Context, edits []sitefiles.Edit) (a *addresses, err error) {
	var pages []siteurls.Page

	pages, err = s.pagesAfter(ctx, edits)
	if err != nil {
		goto end
	}
	a = &addresses{terms: map[termKey]siteurls.Page{}, taxonomies: map[termKey]siteurls.Page{}, pages: map[string]int{}, homes: map[string]string{}, all: pages}
	for _, p := range pages {
		key := termKey{language: strings.ToLower(p.Language), taxonomy: strings.ToLower(p.Taxonomy)}
		a.homes[key.language] = p.Home
		if p.URL != "" && p.Unbuilt != siteurls.LinkOnly {
			a.pages[p.URL]++
		}
		switch p.Kind {
		case KindTerm:
			key.slug = TermSlug(p.Term)
			a.terms[key] = p
		case KindTaxonomy:
			a.taxonomies[key] = p
		}
	}
end:
	return a, err
}

// of returns the page of a term, or of a taxonomy if key has no slug.
func (a *addresses) of(key termKey) (p siteurls.Page) {
	p = a.terms[key]
	if key.slug == "" {
		p = a.taxonomies[key]
	}
	return p
}

// Propose works out an edit. The site's files are looked at first, and loaded
// again if they changed. The database may not hold unsaved edits.
//
// Hugo is asked twice, and may build the site twice, which takes a while, so
// others can use the database meanwhile. If the site changes in that time, the
// error is ErrStale.
func (s *Site) Propose(ctx context.Context, edit Edit, opts ProposeOptions) (p *Proposal, err error) {
	return s.propose(ctx, edit, opts, func(*sql.Tx, *Proposal) error { return nil })
}

// propose is Propose, with something to do with the result while nobody else
// can change the site.
func (s *Site) propose(ctx context.Context, edit Edit, opts ProposeOptions, keep func(tx *sql.Tx, p *Proposal) error) (p *Proposal, err error) {
	var d *draft
	var _, isUndo = edit.(UndoChange)
	var before, after *addresses
	var seen string
	var hugoErr error
	// needed reports whether the edit cannot go on without Hugo's answers.
	var needed = !opts.NoRedirects
	var pages, isPages = edit.(EditPages)
	var onlyPages = isPages && len(pages.RemoveTerms) == 0
	var trial bool

	if !isUndo {
		before, hugoErr = s.addressesAfter(ctx, nil)
	}
	if hugoErr != nil && needed && !onlyPages {
		err = NewErr(ErrURLsUnknown, hugoErr)
		goto end
	}
	err = s.inTx(ctx, func(tx *sql.Tx) (err error) {
		d, seen, err = s.begin(ctx, tx, edit)
		if err != nil {
			goto end
		}
		d.now = before
		err = edit.draw(ctx, d)
		if err != nil {
			goto end
		}
		err = d.changeData(ctx)
		if err != nil {
			goto end
		}
		for _, heir := range d.heirs {
			if heir.slug == "" && !opts.NoRedirects {
				err = d.taxonomyPage(ctx, heir)
			}
			if err != nil {
				goto end
			}
		}
		if onlyPages && needed {
			// As with a save, Hugo matters only if a URL can change. Taking a term
			// off its last page can make the term's own page go away.
			needed, err = canMove(ctx, tx, d.edits())
		}
	end:
		return err
	})
	if err != nil {
		goto end
	}
	if hugoErr != nil && needed {
		err = NewErr(ErrURLsUnknown, hugoErr)
		goto end
	}
	if len(d.edits()) == 0 {
		err = NewErr(ErrNothingToChange)
		goto end
	}
	if before != nil {
		after, hugoErr = s.addressesAfter(ctx, d.edits())
	}
	if hugoErr != nil && needed {
		err = NewErr(ErrURLsUnknown, hugoErr)
		goto end
	}
	p = &Proposal{Kind: edit.Kind(), madeFrom: seen}
	err = s.inTx(ctx, func(tx *sql.Tx) (err error) {
		var now string
		now, _, err = s.fingerprint(ctx, tx)
		if err != nil {
			goto end
		}
		if now != seen {
			err = NewErr(ErrStale)
			goto end
		}
		d.tx = tx
		switch {
		case d.settled:
		case before == nil || after == nil:
			d.warn(WarnAddressesUnknown, "Hugo could not be asked for the addresses, so links were not changed.", "")
		default:
			err = d.readdress(ctx, before, after, opts, p)
		}
		if err != nil {
			goto end
		}
		p.Summary, p.undoes = d.summary, d.undoes
		err = s.settleProposal(ctx, d, before, after, opts, p)
		if err != nil {
			goto end
		}
		if before != nil && after != nil {
			d.warnOfLost(before, after, p.Redirects)
		}
		p.Warnings = d.warnings
		p.Files, err = describe(ctx, tx, p.edits)
		if err != nil {
			goto end
		}
		err = s.checkTakeDowns(ctx, tx, p.edits, p.urls, opts.By, opts.Reason, opts.Override)
		if err != nil {
			goto end
		}
		trial, err = s.wantsTrial(ctx, edit, before, after)
		if err == nil && !trial {
			err = keep(tx, p)
		}
	end:
		return err
	})
	if err == nil && trial {
		err = s.tryOut(ctx, d, before, after, p)
		if err == nil {
			err = s.keepUnchanged(ctx, p, keep)
		}
	}
	if err != nil {
		p = nil
	}
end:
	return p, err
}

// canMove reports whether edits change front matter that the URL of a page can
// depend on.
func canMove(ctx context.Context, q querier, edits []sitefiles.Edit) (can bool, err error) {
	var files []sitefiles.Path

	files, _, err = urlCandidates(ctx, q, edits, false)
	return len(files) > 0, err
}

// settleProposal looks at the URLs of the pages that the draft changes. The
// old ones redirect, unless opts say otherwise, but an undo only makes the
// redirects that it was asked for.
func (s *Site) settleProposal(ctx context.Context, d *draft, before, after *addresses, opts ProposeOptions, p *Proposal) (err error) {
	var plan = &Plan{edits: d.edits()}
	var redirects []Redirect
	var w = urlWishes{keep: !opts.NoRedirects, always: true, noTerms: true, excused: opts.Override.counts(opts.By, opts.Reason)}

	if before != nil && after != nil {
		w.before, w.after = before.all, after.all
	}
	if d.undoes != "" {
		w.keep, w.always, w.noTerms = d.keepURLs, false, false
		redirects, err = s.settleUndo(ctx, d.tx, plan, d.undoes, w)
	} else {
		redirects, err = s.settlePlan(ctx, d.tx, plan, w)
	}
	if err != nil {
		goto end
	}
	p.edits, p.urls = plan.edits, plan.urls
	for _, r := range redirects {
		if !slices.Contains(p.Redirects, r) {
			p.Redirects = append(p.Redirects, r)
		}
	}
	if before != nil && after != nil {
		// Whether the page moves is known now.
		d.warnings = slices.DeleteFunc(d.warnings, func(w Warning) bool { return w.Code == WarnPageMayMove })
	}
	err = d.warnOfLinks(ctx, plan)
end:
	return err
}

// warnOfLinks says which pages link to a URL that changes. The links stay, as
// a redirect is enough for readers.
func (d *draft) warnOfLinks(ctx context.Context, plan *Plan) (err error) {
	var baseURL string
	var moves []pagelinks.Move
	var rewriter *pagelinks.Rewriter
	var files []sitefiles.Path

	for _, u := range plan.urls {
		if u.To != "" {
			moves = append(moves, pagelinks.Move{From: u.From, To: u.To})
		}
	}
	if len(moves) == 0 {
		goto end
	}
	err = d.tx.QueryRowContext(ctx, `SELECT base_url FROM site`).Scan(&baseURL)
	if err != nil {
		goto end
	}
	rewriter = pagelinks.NewRewriter(baseURL, "/", moves)
	err = eachRow(ctx, d.tx, `SELECT path FROM pages ORDER BY path`, func(scan scanFunc) error {
		var file sitefiles.Path
		err := scan(&file)
		files = append(files, file)
		return err
	})
	if err != nil {
		goto end
	}
	for _, file := range files {
		var now sitefiles.Content
		var doc *frontmatter.Doc
		i := slices.IndexFunc(plan.edits, func(e sitefiles.Edit) bool { return e.Path == file })
		if i >= 0 {
			now = plan.edits[i].After
		} else {
			now, err = read(ctx, d.store, file)
		}
		if err != nil {
			goto end
		}
		if !now.Exists {
			continue
		}
		doc, err = frontmatter.Parse(now.Data)
		if err != nil {
			goto end
		}
		result := rewriter.Rewrite(doc.Body(), pagelinks.MarkupOf(string(file)))
		if result.Changed > 0 || len(result.Unsure) > 0 {
			d.warn(WarnLinksLeft, "The page links to a URL that changes. The link stays as it is.", file)
		}
	}
end:
	return err
}

// begin starts a draft on the site's files as they are now.
func (s *Site) begin(ctx context.Context, tx *sql.Tx, edit Edit) (d *draft, seen string, err error) {
	var revision, loaded Revision
	var _, isUnsaved = edit.(DatabaseEdits)

	if !isUnsaved {
		err = s.checkSaved(ctx, tx)
	}
	if err != nil {
		goto end
	}
	seen, revision, err = s.fingerprint(ctx, tx)
	if err != nil {
		goto end
	}
	loaded, err = readRevision(ctx, tx)
	if err != nil {
		goto end
	}
	if loaded != revision && !isUnsaved {
		err = s.rebuild(ctx, tx)
		if err != nil {
			goto end
		}
	}
	d = &draft{store: s.store, tx: tx, files: map[sitefiles.Path]*sitefiles.Edit{}, heirs: map[termKey]termKey{}}
	d.config, err = hugoconf.Load(ctx, s.store, s.environment)
	if err != nil {
		goto end
	}
	if loaded != revision && isUnsaved {
		d.warn(WarnFilesChanged, "Files changed since they were loaded. Your edits are merged with that, but pages that are new are not looked at.", "")
	}
	err = d.readTerms(ctx)
end:
	return d, seen, err
}

// fingerprint identifies everything that an edit is worked out from: the
// site's content, Hugo config and settings as the files are now, and unsaved
// edits in the database. revision leaves the edits out.
func (s *Site) fingerprint(ctx context.Context, tx *sql.Tx) (seen string, revision Revision, err error) {
	var l *loader
	var settings Settings
	var plan *Plan
	var sum = sha256.New()

	l = &loader{store: s.store, loaded: map[sitefiles.Path]bool{}}
	l.config, err = hugoconf.Load(ctx, s.store, s.environment)
	if err != nil {
		goto end
	}
	settings, err = loadSettings(ctx, s.store)
	if err != nil {
		goto end
	}
	l.ignore = glob.Compile(settings.Ignore)
	err = l.look(ctx, settings.DataFiles)
	if err != nil {
		goto end
	}
	err = l.countRules(ctx, s.environment)
	if err != nil {
		goto end
	}
	revision = l.revision()
	sum.Write([]byte(revision))
	plan, err = makePlan(ctx, s.store, tx)
	if err != nil {
		goto end
	}
	for _, e := range plan.edits {
		sum.Write([]byte("\n" + string(e.Path) + " " + string(e.Before.Version()) + " " + string(e.After.Version())))
	}
	for _, r := range plan.relabeled {
		sum.Write([]byte("\n" + r.language + " " + r.taxonomy + " " + r.slug + " " + r.label))
	}
	for _, key := range plan.inserted {
		sum.Write([]byte("\n" + key.language + " " + key.taxonomy + " " + key.slug))
	}
	seen = hex.EncodeToString(sum.Sum(nil))
end:
	if err != nil {
		err = NewErr(ErrLoading, err)
	}
	return seen, revision, err
}

// readdress deals with the addresses that the draft changes: it adds aliases
// to the pages that take over, and changes the links in all pages.
func (d *draft) readdress(ctx context.Context, before, after *addresses, opts ProposeOptions, p *Proposal) (err error) {
	var moves = map[string][]pagelinks.Move{}
	var settled = map[string]bool{}

	// A term that stays can get another address too, with its page or title.
	for key := range before.terms {
		_, leaves := d.heirs[key]
		if !leaves && before.of(key).URL != after.of(key).URL && after.of(key).URL != "" {
			d.heirs[key] = key
			d.leaving = append(d.leaving, key)
		}
	}
	slices.SortStableFunc(d.leaving, func(a, b termKey) int {
		return strings.Compare(a.language+a.taxonomy, b.language+b.taxonomy)
	})
	for _, key := range d.leaving {
		heir := d.heirs[key]
		from, to := before.of(key).URL, after.of(heir).URL
		if from == "" || from == to {
			continue
		}
		settled[from] = true
		if after.pages[from] > 0 {
			d.warn(WarnSharedAddress, "Another page has the address "+from+" too, so it does not lead to "+to+".", "")
			continue
		}
		if to == "" {
			d.gone(from, "Nothing will be at "+from+".", "")
			continue
		}
		moves[key.language] = append(moves[key.language], pagelinks.Move{From: from, To: to})
		if opts.NoRedirects {
			d.gone(from, "Nothing will be at "+from+".", "")
			continue
		}
		err = d.addAlias(ctx, heir, from, after.homes[key.language])
		if err != nil {
			goto end
		}
		p.Redirects = append(p.Redirects, Redirect{From: from, To: to})
	}
	err = d.keepAliases(ctx, before, after, opts)
	if err != nil {
		goto end
	}
	err = d.keepMoved(ctx, before, after, opts, p)
	if err != nil {
		goto end
	}
	for key, page := range before.terms {
		if page.URL != "" && after.pages[page.URL] == 0 && !settled[page.URL] {
			d.gone(page.URL, "Nothing will be at "+page.URL+", as no page has "+key.slug+" any more.", "")
		}
	}
	for key := range after.terms {
		address := after.of(key).URL
		_, wasThere := before.terms[key]
		if !wasThere && address != "" && after.pages[address] > 1 {
			d.warn(WarnSharedAddress, "Several pages have the address "+address+", and Hugo publishes only one of them.", "")
		}
	}
	slices.SortFunc(d.warnings, func(a, b Warning) int {
		return strings.Compare(a.Code+string(a.Path)+a.Message, b.Code+string(b.Path)+b.Message)
	})
	err = d.relink(ctx, after.homes, moves)
end:
	return err
}

// aliasFor returns what to write for an address. Hugo puts the language's home
// in front of it, and wants it without escapes.
func aliasFor(address, home string) (alias string, ok bool) {
	rest, ok := strings.CutPrefix(address, home)
	alias, err := url.PathUnescape("/" + rest)
	return alias, ok && err == nil
}

func (d *draft) addAlias(ctx context.Context, heir termKey, address, home string) (err error) {
	file, exists := d.pages[heir]
	alias, ok := aliasFor(address, home)
	if !exists || !ok {
		err = NewErr(ErrNoRedirect, "address", address, "term", heir.slug)
		goto end
	}
	err = d.changeAliases(ctx, file, func(aliases []string) []string { return append(aliases, alias) })
end:
	return err
}

// changeAliases edits the aliases of a page, and keeps each once.
func (d *draft) changeAliases(ctx context.Context, file sitefiles.Path, do func(aliases []string) []string) error {
	return d.change(ctx, file, func(doc *frontmatter.Doc) error { return editAliases(doc, do) })
}

func editAliases(doc *frontmatter.Doc, do func(aliases []string) []string) (err error) {
	var kept []string

	old, isTexts := doc.Get(aliasesKey).Texts()
	if !isTexts {
		err = NewErr(ErrInvalidEdit, "key", aliasesKey, "reason", "it is not a list of texts")
		goto end
	}
	for _, alias := range do(slices.Clone(old)) {
		if !slices.ContainsFunc(kept, func(k string) bool { return sameAlias(k, alias) }) {
			kept = append(kept, alias)
		}
	}
	switch {
	case slices.Equal(kept, old):
	case len(kept) == 0:
		err = doc.Set(aliasesKey, frontmatter.Absent)
	default:
		err = doc.Set(aliasesKey, frontmatter.ListValue(kept))
	}
end:
	return err
}

func sameAlias(a, b string) bool {
	return strings.EqualFold(strings.Trim(a, "/"), strings.Trim(b, "/"))
}

// keepAliases hands the older aliases of terms that go away to their heirs,
// and drops those that are at the address of a page now, since Hugo would
// write one over the other.
func (d *draft) keepAliases(ctx context.Context, before, after *addresses, opts ProposeOptions) (err error) {
	for _, key := range d.leaving {
		var old []string
		heir := d.heirs[key]
		home := after.homes[key.language]
		t := d.terms[key]
		if heir == key || t == nil || t.page == "" || d.pages[heir] == "" {
			continue
		}
		old, err = d.aliasesBefore(ctx, t.page)
		if err != nil {
			goto end
		}
		for i, alias := range old {
			if !strings.HasPrefix(alias, "/") {
				// It counts from the folder above the page, which changes.
				full, _ := aliasFor(before.of(key).URL, home)
				old[i] = path.Join(path.Dir(strings.TrimSuffix(full, "/")), alias) + "/"
			}
		}
		if opts.NoRedirects && len(old) > 0 && !d.inherits(heir, t) {
			d.warn(WarnAddressGone, "The page of the term has aliases, and they go away with it.", t.page)
			continue
		}
		err = d.changeAliases(ctx, d.pages[heir], func(aliases []string) []string {
			// Those that came with the page are written in full now.
			own := slices.DeleteFunc(aliases, func(a string) bool { return !strings.HasPrefix(a, "/") && d.inherits(heir, t) })
			mine, _ := aliasFor(before.of(key).URL, home)
			at := slices.IndexFunc(own, func(a string) bool { return sameAlias(a, mine) })
			if at < 0 {
				at = len(own)
			}
			// The oldest first.
			joined := slices.Insert(own, at, old...)
			return slices.DeleteFunc(joined, func(a string) bool {
				address := home + strings.TrimPrefix((&url.URL{Path: a}).EscapedPath(), "/")
				return after.pages[strings.TrimSuffix(address, "/")+"/"] > 0
			})
		})
		if err != nil {
			goto end
		}
	}
end:
	return err
}

// inherits reports whether a term got the page of the one it replaces.
func (d *draft) inherits(heir termKey, old *term) bool {
	t := d.terms[heir]
	return (t == nil || t.page == "") && path.Base(string(d.pages[heir])) == path.Base(string(old.page))
}

func (d *draft) aliasesBefore(ctx context.Context, file sitefiles.Path) (aliases []string, err error) {
	var e *sitefiles.Edit
	var doc *frontmatter.Doc

	e, err = d.file(ctx, file)
	if err != nil {
		goto end
	}
	doc, err = frontmatter.Parse(e.Before.Data)
	if err != nil {
		goto end
	}
	aliases, _ = doc.Get(aliasesKey).Texts()
end:
	return aliases, err
}

// relink changes the links to addresses that move, in the pages of every
// language. After a removal it only says which pages have such links.
func (d *draft) relink(ctx context.Context, homes map[string]string, moves map[string][]pagelinks.Move) (err error) {
	var baseURL string
	var pages []sitefiles.Path
	var rewriters []*pagelinks.Rewriter

	err = d.tx.QueryRowContext(ctx, `SELECT base_url FROM site`).Scan(&baseURL)
	if err != nil {
		goto end
	}
	for language, list := range moves {
		rewriters = append(rewriters, pagelinks.NewRewriter(baseURL, homes[language], list))
	}
	if len(rewriters) == 0 {
		goto end
	}
	err = eachRow(ctx, d.tx, `SELECT path FROM pages ORDER BY path`, func(scan scanFunc) error {
		var file sitefiles.Path
		err := scan(&file)
		pages = append(pages, file)
		return err
	})
	if err != nil {
		goto end
	}
	for _, file := range d.pages {
		if !slices.Contains(pages, file) {
			pages = append(pages, file)
		}
	}
	for _, file := range pages {
		err = d.relinkFile(ctx, file, rewriters)
		if err != nil {
			goto end
		}
	}
end:
	return err
}

func (d *draft) relinkFile(ctx context.Context, file sitefiles.Path, rewriters []*pagelinks.Rewriter) (err error) {
	var e *sitefiles.Edit

	e, err = d.file(ctx, file)
	if err != nil || !e.After.Exists {
		goto end
	}
	err = d.change(ctx, file, func(doc *frontmatter.Doc) error {
		for _, r := range rewriters {
			result := r.Rewrite(doc.Body(), pagelinks.MarkupOf(string(file)))
			for _, address := range result.Unsure {
				d.warn(WarnLinksLeft, "The page mentions "+address+" in a way that cannot be changed safely.", file)
			}
			if result.Changed == 0 {
				continue
			}
			if d.removal {
				d.warn(WarnLinksLeft, "The page links to the address of the removed term.", file)
				continue
			}
			doc.SetBody(result.Text)
		}
		return nil
	})
end:
	return err
}

// describe says what the edits do to each file.
func describe(ctx context.Context, q querier, edits []sitefiles.Edit) (files []ProposedFile, err error) {
	var pages = map[sitefiles.Path]int64{}
	var terms = map[sitefiles.Path]int64{}
	var f ProposedFile

	err = eachRow(ctx, q, `SELECT p.path, p.id, coalesce(t.id, 0) FROM pages p LEFT JOIN terms t ON t.page_id = p.id`, func(scan scanFunc) error {
		var file sitefiles.Path
		var page, term int64
		err := scan(&file, &page, &term)
		pages[file], terms[file] = page, term
		return err
	})
	if err != nil {
		goto end
	}
	for _, e := range edits {
		f, err = describeFile(e)
		if err != nil {
			goto end
		}
		f.Term = terms[e.Path]
		if f.Term == 0 {
			f.Page = pages[e.Path]
		}
		files = append(files, f)
	}
end:
	return files, err
}

func describeFile(e sitefiles.Edit) (f ProposedFile, err error) {
	var docs [2]*frontmatter.Doc

	f = ProposedFile{Path: e.Path, Action: FileChanged}
	switch {
	case !e.Before.Exists:
		f.Action = FileCreated
	case !e.After.Exists:
		f.Action = FileDeleted
	}
	if !isContent(e.Path) {
		goto end
	}
	for i, c := range []sitefiles.Content{e.Before, e.After} {
		docs[i], err = frontmatter.Parse(c.Data)
		if err != nil {
			err = WithErr(err, "path", e.Path)
			goto end
		}
	}
	for _, key := range append(docs[0].Keys(), docs[1].Keys()...) {
		before, after := docs[0].Get(key), docs[1].Get(key)
		known := slices.ContainsFunc(f.Keys, func(k KeyChange) bool { return strings.EqualFold(k.Key, key) })
		if !known && !before.Equal(after) {
			f.Keys = append(f.Keys, KeyChange{Key: key, Before: before, After: after})
		}
	}
	f.TextChanged = docs[0].Body() != docs[1].Body()
end:
	return f, err
}
