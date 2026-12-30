-- One Hugo site as a database that can be deleted and rebuilt at any time.
-- The site's own files stay the source of truth; a save writes edits made
-- here back to them.
--
-- Meant to be edited: fields, page_terms, pages.archived, pages.body and
-- data_files.content, and new rows in terms.
--
-- After a change here, raise schemaVersion and add a step to upgrades/ that
-- makes the same change to an older database.

-- One row about the site. loaded is 0 only while the engine fills the tables.
CREATE TABLE site (
  id         INTEGER PRIMARY KEY CHECK (id = 1),
  loaded     INTEGER NOT NULL DEFAULT 0,
  revision   TEXT    NOT NULL DEFAULT '', -- identifies the content of all the files as loaded
  title      TEXT    NOT NULL DEFAULT '',
  base_url   TEXT    NOT NULL DEFAULT '',
  permalinks TEXT    NOT NULL DEFAULT '', -- the Hugo config's permalinks section as JSON
  urls_error TEXT    NOT NULL DEFAULT '', -- why terms.url and hugo_pages are unknown; '' = Hugo was asked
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

-- The taxonomies in the site's Hugo config. Each language has its own.
CREATE TABLE taxonomies (
  language TEXT NOT NULL REFERENCES languages(name) DEFERRABLE INITIALLY DEFERRED,
  name     TEXT NOT NULL COLLATE NOCASE, -- the plural: front matter key and content folder
  singular TEXT NOT NULL,
  PRIMARY KEY (language, name)
);

-- As in Hugo, the same word in two languages is two terms.
CREATE TABLE terms (
  id       INTEGER PRIMARY KEY,
  language TEXT NOT NULL,
  taxonomy TEXT NOT NULL,
  slug     TEXT NOT NULL CHECK (slug <> ''), -- what tells terms apart, and their content folder: lowercase, no spaces. NOT the URL
  label    TEXT,                             -- how pages mostly write it; NULL = as slug
  page_id  INTEGER REFERENCES pages(id) ON DELETE SET NULL, -- the term's own page, if it has one
  url      TEXT,                             -- from Hugo, as a path; NULL = unknown (see site.urls_error) or none. Terms can share one
  UNIQUE (language, taxonomy, slug),
  FOREIGN KEY (language, taxonomy) REFERENCES taxonomies(language, name)
);
CREATE INDEX terms_url ON terms(url);

CREATE TABLE page_terms (
  page_id INTEGER NOT NULL REFERENCES pages(id) ON DELETE CASCADE,
  term_id INTEGER NOT NULL REFERENCES terms(id) ON DELETE CASCADE DEFERRABLE INITIALLY DEFERRED,
  label   TEXT,                          -- as this page writes it; NULL = terms.label
  ord     INTEGER NOT NULL DEFAULT 1000, -- place in the page's list
  PRIMARY KEY (page_id, term_id)
);
CREATE INDEX page_terms_term ON page_terms(term_id);

-- Every page that Hugo has, with or without a content file. It is empty while
-- site.urls_error says why it is unknown. A row in pages that is not here,
-- such as a resource, is not a page to Hugo.
CREATE TABLE hugo_pages (
  id         INTEGER PRIMARY KEY, -- of this row only; it changes
  language   TEXT NOT NULL,
  kind       TEXT NOT NULL, -- home, section, taxonomy, term or page
  url        TEXT,          -- as a path; NULL = the page has none. Pages can share one
  made_from  TEXT NOT NULL, -- file, generated (by a content adapter) or automatic (by Hugo itself)
  file       TEXT,          -- the content file, from the site's root; NULL = none, or outside the site
  unbuilt    TEXT NOT NULL, -- why Hugo leaves it out of the site: draft, future, expired, never or link; '' = it does not
  page_id    INTEGER REFERENCES pages(id) ON DELETE CASCADE, -- the page of that file
  term_id    INTEGER REFERENCES terms(id) ON DELETE CASCADE  -- for the page of a term
);
CREATE INDEX hugo_pages_url ON hugo_pages(url);
CREATE INDEX hugo_pages_page ON hugo_pages(page_id);
CREATE INDEX hugo_pages_term ON hugo_pages(term_id);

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

-- The id of every page and term there ever was, so that none is given to
-- another, and one that comes back has the id it had. Loading keeps these two
-- tables.
CREATE TABLE page_ids (
  id   INTEGER PRIMARY KEY,
  path TEXT NOT NULL UNIQUE
);

CREATE TABLE term_ids (
  id       INTEGER PRIMARY KEY,
  language TEXT NOT NULL,
  taxonomy TEXT NOT NULL,
  slug     TEXT NOT NULL,
  UNIQUE (language, taxonomy, slug)
);

-- Changes that were worked out but not made yet. Loading keeps these two
-- tables.
CREATE TABLE plans (
  id         TEXT PRIMARY KEY, -- the change's batch, once it is made
  kind       TEXT NOT NULL,
  summary    TEXT NOT NULL,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  made_from  TEXT NOT NULL, -- identifies the site's files, config and unsaved edits as they were
  notes      TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(notes)) -- redirects and warnings: URLs, paths and codes
);

