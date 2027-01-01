package engine

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/newclarity/javert/datafile"
	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/sitefiles"
)

// Base is the version of the site an edit started from. Give at least one of
// its fields.
type Base struct {
	// Revision is the whole site's; any change since then stops the save.
	Revision Revision
	// Files holds the versions of the files the edit is about, so that saves
	// of other files do not get in its way. The edit may change no others.
	Files map[sitefiles.Path]sitefiles.Version
	// Exact makes a save fail if one of Files changed on disk since it was
	// loaded. Otherwise the save keeps both changes if it can.
	Exact bool
}

// Request describes a save.
type Request struct {
	By      By
	Message string
	// Reason is why, in the author's words. Most changes need none.
	Reason string
	Base   Base
	// Edit makes the change, with SQL. If it is nil, the edits that are in
	// the database already are saved. The connection is Edit's alone until it
	// returns, and its changes are dropped if the save fails.
	Edit func(ctx context.Context, tx *sql.Tx) error
	// Files creates, replaces or deletes whole files in the same save. Each
	// says what the file held before, so Base need not list them.
	Files []sitefiles.Edit
	// KeepURLs adds a redirect, as an alias, wherever the URL of a published
	// page changes. That can add pages to the change that it was not about.
	KeepURLs bool
	// Override is nil except to take down pages that were published.
	Override *Override
}

// UndoRequest describes an undo.
type UndoRequest struct {
	By     By
	Reason string
	// KeepURLs is as in Request. Without it, the files become exactly as they
	// were before the change, or nothing is done.
	KeepURLs bool
	// Override is as in Request, since taking back a change can take a page
	// down as well.
	Override *Override
}

// Change is a save in the history.
type Change struct {
	ID      int64
	Batch   string
	By      By
	Message string
	Reason  string
	Time    time.Time
	// Undoes is the id of the change this one took back, or 0.
	Undoes int64
	// Undone reports whether a later change took this one back.
	Undone bool
	// Erased reports whether some of what the change did was erased for good.
	// It cannot be undone then.
	Erased bool
	Files  []sitefiles.Path
}

// Saved is the result of a save.
type Saved struct {
	// ID is the change's id in the history, or 0 if there was nothing to save.
	ID int64
	// Plan is what was done, or if there were conflicts, what was not.
	Plan *Plan
	// Redirects are those that were made because of KeepURLs.
	Redirects []Redirect
	// Revision is the site's version after the save.
	Revision Revision
}

// Save writes edits to the site's files, all of them or none, and loads the
// site again. Edits made in the files since they were loaded are kept. If
// both sides changed the same thing, Save returns ErrConflict and saves
// nothing. After any error but ErrSavedNotLoaded, a zero ID in the result
// means the files are as they were.
func (s *Site) Save(ctx context.Context, r Request) (saved Saved, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) (err error) {
		saved.Plan, err = s.planRequest(ctx, tx, r)
		if err != nil {
			goto end
		}
		saved.Redirects, err = s.settlePlan(ctx, tx, saved.Plan, urlWishes{keep: r.KeepURLs, excused: r.Override.counts(r.By, r.Reason)})
		if err != nil {
			goto end
		}
		saved.ID, err = s.apply(ctx, tx, saved.Plan, newBatch(r.By, r.Message, r.Reason), r.By, r.Override)
		if err != nil {
			goto end
		}
		saved.Revision, err = readRevision(ctx, tx)
	end:
		return err
	})
	return s.confirm(ctx, saved, err)
}

// planRequest makes the edit in the transaction, and works out what it does to
// the files.
func (s *Site) planRequest(ctx context.Context, tx *sql.Tx, r Request) (plan *Plan, err error) {
	err = r.check(ctx, s.store, tx)
	if err != nil {
		goto end
	}
	if r.Edit != nil || len(r.Files) > 0 {
		// Someone else's unsaved edits must not go out under this name.
		err = s.checkSaved(ctx, tx)
		if err != nil {
			goto end
		}
	}
	if r.Edit != nil {
		err = r.Edit(ctx, tx)
		if err != nil {
			err = NewErr(ErrEditing, err)
			goto end
		}
	}
	plan, err = makePlan(ctx, s.store, tx, r.Files...)
	if err != nil {
		goto end
	}
	err = r.checkFiles(plan)
end:
	return plan, err
}

