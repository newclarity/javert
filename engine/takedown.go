package engine

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitefiles"
)

const (
	// DefaultPublishGrace is how long after a page was first published it can
	// still be taken down, unless the site's settings say otherwise.
	DefaultPublishGrace = 4 * time.Hour

	// clockError is how far in the future a commit may seem to be.
	clockError = 5 * time.Minute
)

// Refusal is a page that a change may not take down.
type Refusal struct {
	Path sitefiles.Path
	// Deleted is true if the file would be deleted. If not, the page would
	// become a draft, or From says what happens. Either way its URL stops
	// working.
	Deleted bool
	// From is the page's URL if the change leaves the page live but moves it,
	// to To, or if Hugo would leave it out of the site for another reason than
	// that it is a draft. To is "" then. From is "" for the other pages.
	From, To    string
	Publication Publication
	// Err is ErrWasPublished, ErrPublicationUnknown, ErrURLChange or
	// ErrOverrideRefused.
	Err error
}

// RefusedError has every page that a change may not take down. errors.Is finds
// the reason of each.
type RefusedError struct {
	Refusals []Refusal
	// Grace is how long after its publication a page can still be taken down.
	Grace time.Duration
}

// Error implements error.
func (e *RefusedError) Error() string {
	parts := make([]string, len(e.Refusals))
	for i, r := range e.Refusals {
		parts[i] = string(r.Path) + ": " + r.Err.Error()
		if r.To != "" {
			parts[i] += " (from " + r.From + " to " + r.To + ")"
		}
		if r.Publication.Reason != "" {
			parts[i] += " (" + r.Publication.Reason + ")"
		}
	}
	return strings.Join(parts, "; ")
}

// Unwrap returns the reasons.
func (e *RefusedError) Unwrap() (errs []error) {
	for _, r := range e.Refusals {
		errs = append(errs, r.Err)
	}
	return errs
}

// CheckTakeDowns reports, without saving anything, whether a change may take
// down the pages that it does. The error is a *RefusedError with every page
// that must stay. Save and Undo check the same.
//
// A change takes a page down if it deletes its file or makes it a draft. That
// is free as long as the page was never published, and for a while after.
// Later, or if nobody can tell, only an Override allows it. Deleting the file
// of a term, a taxonomy or the home page takes nothing down, as Hugo makes
// those pages without one.
//
// A change also takes a page down if Hugo would no longer put it in the site,
// for example because it expired, or if its URL changes and the old one does
// not lead to the new one.
func (s *Site) CheckTakeDowns(ctx context.Context, edits []sitefiles.Edit, by By, reason string, o *Override) (err error) {
	var urls []URLChange

	_, urls, err = s.settleURLs(ctx, s.db, edits, urlWishes{excused: o.counts(by, reason)})
	if err == nil {
		err = s.checkTakeDowns(ctx, s.db, edits, urls, by, reason, o)
	}
	return err
}

// counts returns the pages that an override lets go, given who asks and why.
func (o *Override) counts(by By, reason string) (pages []sitefiles.Path) {
	if o != nil && by.Source.Kind == SourceCommandLine && strings.TrimSpace(reason) != "" {
		pages = o.Pages
	}
	return pages
}

// Allowance says whether a page may be taken down without an Override.
type Allowance struct {
	// Err is why not, as in Refusal, or nil.
	Err error
	// Until is when it no longer may be, if it was published a short while
	// ago, or else zero.
	Until       time.Time
	Publication Publication
}

// MayTakeDown tells, for one page, what CheckTakeDowns would say now. It is
// only advice, as the answer can change with time.
func (s *Site) MayTakeDown(ctx context.Context, file sitefiles.Path) (a Allowance, err error) {
	var settings Settings
	var now = time.Now()

	settings, err = loadSettings(ctx, s.store)
	if err != nil {
		goto end
	}
	a.Publication, err = s.Published(ctx, file)
	if err != nil {
		goto end
	}
	a.Err = a.Publication.mayEnd(now, settings.publishGrace())
	if a.Err == nil && a.Publication.State == PublishedOnce {
		a.Until = a.Publication.First.Add(settings.publishGrace())
	}
end:
	return a, err
}

