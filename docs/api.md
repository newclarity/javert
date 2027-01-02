# Talking to Javert's service

`javert serve` runs a service on this computer. A browser extension, or another
program of the user's, pairs with it once and can then read the user's Hugo
sites, and change their pages.

[openapi.yaml](../api/v1/openapi.yaml) describes every request, its replies and
errors, and the rules that all requests follow, in OpenAPI 3.1. The service gives
it too, without a token, at `/api/v1/openapi.yaml`. This page has what does not
fit there: how a client finds the service, pairs with it, and makes sure that it
is the real one. `examples/pairclient` is a small client that does all of this.

## Finding the service

The service listens on `127.0.0.1` only, on the first free port of 47811 to
47820. A pairing code starts with the place of the port in that list: `3-…` is
port 47813. A client sends a code to that port and to no other.

Later, the port can be another one, if the service was restarted while its port
was taken. A paired client looks for it by asking each port for a
[proof](#the-proof), and sends its token to none that gives a wrong one.

## Pairing

1. The user runs `javert pair`, which shows a code such as `3-K7Q-F9M-2PX`, and
   pastes or types it in the extension. It works for 10 minutes. In a terminal the
   command also copies the code to the clipboard.
2. The extension trades it for a token and a secret with `POST /pairings`.
3. It asks for a [proof](#the-proof), and checks it, **before it first sends the
   token**. It does that again each time it starts.

If the reply in step 2 gets lost, the same origin can trade the same code again,
until the token is first used or the code expires. The earlier token then stops
working.

After five wrong codes, every code that is still open stops working. Pairings
that were already made do not.

The service keeps only a SHA-256 hash of the token.

## The proof

`GET /identity` takes a challenge, and proves that the service has the secret of
the pairing. The proof is

```
base64url(HMAC-SHA256(key, message))
```

without padding, where

- `key` is the 32 bytes that `secret` stands for, not its text;
- `message` is `javert-identity-v1`, a line feed (byte 0x0A), the port in decimal,
  a line feed, and the challenge as it was sent. There is no line feed at the
  end.

The port is the one the client connected to. That way, a program on another port
cannot pass the challenge on to the real service and use its answer.

To check an implementation:

| | |
| --- | --- |
| Secret (the bytes 0 to 31) | `AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8` |
| Port | 47811 |
| Challenge | `Zm9vYmFyZm9vYmFyZm9vYmFyZm9vYmFy` |
| Proof | `ICFjXqhTaTxVjxQVOQUv24vJ4trA6xA-3ju_FI54HYI` |

## Changes made outside Javert

The user can change the site's files in another program at any time. To show that,
ask `GET /sites/{site}/version` every few seconds while the user sees the site,
and when the window gets the focus. If the text is another one, ask for the site
again, and for what you show of it.

- The service takes a change up within about seven seconds, once the files have been
  still for a moment.
- A page keeps its `id`. One that was deleted gives a `404`. A file that was renamed
  is a new page.
- Keep what the user typed. A save sends the `version` of the page that it started
  from, and is refused if the file is another one now.
- If `unsaved_edits` is `true`, the database has edits that are not in the files,
  and nothing is loaded until they are saved or dropped. `load_error` says what
  else is wrong, such as front matter that cannot be read. The site stays as it was
  loaded before, and recovers by itself.

## Previews

`PUT /sites/{site}/pages/{id}/draft` shows a page with edits that are not saved.
The preview's URL is on `localhost`, on a port of its own, and a client can put it
in a frame. It stays the same for as long as the service runs.

- `PUT` answers at once. Ask with `GET` until `shown_revision` is the revision that
  was sent, and load the frame again whenever `shown_revision` changes.
- Hugo's own server makes the previews. It looks for changes twice a second, so a
  refresh takes up to about half a second. Wait for a pause in the typing before
  sending the next draft.
- If Hugo cannot make a page of a draft, the frame keeps the last good preview, and
  `error` says what is wrong. Other pages with a draft are not affected.
- `url` is null whenever there is nothing to see at it. After a rest of Hugo's, the
  same URL works again: asking for it, or for the draft, starts Hugo.
- Hugo builds only the pages with a draft. Other links in a preview lead nowhere,
  and a list on a page shows the other pages as they are in their files.
- A preview is built for Hugo's `development` environment, as `hugo server` does.
  Parts of a page that are for `production` only, such as visitor counts, are not
  in it.
- Hugo writes nothing to the site's folder.
- The previews' address adds a small script to each page on its way to the browser,
  which goes back to where the reader was when the page is loaded again. It is in
  nothing else: not in the site, and not in what is published.
- A site with a domain for each language cannot be previewed yet; `error` says
  so.

## Publishing

`POST /sites/{site}/publications`, or `javert publish --site <name>`, puts a site online.
A site that is deployed when a branch of its Git repository is pushed needs no
settings for it. Javert

1. builds the site as it would be online: the last commit, with the files that
   Javert changed. If Hugo cannot build that, nothing else happens;
2. compares it with the branch that the site is deployed from, and asks first if
   pages would disappear, if commits that Javert did not make would go online too,
   or if the changes cause [problems](#checks);
3. commits the files that it changed, and only those, on the branch that is checked
   out. Other changes stay as they are, staged or not;
4. pushes that commit to the branch that the site is deployed from.

It never forces a push, merges or rebases. It stops, and says why, if the remote
has commits that this computer does not have; those can be [pulled](#pulling-newer-commits). If a push fails, the commit stays,
and goes out the next time. Git's own settings say who commits and how to sign in;
nothing asks for a password.

**The branch** is that of a workflow in `.github/workflows` that deploys the site
when a branch is pushed, or else the remote's default branch. If another branch is
checked out, such as `dev`, the deploy branch moves forward to its last commit. A
repository that was just made on a Git host has no branches. It gets the one from
the workflow, or else the one that is checked out, once the user has agreed to all
the commits. `message` names both branches if they differ. If a workflow's branch
is not the remote's default, it says why Javert chose it.

**The branch checked out**, if it is another one, is then pushed to the branch of
the same name on the remote, so that the user's other computers can get it. Its
commits are in the deploy branch by then, so nothing goes out that is not
published. If the remote has no such branch, Javert makes none. If this push fails,
the site is published all the same, and `message` says that the branch was not
updated. A workflow that runs for that branch runs as after any push. With a `deploy` command of the site's own, this is left to the
command.

**A source that others can read.** If anybody can read the site's repository, or
Javert cannot tell who can, it asks before its first push there, once for each
repository, since the drafts and old versions in it can be read too. We recommend a
private repository for the source, and a separate public one for the finished pages.
Javert finds out by asking for the repository over `https` without signing in. A
repository that is a folder on this computer counts as private.

**Files left out.** A file that Javert changed, and that was changed outside Javert
since, is not committed. Neither is one that is ignored, or staged in another
version. `left_out` names them, so that nobody takes them for published.

**After the push** the host builds the site. The service looks at up to five of the
changed pages on the live site for about ten minutes, and `live` becomes true once
they have the changes. If it does not see them, `live_check` is `unconfirmed`, which
need not mean that anything is wrong. `javert publish` does not wait for this.
If the service runs with `JAVERT_LIVE_CHECK=off`, it never looks, and `live_check` is
`none`. `false` and `0` do the same, in any case; `on`, `true` and `1` are the usual,
and the service does not start with any other value. That is for trying Javert on a copy of a site, which has the address of the
real one.

### Pulling newer commits

If the remote has newer commits on the branch that is checked out, for example from
another computer, Javert can get them, once the user has seen them and said yes:
with `javert pull`, or `POST /sites/{site}/check-remote` and then `pull`. A publication
that stops for that reason has the same facts as `newer`, and `javert publish` offers it.

- It is a fast-forward only. If both sides have commits of their own, they have to be
  merged, and Javert leaves that to Git or an editor.
- Nothing that is not committed is overwritten, moved or put aside, and that includes
  files that Git ignores. If such a file is in the way, nothing is pulled.
- Only what the user saw is pulled. If there is more by then, they see that first.
- If the settings for publishing in `.javert/config.yaml` change, `message` says so, as they can
  have commands that run on this computer.
- Javert never looks by itself. Each look asks the Git host with the user's sign-in, but
  never has Git ask for a password. A program that keeps SSH keys may still show a
  question of its own.

### Checks

Javert builds the site as it is online too, and compares the two. Only what the
changes cause has to be confirmed; what was wrong before is listed in `problems`.
Nothing here is final, since Javert can be mistaken: a host can have pages and
redirects that are not in the site's files.

To be confirmed:

- `links`: a page links to an address of the site with nothing at it.
- `lost_urls`: a page is online now and would be gone, without a redirect. Hugo's
  aliases count, and the rules in a `_redirects` file. Redirects that a script or
  the host makes do not, as Javert cannot see them.
- `future`: a page has a date in the future, so Hugo leaves it out.
- `feeds`: a feed or sitemap is not valid XML, or would be gone.
- `template`: a page has `<no value>` in its text or `ZgotmplZ` in a URL, which a
  template leaves when it goes wrong. In code they are fine, and so is `<no value>`
  on a site whose content writes about it.
- `redirects`: an old address leads to nothing, or in a circle. This is about
  aliases, the old addresses that Javert keeps, and the rules in `_redirects`.

Advice only: what the sitemap lists that search engines should not have (`sitemap`),
images without a description (`images`) or over 1 MB (`large_images`), pages without
a description or with the same one (`descriptions`), and Hugo's warnings (`hugo`).

A site with a domain for each language can be published, but is not checked yet;
`message` says so.

### Links to other sites

These are never checked while a site is published, and not at all unless the user
wants it: with `POST /sites/{site}/check-links`, with `javert site check-links`, or
once a day with `external_links: daily` in the site's `.javert/config.yaml`.
`GET /sites/{site}/dead-links` lists what was found.

- Javert asks for each link at most once a day, and one after another of each host.
  It asks with `HEAD`, and with `GET` if that does not work, and does not read what
  comes.
- The other site learns that something called `Javert` asks, and this computer's
  address, as from any visitor. It does not learn which page has the link.
- Nothing in the network that this computer is in is ever asked, not even if a
  public site redirects there.
- A link is dead if the answer is 404 or 410, or if it fails in any other way on two
  different days. An answer such as 401, 403 or 429 says only that the site does not
  want programs, so it does not count.
- If no other site can be reached at all, nothing is taken from that.

### Settings

A site can have these in its `.javert/config.yaml`. All of them can be left out.

```yaml
publish:
  before:               # runs first, each time that there is something to publish
    run: just redirects
    commit: [../ops/redirects.tsv]   # what it writes, to be committed too
  check: just check     # must succeed before the site is published
  deploy: just deploy   # publishes the site, in place of the push
  commit: false         # Javert does not commit; what is not committed stays behind
  branch: main          # where to push, if Javert cannot tell or is wrong
```

The command in `before` is for files that are made from the site and are not part
of it, such as a list of redirects to load into a host. It runs after the user has
agreed to what would be published, and before the commit. The files under `commit`
are committed as it leaves them, so nobody should edit them by hand. They are paths
from the site's folder, in its repository, and not in a folder that Hugo reads, since
the site was built by then. If the command fails, nothing is published. Undo does not
change these files; the next publication does.

The commands run in the site's folder, and the others after the commit. `JAVERT_PUBLIC` is the
folder with the site that Hugo has built. A `deploy` command can succeed without
having published anything, for example if it only builds again what is on a branch.
So Javert looks afterwards whether the branch has the commit; `pushed` is false if
not, and the message says so.

A site that is not in a Git repository needs a `deploy` command. Pages that would
disappear are then found from Javert's own history, which can have gaps:
`incomplete` says so, and the user has to agree to that as well, once.

## Backups

Javert keeps what is not published yet in the site's own repository, so that it is not
only on this computer. `javert serve` makes a backup three minutes after the last edit,
or ten after the first one if the edits go on. `javert backup now`, or
`POST /sites/{site}/backups`, makes one at once.

**A backup is a snapshot** of the files that are not as in the last commit that the
remote has: those that Javert changed, and everything else that changed in the folders
for content, images and data, new and deleted files too, and `.javert/config.yaml`. Files
that are committed but not pushed are in it as well. Other changed files stay out, as they could have
passwords, and so do files that Git ignores and files over 50 MB. What was typed and not
saved, and edits made with SQL that are not in the files yet, are not backed up.
`left_out` names files that should be in it and cannot be, with the reason. The settings
are among them if the site's `.gitignore` hides all of `.javert/`: only `.javert/work/`
belongs there.

**Where it is.** In `refs/javert/backup/<random name>`, one for each computer. That is
outside all branches, so no host takes it for a version of the site to show, and a clone
does not get it. Nothing else in the repository changes: no branch, nothing that is
staged, no file, and nothing in the site's `.git` folder. Javert's own copy is in its
state folder, in `backup/`. A snapshot has no link to the site's commits, so it pushes
none of them.

**If it does not work**, the snapshot stays on this computer, and Javert tries again
after 5, 15 and 30 minutes, and then every hour. Nothing asks for a password. `GET
/sites/{site}/backup`, or `javert backup list`, says when it last worked.

**Who can read it.** Backups are on from the start if the repository is private. If
anybody can read it, or Javert cannot tell, nothing is pushed until the user agrees to
that, for this repository: unfinished pages could be read there. What waited is pushed
right after the yes. That is not the same
yes as the one for publishing. Javert looks again before each backup, as a repository
can become public.

**Restoring.** `javert backup show` and `GET /sites/{site}/backups/{id}` compare a
snapshot with the site. Restoring brings back the files that were picked, as one change
that can be undone, and makes a snapshot of the files as they are first. The rules for
[published pages](../README.md#taking-down-a-page) hold here too. `javert backup list
--others`, or `check-backups`, gets the snapshots of the user's other computers.

**Erasing a page** with `javert page delete --erase-copy` or `--erase-git-history` also
removes it from all snapshots, those of other computers too. Javert pushes the
snapshots without the page under a new name, makes sure that they arrived, and only then
deletes the old ones, if nobody changed them meanwhile. If that fails, it says so, and
the page may still be there. A Git host can keep what was deleted for a while.

Snapshots are kept until then. They have only the files that changed, so they are small.

For tests, a Javert that was built with `-tags javerttest` reads
`JAVERT_TEST_BACKUP_WAIT`, such as `300ms`, in place of the three minutes, and
`JAVERT_TEST_VISIBILITY`, which is `public`, `private` or `unknown`, for a repository that
is a folder. An ordinary one reads neither.

## The staging site

A staging site is a copy of the site on a host of its own, typically a subdomain of
the site's domain such as `staging.example.com`, for others to look at
before the site is published. `POST /sites/{site}/staging`, or `javert staging publish`,
puts it there. Javert builds what Publish would put online, for the address of the
staging site, and pushes the finished pages to a repository that has nothing else.
The site, its repository and the live site stay as they are: nothing is committed
there, no branch moves, and the site needs no live site or remote yet.

Each page gets a banner that says what it is, and asks search engines not to list
it. That is no lock. **Anyone who has the address can read the staging site, and the
repository too if it is public, with the drafts that were picked.**

### Setting it up

With GitHub Pages, in this order, as Pages can only be turned on for a branch that
exists:

1. Make a new repository without any files, not even a README.
2. Save the address of the staging site and that of the repository: with
   `PUT /sites/{site}/staging`, or `javert staging set --url https://staging.example.com
   --repository git@github.com:name/repository.git`.
3. Publish to staging once.
4. On GitHub, in the repository's settings under Pages, deploy from the branch that
   Javert pushed to, and enter the staging site's name as the custom domain.
5. Where the domain is managed, add a CNAME record for the staging site's name that
   leads to `name.github.io`.
6. Look how it went, with `POST /sites/{site}/check-staging` or `javert staging show`.
   New DNS records and certificates can take a while.

With the [No Domain option](../README.md#domain) there is no name to enter in step 4,
and no step 5. The staging site needs another name than the live site, though. If the
live site is at `<account>.github.io`, which an account has only one of, staging needs
a Cloudflare Pages project, which has not been tested with Javert.

The settings are in the site's `.javert/config.yaml`, and saving them is a change that can be
undone:

```yaml
staging:
  url: https://staging.example.com/   # a host of its own, without a folder
  repository: git@github.com:name/repository.git
  branch: main                        # if it is not the repository's default
```

Any host works that serves the branch of a Git repository. The address may have no
folder, as links that start at the top of the site would lead out of it.

### What is there

- **Pages that are not online yet.** Drafts and pages with a date in the future stay
  out, unless they are picked, each time: with `pages` in the request, or
  `--include content/some/page.md`. `GET /sites/{site}/staging` lists them.
- **The environment** is `production`, or `staging` if the site has a folder
  `config/staging`.
- **No analytics.** Javert takes the scripts of these services out of the staging
  pages, and no other scripts: Cloudflare Web Analytics, Google Analytics and Tag
  Manager, Plausible, Umami Cloud, GoatCounter, Fathom, Simple Analytics, Hotjar,
  Microsoft Clarity and Matomo. It knows them by their address, or by the snippet that
  the service gives out. It does not catch other services, a
  script that the site has on its own host under another name, or one that another
  script adds later. The live site stays as it is.
- **Files.** Javert leaves out `sitemap.xml`, writes a `robots.txt` that lets crawlers
  see that they should not list the pages, and writes the staging host in `CNAME`,
  unless its name ends in `.github.io`. It adds `_headers`, with `X-Robots-Tag: noindex` for
  every file, before the rules that the site has there; Cloudflare Pages reads it, and
  GitHub Pages does not. It also adds `.nojekyll`, `javert-staging.css` for the
  banner, and `javert-staging.txt`, by which it knows the version that is online.
- **Search.** If the site uses [Pagefind](https://pagefind.app) and has no index,
  Javert makes one. The first time it gets the program from Pagefind's releases on
  GitHub, in one certain version, and uses it only if its checksum is right.
- `publish.before`, `publish.check` and `publish.deploy` do not run.

A site with a domain for each language cannot have a staging site yet.

### What Javert refuses

It never forces a push, and pushes only to a repository that is empty or has this
site's staging. GitHub's own change of `CNAME` is fine. It refuses the site's own
repository, one that a workflow of the site names, and the host of the live site.
Commits there are by `Javert`, without the user's name and address.

**The repository has to be confirmed** on the computer itself, with Touch ID or the
password, before anything goes there. Javert remembers the address in its own folder,
outside the site. If `.javert/config.yaml` has another one, however it got there, Javert asks
again. Where the service cannot ask, which is everywhere but on macOS, the reply is a
403 with `cannot_confirm`, and a command in a terminal asks instead.

For tests there is a stand-in for the user that is not in an ordinary Javert: only
one that was built with `go build -tags javerttest ./cmd/javert` looks at
`JAVERT_TEST_OWNER`, which is `yes`, `no` or `cannot`.

### Where it is built

In a folder of Javert's own, outside the site. `javert staging folder <dir>` chooses
another one, for example on a larger disk, and `--usual` goes back. It cannot be in
the site. This is a setting of the computer, not of the site.

## The service's own pages

A paired client can open a page that the service itself serves without the user
typing a code. It gets a code with `POST /pairing-codes`, and opens the page with
the code after the `#` in its URL. The page trades it with `POST /pairings` like
any other.

Such a pairing is kept in memory only. It ends when the service stops, or when
the pairing that asked for the code is removed.

The service has one such page, Javert's GUI, at `/`:

```
http://127.0.0.1:47811/#code=3-NKC-32N-PCE&to=/sites/example.com/pages/18
```

`to` is optional, and is what the page shows first: the part of its own address
after the `#`. The page takes the code out of the address before it uses it, and
keeps its token in `sessionStorage`, for one tab.

If the service moves to another port, an open page cannot follow by itself: to
the browser, that is another site. The extension changes only what is after the
`#` in the page's URL, to `moved-by` with its own ID and a `ticket`. The page
leaves its unsaved text with the extension under that ticket, by
`runtime.sendMessage`, and gets the new address, where it picks the text up
again. A browser that does not let a page do that shows a warning instead.

## Finding the page that a browser shows

`GET /sites/{site}/source?url=…` says which content file makes the page at an
address, or why there is none to edit. The browser extension asks it of every site:

- One that answers `other_site` does not have that address.
- An address on this computer may be a preview, and counts as any site's. If several
  sites have such a page, the extension asks the user which one it is.
- A 503 with the code `urls_unknown` means that Hugo has not answered yet, as it is
  asked again after each load and save. Ask again a moment later.
