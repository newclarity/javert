package localapi

import (
	"net/http"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/pageedit"
	"github.com/newclarity/javert/preview"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls/localhugo"
)

// draftReply is how far along the preview of a page is.
type draftReply struct {
	// URL is that of the last good preview, or null if there is none yet or
	// the page has no URL.
	URL      *string `json:"url"`
	UpToDate bool    `json:"up_to_date"`
	// Error is what Hugo said about ErrorRevision, or null.
	Error         *string `json:"error"`
	ErrorRevision *int64  `json:"error_revision"`
	// Revision is the last text received, and ShownRevision the one that the
	// preview shows, or null.
	Revision      int64  `json:"revision"`
	ShownRevision *int64 `json:"shown_revision"`
}

func newDraftReply(site *openSite, status preview.Status) (r draftReply) {
	r = draftReply{Revision: status.Revision, UpToDate: status.UpToDate()}
	if status.URL != "" {
		r.URL = &status.URL
	}
	if status.Shown != 0 {
		r.ShownRevision = &status.Shown
	}
	if status.Failure != nil {
		r.Error = new(site.scrub.clean(localhugo.Message(status.Failure)))
		r.ErrorRevision = &status.FailedRevision
	}
	return r
}

// putDraft takes edits of a page that are not saved, and has them previewed.
// It does not wait for Hugo.
func (s *Service) putDraft(c *call) (result any, err error) {
	var in changeRequest
	var id int64
	var site *openSite
	var file sitefiles.Path
	var text []byte
	var status preview.Status

	id, site, err = s.pageOf(c)
	if err != nil {
		goto end
	}
	err = c.decode(&in)
	if err != nil {
		goto end
	}
	err = site.use(func(from *engine.Site) (err error) {
		editor := pageedit.Editor{Site: from, Store: site.store}
		file, text, err = editor.Draft(c.Context(), id, pageedit.Change{Fields: in.Fields, Terms: in.Terms, Archived: in.Archived, Body: in.Body})
		return err
	})
	if err != nil {
		err = site.asProblem(editProblem(err))
		goto end
	}
	status, err = site.previews.Put(id, string(file), text)
	if err != nil {
		goto end
	}
	c.code = http.StatusAccepted
	result = newDraftReply(site, status)
end:
	return result, err
}

func noDraft() *Problem {
	return newProblem(CodeNotFound, "The page has no draft that is being previewed.", nil)
}

func (s *Service) showDraft(c *call) (result any, err error) {
	var id int64
	var site *openSite
	var status preview.Status
	var open bool

	id, site, err = s.pageOf(c)
	if err != nil {
		goto end
	}
	status, open = site.previews.Status(id)
	if !open {
		err = noDraft()
		goto end
	}
	result = newDraftReply(site, status)
end:
	return result, err
}

func (s *Service) dropDraft(c *call) (result any, err error) {
	var id int64
	var site *openSite

	id, site, err = s.pageOf(c)
	if err == nil && !site.previews.Drop(id) {
		err = noDraft()
	}
	c.code = http.StatusNoContent
	return nil, err
}