// settlePlan finds out what a plan does to URLs, and adds the redirects that
// are wanted. apply then has what it needs to check.
func (s *Site) settlePlan(ctx context.Context, q querier, plan *Plan, w urlWishes) (redirects []Redirect, err error) {
	var edits []sitefiles.Edit

	if plan.err() != nil || len(plan.relabeled) > 0 {
		// Nothing will be saved.
		goto end
	}
	edits, plan.urls, err = s.settleURLs(ctx, q, plan.edits, w)
	if err != nil {
		goto end
	}
	for _, e := range edits {
		i := slices.IndexFunc(plan.edits, func(old sitefiles.Edit) bool { return old.Path == e.Path })
		if i >= 0 && plan.edits[i].After.Version() == e.After.Version() {
			continue
		}
		at := slices.IndexFunc(plan.Changes, func(c FileChange) bool { return c.Path == e.Path })
		switch {
		case at < 0:
			plan.Changes = append(plan.Changes, FileChange{Path: e.Path, Keys: []string{aliasesKey}})
		case !containsFold(plan.Changes[at].Keys, aliasesKey) && !slices.Contains(plan.Changes[at].Keys, WholeFile):
			plan.Changes[at].Keys = append(plan.Changes[at].Keys, aliasesKey)
		}
	}
	plan.edits = edits
	if w.keep {
		redirects = redirectsOf(plan.urls)
	}
end:
	return redirects, err
}

// check checks who is saving, and that the site is as they last saw it.
func (r Request) check(ctx context.Context, store sitefiles.Store, tx *sql.Tx) (err error) {
	var now sitefiles.Content
	var revision Revision
	var version sitefiles.Version

	err = r.By.check()
	if err != nil {
		goto end
	}
	if r.Base.Revision == "" && len(r.Base.Files) == 0 {
		err = NewErr(ErrNoBase)
		goto end
	}
	revision, err = readRevision(ctx, tx)
	if err != nil {
		goto end
	}
	if r.Base.Revision != "" && r.Base.Revision != revision {
		err = NewErr(ErrStale, "started_from", r.Base.Revision, "now", revision)
		goto end
	}
	for file, started := range r.Base.Files {
		version, err = readVersion(ctx, tx, file)
		if err != nil {
			goto end
		}
		if version != started {
			err = NewErr(ErrStale, "path", file, "started_from", started, "now", version)
			goto end
		}
		if !r.Base.Exact {
			continue
		}
		now, err = read(ctx, store, file)
		if err != nil {
			goto end
		}
		if now.Version() != started {
			err = NewErr(ErrStale, "path", file, "started_from", started, "in_the_file", now.Version())
			goto end
		}
	}
end:
	return err
}

// checkFiles checks that the version was given of every file being changed.
func (r Request) checkFiles(plan *Plan) (err error) {
	if r.Base.Revision != "" {
		goto end
	}
	for _, change := range plan.Changes {
		if slices.ContainsFunc(r.Files, func(e sitefiles.Edit) bool { return e.Path == change.Path }) {
			continue
		}
		_, listed := r.Base.Files[change.Path]
		if !listed {
			err = NewErr(ErrUnlistedFile, "path", change.Path)
			goto end
		}
	}
end:
	return err
}

func newBatch(by By, message, reason string) sitefiles.Batch {
	return sitefiles.Batch{ID: rand.Text(), Author: by.Author, Source: string(by.Source.Kind), SourceID: by.Source.ID,
		SourceName: by.Source.Name, Message: message, Reason: reason, Time: time.Now().UTC()}
}

// apply carries out a plan and brings the database up to date. Every change
// goes through it, so it is where the rule about taking down pages is kept.
func (s *Site) apply(ctx context.Context, tx *sql.Tx, plan *Plan, batch sitefiles.Batch, by By, o *Override) (id int64, err error) {
	err = plan.err()
	if err != nil {
		goto end
	}
	if len(plan.relabeled) > 0 {
		err = NewErr(ErrNeedsPlan, "term", plan.relabeled[0].slug, "label", plan.relabeled[0].label)
		goto end
	}
	if len(plan.edits) == 0 {
		// The files may hold these very edits already, made by someone else.
		err = s.rebuild(ctx, tx)
		goto end
	}
	err = s.checkTakeDowns(ctx, tx, plan.edits, plan.urls, by, batch.Reason, o)
	if err != nil {
		goto end
	}
	batch.Edits = plan.edits
	err = s.store.Apply(ctx, batch)
	if err != nil {
		err = NewErr(ErrSaving, err)
		goto end
	}
	// The files are saved, so a caller giving up now must not stop the rest.
	ctx = context.WithoutCancel(ctx)
	id, err = record(ctx, tx, batch)
	if err == nil {
		err = s.rebuild(ctx, tx)
	}
	if err != nil {
		err = NewErr(ErrSavedNotLoaded, "batch", batch.ID, err)
	}
end:
	return id, err
}

