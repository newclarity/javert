package engine

import (
	"context"
	"database/sql"
	"time"

	"github.com/newclarity/javert/sitefiles"
)

const (
	checkpointTries = 20
	checkpointWait  = 250 * time.Millisecond
)

// Erase removes the content of files from the history for good, for a page
// that must not be kept, for legal reasons say. The changes themselves stay,
// with who made them, when and why, but they can no longer be undone. Whether
// a page was live stays known as well. Plans that were not carried out go, as
// they can hold any page's text.
//
// Delete the files first: what is still in the site is loaded again.
func (s *Site) Erase(ctx context.Context, wanted func(sitefiles.Path) bool) (err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) (err error) {
		var rows []erasure

		rows, err = toErase(ctx, tx, wanted)
		if err != nil {
			goto end
		}
		for _, row := range rows {
			_, err = tx.ExecContext(ctx, `UPDATE change_files SET before = NULL, after = NULL, before_mode = NULL, after_mode = NULL,
				erased = 1, erased_live = ? WHERE change_id = ? AND path = ?`, row.live, row.change, string(row.path))
			if err != nil {
				goto end
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM plans`)
		if err != nil {
			goto end
		}
		// The files can have changed since the last load.
		err = s.rebuild(ctx, tx)
	end:
		return err
	})
	if err == nil {
		err = s.shred(ctx)
	}
	if err != nil {
		err = NewErr(ErrErasing, err)
	}
	return err
}

// erasure is a row of change_files that is to lose its content.
type erasure struct {
	change int64
	path   sitefiles.Path
	// live is whether either version was, or NULL if that is not known.
	live sql.NullBool
}

func toErase(ctx context.Context, tx *sql.Tx, wanted func(sitefiles.Path) bool) (rows []erasure, err error) {
	err = eachRow(ctx, tx, `SELECT change_id, path, before, after FROM change_files WHERE erased = 0`, func(scan scanFunc) error {
		var row erasure
		var before, after []byte

		err := scan(&row.change, &row.path, &before, &after)
		if err != nil || !wanted(row.path) {
			return err
		}
		row.live.Valid = true
		for _, data := range [][]byte{before, after} {
			if data == nil || !isContent(row.path) {
				continue
			}
			live, known := isLive(data)
			row.live.Bool = row.live.Bool || live
			row.live.Valid = row.live.Valid && known
		}
		// One live version settles it, whatever the other one was.
		row.live.Valid = row.live.Valid || row.live.Bool
		rows = append(rows, row)
		return nil
	})
	return rows, err
}

// shred writes the database anew, since SQLite leaves what was deleted in the
// file until something else needs the room.
func (s *Site) shred(ctx context.Context) (err error) {
	var busy, pages, moved int

	_, err = s.db.ExecContext(ctx, `VACUUM`)
	if err != nil {
		goto end
	}
	for range checkpointTries {
		// The log next to the database has its own copy. It can only go while
		// nobody else, such as the service, reads the database.
		err = s.db.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &pages, &moved)
		if err != nil || busy == 0 {
			goto end
		}
		time.Sleep(checkpointWait)
	}
	err = NewErr(ErrDatabase, "reason", "another program is using it; stop `javert serve` and erase again")
end:
	return err
}
