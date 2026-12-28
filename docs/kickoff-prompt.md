# Kick off Javert: a tool that finishes the job when you change a Hugo site

Start the Javert project (javert.app). Javert helps people who manage content on
a Hugo site. The user does one task, such as "rename this tag", and Javert does
everything the task requires, so the user does not have to know the steps.

First deliver a short design (about two pages) and stop for my approval. Then
build the first version described below.

## Where it fits

- Valjean: converts a site to Hugo.
- Valjean Pro: for professional site builders.
- Javert: for people who manage content on a Hugo site.
- Javert Pro (possible, later): for content or business teams that maintain
  complex content. Do not design it now. Only avoid choices that assume there
  can never be more than one user.

## Why I want it now

I am the first user, and mikeschinkel.com is the first site. If Javert does not
meet my own needs, it will not meet anyone else's.

I also want repeatable work done by code instead of asking AI to do the same
work every time. Use AI to write Javert, but Javert must not need AI to run
these tasks.

Javert must save me time for writing blog posts, not take it away. Keep the
first version small enough to use soon, and make each later step useful alone.

## The example that started it

I split one malformed tag, `webbasedapps-windowsserver-webedition`, into three
tags by editing files in my IDE, and deleted the old tag's page. The old URL
still had visits in the access logs and nothing redirected it, so `just deploy`
failed later. The fix needed two entries in `site/static/redirects.json`, a
regenerated `ops/bulk-redirects.tsv`, two corrected rows in the redirect test
data, and a separate Cloudflare command after the deploy.

`tools/hugo2db` already adds redirects when it renames or splits a tag, but I
did not use it, so it could not help.

## First version: one thin slice, from browser to files

1. **Engine and command line, in Go.** Start from `tools/hugo2db` in
   ~/Projects/mikeschinkel.com. Read its README first. Keep its rules: Markdown
   files stay the source of truth, the SQLite database is disposable, and edits
   made to files and database at the same time are merged or reported.
2. **A local daemon** that serves the engine to the browser and watches the
   site's folder.
3. **A browser extension**, kept thin. When I look at a page of my site, live
   or in the local preview, it knows which source file the page comes from and
   offers the tasks that fit. All logic stays in the engine.

Tasks for the first version:

- Rename, merge or split a tag.
- Remove a page or a tag page, and choose where its old URL goes.

Every task shows the full plan before it changes a file, applies all of it or
none of it, runs the site's checks, and can be undone. Javert never commits,
pushes or deploys on its own.

## It must also catch edits made in any editor

I edit in GoLand and IntelliJ. Do not write IDE plugins for this. The daemon
watches the files on disk, so it does not matter which editor saved them.

- Compare the site with its last deployed state, not only with the last event
  seen, so changes made while the daemon was off are found too.
- An edit is often several saves over some minutes, and these IDEs save
  automatically. Wait until the work settles, and keep a list of open questions
  instead of interrupting on each save.
- Example of a question: "The tag page `x` is gone and its URL is live. Where
  should it go?" with the likely answers offered.
- Show it as a count on the extension's icon, and on the command line, so
  `just deploy` can stop early with the same question.

## Rules for the design

- **Works on other Hugo sites.** `redirects.json`, `redirect.js`, the Cloudflare
  list and `data/topics.yaml` belong to my site. Put them behind adapters. Hugo's
  own `aliases` should be the default way to redirect.
- **Safe daemon.** It can change files, so it listens only on localhost, pairs
  with the extension using a secret, and refuses requests from any web page.
- **No false alarms.** A warning that I must judge as harmless is a bug.

## What the design must answer

- How does the extension find the source file for a page on the live site, on a
  site that was not prepared for Javert?
- Does the code move out of the mikeschinkel.com repository, and when? How does
  that site use it afterward?
- What do existing Hugo editors do for these tasks? Spend little time on this.
  Use it to borrow ideas and avoid mistakes, not to decide whether to build.

## Likely next tasks, not now

Suggest tags for a post, find internal links to add between posts, prepare a new
post with its image and front matter, and apply Cloudflare redirects as part of
a deploy.

## How to work with me

- Ask one question at a time, and recommend an answer.
- Answer my questions before you change anything because of them.
- Work on a branch. Use rebase, not merge. I do the deploys.
