-- Every page that Hugo has. Until Hugo is asked again, the URLs of terms count
-- as unknown too, since both are learned together.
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

CREATE TRIGGER hugo_pages_no_insert BEFORE INSERT ON hugo_pages WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'hugo_pages comes from Hugo and cannot be changed'); END;
CREATE TRIGGER hugo_pages_no_update BEFORE UPDATE ON hugo_pages WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'hugo_pages comes from Hugo and cannot be changed'); END;
CREATE TRIGGER hugo_pages_no_delete BEFORE DELETE ON hugo_pages WHEN (SELECT loaded FROM site) = 1
BEGIN SELECT RAISE(ABORT, 'hugo_pages comes from Hugo and cannot be changed'); END;

-- The tables refuse this while loaded is 1.
UPDATE site SET loaded = -loaded, urls_error = 'Hugo has not been asked since the site was last loaded or saved';
UPDATE terms SET url = NULL;
UPDATE site SET loaded = -loaded;
