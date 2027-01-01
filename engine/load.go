package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"path"
	"slices"
	"strings"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/internal/glob"
	"github.com/newclarity/javert/sitefiles"
)

// loader fills the tables from the site's files.
type loader struct {
	store  sitefiles.Store
	tx     *sql.Tx
	config *hugoconf.Config
	ignore glob.Set

	insertFile, insertPage, insertField, insertPageTerm *sql.Stmt

	// pageIDs and termIDs are the ids given so far, so that a page or term
	// keeps its id, and gets it back if it was away.
	pageIDs map[string]int64
	termIDs map[termKey]int64
	// lastPage and lastTerm are the highest ids ever given.
	lastPage, lastTerm int64
	terms              map[termKey]*termInfo
	order              []termKey
	// versions holds a line per file, for the revision.
	versions []string
	loaded   map[sitefiles.Path]bool
}

type termKey struct {
	language, taxonomy, slug string
}

type termInfo struct {
	id int64
	// labels counts how pages write the term.
	labels map[string]int
	pageID sql.NullInt64
}

// rebuild replaces everything but the history with what the files hold now.
func (s *Site) rebuild(ctx context.Context, tx *sql.Tx) (err error) {
	var settings Settings
	var warnings []byte

	l := &loader{store: s.store, tx: tx, terms: map[termKey]*termInfo{}, loaded: map[sitefiles.Path]bool{}}
	l.config, err = hugoconf.Load(ctx, s.store, s.environment)
	if err != nil {
		goto end
	}
	settings, err = loadSettings(ctx, s.store)
	if err != nil {
		goto end
	}
	l.ignore = glob.Compile(settings.Ignore)
	err = l.begin(ctx)
	if err != nil {
		goto end
	}
	for _, root := range l.config.Roots {
		err = l.root(ctx, root)
		if err != nil {
			goto end
		}
	}
	err = l.finishTerms(ctx)
	if err != nil {
		goto end
	}
	err = keepIDs(ctx, tx)
	if err != nil {
		goto end
	}
	err = l.dataFiles(ctx, settings.DataFiles)
	if err != nil {
		goto end
	}
	err = l.countRules(ctx, s.environment)
	if err != nil {
		goto end
	}
	warnings, err = json.Marshal(append([]string{}, l.config.Warnings...))
	if err != nil {
		goto end
	}
	_, err = tx.ExecContext(ctx, `UPDATE site SET loaded = 1, revision = ?, title = ?, base_url = ?, permalinks = ?, warnings = ?, urls_error = ?`,
		string(l.revision()), l.config.Title, l.config.BaseURL, l.config.Permalinks, string(warnings), URLsNotAsked)
end:
	if err != nil {
		err = NewErr(ErrLoading, err)
	}
	return err
}

// begin empties the tables, remembering the ids, and fills those that come
// from the config.
func (l *loader) begin(ctx context.Context) (err error) {
	// Someone may have added terms since the last load.
	err = keepIDs(ctx, l.tx)
	if err != nil {
		goto end
	}
	l.pageIDs, l.termIDs, err = readIDs(ctx, l.tx)
	if err != nil {
		goto end
	}
	for _, id := range l.pageIDs {
		l.lastPage = max(l.lastPage, id)
	}
	for _, id := range l.termIDs {
		l.lastTerm = max(l.lastTerm, id)
	}
	_, err = l.tx.ExecContext(ctx, `
		INSERT INTO site (id) VALUES (1) ON CONFLICT DO UPDATE SET loaded = 0;
		DELETE FROM hugo_pages; DELETE FROM page_terms; DELETE FROM fields; DELETE FROM terms; DELETE FROM pages; DELETE FROM files;
		DELETE FROM taxonomies; DELETE FROM languages; DELETE FROM data_files; DELETE FROM problems;`)
	if err != nil {
		goto end
	}
	for _, t := range l.config.Taxonomies {
		_, err = l.tx.ExecContext(ctx, `INSERT INTO taxonomies (language, name, singular) VALUES (?, ?, ?)`, t.Language, t.Name, t.Singular)
		if err != nil {
			goto end
		}
	}
	for _, name := range l.config.Languages {
		_, err = l.tx.ExecContext(ctx, `INSERT INTO languages (name, is_default) VALUES (?, ?)`, name, name == l.config.DefaultLanguage)
		if err != nil {
			goto end
		}
	}
	for _, p := range []struct {
		stmt  **sql.Stmt
		query string
	}{
		{&l.insertFile, `INSERT INTO files (path, version, content) VALUES (?, ?, ?)`},
		{&l.insertPage, `INSERT INTO pages (id, path, language, kind, section, slug, format, archived, body) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`},
		{&l.insertField, `INSERT INTO fields (page_id, key, value, ord) VALUES (?, ?, ?, ?)`},
		{&l.insertPageTerm, `INSERT INTO page_terms (page_id, term_id, label, ord) VALUES (?, ?, ?, ?)`},
	} {
		// The transaction closes its statements when it ends.
		*p.stmt, err = l.tx.PrepareContext(ctx, p.query)
		if err != nil {
			goto end
		}
	}
end:
	return err
}

