package engine

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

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
	// Deleted is true if the file would be deleted, and false if the page
	// would become a draft. Either way its URL stops working.
	Deleted     bool
	Publication Publication
	// Err is ErrWasPublished, ErrPublicationUnknown or ErrOverrideRefused.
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
func (s *Site) CheckTakeDowns(ctx context.Context, edits []sitefiles.Edit, by By, reason string, o *Override) error {
	return s.checkTakeDowns(ctx, s.db, edits, by, reason, o)
}

func (s *Site) checkTakeDowns(ctx context.Context, q querier, edits []sitefiles.Edit, by By, reason string, o *Override) (err error) {
	var down []Refusal
	var settings Settings
	var e *evidence
	var refused *RefusedError

	down, err = takeDowns(ctx, q, edits)
	if err != nil || len(down) == 0 {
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
		r.Err = r.Publication.mayEnd(time.Now(), refused.Grace)
		if r.Err != nil && o != nil && slices.Contains(o.Pages, r.Path) {
			r.Err = nil
			if by.Source.Kind != SourceCommandLine || strings.TrimSpace(reason) == "" {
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
		if e.After.Exists {
			before, beforeKnown := isLive(e.Before.Data)
			after, afterKnown := isLive(e.After.Data)
			if beforeKnown && !before || !afterKnown || after {
				continue
			}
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
		if below && (path.Dir(other) != path.Dir(string(file)) || !isIndex(file)) {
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

// isIndex reports whether a file is the one that makes its folder a page, in
// any language.
func isIndex(file sitefiles.Path) bool {
	name, _, _ := strings.Cut(path.Base(string(file)), ".")
	return isContent(file) && (strings.EqualFold(name, leafName) || strings.EqualFold(name, branchName))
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