// confirm tells the store that a change is in the history.
func (s *Site) confirm(ctx context.Context, saved Saved, err error) (Saved, error) {
	var batch string

	if err != nil {
		saved.ID = 0
		goto end
	}
	if saved.ID == 0 {
		goto end
	}
	ctx = context.WithoutCancel(ctx)
	err = s.db.QueryRowContext(ctx, `SELECT batch FROM changes WHERE id = ?`, saved.ID).Scan(&batch)
	if err == nil {
		err = s.store.Confirm(ctx, batch)
	}
end:
	return saved, err
}

// record adds a batch to the history, once.
func record(ctx context.Context, tx *sql.Tx, batch sitefiles.Batch) (id int64, err error) {
	var result sql.Result
	var added int64

	result, err = tx.ExecContext(ctx, `
		INSERT INTO changes (batch, author, source, source_id, source_name, message, reason, saved_at, undoes)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, nullif(?, '')) ON CONFLICT (batch) DO NOTHING`,
		batch.ID, batch.Author, batch.Source, batch.SourceID, batch.SourceName, batch.Message, batch.Reason,
		batch.Time.Format(time.RFC3339Nano), batch.Undoes)
	if err != nil {
		goto end
	}
	added, err = result.RowsAffected()
	if err != nil {
		goto end
	}
	err = tx.QueryRowContext(ctx, `SELECT id FROM changes WHERE batch = ?`, batch.ID).Scan(&id)
	if err != nil || added == 0 {
		goto end
	}
	for _, e := range batch.Edits {
		_, err = tx.ExecContext(ctx, `INSERT INTO change_files (change_id, path, before, before_mode, after, after_mode)
			VALUES (?, ?, ?, nullif(?, 0), ?, nullif(?, 0))`,
			id, string(e.Path), blob(e.Before), int64(e.Before.Mode), blob(e.After), int64(e.After.Mode))
		if err != nil {
			goto end
		}
	}
end:
	return id, err
}

// blob returns content for a column where NULL means there is no file.
func blob(c sitefiles.Content) (v any) {
	if c.Exists {
		v = append([]byte{}, c.Data...)
	}
	return v
}

// History returns the changes saved, newest first.
func (s *Site) History(ctx context.Context) (changes []Change, err error) {
	changes, _, err = s.HistoryPart(ctx, math.MaxInt, 0)
	return changes, err
}

// HistoryPart returns at most limit changes, newest first, after leaving out
// the first offset ones. total is how many there are in all.
func (s *Site) HistoryPart(ctx context.Context, limit, offset int) (changes []Change, total int, err error) {
	var undoes []string
	var index = map[int64]int{}
	var ids = map[string]int64{}
	// undone holds the batches that a change still in effect took back.
	var undone = map[string]bool{}

	err = eachRow(ctx, s.db, `
		SELECT id, batch, author, source, source_id, source_name, message, reason, saved_at, coalesce(undoes, ''),
			EXISTS (SELECT 1 FROM change_files WHERE change_id = changes.id AND erased = 1)
		FROM changes ORDER BY id DESC`, func(scan scanFunc) error {
		var c Change
		var at, undid string
		err := scan(&c.ID, &c.Batch, &c.By.Author, &c.By.Source.Kind, &c.By.Source.ID, &c.By.Source.Name, &c.Message, &c.Reason, &at, &undid, &c.Erased)
		if err != nil {
			return err
		}
		c.Time, err = time.Parse(time.RFC3339Nano, at)
		c.Undone = undone[c.Batch]
		if undid != "" && !c.Undone {
			undone[undid] = true
		}
		undoes = append(undoes, undid)
		ids[c.Batch] = c.ID
		index[c.ID] = len(changes)
		changes = append(changes, c)
		return err
	})
	if err != nil {
		goto end
	}
	for i := range changes {
		changes[i].Undoes = ids[undoes[i]]
	}
	total = len(changes)
	offset = min(offset, total)
	changes = changes[offset : offset+min(limit, total-offset)]
	if len(changes) == 0 {
		goto end
	}
	err = eachRow(ctx, s.db, `SELECT change_id, path FROM change_files WHERE change_id BETWEEN ? AND ? ORDER BY change_id, path`, func(scan scanFunc) error {
		var id int64
		var file sitefiles.Path
		err := scan(&id, &file)
		i, exists := index[id]
		if exists {
			changes[i-offset].Files = append(changes[i-offset].Files, file)
		}
		return err
	}, changes[len(changes)-1].ID, changes[0].ID)
end:
	if err != nil {
		err = NewErr(ErrDatabase, err)
	}
	return changes, total, err
}