// keepIDs remembers the ids of the pages and terms there are. An id that once
// was another term's is not kept, and the term gets a new one.
func keepIDs(ctx context.Context, tx *sql.Tx) (err error) {
	_, err = tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO page_ids (id, path) SELECT id, path FROM pages;
		INSERT OR IGNORE INTO term_ids (id, language, taxonomy, slug) SELECT id, language, taxonomy, slug FROM terms;`)
	return err
}

func readIDs(ctx context.Context, tx *sql.Tx) (pages map[string]int64, terms map[termKey]int64, err error) {
	pages, terms = map[string]int64{}, map[termKey]int64{}
	err = eachRow(ctx, tx, `SELECT id, path FROM page_ids`, func(scan scanFunc) error {
		var id int64
		var file string
		err := scan(&id, &file)
		pages[file] = id
		return err
	})
	if err != nil {
		goto end
	}
	err = eachRow(ctx, tx, `SELECT id, language, taxonomy, slug FROM term_ids`, func(scan scanFunc) error {
		var id int64
		var key termKey
		err := scan(&id, &key.language, &key.taxonomy, &key.slug)
		terms[key] = id
		return err
	})
end:
	return pages, terms, err
}

// root loads the content files below one folder.
func (l *loader) root(ctx context.Context, root hugoconf.Root) (err error) {
	var rels []string
	var bundles map[string]bool

	rels, bundles, err = l.list(ctx, root)
	if err != nil {
		goto end
	}
	for _, rel := range rels {
		err = l.page(ctx, sitefiles.Path(path.Join(string(root.Source), rel)), placeOf(l.config, root, rel, bundles))
		if err != nil {
			goto end
		}
	}
end:
	return err
}

// list returns the content files below one folder, and which of the folders
// in it are pages.
func (l *loader) list(ctx context.Context, root hugoconf.Root) (rels []string, bundles map[string]bool, err error) {
	var files []sitefiles.Path

	bundles = map[string]bool{}
	files, err = l.store.List(ctx, root.Source)
	if err != nil {
		goto end
	}
	for _, file := range files {
		rel := strings.TrimPrefix(string(file), string(root.Source)+"/")
		if !isContent(file) || !l.config.Holds(root, rel) || l.ignore.Match(string(file)) || l.loaded[file] {
			continue
		}
		rels = append(rels, rel)
		name, _ := splitName(l.config, rel)
		if name == leafName && path.Dir(rel) != "." {
			bundles[path.Dir(rel)] = true
		}
	}
end:
	return rels, bundles, err
}

// look reads all the files that would be loaded, for the revision, and loads
// nothing.
func (l *loader) look(ctx context.Context, patterns []string) (err error) {
	var rels []string
	var files []sitefiles.Path

	for _, root := range l.config.Roots {
		rels, _, err = l.list(ctx, root)
		if err != nil {
			goto end
		}
		for _, rel := range rels {
			_, _, err = l.read(ctx, sitefiles.Path(path.Join(string(root.Source), rel)))
			if err != nil {
				goto end
			}
		}
	}
	files, err = l.listData(ctx, patterns)
	if err != nil {
		goto end
	}
	for _, file := range files {
		_, _, err = l.read(ctx, file)
		if err != nil {
			goto end
		}
	}
end:
	return err
}

// read reads a file and counts it for the revision.
func (l *loader) read(ctx context.Context, file sitefiles.Path) (data []byte, version sitefiles.Version, err error) {
	data, err = l.store.Read(ctx, file)
	if err != nil {
		goto end
	}
	if data == nil {
		data = []byte{}
	}
	version = sitefiles.VersionOf(data)
	l.loaded[file] = true
	l.versions = append(l.versions, string(version)+" "+string(file))
end:
	return data, version, err
}

// file reads a file and records it as loaded.
func (l *loader) file(ctx context.Context, file sitefiles.Path) (data []byte, err error) {
	var version sitefiles.Version

	data, version, err = l.read(ctx, file)
	if err == nil {
		_, err = l.insertFile.ExecContext(ctx, string(file), string(version), data)
	}
	return data, err
}

func (l *loader) page(ctx context.Context, file sitefiles.Path, p place) (err error) {
	var data []byte
	var doc *frontmatter.Doc
	var id int64

	data, err = l.file(ctx, file)
	if err != nil {
		goto end
	}
	doc, err = frontmatter.Parse(data)
	if err != nil {
		_, err = l.tx.ExecContext(ctx, `INSERT INTO problems (path, message) VALUES (?, ?)`, string(file), err.Error())
		goto end
	}
	if isHTML(file) && doc.Format() == frontmatter.None {
		goto end
	}
	id, err = l.insertPageRow(ctx, file, p, doc)
	if err != nil {
		goto end
	}
	if p.kind == KindTerm {
		l.term(termKey{p.language, p.taxonomy, p.term}).pageID = sql.NullInt64{Int64: id, Valid: true}
	}
	for i, key := range doc.Keys() {
		err = l.field(ctx, id, p.language, i, key, doc.Get(key))
		if err != nil {
			goto end
		}
	}
end:
	if err != nil {
		err = NewErr(ErrLoading, "path", file, err)
	}
	return err
}

func (l *loader) insertPageRow(ctx context.Context, file sitefiles.Path, p place, doc *frontmatter.Doc) (id int64, err error) {
	id = l.pageIDs[string(file)]
	if id == 0 {
		l.lastPage++
		id = l.lastPage
	}
	_, err = l.insertPage.ExecContext(ctx, id, string(file), p.language, p.kind, p.section, p.slug,
		string(doc.Format()), doc.Get(archivedKey).Equal(yes), doc.Body())
	return id, err
}

// field stores one front matter key: in page_terms if it is a taxonomy, in
// pages.archived if it says the page is archived, else in fields.
func (l *loader) field(ctx context.Context, pageID int64, language string, ord int, key string, v frontmatter.Value) (err error) {
	t, isTaxonomy := l.config.Taxonomy(language, key)
	labels, isTerms := termLabels(v)
	if strings.EqualFold(key, archivedKey) && v.Equal(yes) {
		goto end
	}
	if !isTaxonomy || !isTerms {
		_, err = l.insertField.ExecContext(ctx, pageID, key, string(v), ord)
		goto end
	}
	for i, label := range labels {
		info := l.term(termKey{language, t.Name, TermSlug(label)})
		info.labels[label]++
		_, err = l.insertPageTerm.ExecContext(ctx, pageID, info.id, label, i)
		if err != nil {
			goto end
		}
	}
end:
	return err
}

// term returns a term, giving it an id if it is new.
func (l *loader) term(key termKey) (info *termInfo) {
	info = l.terms[key]
	if info != nil {
		goto end
	}
	info = &termInfo{labels: map[string]int{}}
	info.id = l.termIDs[key]
	if info.id == 0 {
		l.lastTerm++
		info.id = l.lastTerm
	}
	l.terms[key] = info
	l.order = append(l.order, key)
end:
	return info
}

func (l *loader) finishTerms(ctx context.Context) (err error) {
	for _, key := range l.order {
		info := l.terms[key]
		label := usualLabel(info.labels)
		_, err = l.tx.ExecContext(ctx, `INSERT INTO terms (id, language, taxonomy, slug, label, page_id) VALUES (?, ?, ?, ?, ?, ?)`,
			info.id, key.language, key.taxonomy, key.slug, label, info.pageID)
		if err != nil {
			break
		}
	}
	return err
}

// usualLabel returns how most pages write a term, or NULL if none does.
func usualLabel(labels map[string]int) (label sql.NullString) {
	most := 0
	for text, n := range labels {
		if n > most || (n == most && text < label.String) {
			label, most = sql.NullString{String: text, Valid: true}, n
		}
	}
	return label
}

// dataFiles loads the other files that the site's settings name.
func (l *loader) dataFiles(ctx context.Context, patterns []string) (err error) {
	var files []sitefiles.Path
	var data []byte

	files, err = l.listData(ctx, patterns)
	if err != nil {
		goto end
	}
	for _, file := range files {
		data, err = l.file(ctx, file)
		if err != nil {
			goto end
		}
		_, err = l.tx.ExecContext(ctx, `INSERT INTO data_files (path, content) VALUES (?, ?)`, string(file), string(data))
		if err != nil {
			goto end
		}
	}
end:
	return err
}

// listData returns the files that match the patterns and are not content.
func (l *loader) listData(ctx context.Context, patterns []string) (files []sitefiles.Path, err error) {
	var wanted = glob.Compile(patterns)

	if len(patterns) == 0 {
		goto end
	}
	files, err = l.store.List(ctx, ".")
	files = slices.DeleteFunc(files, func(file sitefiles.Path) bool {
		return l.loaded[file] || !wanted.Match(string(file))
	})
end:
	return files, err
}

// countRules counts the Hugo config and Javert's settings for the revision, as
// they say how the files are loaded.
func (l *loader) countRules(ctx context.Context, environment string) (err error) {
	var files []sitefiles.Path
	var c sitefiles.Content

	files, err = hugoconf.Files(ctx, l.store, environment)
	if err != nil {
		goto end
	}
	for _, file := range append(files, SettingsFile) {
		c, err = read(ctx, l.store, file)
		if err != nil {
			goto end
		}
		l.versions = append(l.versions, string(c.Version())+" "+string(file))
	}
end:
	return err
}

// revision identifies the content of every file loaded, and of the config.
func (l *loader) revision() Revision {
	slices.SortFunc(l.versions, func(a, b string) int { return cmp.Compare(a, b) })
	sum := sha256.Sum256([]byte(strings.Join(l.versions, "\n")))
	return Revision(hex.EncodeToString(sum[:]))
}
