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

// LoadURLs asks Hugo for its pages and puts them in hugo_pages, and the URLs
// of the terms in terms.url. It takes as long as Hugo does, and others can use the database meanwhile. If
// Hugo cannot be asked, the URLs stay unknown, site.urls_error says why, and
// the error is siteurls.ErrUnknown. If the site was loaded or saved while
// Hugo was busy, the error is ErrStale; call it again.
//
// A term whose URL is NULL afterwards has no page that Hugo publishes or
// lists.
func (s *Site) LoadURLs(ctx context.Context) (err error) {
	var before Revision
	var pages []siteurls.Page
	var askErr error

	before, err = s.Revision(ctx)
	if err != nil {
		goto end
	}
	pages, askErr = s.askForPages(ctx)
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
		err = storeURLs(ctx, tx, pages, askErr)
	end:
		return err
	})
	err = errors.Join(askErr, err)
end:
	return err
}

func (s *Site) askForPages(ctx context.Context) (pages []siteurls.Page, err error) {
	if s.urls == nil {
		err = NewErr(siteurls.ErrUnknown, "reason", "the site was opened without a way to ask Hugo")
		goto end
	}
	pages, err = s.urls.Pages(ctx)
end:
	return pages, err
}

// storeURLs replaces every URL with what Hugo said, or with nothing if it
// could not be asked.
func storeURLs(ctx context.Context, tx *sql.Tx, pages []siteurls.Page, askErr error) (err error) {
	var insert, update *sql.Stmt
	var reason string

	if askErr != nil {
		reason = askErr.Error()
		pages = nil
	}
	ctx = context.WithoutCancel(ctx)
	// The tables refuse this while they count as loaded.
	_, err = tx.ExecContext(ctx, `UPDATE site SET loaded = 0, urls_error = ?; UPDATE terms SET url = NULL; DELETE FROM hugo_pages`, reason)
	if err != nil {
		goto end
	}
	insert, err = tx.PrepareContext(ctx, `
		INSERT INTO hugo_pages (language, kind, url, made_from, file, unbuilt, page_id, term_id)
		VALUES (?1, ?2, nullif(?3, ''), ?4, nullif(?5, ''), ?6, (SELECT id FROM pages WHERE path = ?5),
			(SELECT id FROM terms WHERE ?2 = '`+KindTerm+`' AND language = ?1 AND taxonomy = ?7 AND slug = ?8))`)
	if err != nil {
		goto end
	}
	update, err = tx.PrepareContext(ctx, `UPDATE terms SET url = nullif(?, '') WHERE language = ? AND taxonomy = ? AND slug = ?`)
	if err != nil {
		goto end
	}
	for _, p := range pages {
		taxonomy, slug := strings.ToLower(p.Taxonomy), TermSlug(p.Term)
		_, err = insert.ExecContext(ctx, p.Language, p.Kind, p.URL, string(p.MadeFrom), p.File, string(p.Unbuilt), taxonomy, slug)
		if err != nil {
			goto end
		}
		if p.Kind != KindTerm {
			continue
		}
		_, err = update.ExecContext(ctx, p.URL, p.Language, taxonomy, slug)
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
