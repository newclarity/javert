package localapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/pageedit"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitefiles/localdir"
	"github.com/newclarity/javert/sitequery"
)

const (
	etagHeader        = "ETag"
	ifMatchHeader     = "If-Match"
	ifNoneMatchHeader = "If-None-Match"
	anyVersion        = "*"
)

var etagPattern = regexp.MustCompile(`^"([^"]+)"$`)

func etagOf(version string) string {
	return `"` + version + `"`
}

// allowance says whether a browser may do something to a page now. It is only
// advice, as a save checks again.
type allowance struct {
	Allowed bool `json:"allowed"`
	// Code is that of the problem that a request would get, or null.
	Code *string `json:"code"`
	// Until is when it will no longer be allowed, or null if that is not
	// known to come.
	Until *time.Time `json:"until"`
}

func newAllowance(a engine.Allowance) (out allowance) {
	out.Allowed = a.Err == nil
	switch {
	case errors.Is(a.Err, pageedit.ErrNotDeletable):
		out.Code = new(CodeNotDeletable)
	case a.Err != nil:
		out.Code = new(refusalCode(a.Err))
	case !a.Until.IsZero():
		out.Until = new(a.Until.UTC().Truncate(time.Second))
	}
	return out
}

type takeDown struct {
	Delete    allowance `json:"delete"`
	MakeDraft allowance `json:"make_draft"`
}

// pageReply is a page with what may be done to it.
type pageReply struct {
	sitequery.PageDetail
	TakeDown takeDown `json:"take_down"`
}

// savedPage is a page after a change.
type savedPage struct {
	pageReply
	changeReply
	// Redirects are those that were asked for.
	Redirects []planRedirect `json:"redirects"`
}

// changeReply has the id of a change in the history, to undo it with, or null
// if there was nothing to change.
type changeReply struct {
	Change *int64 `json:"change"`
}

func newChange(id int64) (r changeReply) {
	if id != 0 {
		r.Change = &id
	}
	return r
}

func (s *Service) showPage(c *call) (result any, err error) {
	var id int64
	var site *openSite
	var reply pageReply

	id, site, err = s.pageOf(c)
	if err != nil {
		goto end
	}
	err = site.use(func(from *engine.Site) (err error) {
		var page sitequery.PageDetail
		editor := pageedit.Editor{Site: from, Store: site.store}
		page, err = editor.Page(c.Context(), id)
		if err == nil {
			reply, err = replyOf(c.Context(), editor, page)
		}
		return err
	})
	if err != nil {
		err = site.asProblem(editProblem(err))
		goto end
	}
	c.reply.Header().Set(etagHeader, etagOf(reply.Version))
	result = reply
end:
	return result, err
}

func replyOf(ctx context.Context, editor pageedit.Editor, page sitequery.PageDetail) (reply pageReply, err error) {
	var may pageedit.Allowances

	may, err = editor.MayTakeDown(ctx, page)
	reply = pageReply{PageDetail: page, TakeDown: takeDown{Delete: newAllowance(may.Delete), MakeDraft: newAllowance(may.MakeDraft)}}
	return reply, err
}

// pageOf returns the site and the page's id that the path names.
func (s *Service) pageOf(c *call) (id int64, site *openSite, err error) {
	id, err = pathID(c)
	if err == nil {
		site, err = s.site(c)
	}
	return id, site, err
}

// edit makes a change to a site's pages for the browser that asks.
func (s *Service) edit(c *call, site *openSite, do func(ctx context.Context, editor pageedit.Editor) error) error {
	return site.write(c.Context(), func(ctx context.Context, from *engine.Site) (reloaded bool, err error) {
		editor := pageedit.Editor{Site: from, Store: site.store}
		editor.By, err = author(ctx, c, site)
		if err == nil {
			err = do(ctx, editor)
		}
		reloaded = err == nil
		if errors.Is(err, engine.ErrStale) {
			// Whoever asks next must get the page as it is now.
			reloaded = from.Load(ctx, engine.Refuse) == nil
		}
		return reloaded, editProblem(err)
	})
}

// author says who makes a change that a browser asks for.
func author(ctx context.Context, c *call, site *openSite) (by engine.By, err error) {
	by.Source = engine.Source{Kind: engine.SourceBrowser, ID: c.by.ID, Name: c.by.Name}
	by.Author, err = site.git().Author(ctx)
	return by, err
}

