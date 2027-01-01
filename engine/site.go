// Package engine loads a Hugo site into a SQLite database, where it can be
// queried and edited, and saves the edits back to the site's files.
//
// The files are the source of truth: the database can be deleted and rebuilt.
// It knows nothing about any one site. What a site calls its taxonomies and
// where it keeps its content come from its Hugo config, other rules from its
// settings file, and its files from a sitefiles.Store.
package engine

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"net/url"
	"path/filepath"
	"strconv"

	"github.com/mikeschinkel/go-dt"
	_ "modernc.org/sqlite"

	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitehistory"
	"github.com/newclarity/javert/siteurls"
)

//go:embed schema.sql
var schemaSQL string

// upgrades holds a file for each version of the schema, named after it, that
// brings a database of the version before it up to date.
//
//go:embed upgrades/*.sql
var upgrades embed.FS

const (
	// schemaVersion changes whenever schema.sql does.
	schemaVersion = 4
	// oldestVersion is the oldest one that can be upgraded.
	oldestVersion = 2
)

// Revision identifies the content of all of a site's files together.
type Revision string

// Site is one Hugo site, loaded. It is safe for use by several goroutines,
// and several programs may have the same database open.
type Site struct {
	store       sitefiles.Store
	db          *sql.DB
	environment string
	urls        siteurls.Source
	history     sitehistory.Source
	trial       Trial
}

// Options says what to open.
type Options struct {
	// Store reaches the site's files.
	Store sitefiles.Store
	// Database is the SQLite file. It is made if it does not exist.
	Database dt.Filepath
	// Environment picks the folder in the Hugo config, by default production.
	Environment string
	// URLs asks Hugo for the site's addresses, for LoadURLs. Without it they
	// stay unknown.
	URLs siteurls.Source
	// History reads the site's Git history, for Published. Without it, most
	// answers are unknown.
	History sitehistory.Source
	// Trial builds the site to see what an edit breaks, for Propose. Without it,
	// only the addresses are compared.
	Trial Trial
}

// Open opens a site's database, first making it from the site's files if it
// is new. If the last save was cut off, Open finishes or takes back that save.
// An existing database is not loaded again; call Load for that.
func Open(ctx context.Context, opts Options) (s *Site, err error) {
	var fresh bool

	s = &Site{store: opts.Store, environment: opts.Environment, urls: opts.URLs, history: opts.History, trial: opts.Trial}
	if s.environment == "" {
		s.environment = hugoconf.Production
	}
	s.db, err = sql.Open("sqlite", dataSource(opts.Database))
	if err != nil {
		err = NewErr(ErrDatabase, opts.Database.ErrKV(), err)
		goto end
	}
	fresh, err = s.prepareSchema(ctx)
	if err != nil {
		err = NewErr(ErrDatabase, opts.Database.ErrKV(), err)
		goto end
	}
	if fresh {
		err = s.Load(ctx, Discard)
		goto end
	}
	err = s.inTx(ctx, func(*sql.Tx) error { return nil })
end:
	if err != nil && s.db != nil {
		err = errors.Join(err, s.db.Close())
		s = nil
	}
	return s, err
}

// dataSource makes writers wait for each other instead of failing, and lets
// others read during a save.
func dataSource(file dt.Filepath) string {
	params := url.Values{
		"_pragma": {"foreign_keys(1)", "busy_timeout(30000)", "journal_mode(wal)"},
		"_txlock": {"immediate"},
	}
	name := url.URL{Scheme: "file", Opaque: (&url.URL{Path: filepath.ToSlash(string(file))}).EscapedPath(), RawQuery: params.Encode()}
	return name.String()
}

// Close closes the database. The Store is the caller's to close.
func (s *Site) Close() error {
	return s.db.Close()
}

// DB returns the database, for queries, and for edits to be saved later by
// calling Save without an edit function.
func (s *Site) DB() *sql.DB {
	return s.db
}

