package engine

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls"
)

const cascadeKey = "cascade"

// harmlessKeys are front matter keys that no page's URL depends on. With any
// other one Hugo is asked, as a site can have its dates in keys of its own.
var harmlessKeys = []string{draftKey, archivedKey, aliasesKey, "description", "summary", "keywords", "weight", "linktitle", "images", "videos", "audio"}

// URLChange is what a change does to the URL of a page that was published, or
// may have been. A URL is a path as Hugo writes it.
type URLChange struct {
	Path sitefiles.Path `json:"path"`
	// From is the page's URL now, and To the one after the change. To is "" if
	// Hugo would leave the page out of the site.
	From string `json:"from"`
	To   string `json:"to,omitempty"`
	// Unbuilt is why Hugo would, or "".
	Unbuilt siteurls.Unbuilt `json:"unbuilt,omitempty"`
	// Redirected reports whether From will lead to the page.
	Redirected bool `json:"-"`
	// Publication is what is known about when the page was published.
	Publication Publication `json:"-"`
	// Err is why the change needs a redirect or an Override, as in Refusal, or
	// nil.
	Err error `json:"-"`
}

// PreviewURLs tells what a save would do to the URLs of pages that are live,
// and saves nothing. With Request.KeepURLs it also tells whether the redirects
// can be made. Pages that were never published are left out, as are those that
// the change deletes or makes drafts. It takes as long as Hugo does, unless
// nothing changes that a URL can depend on.
func (s *Site) PreviewURLs(ctx context.Context, r Request) (changes []URLChange, err error) {
	var preview = errors.New("only a preview")

	err = s.inTx(ctx, func(tx *sql.Tx) (err error) {
		var plan *Plan
		var settings Settings

		plan, err = s.planRequest(ctx, tx, r)
		if err == nil {
			err = plan.err()
		}
		if err == nil {
			settings, err = loadSettings(ctx, s.store)
		}
		if err != nil {
			goto end
		}
		_, changes, err = s.settleURLs(ctx, tx, plan.edits, urlWishes{keep: r.KeepURLs, always: true})
		if err != nil {
			goto end
		}
		for i, c := range changes {
			if !c.Redirected {
				changes[i].Err = c.mayHappen(time.Now(), settings.publishGrace())
			}
		}
		// Nothing of this may stay in the database.
		err = preview
	end:
		return err
	})
	if errors.Is(err, preview) {
		err = nil
	}
	return changes, err
}

// mayHappen returns why a URL has to stay, or nil.
func (c URLChange) mayHappen(now time.Time, grace time.Duration) (err error) {
	err = c.Publication.mayEnd(now, grace)
	if err != nil && c.To != "" {
		err = ErrURLChange
	}
	return err
}

// urlWishes says how to look at the URLs that a change breaks.
type urlWishes struct {
	// keep adds a redirect wherever a URL moves.
	keep bool
	// always asks Hugo even if the change is allowed whatever the answer is.
	always bool
	// noTerms leaves out the pages of terms and taxonomies, which a plan deals
	// with by itself.
	noTerms bool
	// excused has the pages that an Override names, if it counts.
	excused []sitefiles.Path
	// undone is when the change was saved that is taken back now, or zero.
	undone time.Time
	// before and after are Hugo's answers, if they are known.
	before, after []siteurls.Page
}

// settleURLs finds out what edits do to the URLs of published pages. The new
// edits have the redirects that were asked for.
func (s *Site) settleURLs(ctx context.Context, q querier, edits []sitefiles.Edit, w urlWishes) (settled []sitefiles.Edit, changes []URLChange, err error) {
	var candidates []sitefiles.Path
	var wide bool
	var settings Settings
	var m *moves
	var mustStay func(file sitefiles.Path) bool

	settled = edits
	if s.urls == nil {
		goto end
	}
	candidates, wide, err = urlCandidates(ctx, q, edits, w.noTerms)
	if err != nil || len(candidates) == 0 {
		goto end
	}
	settings, err = loadSettings(ctx, s.store)
	if err != nil {
		goto end
	}
	if !w.keep && !w.undone.IsZero() && time.Since(w.undone) <= settings.publishGrace() {
		// What the undone change put online has not been there for long, and
		// what was there before comes back.
		goto end
	}
	m = &moves{site: s, q: q, edits: slices.Clone(edits), wishes: w}
	mustStay = func(file sitefiles.Path) bool {
		return m.published[file].mayEnd(time.Now(), settings.publishGrace()) != nil && !slices.Contains(w.excused, file)
	}
	if !wide {
		err = m.learnPublications(ctx, candidates)
		if err != nil {
			goto end
		}
		candidates = slices.DeleteFunc(candidates, func(file sitefiles.Path) bool {
			return m.published[file].State == NeverPublished || !w.keep && !w.always && !mustStay(file)
		})
		if len(candidates) == 0 {
			goto end
		}
	}
	err = m.ask(ctx)
	if err != nil {
		if !wide && !w.keep && !slices.ContainsFunc(candidates, mustStay) {
			// It is allowed, whatever Hugo would say.
			err = nil
			goto end
		}
		err = NewErr(ErrURLsUnknown, "path", candidates[0], err)
		goto end
	}
	changes, err = m.find(ctx)
	if err != nil {
		goto end
	}
	settled = m.edits
end:
	return settled, changes, err
}