-- The only place where a plan holds what is in the site's files. Empty once
-- the plan is carried out, since change_files has it then.
CREATE TABLE plan_files (
  plan_id TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
  path    TEXT NOT NULL,
  before  BLOB, -- NULL = there is no file
  after   BLOB, -- NULL = the file is to be deleted
  PRIMARY KEY (plan_id, path)
);

-- What was saved, for undo. Loading keeps these two tables.
CREATE TABLE changes (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  batch       TEXT NOT NULL UNIQUE,
  author      TEXT NOT NULL CHECK (author <> ''),
  message     TEXT NOT NULL,
  saved_at    TEXT NOT NULL,
  undoes      TEXT, -- the batch this change took back
  source      TEXT NOT NULL DEFAULT '' CHECK (source IN ('', 'browser', 'command line')), -- '' = not recorded
  source_id   TEXT NOT NULL DEFAULT '',
  source_name TEXT NOT NULL DEFAULT '',
  reason      TEXT NOT NULL DEFAULT ''
);

CREATE TABLE change_files (
  change_id   INTEGER NOT NULL REFERENCES changes(id) ON DELETE CASCADE,
  path        TEXT    NOT NULL,
  before      BLOB, -- NULL = there was no file
  after       BLOB, -- NULL = the file was deleted
  before_mode INTEGER, -- permissions; NULL = no file, or not recorded
  after_mode  INTEGER,
  erased      INTEGER NOT NULL DEFAULT 0 CHECK (erased IN (0, 1)),
  erased_live INTEGER CHECK (erased_live IN (0, 1)),
  PRIMARY KEY (change_id, path)
);

CREATE TRIGGER pages_read_only BEFORE UPDATE OF id, path, language, kind, section, slug, format ON pages
WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'only archived and body can be changed in pages'); END;
CREATE TRIGGER pages_no_insert BEFORE INSERT ON pages WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'pages cannot be added here yet; add a file and load again'); END;
CREATE TRIGGER pages_no_delete BEFORE DELETE ON pages WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'pages cannot be deleted here yet; delete the file and load again'); END;
CREATE TRIGGER terms_read_only BEFORE UPDATE OF id, language, taxonomy, slug, page_id, url ON terms WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'only label can be changed in terms'); END;
CREATE TRIGGER terms_no_delete BEFORE DELETE ON terms WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'terms cannot be deleted here yet; delete rows in page_terms'); END;
CREATE TRIGGER terms_slug BEFORE INSERT ON terms WHEN (SELECT loaded FROM site) = 1
  AND NEW.slug <> lower(replace(NEW.slug, ' ', '-'))