type createRequest struct {
	Path     sitefiles.Path      `json:"path"`
	Section  string              `json:"section"`
	Slug     string              `json:"slug"`
	Language string              `json:"language"`
	Single   bool                `json:"single_file"`
	Format   frontmatter.Format  `json:"format"`
	Fields   pageedit.Fields     `json:"fields"`
	Terms    map[string][]string `json:"terms"`
	Archived bool                `json:"archived"`
	Body     string              `json:"body"`
}

func (s *Service) createPage(c *call) (result any, err error) {
	var in createRequest
	var site *openSite
	var reply savedPage

	site, err = s.site(c)
	if err != nil {
		goto end
	}
	err = c.decode(&in)
	if err != nil {
		goto end
	}
	err = s.edit(c, site, func(ctx context.Context, editor pageedit.Editor) (err error) {
		var done pageedit.Done
		done, err = editor.Create(ctx, pageedit.New(in))
		if err == nil {
			reply, err = savedReply(ctx, editor, done)
		}
		return err
	})
	if err != nil {
		goto end
	}
	c.code = http.StatusCreated
	c.reply.Header().Set("Location", fmt.Sprintf("%s/sites/%s/pages/%d", basePath, site.listed.Name, reply.ID))
	c.reply.Header().Set(etagHeader, etagOf(reply.Version))
	result = reply
end:
	return result, err
}

func savedReply(ctx context.Context, editor pageedit.Editor, done pageedit.Done) (reply savedPage, err error) {
	reply.changeReply = newChange(done.Change)
	reply.Redirects = newRedirects(done.Redirects)
	reply.pageReply, err = replyOf(context.WithoutCancel(ctx), editor, *done.Page)
	return reply, err
}

type changeRequest struct {
	Fields   pageedit.Fields     `json:"fields"`
	Terms    map[string][]string `json:"terms"`
	Archived *bool               `json:"archived"`
	Body     *string             `json:"body"`
	Redirect bool                `json:"redirect"`
}

func (s *Service) changePage(c *call) (result any, err error) {
	var in changeRequest
	var id int64
	var site *openSite
	var version *sitefiles.Version
	var reply savedPage

	id, site, err = s.pageOf(c)
	if err != nil {
		goto end
	}
	version, err = c.version(false)
	if err != nil {
		goto end
	}
	err = c.decode(&in)
	if err != nil {
		goto end
	}
	err = s.edit(c, site, func(ctx context.Context, editor pageedit.Editor) (err error) {
		var done pageedit.Done
		done, err = editor.Change(ctx, id, *version, pageedit.Change{Fields: in.Fields, Terms: in.Terms, Archived: in.Archived, Body: in.Body, Redirect: in.Redirect})
		if err == nil {
			reply, err = savedReply(ctx, editor, done)
		}
		return err
	})
	if err != nil {
		err = withCurrent(err, site, func(ctx context.Context, editor pageedit.Editor) (string, error) {
			page, err := editor.Page(ctx, id)
			return page.Version, err
		})
		goto end
	}
	c.reply.Header().Set(etagHeader, etagOf(reply.Version))
	result = reply
end:
	return result, err
}

type deleteRequest struct {
	Reason string `json:"reason"`
}

func (s *Service) deletePage(c *call) (result any, err error) {
	var in deleteRequest
	var id int64
	var site *openSite
	var version *sitefiles.Version
	var done pageedit.Done

	id, site, err = s.pageOf(c)
	if err != nil {
		goto end
	}
	version, err = c.version(false)
	if err != nil {
		goto end
	}
	if c.ContentLength != 0 {
		err = c.decode(&in)
		if err != nil {
			goto end
		}
	}
	err = s.edit(c, site, func(ctx context.Context, editor pageedit.Editor) (err error) {
		done, err = editor.Delete(ctx, id, *version, pageedit.Removal{Permission: pageedit.Permission{Reason: in.Reason}})
		return err
	})
	if err != nil {
		err = withCurrent(err, site, func(ctx context.Context, editor pageedit.Editor) (string, error) {
			page, err := editor.Page(ctx, id)
			return page.Version, err
		})
		goto end
	}
	result = newChange(done.Change)
end:
	return result, err
}

