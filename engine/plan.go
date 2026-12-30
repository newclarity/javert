package engine

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitefiles"
)

// Plan is what a save would do.
type Plan struct {
	Changes   []FileChange
	Conflicts []Conflict
	edits     []sitefiles.Edit
	// relabeled and inserted are the terms whose label was changed in the
	// database, and those that were added there and that pages have.
	relabeled []relabeled
	inserted  []termKey
}

// relabeled is a term with another label than when it was loaded.
type relabeled struct {
	termKey
	was, label string
}

// FileChange is one file a save changes.
type FileChange struct {
	Path sitefiles.Path
	// Keys lists what changes in it: front matter keys, BodyKey or WholeFile.
	Keys []string
}

// Empty reports whether there is nothing to save, and nothing in conflict.
func (p *Plan) Empty() bool {
	return len(p.edits) == 0 && len(p.Conflicts) == 0 && len(p.relabeled) == 0
}

// Edits returns what the plan does to each file, for CheckTakeDowns.
func (p *Plan) Edits() []sitefiles.Edit {
	return slices.Clone(p.edits)
}

func (p *Plan) add(file sitefiles.Path, keys []string, before, after sitefiles.Content) {
	if before.Version() == after.Version() {
		return
	}
	p.Changes = append(p.Changes, FileChange{Path: file, Keys: keys})
	p.edits = append(p.edits, sitefiles.Edit{Path: file, Before: before, After: after})
}

func (p *Plan) conflict(file sitefiles.Path, reason string) {
	p.Conflicts = append(p.Conflicts, Conflict{Path: file, Key: WholeFile, Reason: reason})
}

// err returns the conflicts as an error, or nil.
func (p *Plan) err() (err error) {
	var errs []error
	for _, c := range p.Conflicts {
		errs = append(errs, NewErr(ErrConflict, "path", c.Path, "key", c.Key, "loaded", string(c.Base),
			"database", string(c.Database), "file", string(c.File), "reason", c.Reason))
	}
	return CombineErrs(errs)
}

// pageRow is a page as the database holds it.
type pageRow struct {
	path     sitefiles.Path
	language string
	archived bool
	body     string
	base     []byte
	fields   map[string]frontmatter.Value
	terms    map[string][]string
	keys     []string
}

// want returns the value the database gives a front matter key.
func (r *pageRow) want(key string) (v frontmatter.Value) {
	key = strings.ToLower(key)
	v = r.fields[key]
	switch {
	case len(r.terms[key]) > 0:
		v = frontmatter.ListValue(r.terms[key])
	case key != archivedKey:
	case r.archived:
		v = yes
	case v.Equal(yes):
		// The column decides.
		v = frontmatter.Absent
	}
	return v
}

// planner works out what differs between the database, the files as loaded
// and the files now.
type planner struct {
	store sitefiles.Store
	// taxonomies holds the names of each language's taxonomies, in lowercase.
	taxonomies map[string][]string
	// labels counts how the pages wrote each term when they were loaded.
	labels map[termKey]map[string]int
	plan   *Plan
}

func newPlanner(ctx context.Context, store sitefiles.Store, tx querier) (p *planner, err error) {
	p = &planner{store: store, taxonomies: map[string][]string{}, labels: map[termKey]map[string]int{}, plan: &Plan{}}
	err = eachRow(ctx, tx, `SELECT language, name FROM taxonomies`, func(scan scanFunc) error {
		var language, name string
		err := scan(&language, &name)
		p.taxonomies[language] = append(p.taxonomies[language], strings.ToLower(name))
		return err
	})
	return p, err
}

func (p *planner) isTaxonomy(language, key string) bool {
	return slices.Contains(p.taxonomies[language], strings.ToLower(key))
}

// makePlan works out what the edits in the database do to the files.
// files are changes of whole files to make as well.
func makePlan(ctx context.Context, store sitefiles.Store, tx querier, files ...sitefiles.Edit) (plan *Plan, err error) {
	var p *planner
	var rows []*pageRow

	p, err = newPlanner(ctx, store, tx)
	if err != nil {
		goto end
	}
	rows, err = readPages(ctx, tx)
	if err != nil {
		goto end
	}
	for _, row := range rows {
		err = p.page(ctx, row)
		if err != nil {
			err = WithErr(err, "path", row.path)
			goto end
		}
	}
	err = p.terms(ctx, tx)
	if err != nil {
		goto end
	}
	err = p.dataFiles(ctx, tx)
	if err != nil {
		goto end
	}
	err = p.files(ctx, files)
	plan = p.plan
end:
	return plan, err
}