// prepareSchema makes the tables in an empty database, or brings those of an
// older version up to date. It refuses a database that it cannot upgrade.
func (s *Site) prepareSchema(ctx context.Context) (fresh bool, err error) {
	var version, tables int
	var tx *sql.Tx

	tx, err = s.db.BeginTx(ctx, nil)
	if err != nil {
		goto end
	}
	err = tx.QueryRowContext(ctx, `SELECT (SELECT user_version FROM pragma_user_version), (SELECT count(*) FROM sqlite_master)`).Scan(&version, &tables)
	switch {
	case err != nil:
	case tables == 0:
		_, err = tx.ExecContext(ctx, schemaSQL+"\nPRAGMA user_version = "+strconv.Itoa(schemaVersion)+";")
	case version < oldestVersion, version > schemaVersion:
		err = NewErr(ErrOtherSchema, "want", schemaVersion, "got", version)
	default:
		err = upgrade(ctx, tx, version)
	}
	err = finish(tx, err)
	if err != nil {
		goto end
	}
	// Another program may have made the tables but not filled them.
	err = s.db.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT 1 FROM site WHERE loaded = 1)`).Scan(&fresh)
end:
	return fresh, err
}

// upgrade takes a database of an older version through every version since.
// Nothing in it is lost, unsaved edits included.
func upgrade(ctx context.Context, tx *sql.Tx, version int) (err error) {
	var step []byte

	for next := version + 1; next <= schemaVersion; next++ {
		step, err = upgrades.ReadFile("upgrades/" + strconv.Itoa(next) + ".sql")
		if err != nil {
			goto end
		}
		_, err = tx.ExecContext(ctx, string(step)+"\nPRAGMA user_version = "+strconv.Itoa(next)+";")
		if err != nil {
			err = NewErr(ErrUpgrading, "to_version", next, err)
			goto end
		}
	}
end:
	return err
}

// finish commits tx, or rolls it back if err is set.
func finish(tx *sql.Tx, err error) error {
	if err == nil {
		return tx.Commit()
	}
	rollbackErr := tx.Rollback()
	if errors.Is(rollbackErr, sql.ErrTxDone) {
		rollbackErr = nil
	}
	return errors.Join(err, rollbackErr)
}

// inTx runs do in a transaction that no other writer can enter. Before that,
// it records any save that reached the files but not the database.
func (s *Site) inTx(ctx context.Context, do func(tx *sql.Tx) error) (err error) {
	var tx *sql.Tx
	var recovered []sitefiles.Batch

	// Giving up on ctx must not undo the transaction once files are saved.
	tx, err = s.db.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		err = NewErr(ErrDatabase, err)
		goto end
	}
	recovered, err = s.recover(ctx, tx)
	if err == nil {
		err = do(tx)
	}
	err = finish(tx, err)
	if err != nil {
		goto end
	}
	for _, batch := range recovered {
		err = s.store.Confirm(ctx, batch.ID)
		if err != nil {
			goto end
		}
	}
end:
	return err
}

// recover has the store clean up after a save that was cut off, and records
// the ones that did go through.
func (s *Site) recover(ctx context.Context, tx *sql.Tx) (batches []sitefiles.Batch, err error) {
	var plan *Plan
	var loaded bool

	batches, err = s.store.Recover(ctx)
	if err != nil || len(batches) == 0 {
		goto end
	}
	for _, batch := range batches {
		_, err = record(ctx, tx, batch)
		if err != nil {
			goto end
		}
	}
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM site WHERE loaded = 1)`).Scan(&loaded)
	if err != nil || !loaded {
		goto end
	}
	// The edits that were saved are in both places now, so unless there are
	// others the database can catch up.
	plan, err = makePlan(ctx, s.store, tx)
	if err == nil && plan.Empty() {
		err = s.rebuild(ctx, tx)
	}
end:
	return batches, err
}

// Unsaved says what Load does with edits that were not saved.
type Unsaved int

const (
	// Refuse makes Load return ErrUnsavedEdits.
	Refuse Unsaved = iota
	// Discard drops the edits.
	Discard
)

// Load reads the site's files again, replacing everything in the database but
// the history. Pages and terms keep their ids. The URLs are unknown again
// after it, as they are after a save; see LoadURLs.
func (s *Site) Load(ctx context.Context, unsaved Unsaved) error {
	return s.inTx(ctx, func(tx *sql.Tx) (err error) {
		if unsaved == Refuse {
			err = s.checkSaved(ctx, tx)
			if err != nil {
				goto end
			}
		}
		err = s.rebuild(ctx, tx)
	end:
		return err
	})
}

// checkSaved returns ErrUnsavedEdits if the database holds any.
func (s *Site) checkSaved(ctx context.Context, tx *sql.Tx) (err error) {
	var plan *Plan

	plan, err = makePlan(ctx, s.store, tx)
	if err != nil {
		goto end
	}
	if !plan.Empty() {
		err = NewErr(ErrUnsavedEdits, "files", len(plan.Changes), "conflicts", len(plan.Conflicts))
	}
end:
	return err
}

// Plan returns what saving the edits in the database would do.
func (s *Site) Plan(ctx context.Context) (plan *Plan, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) (err error) {
		plan, err = makePlan(ctx, s.store, tx)
		return err
	})
	return plan, err
}

// Revision returns the version of the site as loaded, for the Base of a save.
func (s *Site) Revision(ctx context.Context) (r Revision, err error) {
	return readRevision(ctx, s.db)
}

func readRevision(ctx context.Context, q querier) (r Revision, err error) {
	err = q.QueryRowContext(ctx, `SELECT revision FROM site`).Scan(&r)
	if err != nil {
		err = NewErr(ErrDatabase, err)
	}
	return r, err
}

// FileVersion returns the version of one file as loaded, for the Base of a
// save, or NoFile.
func (s *Site) FileVersion(ctx context.Context, file sitefiles.Path) (v sitefiles.Version, err error) {
	return readVersion(ctx, s.db, file)
}

func readVersion(ctx context.Context, q querier, file sitefiles.Path) (v sitefiles.Version, err error) {
	err = q.QueryRowContext(ctx, `SELECT version FROM files WHERE path = ?`, string(file)).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		err = NewErr(ErrDatabase, "path", file, err)
	}
	return v, err
}