BEGIN SELECT RAISE(ABORT, 'terms.slug must be lowercase, without spaces; the text goes in label'); END;
CREATE TRIGGER terms_url_from_hugo BEFORE INSERT ON terms WHEN (SELECT loaded FROM site) = 1 AND NEW.url IS NOT NULL
BEGIN SELECT RAISE(ABORT, 'terms.url comes from Hugo and cannot be set'); END;
CREATE TRIGGER page_terms_insert_check BEFORE INSERT ON page_terms WHEN (SELECT loaded FROM site) = 1
  AND (SELECT language FROM pages WHERE id = NEW.page_id) <> (SELECT language FROM terms WHERE id = NEW.term_id)
BEGIN SELECT RAISE(ABORT, 'the page and the term are in different languages'); END;
CREATE TRIGGER page_terms_update_check BEFORE UPDATE ON page_terms WHEN (SELECT loaded FROM site) = 1
  AND (SELECT language FROM pages WHERE id = NEW.page_id) <> (SELECT language FROM terms WHERE id = NEW.term_id)
BEGIN SELECT RAISE(ABORT, 'the page and the term are in different languages'); END;
CREATE TRIGGER fields_insert_check BEFORE INSERT ON fields WHEN (SELECT loaded FROM site) = 1
BEGIN
  SELECT RAISE(ABORT, 'terms go in page_terms, not in fields')
  WHERE NEW.key IN (SELECT name FROM taxonomies WHERE language = (SELECT language FROM pages WHERE id = NEW.page_id));
  SELECT RAISE(ABORT, 'set pages.archived = 1 instead') WHERE NEW.key = 'archived' AND json_type(NEW.value) = 'true';
END;
CREATE TRIGGER fields_update_check BEFORE UPDATE ON fields WHEN (SELECT loaded FROM site) = 1
BEGIN
  SELECT RAISE(ABORT, 'terms go in page_terms, not in fields')
  WHERE NEW.key IN (SELECT name FROM taxonomies WHERE language = (SELECT language FROM pages WHERE id = NEW.page_id));
  SELECT RAISE(ABORT, 'set pages.archived = 1 instead') WHERE NEW.key = 'archived' AND json_type(NEW.value) = 'true';
END;
CREATE TRIGGER data_files_read_only BEFORE UPDATE OF path ON data_files WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'only content can be changed in data_files'); END;
CREATE TRIGGER data_files_no_insert BEFORE INSERT ON data_files WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'files cannot be added here yet'); END;
CREATE TRIGGER data_files_no_delete BEFORE DELETE ON data_files WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'files cannot be deleted here yet'); END;

CREATE TRIGGER hugo_pages_no_insert BEFORE INSERT ON hugo_pages WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'hugo_pages comes from Hugo and cannot be changed'); END;
CREATE TRIGGER hugo_pages_no_update BEFORE UPDATE ON hugo_pages WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'hugo_pages comes from Hugo and cannot be changed'); END;
CREATE TRIGGER hugo_pages_no_delete BEFORE DELETE ON hugo_pages WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'hugo_pages comes from Hugo and cannot be changed'); END;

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

-- name is the title of the term's own page, or else its label. same_url is
-- how many other terms have the same URL; Hugo publishes only one of them.
CREATE VIEW v_terms AS
SELECT t.id, t.language, t.taxonomy, t.slug, t.url,
       (SELECT count(*) FROM terms o WHERE o.url = t.url AND o.id <> t.id) AS same_url,
       coalesce((SELECT value ->> '$' FROM fields WHERE page_id = t.page_id AND key = 'title'), t.label, t.slug) AS name,
       count(p.id) AS pages,
       coalesce(sum(p.archived), 0) AS archived_pages
FROM terms t
LEFT JOIN page_terms pt ON pt.term_id = t.id
LEFT JOIN pages p ON p.id = pt.page_id
GROUP BY t.id;