// fileItem is a file in a page's folder.
type fileItem struct {
	Name        string `json:"name"`
	Size        int    `json:"size"`
	ContentType string `json:"content_type"`
	ETag        string `json:"etag"`
}

func newFileItem(f pageedit.File) fileItem {
	kind := mime.TypeByExtension(strings.ToLower(path.Ext(f.Name)))
	if kind == "" {
		kind = bytesType
	}
	return fileItem{Name: f.Name, Size: f.Size, ContentType: kind, ETag: etagOf(string(f.Version))}
}

type fileList struct {
	Total int        `json:"total"`
	Items []fileItem `json:"items"`
}

func (s *Service) listFiles(c *call) (result any, err error) {
	var id int64
	var site *openSite
	var files []pageedit.File
	var list = fileList{Items: []fileItem{}}

	p := parameters{query: c.URL.Query()}
	limit, offset := p.number(paramLimit, defaultLimit, 1, maxLimit), p.number(paramOffset, 0, 0, 1<<31-1)
	if p.err != nil {
		err = p.err
		goto end
	}
	id, site, err = s.pageOf(c)
	if err != nil {
		goto end
	}
	err = site.use(func(from *engine.Site) (err error) {
		files, err = pageedit.Editor{Site: from, Store: site.store}.Files(c.Context(), id)
		return err
	})
	if err != nil {
		err = editProblem(err)
		goto end
	}
	list.Total = len(files)
	for _, f := range files[min(offset, len(files)):min(offset+limit, len(files))] {
		list.Items = append(list.Items, newFileItem(f))
	}
	result = list
end:
	return result, err
}

// getFile gives a file as plain bytes, whatever it is, so that nothing in it
// can run as if it came from the service.
func (s *Service) getFile(c *call) (result any, err error) {
	var id int64
	var site *openSite
	var f pageedit.File
	var data []byte

	id, site, err = s.pageOf(c)
	if err != nil {
		goto end
	}
	err = site.use(func(from *engine.Site) (err error) {
		f, data, err = pageedit.Editor{Site: from, Store: site.store}.ReadFile(c.Context(), id, c.PathValue("name"))
		return err
	})
	if err != nil {
		err = editProblem(err)
		goto end
	}
	c.reply.Header().Set(etagHeader, etagOf(string(f.Version)))
	c.reply.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	c.reply.Header().Set("Content-Disposition", "attachment")
	result = file{contentType: bytesType, data: data}
end:
	return result, err
}

// savedFile is a file after it was put in its place.
type savedFile struct {
	fileItem
	changeReply
}

func (s *Service) putFile(c *call) (result any, err error) {
	var id, change int64
	var site *openSite
	var version *sitefiles.Version
	var data []byte
	var created bool
	var tooLarge *http.MaxBytesError
	var item fileItem

	id, site, err = s.pageOf(c)
	if err != nil {
		goto end
	}
	version, err = c.version(true)
	if err != nil {
		goto end
	}
	data, err = io.ReadAll(c.Body)
	if errors.As(err, &tooLarge) {
		err = newProblem(CodeTooLarge, "", nil).with("limit", tooLarge.Limit)
	}
	if err != nil {
		goto end
	}
	err = s.edit(c, site, func(ctx context.Context, editor pageedit.Editor) (err error) {
		change, created, err = editor.PutFile(ctx, id, c.PathValue("name"), data, version)
		return err
	})
	if err != nil {
		err = fileProblem(c, err, site, id, version)
		goto end
	}
	if created {
		c.code = http.StatusCreated
	}
	item = newFileItem(pageedit.File{Name: c.PathValue("name"), Size: len(data), Version: sitefiles.VersionOf(data)})
	c.reply.Header().Set(etagHeader, item.ETag)
	result = savedFile{fileItem: item, changeReply: newChange(change)}
end:
	return result, err
}