func (s *Site) checkTakeDowns(ctx context.Context, q querier, edits []sitefiles.Edit, urls []URLChange, by By, reason string, o *Override) (err error) {
	var down []Refusal
	var settings Settings
	var e *evidence
	var refused *RefusedError

	down, err = takeDowns(ctx, q, edits)
	if err != nil {
		goto end
	}
	for _, u := range urls {
		// A file that moved is deleted at its old place, but nothing else is.
		down = slices.DeleteFunc(down, func(r Refusal) bool { return r.Path == u.Path })
		if !u.Redirected {
			down = append(down, Refusal{Path: u.Path, From: u.From, To: u.To})
		}
	}
	if len(down) == 0 {
		goto end
	}
	settings, err = loadSettings(ctx, s.store)
	if err != nil {
		goto end
	}
	e, err = s.gatherEvidence(ctx, q, func(file sitefiles.Path) bool {
		return slices.ContainsFunc(down, func(r Refusal) bool { return r.Path == file })
	})
	if err != nil {
		goto end
	}
	refused = &RefusedError{Grace: settings.publishGrace()}
	for _, r := range down {
		r.Publication = e.publication(r.Path)
		r.Err = URLChange{To: r.To, Publication: r.Publication}.mayHappen(time.Now(), refused.Grace)
		if r.Err != nil && o != nil && slices.Contains(o.Pages, r.Path) {
			r.Err = nil
			if !slices.Contains(o.counts(by, reason), r.Path) {
				r.Err = ErrOverrideRefused
			}
		}
		if r.Err != nil {
			refused.Refusals = append(refused.Refusals, r)
		}
	}
	if len(refused.Refusals) > 0 {
		err = refused
	}
end:
	return err
}

// mayEnd returns why a page has to stay as it is, or nil.
func (p Publication) mayEnd(now time.Time, grace time.Duration) (err error) {
	switch {
	case p.State == NeverPublished:
	case p.State != PublishedOnce:
		err = ErrPublicationUnknown
	case now.Sub(p.First) > grace:
		err = ErrWasPublished
	case !p.Exact, p.First.Sub(now) > clockError:
		// It may have been long ago after all.
		err = ErrPublicationUnknown
	}
	return err
}

// takeDowns returns the pages that the edits take down, if they are live.
func takeDowns(ctx context.Context, q querier, edits []sitefiles.Edit) (down []Refusal, err error) {
	var kind string

	for _, e := range edits {
		if !isContent(e.Path) || !e.Before.Exists {
			continue
		}
		if e.After.Exists && !becomesDraft(e.Before.Data, e.After.Data) {
			continue
		}
		kind, err = kindOf(ctx, q, e.Path)
		if err != nil {
			goto end
		}
		deleted := !e.After.Exists
		switch kind {
		case KindResource, "":
			continue
		case KindHome, KindTaxonomy, KindTerm:
			if deleted {
				continue
			}
		}
		down = append(down, Refusal{Path: e.Path, Deleted: deleted})
	}
end:
	return down, err
}

// becomesDraft reports whether an edit makes a live page a draft. Only `true`
// is sure to make a draft, but Hugo takes some texts and numbers for it too, so
// a value that is neither absent nor `false` counts when it is new.
func becomesDraft(before, after []byte) (becomes bool) {
	var was frontmatter.Value
	var is frontmatter.Value

	old, oldErr := frontmatter.Parse(before)
	doc, err := frontmatter.Parse(after)
	if err != nil {
		goto end
	}
	is = doc.Get(draftKey)
	if oldErr == nil {
		was = old.Get(draftKey)
	}
	becomes = !was.Equal(yes) && !is.Equal(was) && is != frontmatter.Absent && !is.Equal(no)
end:
	return becomes
}

// kindOf returns what a content file is, or "" if it is none of the site's
// pages. A file that could not be read counts as a regular page.
func kindOf(ctx context.Context, q querier, file sitefiles.Path) (kind string, err error) {
	var isData bool

	err = eachRow(ctx, q, `SELECT kind FROM pages WHERE path = ?`, func(scan scanFunc) error {
		return scan(&kind)
	}, string(file))
	if err != nil || kind != "" {
		goto end
	}
	err = q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM data_files WHERE path = ?)`, string(file)).Scan(&isData)
	if err != nil || isData {
		goto end
	}
	kind = KindPage
	// Such as plain HTML that comes with a page.
	err = eachRow(ctx, q, `SELECT path FROM pages WHERE kind = ? AND path LIKE '%/`+leafName+`.%'`, func(scan scanFunc) error {
		var other string
		err := scan(&other)
		below := strings.HasPrefix(string(file), path.Dir(other)+"/")
		if below && (path.Dir(other) != path.Dir(string(file)) || !IsIndex(file)) {
			kind = KindResource
		}
		return err
	}, KindPage)
end:
	if err != nil {
		err = NewErr(ErrDatabase, "path", file, err)
	}
	return kind, err
}

// publishGrace returns the site's own grace period, or the usual one.
func (s Settings) publishGrace() (grace time.Duration) {
	grace = DefaultPublishGrace
	if s.PublishGrace != nil {
		grace = time.Duration(*s.PublishGrace)
	}
	return grace
}

// Duration is a time.Duration that is written like 4h or 1h30m.
type Duration time.Duration

// UnmarshalText implements encoding.TextUnmarshaler.
func (d *Duration) UnmarshalText(text []byte) (err error) {
	var parsed time.Duration

	parsed, err = time.ParseDuration(string(text))
	if err == nil && parsed < 0 {
		err = errors.New("it is less than nothing")
	}
	*d = Duration(parsed)
	return err
}
