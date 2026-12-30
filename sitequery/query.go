// Package sitequery answers questions about a site from the database that the
// engine made of it. It only reads. Everything a caller gives goes to SQLite
// as a parameter, never as part of the SQL.
package sitequery

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"strings"
)

// Querier is a *sql.Tx, or anything else that runs queries.
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Snapshot calls read with the database as it is at one moment, so that
// several queries agree with each other. It waits for nobody and nobody waits
// for it.
func Snapshot(ctx context.Context, db *sql.DB, read func(q Querier) error) (err error) {
	var tx *sql.Tx
	var rollbackErr error

	tx, err = db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		err = NewErr(ErrQuerying, err)
		goto end
	}
	err = read(tx)
	rollbackErr = tx.Rollback()
	if err == nil && rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
		err = NewErr(ErrQuerying, rollbackErr)
	}
end:
	return err
}

// Window is the part wanted of a list.
type Window struct {
	// Sort is what to sort by, with a dash in front for the reverse.
	Sort          string
	Limit, Offset int
}

// sorts maps what a caller may sort by to SQL. It is the only way that a
// caller has a say in the text of a query, and then only by picking one.
type sorts map[string]string

func (s sorts) names() []string {
	return slices.Sorted(maps.Keys(s))
}

// orderBy returns the ORDER BY for sort. Rows without a value come last
// either way, and equal ones are in order of tie.
func (s sorts) orderBy(sort, tie string) (clause string, err error) {
	var direction string

	name, reverse := strings.CutPrefix(sort, "-")
	column, ok := s[name]
	if !ok {
		err = NewErr(ErrInvalidSort, "sort", sort, "allowed", strings.Join(s.names(), ", "))
		goto end
	}
	direction = " ASC"
	if reverse {
		direction = " DESC"
	}
	clause = " ORDER BY " + column + direction + " NULLS LAST, " + tie
end:
	return clause, err
}

// conditions collects the parts of a WHERE and their parameters.
type conditions struct {
	parts []string
	args  []any
}

func (c *conditions) add(part string, args ...any) {
	c.parts = append(c.parts, part)
	c.args = append(c.args, args...)
}

// addText adds a condition unless there is nothing to compare with.
func (c *conditions) addText(part, value string) {
	if value != "" {
		c.add(part, value)
	}
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// addWords wants every word of text to be somewhere in column.
func (c *conditions) addWords(column, text string) {
	for _, word := range strings.Fields(text) {
		c.add(column+` LIKE ? ESCAPE '\'`, "%"+likeEscaper.Replace(word)+"%")
	}
}

func (c *conditions) where() (clause string) {
	if len(c.parts) > 0 {
		clause = " WHERE " + strings.Join(c.parts, " AND ")
	}
	return clause
}

// scanFunc reads the current row.
type scanFunc func(dest ...any) error

// all runs a query and collects what one returns for each row. The list is
// never nil, so that in JSON an empty one is [].
func all[T any](ctx context.Context, q Querier, one func(scan scanFunc) (T, error), query string, args ...any) (list []T, err error) {
	var rows *sql.Rows
	var item T

	list = []T{}
	rows, err = q.QueryContext(ctx, query, args...)
	if err != nil {
		goto end
	}
	defer func() {
		err = cmp.Or(err, rows.Close())
	}()
	for rows.Next() {
		item, err = one(rows.Scan)
		if err != nil {
			goto end
		}
		list = append(list, item)
	}
	err = rows.Err()
end:
	if err != nil {
		err = NewErr(ErrQuerying, err)
	}
	return list, err
}

// one runs a query for one row, and returns ErrNotFound if there is none.
func one[T any](ctx context.Context, q Querier, scan func(scan scanFunc) (T, error), query string, args ...any) (item T, err error) {
	item, err = scan(q.QueryRowContext(ctx, query, args...).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		err = NewErr(ErrNotFound)
		goto end
	}
	if err != nil {
		err = NewErr(ErrQuerying, err)
	}
end:
	return item, err
}

// listed is one part of a list, and how long all of it is.
type listed[T any] struct {
	Total int `json:"total"`
	Items []T `json:"items"`
}

// window runs a query for part of a list. columns, from and c make up the
// query without its order.
func window[T any](ctx context.Context, q Querier, scan func(scan scanFunc) (T, error), columns, from string, c conditions, order string, w Window) (l listed[T], err error) {
	l.Total, err = one(ctx, q, scanInt, "SELECT count(*) "+from+c.where(), c.args...)
	if err != nil {
		goto end
	}
	l.Items, err = all(ctx, q, scan, "SELECT "+columns+" "+from+c.where()+order+" LIMIT ? OFFSET ?",
		append(slices.Clone(c.args), w.Limit, w.Offset)...)
end:
	return l, err
}

func scanInt(scan scanFunc) (n int, err error) {
	err = scan(&n)
	return n, err
}