// urlCandidates returns the files whose URL the edits can change. wide is true
// if they can change those of other pages too.
func urlCandidates(ctx context.Context, q querier, edits []sitefiles.Edit, noTerms bool) (files []sitefiles.Path, wide bool, err error) {
	var harmless = slices.Clone(harmlessKeys)
	var kind string

	err = eachRow(ctx, q, `SELECT DISTINCT name FROM taxonomies`, func(scan scanFunc) error {
		var name string
		err := scan(&name)
		harmless = append(harmless, name)
		return err
	})
	if err != nil {
		err = NewErr(ErrDatabase, err)
		goto end
	}
	for _, e := range edits {
		if !isContent(e.Path) {
			continue
		}
		kind, err = kindOf(ctx, q, e.Path)
		if err != nil {
			goto end
		}
		if kind == KindResource || kind == "" || noTerms && isTermKind(kind) {
			continue
		}
		changed, cascades := urlKeys(e, harmless)
		if cascades || changed && IsIndex(e.Path) && !IsLeafIndex(e.Path) {
			wide = true
		}
		// A deleted file may have moved.
		if e.Before.Exists && (changed || cascades || !e.After.Exists && createsPage(edits)) {
			files = append(files, e.Path)
		} else if cascades {
			files = append(files, e.Path)
		}
	}
end:
	return files, wide, err
}

func isTermKind(kind string) bool {
	return kind == KindTerm || kind == KindTaxonomy
}

func createsPage(edits []sitefiles.Edit) bool {
	return slices.ContainsFunc(edits, func(e sitefiles.Edit) bool { return isContent(e.Path) && !e.Before.Exists && e.After.Exists })
}

// urlKeys reports whether an edit changes front matter that a URL can depend
// on, and whether it changes what the pages below inherit.
func urlKeys(e sitefiles.Edit, harmless []string) (changed, cascades bool) {
	var docs [2]*frontmatter.Doc
	var err error

	for i, c := range []sitefiles.Content{e.Before, e.After} {
		docs[i], err = frontmatter.Parse(c.Data)
		if err != nil {
			// Nobody can tell.
			changed, cascades = true, IsIndex(e.Path) && !IsLeafIndex(e.Path)
			goto end
		}
	}
	for _, key := range append(docs[0].Keys(), docs[1].Keys()...) {
		if docs[0].Get(key).Equal(docs[1].Get(key)) || containsFold(harmless, key) {
			continue
		}
		cascades = cascades || strings.EqualFold(key, cascadeKey)
		changed = changed || e.Before.Exists && e.After.Exists
	}
end:
	return changed, cascades
}

// redirectsOf returns the redirects of the pages that move.
func redirectsOf(changes []URLChange) (redirects []Redirect) {
	for _, c := range changes {
		if c.Redirected && c.From != c.To {
			redirects = append(redirects, Redirect{From: c.From, To: c.To})
		}
	}
	return redirects
}

// moves works out which URLs change.
type moves struct {
	site   *Site
	q      querier
	edits  []sitefiles.Edit
	wishes urlWishes

	published     map[sitefiles.Path]Publication
	before, after []siteurls.Page
	// aliases has the pages whose aliases are at an address after the edits.
	aliases map[string][]sitefiles.Path
}

func (m *moves) learnPublications(ctx context.Context, files []sitefiles.Path) (err error) {
	var e *evidence

	e, err = m.site.gatherEvidence(ctx, m.q, func(file sitefiles.Path) bool { return slices.Contains(files, file) })
	if err != nil {
		goto end
	}
	m.published = map[sitefiles.Path]Publication{}
	for _, file := range files {
		m.published[file] = e.publication(file)
	}
end:
	return err
}

// ask asks Hugo about the site as it is, and as it would be.
func (m *moves) ask(ctx context.Context) (err error) {
	var beforeErr, afterErr error
	var wait sync.WaitGroup

	m.before, m.after = m.wishes.before, m.wishes.after
	if m.before != nil && m.after != nil {
		goto end
	}
	wait.Go(func() { m.before, beforeErr = m.site.pagesAfter(ctx, nil) })
	wait.Go(func() { m.after, afterErr = m.site.pagesAfter(ctx, m.edits) })
	wait.Wait()
	err = errors.Join(beforeErr, afterErr)
end:
	return err
}

