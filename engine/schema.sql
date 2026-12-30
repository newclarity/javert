-- One Hugo site as a database that can be deleted and rebuilt at any time.
-- The site's own files stay the source of truth; a save writes edits made
-- here back to them.
--
-- Meant to be edited: fields, page_terms, pages.archived, pages.body and
-- data_files.content, and new rows in terms.

-- One row about the site. loaded is 0 only while the engine fills the tables.
CREATE TABLE site (
  id         INTEGER PRIMARY KEY CHECK (id = 1),
  loaded     INTEGER NOT NULL DEFAULT 0,
  revision   TEXT    NOT NULL DEFAULT '', -- identifies the content of all the files as loaded
  title      TEXT    NOT NULL DEFAULT '',
  base_url   TEXT    NOT NULL DEFAULT '',
  permalinks TEXT    NOT NULL DEFAULT '', -- the Hugo config's permalinks section as JSON
  warnings   TEXT    NOT NULL DEFAULT '[]'
);

-- Every file as it was loaded. A save compares it with the tables below and
-- with the file as it is then, so edits on either side survive.
CREATE TABLE files (
  path    TEXT PRIMARY KEY,
  version TEXT NOT NULL,
  content BLOB NOT NULL
);

CREATE TABLE languages (
  name       TEXT PRIMARY KEY,
  is_default INTEGER NOT NULL DEFAULT 0
);

-- One row per content file.
CREATE TABLE pages (
  id       INTEGER PRIMARY KEY,
  path     TEXT    NOT NULL UNIQUE REFERENCES files(path),
  language TEXT    NOT NULL,
  kind     TEXT    NOT NULL, -- home, section, taxonomy, term, page, or resource (belongs to a page)
  section  TEXT    NOT NULL, -- first folder; '' at the top
  slug     TEXT    NOT NULL, -- the file's name without its extension, or its folder's
  format   TEXT    NOT NULL, -- of the front matter: yaml, toml, json or '' for none
  archived INTEGER NOT NULL DEFAULT 0 CHECK (typeof(archived) = 'integer' AND archived IN (0, 1)),
  body     TEXT    NOT NULL
);

-- Front matter, except terms and `archived: true`.
CREATE TABLE fields (
  page_id INTEGER NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
  key     TEXT    NOT NULL COLLATE NOCASE CHECK (key <> ''),
  value   TEXT    NOT NULL CHECK (json_valid(value)), -- JSON; null is a key without a value
  ord     INTEGER NOT NULL DEFAULT 1000,
  PRIMARY KEY (page_id, key)
);

-- The taxonomies in the site's Hugo config.
CREATE TABLE taxonomies (
  name     TEXT PRIMARY KEY COLLATE NOCASE, -- the plural: front matter key and URL
  singular TEXT NOT NULL
);

CREATE TABLE terms (
  id       INTEGER PRIMARY KEY,
  taxonomy TEXT NOT NULL REFERENCES taxonomies(name),
  slug     TEXT NOT NULL CHECK (slug <> ''), -- as in the term's URL: lowercase, no spaces
  label    TEXT,                             -- how pages mostly write it; NULL = as slug
  page_id  INTEGER REFERENCES pages(id) ON DELETE SET NULL, -- the term's own page, if it has one
  UNIQUE (taxonomy, slug)
);

CREATE TABLE page_terms (
  page_id INTEGER NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
  term_id INTEGER NOT NULL REFERENCES terms(id) ON DELETE CASCADE DEFERRABLE INITIALLY DEFERRED,
  label   TEXT,                          -- as this page writes it; NULL = terms.label
  ord     INTEGER NOT NULL DEFAULT 1000, -- place in the page's list
  PRIMARY KEY (page_id, term_id)
);
CREATE INDEX page_terms_term ON page_terms(term_id);

-- Other files that the site's settings ask for, whole.
CREATE TABLE data_files (
  path    TEXT PRIMARY KEY,
  content TEXT NOT NULL
);

-- Content files that could not be read. They are left alone.
CREATE TABLE problems (
  path    TEXT PRIMARY KEY,
  message TEXT NOT NULL
);

-- What was saved, for undo. Loading keeps these two tables.
CREATE TABLE changes (
  id       INTEGER PRIMARY KEY AUTOINCREMENT,
  batch    TEXT NOT NULL UNIQUE,
  author   TEXT NOT NULL CHECK (author <> ''),
  message  TEXT NOT NULL,
  saved_at TEXT NOT NULL,
  undoes   TEXT -- the batch this change took back
);

