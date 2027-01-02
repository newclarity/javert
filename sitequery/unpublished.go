package sitequery

import (
	"context"
	"time"
)

// Unpublished is a page that is not online yet, and why: it is a draft, or its
// date is in the future. A draft with such a date is a draft.
type Unpublished struct {
	ID    int64   `json:"id"`
	Path  string  `json:"path"`
	Title *string `json:"title"`
	// Reason is draft or future.
	Reason string `json:"reason"`
}

// publishDate is when Hugo begins to build a page, unless the site's config has
// other rules.
const publishDate = `coalesce((SELECT nullif(value ->> '$', '') FROM fields WHERE page_id = p.id AND lower(key) = 'publishdate'), p.date)`

// UnpublishedPages lists them by path.
func UnpublishedPages(ctx context.Context, q Querier, now time.Time) (list []Unpublished, err error) {
	rows, err := q.QueryContext(ctx, `SELECT p.id, p.path, p.title, CASE WHEN p.draft THEN 'draft' ELSE 'future' END
		FROM v_pages p WHERE p.draft OR julianday(`+publishDate+`) > julianday(?) ORDER BY p.path`, now.UTC().Format(time.RFC3339))
	if err != nil {
		goto end
	}
	list = []Unpublished{}
	for rows.Next() {
		var p Unpublished
		err = rows.Scan(&p.ID, &p.Path, &p.Title, &p.Reason)
		if err != nil {
			break
		}
		list = append(list, p)
	}
	err = CombineErrs([]error{err, rows.Err(), rows.Close()})
end:
	if err != nil {
		err = NewErr(ErrQuerying, err)
	}
	return list, err
}