func (s *Service) removeFile(c *call) (result any, err error) {
	var id, change int64
	var site *openSite
	var version *sitefiles.Version

	id, site, err = s.pageOf(c)
	if err != nil {
		goto end
	}
	version, err = c.version(false)
	if err != nil {
		goto end
	}
	err = s.edit(c, site, func(ctx context.Context, editor pageedit.Editor) (err error) {
		change, err = editor.RemoveFile(ctx, id, c.PathValue("name"), version)
		return err
	})
	if err != nil {
		err = fileProblem(c, err, site, id, version)
		goto end
	}
	result = newChange(change)
end:
	return result, err
}

// version returns the version that a request is about, from its If-Match
// header. If the thing may be new, `If-None-Match: *` says that it must be, and
// the version is then sitefiles.NoFile.
func (c *call) version(mayBeNew bool) (v *sitefiles.Version, err error) {
	var parts []string

	match, noneMatch := c.Header.Values(ifMatchHeader), c.Header.Values(ifNoneMatchHeader)
	switch {
	case mayBeNew && len(match) == 0 && len(noneMatch) == 1 && noneMatch[0] == anyVersion:
		v = new(sitefiles.NoFile)
		goto end
	case len(match) == 0 && len(noneMatch) == 0:
		err = newProblem(CodeVersionMissing, "Send the ETag that you got in an If-Match header.", nil)
		goto end
	case len(match) != 1 || len(noneMatch) != 0:
		err = newProblem(CodeBadRequest, "There must be one If-Match header, and no If-None-Match beside it.", nil).with("header", ifMatchHeader)
		goto end
	}
	parts = etagPattern.FindStringSubmatch(match[0])
	if parts == nil {
		err = newProblem(CodeBadRequest, "If-Match must have one ETag, just as it was given.", nil).with("header", ifMatchHeader)
		goto end
	}
	v = new(sitefiles.Version(parts[1]))
end:
	return v, err
}

// withCurrent adds the version there is now to a page_changed problem, or null
// if the thing is gone.
func withCurrent(err error, site *openSite, current func(ctx context.Context, editor pageedit.Editor) (string, error)) error {
	var p *Problem
	var etag any

	if !errors.As(err, &p) || !slices.Contains([]string{CodePageChanged, CodeFileChanged, CodeAlreadyExists}, p.Code) {
		return err
	}
	useErr := site.use(func(from *engine.Site) error {
		version, err := current(site.life, pageedit.Editor{Site: from, Store: site.store})
		if err == nil {
			etag = etagOf(version)
		}
		return nil
	})
	return p.with("current_etag", etag).because(useErr)
}

// fileProblem says that the file changed, and not its page, or that the name
// of a new one is taken.
func fileProblem(c *call, err error, site *openSite, id int64, version *sitefiles.Version) error {
	var p *Problem

	if errors.As(err, &p) && p.Code == CodePageChanged {
		err = newProblem(CodeFileChanged, "", p.cause)
		if *version == sitefiles.NoFile {
			err = newProblem(CodeAlreadyExists, "", p.cause)
		}
	}
	return withCurrent(err, site, func(ctx context.Context, editor pageedit.Editor) (string, error) {
		f, _, err := editor.ReadFile(ctx, id, c.PathValue("name"))
		return string(f.Version), err
	})
}

// refusalCode returns the code for why a page has to stay.
func refusalCode(err error) (code string) {
	code = CodePublicationUnknown
	switch {
	case errors.Is(err, engine.ErrWasPublished):
		code = CodeWasPublished
	case errors.Is(err, engine.ErrURLChange):
		code = CodeURLWouldChange
	}
	return code
}

// refusedPage is a page that a change may not take down.
type refusedPage struct {
	Path string `json:"path"`
	Code string `json:"code"`
	// FirstPublished is null if it is not known.
	FirstPublished *time.Time `json:"first_published"`
	// OldURL and NewURL are paths. Both are null if the page would be deleted
	// or a draft, and NewURL if Hugo would leave it out for another reason.
	OldURL *string `json:"old_url"`
	NewURL *string `json:"new_url"`
}