func readPages(ctx context.Context, tx querier) (rows []*pageRow, err error) {
	byID := map[int64]*pageRow{}
	err = eachRow(ctx, tx, `SELECT p.id, p.path, p.language, p.archived, p.body, f.content FROM pages p JOIN files f ON f.path = p.path ORDER BY p.path`, func(scan scanFunc) error {
		var id int64
		row := &pageRow{fields: map[string]frontmatter.Value{}, terms: map[string][]string{}}
		err := scan(&id, &row.path, &row.language, &row.archived, &row.body, &row.base)
		byID[id] = row
		rows = append(rows, row)
		return err
	})
	if err != nil {
		goto end
	}
	err = eachRow(ctx, tx, `SELECT page_id, key, value FROM fields ORDER BY page_id, ord, key`, func(scan scanFunc) error {
		var id int64
		var key, value string
		err := scan(&id, &key, &value)
		if err != nil {
			return err
		}
		byID[id].fields[strings.ToLower(key)] = frontmatter.Value(value)
		byID[id].keys = append(byID[id].keys, key)
		return nil
	})
	if err != nil {
		goto end
	}
	err = eachRow(ctx, tx, `
		SELECT pt.page_id, t.taxonomy, coalesce(pt.label, t.label, t.slug)
		FROM page_terms pt JOIN terms t ON t.id = pt.term_id
		ORDER BY pt.page_id, t.taxonomy, pt.ord, t.slug`, func(scan scanFunc) error {
		var id int64
		var taxonomy, label string
		err := scan(&id, &taxonomy, &label)
		if err != nil {
			return err
		}
		terms := byID[id].terms
		if len(terms[strings.ToLower(taxonomy)]) == 0 {
			byID[id].keys = append(byID[id].keys, taxonomy)
		}
		terms[strings.ToLower(taxonomy)] = append(terms[strings.ToLower(taxonomy)], label)
		return nil
	})
end:
	return rows, err
}

// page plans one page. A page the database did not change is left out without
// a look at its file.
func (p *planner) page(ctx context.Context, row *pageRow) (err error) {
	var base, now *frontmatter.Doc
	var before sitefiles.Content
	var changed []string
	var conflicts []Conflict
	var s sides

	base, err = frontmatter.Parse(row.base)
	if err != nil {
		goto end
	}
	p.countLabels(row.language, base)
	s = sides{base: base.Get, want: row.want, baseBody: base.Body(), wantBody: row.body}
	for _, key := range slices.Concat(base.Keys(), row.keys, []string{archivedKey}) {
		if !containsFold(s.keys, key) && p.differs(row.language, key, base.Get(key), row.want(key)) {
			s.keys = append(s.keys, key)
		}
	}
	if len(s.keys) == 0 && s.baseBody == s.wantBody {
		goto end
	}
	before, err = read(ctx, p.store, row.path)
	if err != nil {
		goto end
	}
	if !before.Exists {
		p.plan.conflict(row.path, "it was edited in the database, but the file is gone")
		goto end
	}
	now, err = frontmatter.Parse(before.Data)
	if err != nil {
		p.plan.conflict(row.path, "the file can no longer be read: "+err.Error())
		err = nil
		goto end
	}
	changed, conflicts, err = mergeInto(now, row.path, s, func(key string) bool { return p.isTaxonomy(row.language, key) })
	if err != nil {
		goto end
	}
	p.plan.Conflicts = append(p.plan.Conflicts, conflicts...)
	p.plan.add(row.path, changed, before, sitefiles.FileContent(now.Bytes()))
end:
	return err
}

// countLabels counts how a page, as it was loaded, writes its terms.
func (p *planner) countLabels(language string, base *frontmatter.Doc) {
	for _, taxonomy := range p.taxonomies[language] {
		labels, _ := termLabels(base.Get(taxonomy))
		for _, label := range labels {
			key := termKey{language, taxonomy, TermSlug(label)}
			if p.labels[key] == nil {
				p.labels[key] = map[string]int{}
			}
			p.labels[key][label]++
		}
	}
}

