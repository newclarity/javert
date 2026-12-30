package pageedit

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitequery"
)

// Removal says how to delete a page.
type Removal struct {
	Permission
	// RedirectTo is the id of the page that the old URL is to lead to, or 0.
	// It needs the site's URLs; see engine.Site.LoadURLs. So does Gone.
	RedirectTo int64
	// Gone puts a page at the old URL that says the page was removed.
	Gone bool
}

// Delete deletes a page, and the files in its own folder. If the folder has
// the same page in another language, those files stay. The version is as for
// Change.
func (e Editor) Delete(ctx context.Context, id int64, version sitefiles.Version, r Removal) (d Done, err error) {
	var page sitequery.PageDetail
	var edits []sitefiles.Edit
	var saved engine.Saved
	var request engine.Request

	page, err = e.Page(ctx, id)
	if err != nil {
		goto end
	}
	if page.Kind != engine.KindPage {
		err = NewErr(ErrNotDeletable, "path", page.Path, "kind", page.Kind)
		goto end
	}
	edits, err = e.removal(ctx, page)
	if err != nil {
		goto end
	}
	request = engine.Request{By: e.By, Message: "Delete " + page.Path, Reason: r.Reason,
		Base: exactly(sitefiles.Path(page.Path), version), Files: edits, Override: r.override(sitefiles.Path(page.Path))}
	switch {
	case r.Gone && r.RedirectTo != 0:
		err = NewErr(ErrBadRedirect, "reason", "the old URL can either lead elsewhere or say that the page is gone")
	case r.Gone:
		// The first edit is that of the page itself.
		request.Files[0].After, err = e.tombstone(ctx, page)
	case r.RedirectTo != 0:
		err = e.redirect(ctx, page, r.RedirectTo, &request)
	}
	if err != nil {
		goto end
	}
	saved, err = e.Site.Save(ctx, request)
	d.Change = saved.ID
end:
	return d, err
}

// Belongs returns what tells whether a file is deleted with a page, now or in
// the past, and whether the page's whole folder is.
func (e Editor) Belongs(ctx context.Context, page sitequery.PageDetail) (belongs func(sitefiles.Path) bool, folder bool, err error) {
	var translations []string

	if hasFolder(page) {
		_, translations, err = e.folder(ctx, page)
		folder = len(translations) == 0
	}
	belongs = func(file sitefiles.Path) bool {
		return string(file) == page.Path || folder && strings.HasPrefix(string(file), folderOf(page))
	}
	return belongs, folder, err
}

// removal returns the edits that delete a page, that of its own file first.
func (e Editor) removal(ctx context.Context, page sitequery.PageDetail) (edits []sitefiles.Edit, err error) {
	var names, translations []string
	var data []byte
	var total int
	var files = []sitefiles.Path{sitefiles.Path(page.Path)}

	if hasFolder(page) {
		names, translations, err = e.folder(ctx, page)
		if err != nil {
			goto end
		}
	}
	if len(translations) == 0 {
		for _, name := range names {
			files = append(files, inFolder(page, name))
		}
	}
	for _, file := range files {
		data, err = e.Store.Read(ctx, file)
		if errors.Is(err, sitefiles.ErrNotFound) {
			err = NewErr(engine.ErrStale, "path", file, err)
		}
		if err != nil {
			goto end
		}
		total += len(data)
		if total > maxFolder {
			err = NewErr(ErrTooLarge, "limit", maxFolder, "reason", "the page's folder is too large to be kept for undo; delete its largest files first")
			goto end
		}
		edits = append(edits, sitefiles.Edit{Path: file, Before: sitefiles.FileContent(data)})
	}
end:
	return edits, err
}

// tombstone returns a page that says that another was removed. It has the old
// URL and nothing else of the old page.
func (e Editor) tombstone(ctx context.Context, page sitequery.PageDetail) (c sitefiles.Content, err error) {
	var doc *frontmatter.Doc
	var old string
	var format = frontmatter.Format(page.Format)

	old, err = e.urlOf(ctx, page)
	if err != nil {
		goto end
	}
	if format == frontmatter.None {
		format = frontmatter.YAML
	}
	doc, err = frontmatter.Parse([]byte(empty[format]))
	if err != nil {
		goto end
	}
	for _, field := range [][2]string{
		{"title", `"Page removed"`},
		{"url", quote(old)},
		// In no list, feed or sitemap.
		{"build", `{"list":"never","render":"always"}`},
		{"sitemap", `{"disable":true}`},
	} {
		err = doc.Set(field[0], frontmatter.Value(field[1]))
		if err != nil {
			goto end
		}
	}
	doc.SetBody("This page was removed.\n")
	c = sitefiles.FileContent(doc.Bytes())
end:
	return c, err
}