// isLivePage reports whether Hugo puts a page in the site.
func isLivePage(p siteurls.Page) bool {
	return p.Unbuilt == siteurls.Built && p.URL != ""
}

// find compares the two answers, and adds the redirects.
func (m *moves) find(ctx context.Context) (changes []URLChange, err error) {
	var files []sitefiles.Path
	var pairs [][2]siteurls.Page

	for _, was := range m.before {
		if was.File == "" || !isLivePage(was) || m.wishes.noTerms && isTermKind(was.Kind) {
			continue
		}
		is := m.successor(was)
		if is.URL == was.URL && isLivePage(is) && is.File == was.File || m.isTakenDown(sitefiles.Path(was.File), is) {
			continue
		}
		pairs = append(pairs, [2]siteurls.Page{was, is})
		files = append(files, sitefiles.Path(was.File))
	}
	if len(pairs) == 0 {
		goto end
	}
	err = m.learnPublications(ctx, files)
	if err != nil {
		goto end
	}
	err = m.readAliases(ctx)
	if err != nil {
		goto end
	}
	for _, pair := range pairs {
		var c URLChange
		was, is := pair[0], pair[1]
		c = URLChange{Path: sitefiles.Path(was.File), From: was.URL, Publication: m.published[sitefiles.Path(was.File)]}
		if c.Publication.State == NeverPublished {
			continue
		}
		if !isLivePage(is) {
			c.Unbuilt = is.Unbuilt
			changes = append(changes, c)
			continue
		}
		c.To = is.URL
		if c.To == c.From {
			// The file moved, and the page did not.
			c.Redirected = true
			changes = append(changes, c)
			continue
		}
		if m.isShared(was) {
			// Another page was at the URL as well, and still is.
			continue
		}
		c.Redirected, err = m.redirect(ctx, was, is)
		if err != nil {
			goto end
		}
		changes = append(changes, c)
	}
end:
	return changes, err
}

// successor returns what a page becomes: the one of the same file, or if that
// is deleted, a new one that has its URL or an alias there, or that is the only
// new one.
func (m *moves) successor(was siteurls.Page) (is siteurls.Page) {
	var created []siteurls.Page

	for _, p := range m.after {
		if p.Language != was.Language || p.File == "" {
			continue
		}
		if p.File == was.File {
			is = p
			goto end
		}
		i := m.editOf(sitefiles.Path(p.File))
		if i >= 0 && !m.edits[i].Before.Exists && isLivePage(p) {
			created = append(created, p)
		}
	}
	for _, p := range created {
		if p.URL == was.URL {
			is = p
			goto end
		}
	}
	for _, p := range created {
		aliases, _ := aliasesIn(m.edits[m.editOf(sitefiles.Path(p.File))].After.Data)
		if slices.ContainsFunc(aliases, func(a string) bool { return sameAlias(aliasAddress(a, p), was.URL) }) {
			is = p
			goto end
		}
	}
	if m.wishes.keep && len(created) == 1 && m.deletedPages() == 1 {
		is = created[0]
	}
end:
	return is
}

func (m *moves) deletedPages() (n int) {
	for _, e := range m.edits {
		if isContent(e.Path) && e.Before.Exists && !e.After.Exists {
			n++
		}
	}
	return n
}

func (m *moves) editOf(file sitefiles.Path) int {
	return slices.IndexFunc(m.edits, func(e sitefiles.Edit) bool { return e.Path == file })
}

// isTakenDown reports whether a page is deleted or made a draft by its own
// file, which has a rule already.
func (m *moves) isTakenDown(file sitefiles.Path, is siteurls.Page) (down bool) {
	i := m.editOf(file)
	if i >= 0 {
		e := m.edits[i]
		down = !e.After.Exists && is.URL == "" || e.After.Exists && becomesDraft(e.Before.Data, e.After.Data)
	}
	return down
}

// isShared reports whether another page was and is at a page's old URL.
func (m *moves) isShared(was siteurls.Page) bool {
	count := func(pages []siteurls.Page) (n int) {
		for _, p := range pages {
			if p.URL == was.URL && isLivePage(p) {
				n++
			}
		}
		return n
	}
	return count(m.before) > 1 && count(m.after) > 0
}

