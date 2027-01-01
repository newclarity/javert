package engine

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls"
)

// An alias needs a page with a file to be in, and Hugo makes a page of HTML for
// it, which is of no use to who reads a feed. Old addresses that no alias can
// keep are in a list in the site, from which Hugo makes a page for each. The
// templates for that are only in the site as long as there is such a list.

// moved is an address that changed.
type moved struct {
	// From and To count from the home of the language, without escapes.
	From     string `yaml:"from"`
	To       string `yaml:"to"`
	Language string `yaml:"language"`
	// Feed is the layout of the feed that is at both addresses. If it is "",
	// From leads to To.
	Feed string `yaml:"feed,omitempty"`
}

const (
	// movedName is what the content folder and the layouts are called.
	movedName = "javert-moved"
	movedList = "javert/moved.yaml"

	movedPageName = movedName + ".html"
	movedFeedName = movedName + ".rss.xml"
	// movedMark is in each file that Javert may write over.
	movedMark = "Javert wrote this file"
)

const movedHeader = "# " + movedMark + `, and keeps it up to date. It has the old addresses that
# the aliases of a page cannot keep. Delete an entry to have nothing there.
`

var (
	//go:embed moved/adapter.gotmpl
	movedAdapter []byte
	//go:embed moved/page.html
	movedPage []byte
	//go:embed moved/feed.xml
	movedFeed string
)

// movedFiles are where a site has the list and the templates.
type movedFiles struct {
	list, adapter, page, feed sitefiles.Path
}

func (f movedFiles) all() []sitefiles.Path {
	return []sitefiles.Path{f.list, f.adapter, f.page, f.feed}
}

// movedFilesIn is not ok if Hugo would not read them in the site's folder.
func movedFilesIn(config *hugoconf.Config) (f movedFiles, ok bool) {
	const adapter = movedName + "/_content.gotmpl"

	i := slices.IndexFunc(config.Roots, func(r hugoconf.Root) bool { return r.Target == "" && config.Holds(r, adapter) })
	ok = i >= 0 && config.DataDir != "" && config.LayoutDir != ""
	if ok {
		in := func(dir sitefiles.Path, name string) sitefiles.Path {
			return sitefiles.Path(path.Join(string(dir), name))
		}
		f = movedFiles{list: in(config.DataDir, movedList), adapter: in(config.Roots[i].Source, adapter),
			page: in(config.LayoutDir, movedPageName), feed: in(config.LayoutDir, movedFeedName)}
	}
	return f, ok
}

func readMoved(c sitefiles.Content) (list []moved, err error) {
	err = yaml.Unmarshal(c.Data, &list)
	if err != nil {
		err = NewErr(ErrMovedList, err)
	}
	return list, err
}

// write returns what each of the files has to be for a list.
func (f movedFiles) write(list []moved) (files map[sitefiles.Path]sitefiles.Content, err error) {
	var data []byte
	var layouts []string
	var choices strings.Builder
	var pages bool

	files = map[sitefiles.Path]sitefiles.Content{}
	for _, name := range f.all() {
		files[name] = sitefiles.Content{}
	}
	if len(list) == 0 {
		goto end
	}
	slices.SortFunc(list, func(a, b moved) int { return strings.Compare(a.key(), b.key()) })
	data, err = yaml.Marshal(list)
	if err != nil {
		goto end
	}
	files[f.list] = sitefiles.FileContent(append([]byte(movedHeader), data...))
	files[f.adapter] = sitefiles.FileContent(movedAdapter)
	for _, m := range list {
		pages = pages || m.Feed == ""
		if m.Feed != "" && !slices.Contains(layouts, m.Feed) {
			layouts = append(layouts, m.Feed)
		}
	}
	if pages {
		files[f.page] = sitefiles.FileContent(movedPage)
	}
	if len(layouts) == 0 {
		goto end
	}
	slices.Sort(layouts)
	// A template can only be named in full.
	for _, layout := range layouts {
		choices.WriteString(fmt.Sprintf("        {{- if eq $layout %q }}{{ template %q . }}{{ end -}}\n", layout, layout))
	}
	files[f.feed] = sitefiles.FileContent([]byte(strings.Replace(movedFeed, "LAYOUTS\n", choices.String(), 1)))
end:
	return files, err
}

