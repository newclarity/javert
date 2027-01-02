# javert

Tool for Empowering Bloggers who use Hugo

So far there are two parts:

- The engine, a Go library. It loads the content of any Hugo site into a SQLite
  database, where it can be searched and edited with SQL, and writes the edits
  back to the site's files.
- The service, for the GUI and a browser extension to talk to. It can read a site,
  and create, change and delete its pages and their files.
- The GUI, in the browser: pages that the service itself serves.

## Running the service

```
go build -o bin/ ./cmd/javert
bin/javert site add ~/Sites/example.com
bin/javert serve
```

Adding a site changes nothing in its folder. In another terminal, `javert pair`
shows a one-time code that lets a browser extension in, and copies it to the
clipboard if it can (on Linux with `wl-copy`, `xclip` or `xsel`). `javert pair list`
and `javert pair remove` manage what was let in. `javert publish` puts a site online,
as [docs/api.md](docs/api.md#publishing) describes, `javert pull` gets newer commits, and `javert staging` shows a copy
of it to others [before that](docs/api.md#the-staging-site), and `javert backup` keeps what is not
published yet [in the site's repository](docs/api.md#backups). `javert help` shows the rest.

## Domain

A site normally has a domain of its own, such as `example.com`. Its name goes in
`baseURL` in the Hugo config, and the host of the site is told about it.

**The No Domain option** is to use a name that the host provides:

- **GitHub Pages** gives each account one such name, `<account>.github.io`:
  1. Create a repository named exactly `<account>.github.io`, in lowercase, where
     `<account>` is the name of the user or the organization. The repository's name
     makes the difference; it is not a setting of the account.
  2. In that repository, open **Settings > Pages** and choose the branch to publish.

  The site is then at `https://<account>.github.io/`, with no folder. Every other
  repository of the account is served in a folder, unless it has a domain of its own.
  GitHub has [instructions](https://docs.github.com/en/pages/getting-started-with-github-pages/creating-a-github-pages-site).
- **Cloudflare Pages** gives each project a name of its own, `<project>.pages.dev`.
  This has not been tested with Javert.

A [staging site](docs/api.md#the-staging-site) needs another name than the live site,
as one address can show only one site. Typically that is a subdomain of your domain,
such as `staging.example.com`.

## Changing pages from the command line

```
javert page list --drafts
javert page create --title "Two Cups" --section cups --term flavours=Mint
javert page edit 12 --title "Three Cups" --field rating=5 --body-file text.md
javert page file put 12 ~/Pictures/cup.png
javert page edit 12 --publish
javert page archive 12
javert page delete 12
```

A page is given by its id, which `page list` shows, or by its file: an absolute
path, or one relative to the site's folder. With more than one site, `--site` says
which. The same rules hold as for a browser, with one exception: a page that was
published for longer than the site's grace period can be deleted or made a draft
here, after macOS has asked for Touch ID or your password (elsewhere, `sudo`
does). `page delete` asks why, and what is to be at the old URL: a redirect to
another page, a page that says it was removed, or nothing, which is a 404 on most
web hosts.

`page edit` also protects the URL of a page that was published. If an edit would
change it, with a new `slug` for example, it shows both URLs and offers to redirect
the old one to the new one (`--redirect`). Without a redirect (`--no-redirect`), and
for an edit that takes the page offline, such as a date in the future, the rules are
those for deleting. `change undo` asks the same.

Two flags are for pages that may not be kept, for legal reasons say. Each is
explained and has to be agreed to by itself:

- `--erase-copy` also erases the page's text and files from Javert's own history.
  The deletion cannot be undone then.
- `--erase-git-history` also makes the site's Git history anew without the page,
  on this computer only. Javert never pushes; it prints the commands that are left
  to run.

## Changing terms and many pages at once

```
javert term rename tags/golang --to Go
javert term merge tags/golang tags/go-lang --into tags/go
javert term split tags/web-php --into Web --into PHP
javert term remove tags/misc
javert term move categories --to topics
javert page bulk-edit --with-term tags/go --set rating=5 --archive
javert change list
javert change undo 7
```

A term is written as `taxonomy/name`, with the name that readers see or its slug.
Each command first shows every file that it would change, and asks. With `--yes`
it does not ask. With `--plan-only`, or if there is nobody to answer, it changes
nothing, and says how to make the change within a day. If anything in the site
changed by then, it refuses.

The old address of a term leads to the new one, by an entry in `aliases`, and
links to it in the text of pages are changed. Code is left alone, and so are links
in shortcodes, which are listed. An alias is never written if another page is at
that address, as with "C" and "C#". `--no-redirects` leaves nothing at the old
address.

Some old addresses cannot be an alias: the RSS feed of a term, since Hugo makes a
page of HTML for an alias, and pages without a file, such as those that a content
adapter makes. Javert lists them in `data/javert/moved.yaml`, and adds a content
adapter and layouts, all named `javert-moved`, with which Hugo makes the same feed at
the old address as at the new one, and a redirect for a page. They are added when a
change first needs them, are shown before you confirm, and belong in Git with the
rest of the site. When the list gets empty, as by an undo, they are deleted.

Hugo makes a page for each alias, which leads the browser on. Some hosts can answer
with a real redirect (301) if the site has a file named `_redirects`, such as
Cloudflare Pages, Netlify and GitLab Pages. `javert site redirects-file` adds a
content adapter and a layout, both named `javert-redirects`, with which Hugo writes
that file whenever it builds the site, from all aliases and the list above. Put
`disableAliases: true` in the Hugo config too, as some hosts take a page that is there
over a rule. Each address takes two lines, with and without a slash at the end, and a
host can have a limit; that of Cloudflare Pages is 2,000. `--remove` takes it back.
It is not for a site with a domain for each language. For another host, `publish.before`
in `.javert/config.yaml` can name a command that makes what it needs; see
[docs/api.md](docs/api.md#settings).

What you change in a site's database with SQL is saved by `javert change
save-sql`. Another `label` in the table `terms` renames the term.

Before you confirm, Javert also has Hugo build a copy of the site with the change.
It tells you if the build fails, which addresses would have nothing at them,
which redirects would lead to nothing or in a circle, and which pages would link to
nothing. This takes two full builds; `trial_build` in `.javert/config.yaml` turns it off.

A site can also have slugs or names of terms in its own data files. Javert changes
them where `term_lists` in `.javert/config.yaml` says what is there (see "Settings for one
site"). In other places of `data/` it only tells you that the old slug or name is
still there, and in which line, since the same word can mean something else.

[api/v1/openapi.yaml](api/v1/openapi.yaml) describes the requests; the service
also gives it at `/api/v1/openapi.yaml`. [docs/api.md](docs/api.md) describes how
a client finds the service and pairs with it.
`examples/pairclient` is a small client that acts as an extension would:

```
go run ./examples/pairclient --code 1-K7Q-F9M-2PX --site example.com
```

The service listens on this computer only. Javert keeps its own files, with a
database for each site, in `~/.config/javert`, or in the folder that
`--state-dir` or `JAVERT_STATE_DIR` names. `javert site remove` only takes a site
off the list. Its database stays, as it may hold edits that were not saved.

The list of sites in the GUI has a picture of each home page. For that, Hugo
builds the home page from the site's folder, and a Chromium browser that is
installed (Chrome, Chromium, Brave or Edge) shows it, without a window, in a new
profile. The browser can reach only that page and the site's files, and never the
live site. So a picture counts as no visit, and what the page loads from
elsewhere, such as fonts, is missing in it. `JAVERT_BROWSER` names another
browser, or is `off` for no pictures.

## The engine

- The site's files are the truth. The database can be deleted and is made
  again from them. Only the undo history, and edits not saved yet, live in the
  database alone.
- A save changes only what was edited, down to the lines of the front matter
  key. Saving without edits changes nothing.
- A save writes all of its files or none, even if the computer crashes partway.
- Changes made in the files since they were loaded are kept. If both sides
  changed the same thing, the save reports the conflict and writes nothing.
- Every save records its author, and which browser or command it came through,
  and can be undone.

### Using it

```go
store, err := localdir.Open("/path/to/site")
// ...
site, err := engine.Open(ctx, engine.Options{Store: store, Database: "/path/to/site.db"})
// ...
revision, err := site.Revision(ctx)
// ...
saved, err := site.Save(ctx, engine.Request{
	By:      engine.By{Author: "Ann", Source: engine.Source{Kind: engine.SourceCommandLine}},
	Message: "Archive the old posts",
	Base:    engine.Base{Revision: revision},
	Edit: func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE pages SET archived = 1 WHERE path LIKE 'content/old/%'`)
		return err
	},
})
// ...
_, err = site.Undo(ctx, saved.ID, engine.UndoRequest{By: engine.By{Author: "Ann"}})
```

`Open` does not read an existing database's files again; `Load` does. `Plan`
shows what a save would do. `Base` names the version the edit started from: the
whole site's, or only those of the files the edit is about.

`Request.Files` creates, replaces and deletes whole files in the same save, those
that belong to a page included. Undoing a deletion gives every file its content
and permissions back, and the page its id.

## Packages

| Package | What it does |
| --- | --- |
| `engine` | Loads, plans, saves, undoes. The tables are in `engine/schema.sql`. |
| `sitefiles` | The `Store` interface through which the engine reaches a site's files. |
| `sitefiles/localdir` | A `Store` for a folder on this computer. |
| `internal/owner` | Has the system ask for Touch ID or the password. |
| `siteurls` | The `Source` interface through which the engine asks for addresses. |
| `siteurls/localhugo` | A `Source` that runs the Hugo on this computer. |
| `sitehistory` | The `Source` interface through which the engine asks what files held before. |
| `sitehistory/localgit` | A `Source` that runs the Git on this computer. |
| `hugoconf` | Reads the taxonomies, languages and content folders from the Hugo config. |
| `frontmatter` | Edits one key of YAML, TOML or JSON front matter and leaves the rest alone. |
| `sitequery` | Lists and shows pages, terms and types from a site's database. |
| `pagelinks` | Changes the links in a page's text from one address to another. |
| `pageedit` | Creates, changes and deletes pages and their files, by the same rules for the service and the commands. |
| `localapi` | The service. |
| `webaddress` | Reads the address that a browser shows: which page of the site it is. |
| `thumbnail` | Pictures of the sites' home pages, made with Hugo and an installed browser. |
| `webui` | The GUI's pages, as built from `web/gui`. |
| `preview` | Shows pages with edits that are not saved, in a Hugo server that keeps running. |
| `publish` | Builds a site, commits what Javert changed, and pushes it to where the site is deployed from. Makes the staging site and the backups too. |
| `sitecheck` | Finds what is wrong with a site that Hugo has built, and what a change makes wrong. |
| `deadlinks` | Finds links to other sites that lead nowhere, if the user wants that. |
| `pairing` | Codes, tokens and proofs, by which an extension and the service trust each other. |
| `sitelist` | The list of the user's sites. |
| `userstate` | The folder of Javert's own files. |
| `javertpkg` | The commands. `cmd/javert` only starts them. |

`localdir` keeps its record of a save in progress in `.javert/work/` in the site's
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

## Whether a page was ever published

```go
site, err := engine.Open(ctx, engine.Options{
	Store:    store,
	Database: "/path/to/site.db",
	History:  localgit.Source{Dir: "/path/to/site"},
})
// ...
one, err := site.Published(ctx, "content/a.md")
all, err := site.AllPublished(ctx)
```

A page counts as published if any commit in the site's Git repository, on any
branch or tag, or any change in Javert's own history, holds a version of it that
is not a draft. Earlier names of the file count too, and so do pages that are
gone. `First` is the time of the earliest one. Git records when a commit was
made, not when it was pushed.

If the history is not all there, as in a shallow clone, or a folder without Git,
the state is `PublishUnknown` unless something shows that the page was published.
`Exact` is then false, as it may have been published earlier.

## Taking down a page

Deleting a page breaks its URL, and so does making it a draft, or anything else
that makes Hugo leave it out, such as an `expiryDate` in the past or a date in the
future. So does changing the URL, unless the page gets the old one as an alias. The
engine lets a change do any of that only if

- the page was never published, or
- it was first published no longer ago than the site's `publish_grace`, or
- `Request.Override` names it, the change comes from the command line, and it has
  a reason.

If nobody can tell whether or when the page was published, it stays. `Save` and
`Undo` both check this, whichever way the change was made, and return a
`RefusedError` that lists every page they may not take down. `CheckTakeDowns`
checks without saving. Deleting the file of a term, a taxonomy or the home page
is always allowed, as Hugo makes those pages without one.

What happens to the URLs is up to Hugo, which is asked for them before and after the
change, if front matter changes that a URL can depend on. A `cascade` can change the
URLs of many pages, and all of them are looked at. If Hugo cannot say, a change that
could break a URL is refused with `ErrURLsUnknown`. A site that was opened without
`Options.URLs` is not checked for this.

`Request.KeepURLs` adds the aliases, and `PreviewURLs` tells what a save would do. A
change to `edit_pages` or `database_edits` adds them by itself, unless it is told not
to. An undo within the grace period of what it takes back is always allowed. If
another page has the new URL, or an alias there, the error is `ErrURLTaken`.

## Settings for one site

Nothing about any one site belongs in the engine. What the Hugo config does not
say goes in the site's `.javert/config.yaml`. The file is optional:

```yaml
# Content files to leave out
ignore:
  - content/drafts/**
# Other files to load, so they can be edited and saved with the pages
data_files:
  - data/*.yaml
# Where data files have terms, so that renaming, merging, splitting, moving and
# removing a term changes them too. A file is YAML or JSON. At `key` is a list, a map
# with the terms as its keys, or one term; without it, that is the whole file. In
# `authors.*.topic`, the * stands for each item. Terms are written as `slugs` or
# `names`. A list is about the site's main language unless it has a `language`
term_lists:
  - file: data/topics.yaml
    key: current
    taxonomy: topics
    holds: slugs
  - file: data/terms.json     # {"topics": {"life-lessons": "Life Lessons"}}
    key: topics
    taxonomy: topics
    holds: slugs
    values: names             # the values of the map are the names
# How long after it was first published a page can still be deleted or made a
# draft; 4h unless it says otherwise here
publish_grace: 4h
# Where the site is, besides the base URL in the Hugo config. "Edit this page" in
# the browser extension works there too
live_urls:
  - https://www.example.com/
# A plan builds the whole site twice, without and with the change, to see what
# breaks. Turn that off if it takes too long
trial_build: false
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
and fails if one is missing. The test in `test/` builds the programs and compares
what the client prints for each site with the engine and with Hugo.

One test, in `sitespecific_test.go`, fails if the code names one of those sites
or something only it has, such as its taxonomies or sections.

## The GUI and the extension

They are in `web`, in TypeScript with Preact: `web/gui`, `web/extension`, and what
they share in `web/shared`. The built GUI is in Git, in `webui/dist`, so building
Javert needs only Go. After a change in `web/gui`, build it with Node and commit
the result too:

```
just gui
just test-gui
```

The second uses the GUI in a real Chrome, with a temporary profile, on copies of
the test sites. It touches neither your browser's profile nor `~/.config/javert`.

`just extension` builds the browser extension into `web/extension/.output/chrome-mv3`,
and `just test-extension` uses it in a real Chrome. To try everything by hand:

```
just try ~/Sites/example.com
```

It shows a code to pair with, copies it to the clipboard, and after a key press
opens a Chrome window with an empty profile, on a copy of the site. The copy
and the profile are deleted at the end. Publish can be tried too: the copy
has a Git repository of its own, which pushes only to one in the same temporary
folder, and another one there for its staging site. Its backups go there too. The first time that a copy is
published to staging, your computer asks for Touch ID or your password, as it would
for a real site. The site's own `check` and `deploy` commands are taken out of the copy.
`web/e2e/safe-copy.mjs` refuses a copy from which anything could get out, and
`just test-safety` tests that.

`just test-gui-saving` writes, saves and deletes posts, and `just test-gui-preview`
previews them with Hugo. `just test-gui-plans` changes
topics, tags and many posts at once, and undoes it all. `just test-gui-publish`
publishes, `just test-gui-staging` sets up a staging site and publishes to it, and
`just test-gui-links` lists dead links. `just test-gui-backup` makes backups and restores
files from them. Tests use a Javert that was built for them,
which answers in place of the user, so they never ask for your password.

When a site is opened, the GUI asks its Git remote for newer commits, at most every
10 minutes, and not for archived sites. It gets them only if the user says so.
`just test-gui-newer` tests that, with repositories in a temporary folder.

The order of the sites, which ones are archived and how they are shown are in
Javert's own folder, so they are the same in every browser. Archiving a site only
puts it aside in Javert, where it is not loaded until someone opens it. A file
counts as a page if its type is `page` or `pages`, as it is at the top and in a
folder named `pages`, and else as a post.

The GUI notices when a site changes outside it, such as in another editor: it asks
for the site's version every 5 seconds while it can be seen. Text that is not saved
stays. `just test-gui-outside` tests that, and `just test-gui-outside-times` measures
how long it takes from a file to the screen.

If Javert is restarted on another port, choosing "Open Javert" in the extension
takes the open tabs along, with the text in them that is not saved. The text goes
through the extension's memory, and is in no URL.

The GUI asks the service's own description, `openapi.yaml`, which requests there
are. What this version of the service cannot do yet, the GUI says so.

## Not supported

- Adding, deleting or renaming pages with SQL. The database refuses it; use
  `Request.Files`.
- The addresses of pages other than terms. The permalink settings are only
  stored.
- A content folder shared by several languages. Its files are loaded in one of
  them, with a warning in `site.warnings`.
- Opening a database made by a newer version, or by the first one. `Open` refuses
  it and leaves it as it is. Deleting it has it made again, but its undo history
  is then lost. Databases of other older versions are brought up to date.
- Org mode front matter, content folders outside the site's root, content and
  taxonomies that come from a theme, and pages made by content adapters.
- Merging text line by line. If a page's text changed on both sides, that is a
  conflict.
- In the service, the types that a page gets from `cascade`.
- Windows is untested.
