package engine

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitehistory"
)

const draftKey = "draft"

// PublishState says whether a page was ever published.
type PublishState string

const (
	// PublishedOnce means that the site's Git history, or Javert's own, holds
	// a version of the page that was not a draft. It may be a draft now, or
	// gone.
	PublishedOnce PublishState = "published"
	// NeverPublished means that both were read and neither holds one.
	NeverPublished PublishState = "never"
	// PublishUnknown means that nothing shows the page was published, but
	// something could not be read. Treat it as published.
	PublishUnknown PublishState = "unknown"
)

// Publication is what is known about when a page was first published.
type Publication struct {
	State PublishState
	// First is when the page was first published, as far as can be seen. It is
	// zero unless State is PublishedOnce.
	First time.Time
	// Exact is false if the page may have been published before First.
	Exact bool
	// Reason is why the state is unknown or First is not exact, or "".
	Reason string
}

// Publications is what is known about every page.
type Publications struct {
	// Pages has every page of the site now, and those that are gone but are in
	// a history.
	Pages map[sitefiles.Path]Publication
	// Incomplete is why other pages, now gone, may have been published without
	// being in Pages, or "".
	Incomplete string
}

// Published tells whether a content file was ever published. The file need
// not exist any more. If the Git history cannot be read, that is not an error:
// the state is then PublishUnknown, unless Javert's own history has the answer.
func (s *Site) Published(ctx context.Context, file sitefiles.Path) (p Publication, err error) {
	var e *evidence

	e, err = s.gatherEvidence(ctx, s.db, func(other sitefiles.Path) bool { return other == file })
	if err != nil {
		goto end
	}
	p = e.publication(file)
end:
	return p, err
}

// AllPublished is Published for all pages at once, which takes about as long
// as for one.
func (s *Site) AllPublished(ctx context.Context) (all Publications, err error) {
	var e *evidence
	var config *hugoconf.Config

	config, err = hugoconf.Load(ctx, s.store, s.environment)
	if err != nil {
		goto end
	}
	// The history has the whole repository, with layouts and README files too.
	e, err = s.gatherEvidence(ctx, s.db, func(file sitefiles.Path) bool {
		return isContent(file) && slices.ContainsFunc(config.Roots, func(r hugoconf.Root) bool {
			return strings.HasPrefix(string(file), string(r.Source)+"/")
		})
	})
	if err != nil {
		goto end
	}
	err = eachRow(ctx, s.db, `SELECT path FROM pages UNION SELECT path FROM problems`, func(scan scanFunc) error {
		var file sitefiles.Path
		err := scan(&file)
		e.seen[file] = true
		return err
	})
	if err != nil {
		err = NewErr(ErrDatabase, err)
		goto end
	}
	all = Publications{Pages: map[sitefiles.Path]Publication{}, Incomplete: e.coverage.Missing}
	for file := range e.seen {
		all.Pages[file] = e.publication(file)
	}
end:
	return all, err
}

// evidence is what the histories say.
type evidence struct {
	coverage sitehistory.Coverage
	// seen has every file that is in a history.
	seen map[sitefiles.Path]bool
	// live has when a file was first not a draft.
	live map[sitefiles.Path]time.Time
	// unread has the files with a version that cannot be read.
	unread map[sitefiles.Path]bool
}

func (s *Site) gatherEvidence(ctx context.Context, q querier, wanted func(sitefiles.Path) bool) (e *evidence, err error) {
	e = &evidence{seen: map[sitefiles.Path]bool{}, live: map[sitefiles.Path]time.Time{}, unread: map[sitefiles.Path]bool{}}
	err = changeEvidence(ctx, q, e, wanted)
	if err != nil {
		goto end
	}
	if s.history == nil {
		e.coverage.Missing = "the site was opened without a way to read its Git history"
		goto end
	}
	e.coverage, err = s.history.Versions(ctx, wanted, func(v sitehistory.Version) error {
		e.add(v.Path, v.Time, v.Data)
		return nil
	})
	if errors.Is(err, sitehistory.ErrUnknown) && ctx.Err() == nil {
		e.coverage.Missing = err.Error()
		err = nil
	}
end:
	return e, err
}

// changeEvidence looks through Javert's own history.
func changeEvidence(ctx context.Context, q querier, e *evidence, wanted func(sitefiles.Path) bool) (err error) {
	err = eachRow(ctx, q, `SELECT f.path, c.saved_at, f.before, f.after, f.erased, f.erased_live FROM change_files f JOIN changes c ON c.id = f.change_id`, func(scan scanFunc) error {
		var file sitefiles.Path
		var at string
		var before, after []byte
		var saved time.Time
		var erased bool
		var erasedLive sql.NullBool

		err := scan(&file, &at, &before, &after, &erased, &erasedLive)
		if err != nil || !wanted(file) {
			return err
		}
		saved, err = time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return err
		}
		e.seen[file] = true
		if erased {
			e.note(file, saved, erasedLive.Bool, erasedLive.Valid)
		}
		for _, data := range [][]byte{before, after} {
			if data != nil {
				e.add(file, saved, data)
			}
		}
		return nil
	})
	if err != nil {
		err = NewErr(ErrDatabase, err)
	}
	return err
}

func (e *evidence) add(file sitefiles.Path, at time.Time, data []byte) {
	live, known := isLive(data)
	e.note(file, at, live, known)
}

// note records whether a file was live at a time, if that is known.
func (e *evidence) note(file sitefiles.Path, at time.Time, live, known bool) {
	e.seen[file] = true
	first, exists := e.live[file]
	switch {
	case !known:
		e.unread[file] = true
	case live && (!exists || at.Before(first)):
		e.live[file] = at
	}
}

// publication draws the conclusion for one file.
func (e *evidence) publication(file sitefiles.Path) (p Publication) {
	first, live := e.live[file]
	p.Reason = e.coverage.Gap(file)
	if p.Reason == "" && e.unread[file] {
		p.Reason = "an earlier version of the page cannot be read"
	}
	switch {
	case live:
		p.State, p.First, p.Exact = PublishedOnce, first, p.Reason == ""
	case p.Reason != "":
		p.State = PublishUnknown
	default:
		p.State = NeverPublished
	}
	return p
}

// isLive reports whether a content file is published by a normal build of the
// site, as far as the file itself says: whether it is not a draft. known is
// false if the file cannot be read.
func isLive(data []byte) (live, known bool) {
	doc, err := frontmatter.Parse(data)
	known = err == nil
	live = known && !doc.Get(draftKey).Equal(yes)
	return live, known
}