func (m moved) key() string { return m.Language + " " + strings.Trim(m.From, "/") }

// mergeMoved brings the changes from base to want into now. It returns an
// address that both changed, or "".
func mergeMoved(base, want, now []moved) (merged []moved, clash string) {
	at := func(list []moved, key string) (m moved) {
		i := slices.IndexFunc(list, func(m moved) bool { return m.key() == key })
		if i >= 0 {
			m = list[i]
		}
		return m
	}
	merged = slices.Clone(now)
	for _, m := range slices.Concat(base, want) {
		key := m.key()
		was, wanted, is := at(base, key), at(want, key), at(merged, key)
		if was == wanted || is == wanted {
			continue
		}
		if is != was {
			clash = m.From
			break
		}
		merged = slices.DeleteFunc(merged, func(m moved) bool { return m.key() == key })
		if wanted != (moved{}) {
			merged = append(merged, wanted)
		}
	}
	return merged, clash
}

// undoMoved plans taking back what a change did to the list. The templates
// stay for as long as other addresses are in it. It returns the other edits.
func (p *planner) undoMoved(ctx context.Context, config *hugoconf.Config, edits []sitefiles.Edit) (rest []sitefiles.Edit, err error) {
	var lists [3][]moved
	var now sitefiles.Content
	var merged []moved
	var clash string
	var wanted map[sitefiles.Path]sitefiles.Content

	rest = edits
	files, ok := movedFiles{}, config != nil
	if ok {
		files, ok = movedFilesIn(config)
	}
	i := slices.IndexFunc(edits, func(e sitefiles.Edit) bool { return e.Path == files.list })
	if !ok || i < 0 {
		goto end
	}
	now, err = read(ctx, p.store, files.list)
	if err != nil {
		goto end
	}
	for n, c := range []sitefiles.Content{edits[i].After, edits[i].Before, now} {
		lists[n], err = readMoved(c)
		if err != nil {
			p.plan.conflict(files.list, err.Error())
			err = nil
			goto end
		}
	}
	rest = slices.DeleteFunc(slices.Clone(edits), func(e sitefiles.Edit) bool { return slices.Contains(files.all(), e.Path) })
	merged, clash = mergeMoved(lists[0], lists[1], lists[2])
	if clash != "" {
		p.plan.conflict(files.list, "where "+clash+" leads was changed since")
		goto end
	}
	wanted, err = files.write(merged)
	if err != nil {
		goto end
	}
	for _, name := range files.all() {
		now, err = read(ctx, p.store, name)
		if err != nil {
			goto end
		}
		if now.Version() != wanted[name].Version() {
			p.plan.add(name, []string{WholeFile}, now, wanted[name])
		}
	}
end:
	return rest, err
}

