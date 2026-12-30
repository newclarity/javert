package engine

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/newclarity/javert/siteurls"
)

// urlsNotLoaded is why the URLs are unknown until LoadURLs is called.
const urlsNotLoaded = "Hugo has not been asked since the site was last loaded or saved"

// LoadURLs asks Hugo for the URLs of the terms and puts them in terms.url. It
// takes as long as Hugo does, and others can use the database meanwhile. If
// Hugo cannot be asked, the URLs stay unknown, site.urls_error says why, and
// the error is siteurls.ErrUnknown. If the site was loaded or saved while
// Hugo was busy, the error is ErrStale; call it again.
//
// A term whose URL is NULL afterwards has no page that Hugo publishes or
// lists.
func (s *Site) LoadURLs(ctx context.Context) (err error) {
	var before Revision
	var terms []siteurls.Term
	var askErr error

	before, err = s.Revision(ctx)
	if err != nil {
		goto end
	}
	terms, askErr = s.askForTerms(ctx)
	err = s.inTx(ctx, func(tx *sql.Tx) (err error) {
		var now Revision
		now, err = readRevision(ctx, tx)
		if err != nil {
			goto end
		}
		if now != before {
			err = NewErr(ErrStale, "started_from", before, "now", now)
			goto end
		}
		err = storeURLs(ctx, tx, terms, askErr)
	end:
		return err
	})
	err = errors.Join(askErr, err)
end:
	return err
}

func (s *Site) askForTerms(ctx context.Context) (terms []siteurls.Term, err error) {
	if s.urls == nil {
		err = NewErr(siteurls.ErrUnknown, "reason", "the site was opened without a way to ask Hugo")
		goto end
	}
	terms, err = s.urls.Terms(ctx)
end:
	return terms, err
}

// storeURLs replaces every URL with what Hugo said, or with nothing if it
// could not be asked.
func storeURLs(ctx context.Context, tx *sql.Tx, terms []siteurls.Term, askErr error) (err error) {
	var update *sql.Stmt
	var reason string

	if askErr != nil {
		reason = askErr.Error()
	}
	ctx = context.WithoutCancel(ctx)
	// The tables refuse this while they count as loaded.
	_, err = tx.ExecContext(ctx, `UPDATE site SET loaded = 0, urls_error = ?; UPDATE terms SET url = NULL`, reason)
	if err != nil {
		goto end
	}
	update, err = tx.PrepareContext(ctx, `UPDATE terms SET url = nullif(?, '') WHERE language = ? AND taxonomy = ? AND slug = ?`)
	if err != nil {
		goto end
	}
	for _, t := range terms {
		_, err = update.ExecContext(ctx, t.URL, t.Language, strings.ToLower(t.Taxonomy), TermSlug(t.Text))
		if err != nil {
			goto end
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE site SET loaded = 1`)
end:
	if err != nil {
		err = NewErr(ErrDatabase, err)
	}
	return err
}