// redirect reports whether a page's old URL leads to it, after adding that if
// it is wanted. The error is ErrURLTaken if another page has one of the two
// URLs, since Hugo would write one over the other.
func (m *moves) redirect(ctx context.Context, was, is siteurls.Page) (done bool, err error) {
	var file = sitefiles.Path(is.File)
	var alias string
	var ok bool

	err = m.checkFree(is.URL, file)
	if err != nil {
		goto end
	}
	done = slices.Contains(m.aliases[addressKey(was.URL)], file)
	if done || !m.wishes.keep {
		goto end
	}
	err = m.checkFree(was.URL, file)
	if err != nil {
		goto end
	}
	alias, ok = aliasFor(was.URL, is.Home)
	if !ok {
		err = NewErr(ErrNoRedirect, "address", was.URL, "path", file)
		goto end
	}
	err = m.addAlias(ctx, file, alias, is)
	done = err == nil
end:
	return done, err
}

// checkFree returns an error if another page than file is at a URL, or has an
// alias there.
func (m *moves) checkFree(address string, file sitefiles.Path) (err error) {
	for _, p := range m.after {
		if p.URL == address && isLivePage(p) && p.File != string(file) {
			err = NewErr(ErrURLTaken, "path", file, "url", address, "taken_by", p.File)
			goto end
		}
	}
	for _, other := range m.aliases[addressKey(address)] {
		if other != file {
			err = NewErr(ErrURLTaken, "path", file, "url", address, "taken_by", string(other))
			goto end
		}
	}
end:
	return err
}

// addAlias edits a page's file, whether or not it was going to change.
func (m *moves) addAlias(ctx context.Context, file sitefiles.Path, alias string, is siteurls.Page) (err error) {
	var doc *frontmatter.Doc
	var now sitefiles.Content
	var i = m.editOf(file)

	if i < 0 {
		now, err = read(ctx, m.site.store, file)
		if err != nil {
			goto end
		}
		m.edits = append(m.edits, sitefiles.Edit{Path: file, Before: now, After: now})
		i = len(m.edits) - 1
	}
	doc, err = frontmatter.Parse(m.edits[i].After.Data)
	if err != nil {
		goto end
	}
	err = editAliases(doc, func(aliases []string) []string {
		// One at the page's own URL is of no use any more.
		aliases = slices.DeleteFunc(aliases, func(a string) bool { return sameAlias(aliasAddress(a, is), is.URL) })
		return append(aliases, alias)
	})
	if err != nil {
		err = NewErr(ErrNoRedirect, "path", file, err)
		goto end
	}
	m.edits[i].After.Data = doc.Bytes()
end:
	return err
}

// readAliases finds out where the aliases of all pages are after the edits.
func (m *moves) readAliases(ctx context.Context) (err error) {
	var pages = map[string][]siteurls.Page{}

	m.aliases = map[string][]sitefiles.Path{}
	for _, p := range m.after {
		if p.File != "" && isLivePage(p) {
			pages[p.File] = append(pages[p.File], p)
		}
	}
	add := func(file sitefiles.Path, aliases []string) {
		for _, p := range pages[string(file)] {
			for _, alias := range aliases {
				key := addressKey(aliasAddress(alias, p))
				m.aliases[key] = append(m.aliases[key], file)
			}
		}
	}
	err = eachRow(ctx, m.q, `SELECT p.path, f.value FROM fields f JOIN pages p ON p.id = f.page_id WHERE f.key = '`+aliasesKey+`'`, func(scan scanFunc) error {
		var file sitefiles.Path
		var value string
		err := scan(&file, &value)
		if err == nil && m.editOf(file) < 0 {
			aliases, _ := frontmatter.Value(value).Texts()
			add(file, aliases)
		}
		return err
	})
	if err != nil {
		err = NewErr(ErrDatabase, err)
		goto end
	}
	for _, e := range m.edits {
		if isContent(e.Path) && e.After.Exists {
			aliases, _ := aliasesIn(e.After.Data)
			add(e.Path, aliases)
		}
	}
end:
	return err
}

func aliasesIn(data []byte) (aliases []string, err error) {
	var doc *frontmatter.Doc

	doc, err = frontmatter.Parse(data)
	if err == nil {
		aliases, _ = doc.Get(aliasesKey).Texts()
	}
	return aliases, err
}

// aliasAddress returns the URL of an alias. One without a slash in front counts
// from the folder that the page is in.
func aliasAddress(alias string, page siteurls.Page) (address string) {
	escaped := (&url.URL{Path: alias}).EscapedPath()
	address = page.Home + strings.TrimPrefix(escaped, "/")
	if !strings.HasPrefix(alias, "/") {
		address = path.Join(path.Dir(strings.TrimSuffix(page.URL, "/")), strings.TrimPrefix(escaped, "./"))
	}
	return address
}

// addressKey is the same for all ways to write an address.
func addressKey(address string) string {
	plain, err := url.PathUnescape(address)
	if err != nil {
		plain = address
	}
	return strings.ToLower(strings.Trim(plain, "/"))
}
