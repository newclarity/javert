package engine

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"time"

	"github.com/newclarity/javert/sitefiles"
)

const (
	// planLife is how long a plan can be carried out.
	planLife = 24 * time.Hour
	// maxPlans is how many plans a site keeps.
	maxPlans = 20
)

// StoredPlan is a proposal that is kept in the site's database until it is
// carried out or too old.
type StoredPlan struct {
	*Proposal
	ID               string
	Created, Expires time.Time
	// Change is the id in the history once the plan is carried out, or 0.
	Change int64
}

// planNotes is what the database holds of a plan besides its files.
type planNotes struct {
	Redirects []Redirect `json:"redirects,omitempty"`
	Warnings  []Warning  `json:"warnings,omitempty"`
	Undoes    string     `json:"undoes,omitempty"`
	// URLs are those that change without a redirect, and Moved the files whose
	// page goes on in another file.
	URLs  []URLChange      `json:"urls,omitempty"`
	Moved []sitefiles.Path `json:"moved,omitempty"`
	// Modes holds the permissions of the files that the plan creates, if they
	// come from other files.
	Modes map[sitefiles.Path]fs.FileMode `json:"modes,omitempty"`
}

// MakePlan works out an edit, as Propose does, and keeps it for CarryOut. If
// the edit would take down pages that must stay, the error is a
// *RefusedError.
func (s *Site) MakePlan(ctx context.Context, edit Edit, opts ProposeOptions) (plan StoredPlan, err error) {
	plan.ID = rand.Text()
	plan.Created = time.Now().UTC().Truncate(time.Second)
	plan.Expires = plan.Created.Add(planLife)
	plan.Proposal, err = s.propose(ctx, edit, opts, func(tx *sql.Tx, p *Proposal) error {
		plan.Proposal = p
		return plan.store(ctx, tx)
	})
	return plan, err
}