// keepMoved puts the old addresses in the list that no alias can keep: those of
// the feeds of terms, and of pages that an adapter makes. It also corrects
// where older ones lead.
func (d *draft) keepMoved(ctx context.Context, before, after *addresses, opts ProposeOptions, p *Proposal) (err error) {
	var old, list, added []moved
	var files movedFiles
	var usable bool
	var wanted map[sitefiles.Path]sitefiles.Content
	var redirects []Redirect
	// next says where old addresses are now, as in the list.
	var next = map[string]moved{}
	var wasLive, live = before.live(), after.live()
	// add notes that an address moves, and returns the entry for it, if one can
	// be made.
	var add = func(language, from, to, feed string) (m moved, ok bool) {
		var okTo bool

		home := after.homes[language]
		m = moved{Language: language, Feed: feed}
		m.From, ok = aliasFor(from, home)
		m.To, okTo = aliasFor(to, home)
		ok = ok && okTo
		if ok {
			next[m.key()] = m
		}
		return m, ok
	}

	files, usable, err = d.movedFiles(ctx)
	if err != nil {
		goto end
	}
	if usable {
		old, err = d.movedBefore(ctx, files)
	}
	if err != nil {
		goto end
	}
	for _, key := range d.leaving {
		heir := d.heirs[key]
		was, is := before.of(key), after.of(heir)
		if was.URL != "" && is.URL != "" && was.URL != is.URL {
			add(key.language, was.URL, is.URL, "")
		}
		if was.Feed == "" || was.Feed == is.Feed || live[was.Feed] || opts.NoRedirects {
			continue
		}
		if key.slug != "" && heir.slug == "" || is.Feed == "" {
			// A list of terms is no heir to the posts of one.
			d.gone(was.Feed, "Nothing will be at "+was.Feed+", which is a feed.", "")
			continue
		}
		m, ok := add(key.language, was.Feed, is.Feed, is.FeedLayout)
		if !ok || !usable {
			d.gone(was.Feed, "Nothing will be at "+was.Feed+", which is a feed. The new one is "+is.Feed+".", "")
			continue
		}
		added = append(added, m)
		redirects = append(redirects, Redirect{From: was.Feed, To: is.Feed})
	}
	for _, page := range before.lost(live) {
		to := d.newAddress(page.URL, before, after, live)
		if to == "" {
			continue
		}
		m, ok := add(strings.ToLower(page.Language), page.URL, to, "")
		if ok && usable && !opts.NoRedirects {
			added = append(added, m)
			redirects = append(redirects, Redirect{From: page.URL, To: to})
		}
	}
	for _, r := range slices.Concat(p.Redirects, redirects) {
		live[r.From] = true
	}
	for _, m := range old {
		now, changed := next[(moved{Language: m.Language, From: m.To}).key()]
		if changed && (m.Feed == "") == (now.Feed == "") {
			m.To, m.Feed = now.To, now.Feed
		}
		home := siteurls.Page{Home: after.homes[m.Language]}
		from, to := aliasAddress(m.From, home), aliasAddress(m.To, home)
		switch {
		case live[from]:
			// Another page or an alias is there now.
		case wasLive[to] && !live[to]:
			d.gone(from, "Nothing will be at "+from+", as "+to+" goes away.", "")
		default:
			list = append(list, m)
		}
	}
	list = append(list, added...)
	p.Redirects = append(p.Redirects, redirects...)
	if slices.Equal(list, old) {
		goto end
	}
	wanted, err = files.write(list)
	if err != nil {
		goto end
	}
	for name, content := range wanted {
		e, readErr := d.file(ctx, name)
		if readErr != nil {
			err = readErr
			goto end
		}
		if e.After.Version() != content.Version() {
			e.After = content
		}
	}
end:
	return err
}

// movedFiles is not ok if the site has other files in their place.
func (d *draft) movedFiles(ctx context.Context) (files movedFiles, ok bool, err error) {
	files, ok = movedFilesIn(d.config)
	if !ok {
		goto end
	}
	for _, name := range files.all() {
		var now sitefiles.Content
		now, err = read(ctx, d.store, name)
		if err != nil {
			goto end
		}
		ok = ok && (!now.Exists || bytes.Contains(now.Data, []byte(movedMark)))
	}
end:
	return files, ok, err
}

func (d *draft) movedBefore(ctx context.Context, files movedFiles) (list []moved, err error) {
	var e *sitefiles.Edit

	e, err = d.file(ctx, files.list)
	if err == nil {
		list, err = readMoved(e.Before)
	}
	if err != nil {
		err = WithErr(err, "path", files.list)
	}
	return list, err
}

// live returns every address that has a page or a feed.
func (a *addresses) live() (live map[string]bool) {
	live = map[string]bool{}
	for _, p := range a.all {
		if isLivePage(p) {
			live[p.URL] = true
			live[p.Feed] = true
		}
	}
	delete(live, "")
	return live
}

// lost returns the pages that have no file, are not about a term that Javert
// knows, and have nothing at their address any more.
func (a *addresses) lost(live map[string]bool) (lost []siteurls.Page) {
	for _, p := range a.all {
		known := slices.ContainsFunc(lost, func(l siteurls.Page) bool { return l.URL == p.URL })
		if p.File == "" && p.Kind != KindTerm && isLivePage(p) && !live[p.URL] && !known {
			lost = append(lost, p)
		}
	}
	slices.SortFunc(lost, func(a, b siteurls.Page) int { return strings.Compare(a.URL, b.URL) })
	return lost
}
