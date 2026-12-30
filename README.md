# javert

Tool for Empowering Bloggers who use Hugo

So far this is a Go library, the engine. It loads the content of any Hugo site
into a SQLite database, where it can be searched and edited with SQL, and
writes the edits back to the site's files. There is no command or service yet.

- The site's files are the truth. The database can be deleted and is made
  again from them. Only the undo history, and edits not saved yet, live in the
  database alone.
- A save changes only what was edited, down to the lines of the front matter
  key. Saving without edits changes nothing.
- A save writes all of its files or none, even if the computer crashes partway.
- Changes made in the files since they were loaded are kept. If both sides
  changed the same thing, the save reports the conflict and writes nothing.
- Every save records its author and can be undone.

## Using it

```go
store, err := localdir.Open("/path/to/site")
// ...
site, err := engine.Open(ctx, engine.Options{Store: store, Database: "/path/to/site.db"})
// ...
revision, err := site.Revision(ctx)
// ...
saved, err := site.Save(ctx, engine.Request{
	Author:  "Ann",
	Message: "Archive the old posts",
	Base:    engine.Base{Revision: revision},
	Edit: func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE pages SET archived = 1 WHERE path LIKE 'content/old/%'`)
		return err
	},
})
// ...
_, err = site.Undo(ctx, saved.ID, "Ann")
```

`Open` does not read an existing database's files again; `Load` does. `Plan`
shows what a save would do. `Base` names the version the edit started from: the
whole site's, or only those of the files the edit is about.

## Packages

| Package | What it does |
| --- | --- |
| `engine` | Loads, plans, saves, undoes. The tables are in `engine/schema.sql`. |
| `sitefiles` | The `Store` interface through which the engine reaches a site's files. |
| `sitefiles/localdir` | A `Store` for a folder on this computer. |
| `siteurls` | The `Source` interface through which the engine asks for addresses. |
| `siteurls/localhugo` | A `Source` that runs the Hugo on this computer. |
| `hugoconf` | Reads the taxonomies, languages and content folders from the Hugo config. |
| `frontmatter` | Edits one key of YAML, TOML or JSON front matter and leaves the rest alone. |

`localdir` keeps its record of a save in progress in `.javert/` in the site's
folder, which it makes at the first save and which Git ignores.

## Terms and their addresses

A term is a tag, a category, or an entry in any other taxonomy of the site. As
in Hugo, each language has its own taxonomies and terms: the tag "Go" in
English and in German are two rows in `terms`, and editing one leaves the other
alone. A new row in `terms` needs a `language`.

`terms.slug` is what tells terms apart. It is not the address: "C#" has the slug
`c#`, but its page is at `/tags/c/`, and so is that of "C". `terms.url` holds the
address, as Hugo gives it. The view `v_terms` counts in `same_url` how many
other terms have the same one. The engine keeps such terms apart, but Hugo
publishes only one of their pages.

Only Hugo knows the addresses, so the engine asks it, and only when told to:

```go
site, err := engine.Open(ctx, engine.Options{
	Store:    store,
	Database: "/path/to/site.db",
	URLs:     localhugo.Source{Dir: "/path/to/site"},
})
// ...
err = site.LoadURLs(ctx)
```

They are unknown (NULL) before that, again after every `Load` and `Save`, and
when Hugo cannot be asked. `site.urls_error` then says why; it is empty when
Hugo has answered. A term that is still NULL then has no page that Hugo
publishes or lists. Asking writes nothing to the site.

## Archived pages

A page is archived if its front matter says `archived: true`. The `archived`
column of `pages` is 1 or 0. Saving 1 writes the setting, and saving 0 removes
it.

## Settings for one site

Nothing about any one site belongs in the engine. What the Hugo config does not
say goes in `javert.yaml` in the site's root. The file is optional:

```yaml
# Content files to leave out
ignore:
  - content/drafts/**
# Other files to load, so they can be edited and saved with the pages
data_files:
  - data/*.yaml
```

## Testing

```
just fetch-test-sites
just test
```

The first clones the real sites listed in `testsites.txt`, and the tests work
on temporary copies of them. To add a site, add a line to that file, or to
`.work/testsites.txt`, which Git ignores, if its repository is private. Or put
the site's folder in `.work/test-sites/`. `just test-sites` tests only the sites
and fails if one is missing.

One test, in `sitespecific_test.go`, fails if the code names one of those sites
or something only it has, such as its taxonomies or sections.

## Not supported

- Adding, deleting or renaming pages and terms. The database refuses it.
- The addresses of pages other than terms. The permalink settings are only
  stored.
- A content folder shared by several languages. Its files are loaded in one of
  them, with a warning in `site.warnings`.
- Opening a database made by another version. `Open` refuses it and leaves it as
  it is. Deleting it has it made again, but its undo history is then lost.
- Org mode front matter, content folders outside the site's root, content and
  taxonomies that come from a theme, and pages made by content adapters.
- Merging text line by line. If a page's text changed on both sides, that is a
  conflict.
- Windows is untested.