// store puts a plan in the database, and drops those that are too old or too
// many.
func (plan StoredPlan) store(ctx context.Context, tx *sql.Tx) (err error) {
	var notes []byte
	var modes = map[sitefiles.Path]fs.FileMode{}
	var unredirected []URLChange
	var moved []sitefiles.Path

	for _, e := range plan.edits {
		if !e.Before.Exists && e.After.Mode != 0 {
			modes[e.Path] = e.After.Mode
		}
	}
	for _, u := range plan.urls {
		if u.Redirected {
			moved = append(moved, u.Path)
		} else {
			unredirected = append(unredirected, u)
		}
	}
	notes, err = json.Marshal(planNotes{Redirects: plan.Redirects, Warnings: plan.Warnings, Undoes: plan.undoes, Modes: modes, URLs: unredirected, Moved: moved})
	if err != nil {
		goto end
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO plans (id, kind, summary, created_at, expires_at, made_from, notes) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		plan.ID, plan.Kind, plan.Summary, plan.Created.Format(time.RFC3339), plan.Expires.Format(time.RFC3339), plan.madeFrom, string(notes))
	if err != nil {
		goto end
	}
	for _, e := range plan.edits {
		_, err = tx.ExecContext(ctx, `INSERT INTO plan_files (plan_id, path, before, after) VALUES (?, ?, ?, ?)`,
			plan.ID, string(e.Path), blob(e.Before), blob(e.After))
		if err != nil {
			goto end
		}
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM plans WHERE expires_at <= ? OR rowid NOT IN (SELECT rowid FROM plans ORDER BY rowid DESC LIMIT ?)`,
		plan.Created.Format(time.RFC3339), maxPlans)
end:
	if err != nil {
		err = NewErr(ErrDatabase, err)
	}
	return err
}

// PlanByID returns a plan that MakePlan made, or ErrNoPlan.
func (s *Site) PlanByID(ctx context.Context, id string) (plan StoredPlan, err error) {
	var tx *sql.Tx

	// Everything is read as it is at one moment.
	tx, err = s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		err = NewErr(ErrDatabase, err)
		goto end
	}
	plan, err = readPlan(ctx, tx, id)
	err = errors.Join(err, tx.Rollback())
end:
	return plan, err
}

func readPlan(ctx context.Context, tx *sql.Tx, id string) (plan StoredPlan, err error) {
	var created, expires, stored string
	var notes planNotes

	plan = StoredPlan{ID: id, Proposal: &Proposal{}}
	err = tx.QueryRowContext(ctx, `SELECT kind, summary, created_at, expires_at, made_from, notes, coalesce((SELECT id FROM changes WHERE batch = plans.id), 0)
		FROM plans WHERE id = ?`, id).Scan(&plan.Kind, &plan.Summary, &created, &expires, &plan.madeFrom, &stored, &plan.Change)
	if errors.Is(err, sql.ErrNoRows) {
		err = NewErr(ErrNoPlan, "plan", id)
	}
	if err != nil {
		goto end
	}
	plan.Created, err = time.Parse(time.RFC3339, created)
	if err != nil {
		goto end
	}
	plan.Expires, err = time.Parse(time.RFC3339, expires)
	if err != nil {
		goto end
	}
	if !time.Now().Before(plan.Expires) {
		err = NewErr(ErrNoPlan, "plan", id, "expired", expires)
		goto end
	}
	err = json.Unmarshal([]byte(stored), &notes)
	if err != nil {
		goto end
	}
	plan.Redirects, plan.Warnings, plan.undoes, plan.urls = notes.Redirects, notes.Warnings, notes.Undoes, notes.URLs
	for _, file := range notes.Moved {
		plan.urls = append(plan.urls, URLChange{Path: file, Redirected: true})
	}
	if plan.Change != 0 {
		plan.edits, err = changeFiles(ctx, tx, plan.Change)
	} else {
		plan.edits, err = planFiles(ctx, tx, id)
	}
	if err != nil {
		goto end
	}
	for i := range plan.edits {
		if plan.Change == 0 {
			plan.edits[i].After.Mode = notes.Modes[plan.edits[i].Path]
		}
	}
	plan.Files, err = describe(ctx, tx, plan.edits)
end:
	return plan, err
}

func planFiles(ctx context.Context, tx *sql.Tx, id string) (edits []sitefiles.Edit, err error) {
	err = eachRow(ctx, tx, `SELECT path, before IS NOT NULL, before, after IS NOT NULL, after FROM plan_files WHERE plan_id = ? ORDER BY path`, func(scan scanFunc) error {
		var e sitefiles.Edit
		err := scan(&e.Path, &e.Before.Exists, &e.Before.Data, &e.After.Exists, &e.After.Data)
		edits = append(edits, e)
		return err
	}, id)
	return edits, err
}

// CarryOutRequest says who carries out a plan.
type CarryOutRequest struct {
	By     By
	Reason string
	// Override is as in Request.
	Override *Override
}

// CarryOut makes the change that a plan describes: exactly that, or none. If
// the site's files, its config or the database changed in any way since the
// plan was made, the error is ErrStale.
//
// A plan is carried out once. Doing it again changes nothing and returns the
// same change, for as long as that is in the history.
func (s *Site) CarryOut(ctx context.Context, id string, r CarryOutRequest) (saved Saved, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) (err error) {
		var plan StoredPlan
		var batch sitefiles.Batch
		var seen string

		err = r.By.check()
		if err != nil {
			goto end
		}
		err = eachRow(ctx, tx, `SELECT id FROM changes WHERE batch = ?`, func(scan scanFunc) error {
			return scan(&saved.ID)
		}, id)
		if err != nil {
			goto end
		}
		if saved.ID != 0 {
			saved.Revision, err = readRevision(ctx, tx)
			goto end
		}
		plan, err = readPlan(ctx, tx, id)
		if err != nil {
			goto end
		}
		seen, _, err = s.fingerprint(ctx, tx)
		if err != nil {
			goto end
		}
		if seen != plan.madeFrom {
			err = NewErr(ErrStale, "plan", id)
			goto end
		}
		err = plan.readModes(ctx, s.store)
		if err != nil {
			goto end
		}
		saved.Plan = plan.plan()
		batch = newBatch(r.By, plan.Summary, r.Reason)
		// The change is found by the plan's id from now on, even if the
		// computer crashes before the history has it.
		batch.ID, batch.Undoes = id, plan.undoes
		saved.ID, err = s.apply(ctx, tx, saved.Plan, batch, r.By, r.Override)
		if errors.Is(err, sitefiles.ErrFileChanged) {
			err = NewErr(ErrStale, "plan", id, err)
		}
		if err != nil {
			goto end
		}
		_, err = tx.ExecContext(context.WithoutCancel(ctx), `DELETE FROM plan_files WHERE plan_id = ?`, id)
		if err != nil {
			err = NewErr(ErrSavedNotLoaded, "batch", id, err)
			goto end
		}
		saved.Revision, err = readRevision(ctx, tx)
	end:
		return err
	})
	return s.confirm(ctx, saved, err)
}

// plan returns the proposal as a save has it.
func (p *Proposal) plan() (plan *Plan) {
	plan = &Plan{edits: p.edits, urls: p.urls}
	for _, f := range p.Files {
		change := FileChange{Path: f.Path}
		for _, k := range f.Keys {
			change.Keys = append(change.Keys, k.Key)
		}
		if f.TextChanged {
			change.Keys = append(change.Keys, BodyKey)
		}
		if f.Action != FileChanged {
			change.Keys = []string{WholeFile}
		}
		plan.Changes = append(plan.Changes, change)
	}
	return plan
}

// readModes looks up the permissions of the files that the plan changes or
// deletes, for the history.
func (p *Proposal) readModes(ctx context.Context, store sitefiles.Store) (err error) {
	for i, e := range p.edits {
		if !e.Before.Exists {
			continue
		}
		p.edits[i].Before.Mode, err = store.Mode(ctx, e.Path)
		if err != nil {
			break
		}
		if e.After.Exists {
			p.edits[i].After.Mode = p.edits[i].Before.Mode
		}
	}
	return err
}