// redirect makes the old URL, and those that led to it already, aliases of
// another page.
func (e Editor) redirect(ctx context.Context, page sitequery.PageDetail, to int64, request *engine.Request) (err error) {
	var target sitequery.PageDetail
	var old, address string
	var aliases, others []string

	target, err = e.Page(ctx, to)
	if err != nil {
		goto end
	}
	err = e.CheckRedirect(ctx, page, target)
	if err != nil {
		goto end
	}
	old, err = e.urlOf(ctx, page)
	if err != nil {
		goto end
	}
	address, err = e.urlOf(ctx, target)
	if err != nil {
		goto end
	}
	old, err = e.withoutLanguage(ctx, old, address, page.Language)
	if err != nil {
		goto end
	}
	aliases, err = aliasesOf(target)
	if err != nil {
		goto end
	}
	others, err = aliasesOf(page)
	if err != nil {
		goto end
	}
	for _, alias := range append([]string{old}, others...) {
		// One without a slash in front starts at the page that is deleted.
		if strings.HasPrefix(alias, "/") && !slices.Contains(aliases, alias) {
			aliases = append(aliases, alias)
		}
	}
	request.Base.Files[sitefiles.Path(target.Path)] = sitefiles.Version(target.Version)
	request.Edit = func(ctx context.Context, tx *sql.Tx) error {
		return setFields(ctx, tx, target.ID, Fields{{Key: aliasesKey, Value: json.RawMessage(frontmatter.ListValue(aliases))}})
	}
end:
	return err
}

// CheckRedirect returns why the URL of a page that is to be deleted cannot lead
// to another page, or nil. It needs the site's URLs; see engine.Site.LoadURLs.
func (e Editor) CheckRedirect(ctx context.Context, page, target sitequery.PageDetail) (err error) {
	switch {
	case target.ID == page.ID:
		err = NewErr(ErrBadRedirect, "reason", "it is the page that is deleted")
	case target.Draft:
		err = NewErr(ErrBadRedirect, "path", target.Path, "reason", "it is a draft")
	case target.Language != page.Language:
		// Hugo puts the language in front of an alias.
		err = NewErr(ErrBadRedirect, "path", target.Path, "reason", "it is in another language")
	case strings.HasPrefix(target.Path, folderOf(page)):
		err = NewErr(ErrBadRedirect, "path", target.Path, "reason", "it is deleted as well")
	}
	if err != nil {
		goto end
	}
	_, err = aliasesOf(target)
	if err != nil {
		goto end
	}
	_, err = e.urlOf(ctx, target)
end:
	return err
}

// Address returns the whole URL of a page, as readers see it. It needs the
// site's URLs; see engine.Site.LoadURLs.
func (e Editor) Address(ctx context.Context, page sitequery.PageDetail) (address string, err error) {
	var base *url.URL
	var name string

	base, _, name, err = e.hugoURL(ctx, page)
	if err == nil {
		address = base.Scheme + "://" + base.Host + name
	}
	if err == nil && base.Host == "" {
		address = name
	}
	return address, err
}

// folderOf returns the folder that is deleted with a page, with a slash at the
// end, or else the page's own file.
func folderOf(page sitequery.PageDetail) (prefix string) {
	prefix = page.Path
	if hasFolder(page) {
		prefix = path.Dir(page.Path) + "/"
	}
	return prefix
}

func aliasesOf(page sitequery.PageDetail) (aliases []string, err error) {
	var ok bool

	for _, field := range page.Fields {
		if !strings.EqualFold(field.Key, aliasesKey) {
			continue
		}
		aliases, ok = frontmatter.Value(field.Value).Texts()
		if !ok {
			err = NewErr(ErrBadRedirect, "path", page.Path, "reason", "its aliases are not a list of texts")
		}
		break
	}
	return aliases, err
}

// urlOf returns the URL of a page as front matter has it: not escaped, and from
// the site's root, which can be a folder on its host.
func (e Editor) urlOf(ctx context.Context, page sitequery.PageDetail) (name string, err error) {
	_, name, _, err = e.hugoURL(ctx, page)
	return name, err
}

// hugoURL returns the site's base URL, the URL of a page as urlOf does, and as
// Hugo gives it: escaped, and from the root of the host.
func (e Editor) hugoURL(ctx context.Context, page sitequery.PageDetail) (base *url.URL, name, whole string, err error) {
	var pages []sitequery.HugoPage
	var baseURL string
	var u *url.URL
	var below bool

	err = sitequery.Snapshot(ctx, e.Site.DB(), func(q sitequery.Querier) (err error) {
		pages, err = sitequery.HugoPagesOf(ctx, q, page.ID)
		if err == nil {
			err = q.QueryRowContext(ctx, `SELECT base_url FROM site`).Scan(&baseURL)
		}
		return err
	})
	if err != nil {
		goto end
	}
	base, err = url.Parse(baseURL)
	if err != nil {
		goto end
	}
	for _, p := range pages {
		if p.Language != page.Language || p.URL == nil {
			continue
		}
		u, err = url.Parse(*p.URL)
		if err != nil {
			goto end
		}
		name, below = strings.CutPrefix(u.Path, strings.TrimSuffix(base.Path, "/"))
		if below && strings.HasPrefix(name, "/") {
			whole = *p.URL
			goto end
		}
	}
	err = NewErr(ErrBadRedirect, "path", page.Path, "reason", "Hugo gives the page no URL")
end:
	return base, name, whole, err
}

// withoutLanguage takes the language off the start of an old URL if Hugo will
// put it there again, as it does for the aliases of a page whose own URL starts
// with it.
func (e Editor) withoutLanguage(ctx context.Context, old, target, language string) (name string, err error) {
	var languages int
	var prefix = "/" + language + "/"

	name = old
	err = e.Site.DB().QueryRowContext(ctx, `SELECT count(*) FROM languages`).Scan(&languages)
	if err != nil {
		goto end
	}
	if languages > 1 && strings.HasPrefix(old, prefix) && strings.HasPrefix(target, prefix) {
		name = old[len(prefix)-1:]
	}
end:
	return name, err
}

func quote(text string) string {
	return string(frontmatter.StringValue(text))
}
