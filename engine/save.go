package engine

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/newclarity/javert/frontmatter"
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
}

// Request describes a save.
type Request struct {
	Author  string
	Message string
	Base    Base
	// Edit makes the change, with SQL. If it is nil, the edits that are in
	// the database already are saved. The connection is Edit's alone until it
	// returns, and its changes are dropped if the save fails.
	Edit func(ctx context.Context, tx *sql.Tx) error
}

// Change is a save in the history.
type Change struct {
	ID      int64
	Batch   string
	Author  string
	Message string
	Time    time.Time
	// Undoes is the id of the change this one took back, or 0.
	Undoes int64
	// Undone reports whether a later change took this one back.
	Undone bool
	Files  []sitefiles.Path
}

// Saved is the result of a save.
type Saved struct {
	// ID is the change's id in the history, or 0 if there was nothing to save.
	ID int64
	// Plan is what was done, or if there were conflicts, what was not.
	Plan *Plan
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
		err = r.check(ctx, tx)
		if err != nil {
			goto end
		}
		if r.Edit != nil {
			// Someone else's unsaved edits must not go out under this name.
			err = s.checkSaved(ctx, tx)
			if err != nil {
				goto end
			}
			err = r.Edit(ctx, tx)
			if err != nil {
				err = NewErr(ErrEditing, err)
				goto end
			}
		}
		saved.Plan, err = makePlan(ctx, s.store, tx)
		if err != nil {
			goto end
		}
		err = r.checkFiles(saved.Plan)
		if err != nil {
			goto end
		}
		saved.ID, err = s.apply(ctx, tx, saved.Plan, newBatch(r.Author, r.Message))
		if err != nil {
			goto end
		}
		saved.Revision, err = readRevision(ctx, tx)
	end:
		return err
	})
	return s.confirm(ctx, saved, err)
}

// check checks who is saving, and that the site is as they last saw it.
func (r Request) check(ctx context.Context, tx *sql.Tx) (err error) {
	var revision Revision
	var version sitefiles.Version

	if strings.TrimSpace(r.Author) == "" {
		err = NewErr(ErrNoAuthor)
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
		_, listed := r.Base.Files[change.Path]
		if !listed {
			err = NewErr(ErrUnlistedFile, "path", change.Path)
			goto end
		}
	}
end:
	return err
}

func newBatch(author, message string) sitefiles.Batch {
	return sitefiles.Batch{ID: rand.Text(), Author: author, Message: message, Time: time.Now().UTC()}
}

// apply carries out a plan and brings the database up to date.
func (s *Site) apply(ctx context.Context, tx *sql.Tx, plan *Plan, batch sitefiles.Batch) (id int64, err error) {
	err = plan.err()
	if err != nil {
		goto end
	}
	if len(plan.edits) == 0 {
		// The files may hold these very edits already, made by someone else.
		err = s.rebuild(ctx, tx)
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

	result, err = tx.ExecContext(ctx, `INSERT INTO changes (batch, author, message, saved_at, undoes) VALUES (?, ?, ?, ?, nullif(?, '')) ON CONFLICT (batch) DO NOTHING`,
		batch.ID, batch.Author, batch.Message, batch.Time.Format(time.RFC3339Nano), batch.Undoes)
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
		_, err = tx.ExecContext(ctx, `INSERT INTO change_files (change_id, path, before, after) VALUES (?, ?, ?, ?)`,
			id, string(e.Path), blob(e.Before), blob(e.After))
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
	var undoes []string
	var index = map[int64]int{}
	var ids = map[string]int64{}
	// undone holds the batches that a change still in effect took back.
	var undone = map[string]bool{}

	err = eachRow(ctx, s.db, `SELECT id, batch, author, message, saved_at, coalesce(undoes, '') FROM changes ORDER BY id DESC`, func(scan scanFunc) error {
		var c Change
		var at, undid string
		err := scan(&c.ID, &c.Batch, &c.Author, &c.Message, &at, &undid)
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
	err = eachRow(ctx, s.db, `SELECT change_id, path FROM change_files ORDER BY change_id, path`, func(scan scanFunc) error {
		var id int64
		var file sitefiles.Path
		err := scan(&id, &file)
		i, exists := index[id]
		if exists {
			changes[i].Files = append(changes[i].Files, file)
		}
		return err
	})
end:
	if err != nil {
		err = NewErr(ErrDatabase, err)
	}
	return changes, err
}

// Undo takes back a saved change, as a new change of its own that can be
// undone too. Later edits to other parts of the same files stay; if something
// the change touched was edited since, Undo returns ErrConflict and saves
// nothing.
func (s *Site) Undo(ctx context.Context, id int64, author string) (saved Saved, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) (err error) {
		var p *planner
		var edits []sitefiles.Edit
		var batch sitefiles.Batch

		if strings.TrimSpace(author) == "" {
			err = NewErr(ErrNoAuthor)
			goto end
		}
		batch, err = undoBatch(ctx, tx, id, author)
		if err != nil {
			goto end
		}
		err = s.checkSaved(ctx, tx)
		if err != nil {
			goto end
		}
		edits, err = changeFiles(ctx, tx, id)
		if err != nil {
			goto end
		}
		p, err = newPlanner(ctx, s.store, tx)
		if err != nil {
			goto end
		}
		for _, e := range edits {
			err = p.undo(ctx, tx, e)
			if err != nil {
				goto end
			}
		}
		saved.Plan = p.plan
		if p.plan.Empty() {
			err = NewErr(ErrNothingToUndo, "change", id)
			goto end
		}
		saved.ID, err = s.apply(ctx, tx, p.plan, batch)
		if err != nil {
			goto end
		}
		saved.Revision, err = readRevision(ctx, tx)
	end:
		return err
	})
	return s.confirm(ctx, saved, err)
}

func undoBatch(ctx context.Context, tx *sql.Tx, id int64, author string) (batch sitefiles.Batch, err error) {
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
	batch = newBatch(author, "Undo: "+message)
	batch.Undoes = undone
end:
	return batch, err
}

func changeFiles(ctx context.Context, tx *sql.Tx, id int64) (edits []sitefiles.Edit, err error) {
	err = eachRow(ctx, tx, `SELECT path, before IS NOT NULL, before, after IS NOT NULL, after FROM change_files WHERE change_id = ? ORDER BY path`, func(scan scanFunc) error {
		var e sitefiles.Edit
		err := scan(&e.Path, &e.Before.Exists, &e.Before.Data, &e.After.Exists, &e.After.Data)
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