// ChangeByID returns one change of the history, or ErrNoChange.
func (s *Site) ChangeByID(ctx context.Context, id int64) (c Change, err error) {
	var changes []Change
	var i int

	changes, err = s.History(ctx)
	if err != nil {
		goto end
	}
	i = slices.IndexFunc(changes, func(c Change) bool { return c.ID == id })
	if i < 0 {
		err = NewErr(ErrNoChange, "change", id)
		goto end
	}
	c = changes[i]
end:
	return c, err
}

// Undo takes back a saved change, as a new change of its own that can be
// undone too. Later edits to other parts of the same files stay; if something
// the change touched was edited since, Undo returns ErrConflict and saves
// nothing.
func (s *Site) Undo(ctx context.Context, id int64, r UndoRequest) (saved Saved, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) (err error) {
		var p *planner
		var batch sitefiles.Batch
		var config *hugoconf.Config

		err = r.By.check()
		if err != nil {
			goto end
		}
		err = s.checkSaved(ctx, tx)
		if err != nil {
			goto end
		}
		config, err = hugoconf.Load(ctx, s.store, s.environment)
		if err != nil {
			// The undo may be what mends it.
			config = nil
		}
		p, batch, err = planUndo(ctx, s.store, config, tx, id, r)
		if err != nil {
			goto end
		}
		saved.Plan = p.plan
		saved.Redirects, err = s.settleUndo(ctx, tx, p.plan, batch.Undoes, urlWishes{keep: r.KeepURLs, excused: r.Override.counts(r.By, r.Reason)})
		if err != nil {
			goto end
		}
		saved.ID, err = s.apply(ctx, tx, p.plan, batch, r.By, r.Override)
		if err != nil {
			goto end
		}
		saved.Revision, err = readRevision(ctx, tx)
	end:
		return err
	})
	return s.confirm(ctx, saved, err)
}

// settleUndo is settlePlan for taking back the change with a batch.
func (s *Site) settleUndo(ctx context.Context, q querier, plan *Plan, undone string, w urlWishes) (redirects []Redirect, err error) {
	var at string

	err = q.QueryRowContext(ctx, `SELECT saved_at FROM changes WHERE batch = ?`, undone).Scan(&at)
	if err == nil {
		w.undone, err = time.Parse(time.RFC3339Nano, at)
	}
	if err != nil {
		err = NewErr(ErrDatabase, err)
		goto end
	}
	redirects, err = s.settlePlan(ctx, q, plan, w)
end:
	return redirects, err
}

// planUndo works out how to take back a change.
func planUndo(ctx context.Context, store sitefiles.Store, config *hugoconf.Config, tx *sql.Tx, id int64, r UndoRequest) (p *planner, batch sitefiles.Batch, err error) {
	var edits []sitefiles.Edit

	batch, err = undoBatch(ctx, tx, id, r)
	if err != nil {
		goto end
	}
	edits, err = changeFiles(ctx, tx, id)
	if err != nil {
		goto end
	}
	p, err = newPlanner(ctx, store, tx)
	if err != nil {
		goto end
	}
	edits, err = p.undoMoved(ctx, config, edits)
	if err != nil {
		goto end
	}
	for _, e := range edits {
		err = p.undo(ctx, tx, e)
		if err != nil {
			goto end
		}
	}
	if p.plan.Empty() {
		err = NewErr(ErrNothingToUndo, "change", id)
	}
end:
	return p, batch, err
}

