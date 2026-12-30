-- From version 2: ids that are never used again, plans, and more in the history.
CREATE TABLE page_ids (
  id   INTEGER PRIMARY KEY,
  path TEXT NOT NULL UNIQUE
);
INSERT INTO page_ids (id, path) SELECT id, path FROM pages;

CREATE TABLE term_ids (
  id       INTEGER PRIMARY KEY,
  language TEXT NOT NULL,
  taxonomy TEXT NOT NULL,
  slug     TEXT NOT NULL,
  UNIQUE (language, taxonomy, slug)
);
INSERT INTO term_ids (id, language, taxonomy, slug) SELECT id, language, taxonomy, slug FROM terms;

CREATE TABLE plans (
  id         TEXT PRIMARY KEY,
  kind       TEXT NOT NULL,
  summary    TEXT NOT NULL,
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL,
  made_from  TEXT NOT NULL,
  notes      TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(notes))
);
CREATE TABLE plan_files (
  plan_id TEXT NOT NULL REFERENCES plans(id) ON DELETE CASCADE,
  path    TEXT NOT NULL,
  before  BLOB,
  after   BLOB,
  PRIMARY KEY (plan_id, path)
);

ALTER TABLE changes ADD COLUMN source TEXT NOT NULL DEFAULT '' CHECK (source IN ('', 'browser', 'command line'));
ALTER TABLE changes ADD COLUMN source_id TEXT NOT NULL DEFAULT '';
ALTER TABLE changes ADD COLUMN source_name TEXT NOT NULL DEFAULT '';
ALTER TABLE changes ADD COLUMN reason TEXT NOT NULL DEFAULT '';

ALTER TABLE change_files ADD COLUMN before_mode INTEGER;
ALTER TABLE change_files ADD COLUMN after_mode INTEGER;
ALTER TABLE change_files ADD COLUMN erased INTEGER NOT NULL DEFAULT 0 CHECK (erased IN (0, 1));
ALTER TABLE change_files ADD COLUMN erased_live INTEGER CHECK (erased_live IN (0, 1));