// refusedProblem lists every page that a change may not take down.
func refusedProblem(refused *engine.RefusedError) *Problem {
	var code string
	var advice = "Its URL would stop working. Archive it instead."
	pages := []refusedPage{}
	for _, r := range refused.Refusals {
		page := refusedPage{Path: string(r.Path), Code: refusalCode(r.Err)}
		if !r.Publication.First.IsZero() {
			page.FirstPublished = new(r.Publication.First.UTC().Truncate(time.Second))
		}
		if r.From != "" {
			page.OldURL = &r.From
		}
		if r.To != "" {
			page.NewURL = &r.To
		}
		// What a redirect cannot solve comes first.
		if code == "" || page.Code == CodeWasPublished || code == CodeURLWouldChange {
			code = page.Code
		}
		pages = append(pages, page)
	}
	if code == CodeURLWouldChange {
		advice = "The old URL has to redirect to the new one."
	}
	return newProblem(code, advice, refused).
		with("refused_pages", pages).with("grace_seconds", int64(refused.Grace/time.Second))
}

// badRequests are the errors that are about what was asked for.
var badRequests = []error{pageedit.ErrInvalidName, pageedit.ErrInvalidField, pageedit.ErrNoTaxonomy, pageedit.ErrNothingToSave,
	pageedit.ErrPageFile, engine.ErrNoPlace, engine.ErrNoLanguage, frontmatter.ErrInvalidKey, frontmatter.ErrInvalidValue,
	frontmatter.ErrNullUnwritten, frontmatter.ErrRendering, localdir.ErrNotRegular}

// editProblem turns the errors of package pageedit into problems, and leaves
// others as they are.
func editProblem(err error) error {
	switch {
	case err == nil:
	case errors.Is(err, engine.ErrURLTaken):
		err = takenProblem(err)
	case errors.Is(err, engine.ErrURLsUnknown):
		err = newProblem(CodeURLsUnknown, "The change could move a published page, so nothing was saved.", err)
	case errors.Is(err, engine.ErrNoRedirect):
		err = newProblem(CodeNoRedirect, "Nothing was saved.", err)
	case errors.Is(err, sitequery.ErrNotFound):
		err = newProblem(CodeNotFound, "The site has nothing with that id.", err)
	case errors.Is(err, pageedit.ErrNoFile):
		err = newProblem(CodeNotFound, "The page has no such file.", err)
	case errors.Is(err, engine.ErrStale), errors.Is(err, sitefiles.ErrFileChanged):
		err = newProblem(CodePageChanged, "", err)
	case errors.Is(err, pageedit.ErrExists):
		p := newProblem(CodeAlreadyExists, "", err)
		if name, ok := pageedit.ErrValue[sitefiles.Path](err, "path"); ok {
			p.with("path", name)
		}
		err = p
	case errors.Is(err, pageedit.ErrNotDeletable):
		err = newProblem(CodeNotDeletable, "", err)
	case errors.Is(err, pageedit.ErrNoFolder):
		err = newProblem(CodeNoFolder, "", err)
	case errors.Is(err, pageedit.ErrTooLarge):
		limit, _ := pageedit.ErrValue[int](err, "limit")
		err = newProblem(CodeTooLarge, "", err).with("limit", limit)
	case errors.Is(err, engine.ErrConflict), errors.Is(err, frontmatter.ErrUnsafeEdit), errors.Is(err, frontmatter.ErrTooComplex):
		err = newProblem(CodeConflict, "Nothing was saved.", err)
	default:
		for _, bad := range badRequests {
			if errors.Is(err, bad) {
				err = badEdit(bad, err)
				break
			}
		}
	}
	return err
}

// takenProblem says which page has a URL already.
func takenProblem(err error) error {
	p := newProblem(CodeURLTaken, "Nothing was changed.", err)
	file, _ := engine.ErrValue[sitefiles.Path](err, "path")
	p.with("path", file)
	for _, name := range []string{"url", "taken_by"} {
		value, _ := engine.ErrValue[string](err, name)
		p.with(name, value)
	}
	return p
}

// badEdit says what is wrong with a request, and with which part of it.
func badEdit(bad, err error) error {
	detail := sentence(bad.Error())
	reason, ok := pageedit.ErrValue[string](err, "reason")
	if ok {
		detail += " " + sentence(reason)
	}
	p := newProblem(CodeBadRequest, detail, err)
	key, ok := pageedit.ErrValue[string](err, "key")
	if ok {
		p.with("key", key)
	}
	return p
}

// sentence writes the text of an error as one.
func sentence(text string) string {
	return strings.ToUpper(text[:1]) + text[1:] + "."
}