func undoBatch(ctx context.Context, tx *sql.Tx, id int64, r UndoRequest) (batch sitefiles.Batch, err error) {
	var undone, message string
	var already bool

	err = tx.QueryRowContext(ctx, `SELECT batch, message FROM changes WHERE id = ?`, id).Scan(&undone, &message)
	if errors.Is(err, sql.ErrNoRows) {
		err = NewErr(ErrNoChange, "change", id)
	}
	if err != nil {
		goto end
	}
	// An undo that was itself undone leaves the change in effect again.
	err = tx.QueryRowContext(ctx, `
		WITH RECURSIVE chain (batch, depth) AS (
			SELECT ?, 0
			UNION ALL
			SELECT (SELECT c.batch FROM changes c WHERE c.undoes = chain.batch ORDER BY c.id DESC LIMIT 1), depth + 1
			FROM chain WHERE batch IS NOT NULL
		)
		SELECT max(depth) % 2 = 0 FROM chain`, undone).Scan(&already)
	if err != nil {
		goto end
	}
	if already {
		err = NewErr(ErrAlreadyUndone, "change", id)
		goto end
	}
	batch = newBatch(r.By, "Undo: "+message, r.Reason)
	batch.Undoes = undone
end:
	return batch, err
}

func changeFiles(ctx context.Context, tx *sql.Tx, id int64) (edits []sitefiles.Edit, err error) {
	err = eachRow(ctx, tx, `SELECT path, before IS NOT NULL, before, coalesce(before_mode, 0), after IS NOT NULL, after, coalesce(after_mode, 0), erased FROM change_files WHERE change_id = ? ORDER BY path`, func(scan scanFunc) error {
		var e sitefiles.Edit
		var erased bool
		err := scan(&e.Path, &e.Before.Exists, &e.Before.Data, &e.Before.Mode, &e.After.Exists, &e.After.Data, &e.After.Mode, &erased)
		if erased {
			err = NewErr(ErrErased, "change", id, "path", e.Path)
		}
		edits = append(edits, e)
		return err
	}, id)
	return edits, err
}

// undo plans taking back one file's edit.
func (p *planner) undo(ctx context.Context, tx querier, e sitefiles.Edit) (err error) {
	var now sitefiles.Content
	var docs [3]*frontmatter.Doc
	var changed []string
	var conflicts []Conflict
	var s sides
	var language string

	now, err = read(ctx, p.store, e.Path)
	if err != nil {
		goto end
	}
	if !isContent(e.Path) && now.Version() != e.After.Version() && now.Exists && e.Before.Exists && e.After.Exists {
		// Other lines of it can have changed since.
		merged, ok := datafile.Merge(e.After.Data, e.Before.Data, now.Data)
		if ok {
			p.plan.add(e.Path, []string{WholeFile}, now, sitefiles.FileContent(merged))
			goto end
		}
	}
	if now.Version() == e.After.Version() || !now.Exists || !e.Before.Exists || !e.After.Exists || !isContent(e.Path) {
		err = p.wholeFile(ctx, e.Path, e.After, e.Before)
		goto end
	}
	for i, c := range []sitefiles.Content{e.After, e.Before, now} {
		docs[i], err = frontmatter.Parse(c.Data)
		if err != nil {
			p.plan.conflict(e.Path, "the file can no longer be read: "+err.Error())
			err = nil
			goto end
		}
	}
	err = eachRow(ctx, tx, `SELECT language FROM pages WHERE path = ?`, func(scan scanFunc) error {
		return scan(&language)
	}, string(e.Path))
	if err != nil {
		goto end
	}
	s = sides{base: docs[0].Get, want: docs[1].Get, baseBody: docs[0].Body(), wantBody: docs[1].Body()}
	for _, key := range append(docs[0].Keys(), docs[1].Keys()...) {
		if !containsFold(s.keys, key) {
			s.keys = append(s.keys, key)
		}
	}
	changed, conflicts, err = mergeInto(docs[2], e.Path, s, func(key string) bool { return p.isTaxonomy(language, key) })
	if err != nil {
		goto end
	}
	p.plan.Conflicts = append(p.plan.Conflicts, conflicts...)
	p.plan.add(e.Path, changed, now, sitefiles.FileContent(docs[2].Bytes()))
end:
	return err
}