// terms finds the terms that were given another label, or added.
func (p *planner) terms(ctx context.Context, tx querier) error {
	return eachRow(ctx, tx, `SELECT language, lower(taxonomy), slug, coalesce(label, ''), page_id IS NOT NULL,
			EXISTS (SELECT 1 FROM page_terms WHERE term_id = terms.id)
		FROM terms ORDER BY language, taxonomy, slug`, func(scan scanFunc) error {
		var t relabeled
		var hasPage, used bool
		err := scan(&t.language, &t.taxonomy, &t.slug, &t.label, &hasPage, &used)
		t.was = usualLabel(p.labels[t.termKey]).String
		switch {
		case err != nil:
		case !hasPage && p.labels[t.termKey] == nil:
			if used {
				p.plan.inserted = append(p.plan.inserted, t.termKey)
			}
		case t.label != "" && t.label != t.was:
			p.plan.relabeled = append(p.plan.relabeled, t)
		}
		return err
	})
}

func (p *planner) differs(language, key string, a, b frontmatter.Value) bool {
	if p.isTaxonomy(language, key) {
		x, isX := termLabels(a)
		y, isY := termLabels(b)
		if isX && isY {
			return !slices.Equal(x, y)
		}
	}
	return !a.Equal(b)
}

func containsFold(list []string, s string) bool {
	return slices.ContainsFunc(list, func(item string) bool {
		return strings.EqualFold(item, s)
	})
}

// dataFiles plans the files the site's settings name. Two edits of one of
// them cannot be merged, since the engine does not know what is in it.
func (p *planner) dataFiles(ctx context.Context, tx querier) (err error) {
	var files []sitefiles.Edit

	err = eachRow(ctx, tx, `SELECT d.path, d.content, f.content FROM data_files d JOIN files f ON f.path = d.path ORDER BY d.path`, func(scan scanFunc) error {
		var e sitefiles.Edit
		err := scan(&e.Path, &e.After.Data, &e.Before.Data)
		e.Before.Exists, e.After.Exists = true, true
		if e.Before.Version() != e.After.Version() {
			files = append(files, e)
		}
		return err
	})
	if err != nil {
		goto end
	}
	for _, e := range files {
		err = p.wholeFile(ctx, e.Path, e.Before, e.After)
		if err != nil {
			goto end
		}
	}
end:
	return err
}

// files plans the whole files that a request gives. They must not be edited
// through the database at the same time.
func (p *planner) files(ctx context.Context, edits []sitefiles.Edit) (err error) {
	planned := map[sitefiles.Path]bool{}
	for _, change := range p.plan.Changes {
		planned[change.Path] = true
	}
	for _, e := range edits {
		if !e.Path.Valid() {
			err = NewErr(sitefiles.ErrInvalidPath, "path", e.Path)
			break
		}
		if planned[e.Path] {
			p.plan.conflict(e.Path, "the change has it twice")
			continue
		}
		planned[e.Path] = true
		err = p.wholeFile(ctx, e.Path, e.Before, e.After)
		if err != nil {
			break
		}
	}
	return err
}

// wholeFile plans changing a file from base to want without looking inside.
func (p *planner) wholeFile(ctx context.Context, file sitefiles.Path, base, want sitefiles.Content) (err error) {
	var now sitefiles.Content

	now, err = read(ctx, p.store, file)
	if err != nil {
		goto end
	}
	switch now.Version() {
	case want.Version():
	case base.Version():
		p.plan.add(file, []string{WholeFile}, now, want)
	default:
		p.plan.conflict(file, "the file changed in both places")
	}
end:
	return err
}

// read returns a file's content, whether or not it exists.
func read(ctx context.Context, store sitefiles.Store, file sitefiles.Path) (c sitefiles.Content, err error) {
	c.Data, err = store.Read(ctx, file)
	if errors.Is(err, sitefiles.ErrNotFound) {
		err = nil
		goto end
	}
	if err != nil {
		goto end
	}
	c.Exists = true
	c.Mode, err = store.Mode(ctx, file)
end:
	return c, err
}

// querier is a database or a transaction.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type scanFunc func(dest ...any) error

// eachRow calls do for every row a query returns.
func eachRow(ctx context.Context, q querier, query string, do func(scan scanFunc) error, args ...any) (err error) {
	var rows *sql.Rows

	rows, err = q.QueryContext(ctx, query, args...)
	if err != nil {
		goto end
	}
	for err == nil && rows.Next() {
		err = do(rows.Scan)
	}
	err = errors.Join(err, rows.Err(), rows.Close())
end:
	return err
}