CREATE TABLE change_files (
  change_id INTEGER NOT NULL REFERENCES changes(id) ON DELETE CASCADE,
  path      TEXT    NOT NULL,
  before    BLOB, -- NULL = there was no file
  after     BLOB, -- NULL = the file was deleted
  PRIMARY KEY (change_id, path)
);

CREATE TRIGGER pages_read_only BEFORE UPDATE OF id, path, language, kind, section, slug, format ON pages
WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'only archived and body can be changed in pages'); END;
CREATE TRIGGER pages_no_insert BEFORE INSERT ON pages WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'pages cannot be added here yet; add a file and load again'); END;
CREATE TRIGGER pages_no_delete BEFORE DELETE ON pages WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'pages cannot be deleted here yet; delete the file and load again'); END;
CREATE TRIGGER terms_read_only BEFORE UPDATE OF id, taxonomy, slug, page_id ON terms WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'only label can be changed in terms'); END;
CREATE TRIGGER terms_no_delete BEFORE DELETE ON terms WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'terms cannot be deleted here yet; delete rows in page_terms'); END;
CREATE TRIGGER terms_slug BEFORE INSERT ON terms WHEN (SELECT loaded FROM site) = 1
  AND NEW.slug <> lower(replace(NEW.slug, ' ', '-'))
BEGIN SELECT RAISE(ABORT, 'terms.slug must be lowercase, without spaces; the text goes in label'); END;
CREATE TRIGGER fields_insert_check BEFORE INSERT ON fields WHEN (SELECT loaded FROM site) = 1
BEGIN
  SELECT RAISE(ABORT, 'terms go in page_terms, not in fields') WHERE NEW.key IN (SELECT name FROM taxonomies);
  SELECT RAISE(ABORT, 'set pages.archived = 1 instead') WHERE NEW.key = 'archived' AND json_type(NEW.value) = 'true';
END;
CREATE TRIGGER fields_update_check BEFORE UPDATE ON fields WHEN (SELECT loaded FROM site) = 1
BEGIN
  SELECT RAISE(ABORT, 'terms go in page_terms, not in fields') WHERE NEW.key IN (SELECT name FROM taxonomies);
  SELECT RAISE(ABORT, 'set pages.archived = 1 instead') WHERE NEW.key = 'archived' AND json_type(NEW.value) = 'true';
END;
CREATE TRIGGER data_files_read_only BEFORE UPDATE OF path ON data_files WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'only content can be changed in data_files'); END;
CREATE TRIGGER data_files_no_insert BEFORE INSERT ON data_files WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'files cannot be added here yet'); END;
CREATE TRIGGER data_files_no_delete BEFORE DELETE ON data_files WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'files cannot be deleted here yet'); END;

CREATE VIEW v_pages AS
SELECT p.id, p.path, p.language, p.kind, p.section, p.slug,
       (SELECT value ->> '$' FROM fields WHERE page_id = p.id AND key = 'title')       AS title,
       (SELECT value ->> '$' FROM fields WHERE page_id = p.id AND key = 'date')        AS date,
       (SELECT value ->> '$' FROM fields WHERE page_id = p.id AND key = 'lastmod')     AS lastmod,
       (SELECT value ->> '$' FROM fields WHERE page_id = p.id AND key = 'description') AS description,
       (SELECT value ->> '$' FROM fields WHERE page_id = p.id AND key = 'url')         AS url,
       coalesce((SELECT json_type(value) = 'true' FROM fields WHERE page_id = p.id AND key = 'draft'), 0) AS draft,
       p.archived
FROM pages p;

-- name is the title of the term's own page, or else its label.
CREATE VIEW v_terms AS
SELECT t.id, t.taxonomy, t.slug,
       coalesce((SELECT value ->> '$' FROM fields WHERE page_id = t.page_id AND key = 'title'), t.label, t.slug) AS name,
       count(p.id) AS pages,
       coalesce(sum(p.archived), 0) AS archived_pages
FROM terms t
LEFT JOIN page_terms pt ON pt.term_id = t.id
LEFT JOIN pages p ON p.id = pt.page_id
GROUP BY t.id;
