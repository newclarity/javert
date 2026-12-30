# The requests that Javert's service answers

`javert serve` runs a service on this computer. A browser extension, or another
program of the user's, pairs with it once and can then ask it about the user's
Hugo sites. `examples/pairclient` is a small client that does all of this.

So far everything about a site can only be read.

## Finding the service

The service listens on `127.0.0.1` only, on the first free port of 47811 to
47820. A pairing code starts with the place of the port in that list: `3-…` is
port 47813. A client sends a code to that port and to no other.

Later, the port can be another one, if the service was restarted while its port
was taken. A paired client looks for it by asking each port for a
[proof](#who-is-it), and sends its token to none that gives a wrong one.

## Rules for every request

- URLs start with `http://127.0.0.1:<port>/api/v1`. The `Host` header must be
  exactly that host and port; `localhost` is refused with a 421.
- The token goes in `Authorization: Bearer <token>`, and nowhere else. Cookies
  are ignored. A token in the query is refused like any unknown parameter.
- `POST`, `PUT`, `PATCH` and `DELETE` need an `Origin` header with the origin
  that was paired. Browsers send it. On `GET` it may be missing, since browsers
  leave it out of some, but if it is there it must be the right one.
- `GET` never changes a site or its database, and never reads the site's files
  again.
- Replies never have an `Access-Control-…` header, so no web page can read them.
  An extension can if its manifest has the host permission
  `http://127.0.0.1/*`.
- Bodies are JSON, at most 16 KiB, and may not have members that are not
  described here.
- An unknown parameter, one that is there twice, and an empty one are errors.
- Every reply has `Cache-Control: no-store` and
  `X-Content-Type-Options: nosniff`. The exceptions are requests that are not
  valid HTTP, or have over 16 KiB of headers: Go's HTTP server refuses these
  itself, in plain text.
- Ids are whole numbers. They stay the same as long as the site's database does;
  deleting the database can change them.

## Errors

An error reply is a [problem](https://www.rfc-editor.org/rfc/rfc9457), of type
`application/problem+json`:

```json
{
  "type": "https://javert.app/problems/unknown_parameter",
  "title": "The request has a parameter that does not exist here",
  "status": 400,
  "code": "unknown_parameter",
  "details": {"parameter": "colour", "allowed": ["sort", "limit", "offset"]}
}
```

`code` is the last part of `type`, and is what a program should look at. The
texts may change. `detail` and `details` are left out if there is nothing to say.

| Status | `code` | When | `details` |
| --- | --- | --- | --- |
| 400 | `bad_request` | A parameter or the body is not valid | `parameter` or `member`; for `sort` also `allowed` |
| 400 | `unknown_parameter` | There is no such parameter here | `parameter`, `allowed` |
| 401 | `unauthorized` | The token is missing, or belongs to no pairing | |
| 403 | `origin_refused` | The origin is missing, or not the one that was paired | |
| 403 | `pairing_refused` | The code is wrong, used or too old. The log says which | |
| 404 | `not_found` | No such URL, site, page, term or pairing | |
| 405 | `method_not_allowed` | The URL exists, but not with this method; see the `Allow` header | |
| 409 | `unsaved_edits` | The database has edits that are not in the files yet | `files`, `conflicts`: how many |
| 413 | `too_large` | The body is over the limit | `limit` |
| 421 | `wrong_host` | The `Host` header is not the service's | |
| 422 | `site_unreadable` | The site's files cannot be loaded; `detail` says why | |
| 500 | `internal` | Something went wrong in Javert; its log says what | |
| 503 | `site_not_ready` | The site was never loaded; its `load_error` says why, if it failed | `state` |

Texts never name a folder outside the site. Paths in the site are relative to
its root.

412 (the page changed meanwhile) and 428 (the version is missing) are reserved
for requests that save.

## Pairing

1. The user runs `javert pair`, which shows a code such as `3-K7Q-F9M-2PX`, and
   types it in the extension. It works for 10 minutes. It may be typed in lower
   case and without the dashes, except the first.
2. The extension trades it for a token and a secret:

   ```
   POST /api/v1/pairings
   Origin: chrome-extension://…

   {"code": "3-K7Q-F9M-2PX", "name": "Chrome on my laptop"}
   ```

   ```
   201
   {"id": "gq4weihbd5yti5ir", "token": "…", "secret": "…"}
   ```

3. It asks for a [proof](#who-is-it), and checks it, **before it first sends the
   token**. It does that again each time it starts.

The name is 1 to 100 characters, and is what `javert pair list` shows. The
origin must be that of an extension: `chrome-extension://`, `moz-extension://`
or `safari-web-extension://`. The pairing belongs to that origin from then on.

If the reply gets lost, the same origin can trade the same code again, until the
token is first used or the code expires. The earlier token then stops working.

After five wrong codes, every code that is still open stops working. Pairings
that were already made do not.

`token` and `secret` are 32 random bytes each, in base64url without padding. The
service keeps only a SHA-256 hash of the token.

### Who is it?

```
GET /api/v1/identity?pairing=gq4weihbd5yti5ir&challenge=Zm9vYmFyZm9vYmFyZm9vYmFyZm9vYmFy
```

```json
{"proof": "ICFjXqhTaTxVjxQVOQUv24vJ4trA6xA-3ju_FI54HYI"}
```

This needs no token. `challenge` is new and random each time: 22 to 128
characters out of `A-Z`, `a-z`, `0-9`, `-` and `_`. 32 random bytes in base64url
do well. An unknown pairing gives a 404.

The proof is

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

To check an implementation: with the secret
`AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8` (the bytes 0 to 31), port 47811
and the challenge above, the proof is the one above.

### The service's own pages

```
POST /api/v1/pairing-codes
```

```
201
{"code": "3-NKC-32N-PCE", "expires": "2026-12-30T05:07:48Z"}
```

gives a paired client a code for a page that the service itself serves, so that
the user need not type one. The client opens the page with the code after the `#`
in its URL, and the page trades it with `POST /pairings` like any other. The code
works for one minute, and only from the service's own origin,
`http://127.0.0.1:<port>`. Such a pairing is kept in memory only. It ends when
the service stops, or when the pairing that asked for it is removed.

There are no such pages yet.

### Managing pairings

`GET /api/v1/pairings` lists them:

```json
{"items": [{
  "id": "gq4weihbd5yti5ir", "name": "Chrome on my laptop", "origin": "chrome-extension://…",
  "created": "2026-12-30T05:00:13Z", "used": true, "temporary": false, "you": true
}]}
```

`used` says whether the token was ever used, `temporary` marks one of the
service's own pages, and `you` the pairing that asks. Tokens and secrets are
never shown again.

`DELETE /api/v1/pairings/{id}` ends one, at once. It replies with a 204. A client
may end its own.

## Sites

`GET /api/v1/sites` lists the sites that were added with `javert site add`:

```json
{"items": [{"name": "example.com", "state": "ready", "title": "Example", "base_url": "https://example.com/"}]}
```

`state` is

- `loading` until the site is first loaded after the service starts, or after it
  is added;
- `ready` once it can be used;
- `failed` if there is no database to use.

`title` and `base_url` are null unless it is ready. The service notices within a
second that a site was added or removed.

`GET /api/v1/sites/{site}` gives one:

```json
{
  "name": "example.com",
  "state": "ready",
  "load_error": "",
  "unsaved_edits": false,
  "title": "Example",
  "base_url": "https://example.com/",
  "languages": [{"name": "en", "default": true}],
  "taxonomies": [{"language": "en", "name": "flavours", "singular": "flavour", "terms": 7}],
  "revision": "e6bbffc019e4…",
  "warnings": [],
  "problems": [{"path": "content/broken.md", "message": "…"}],
  "urls_error": ""
}
```

- `load_error` is why the last load failed. If the state is still `ready`, the
  rest is as it was loaded before.
- `unsaved_edits` is true if the last load was refused because the database has
  edits that are not in the files yet.
- `revision` changes whenever any file of the site does, once it is loaded.
- `problems` are content files that could not be read, and were left out.
- `urls_error` is why the URLs of terms are unknown. Hugo is asked for them after
  each load, which takes a few seconds for a large site; until then they are null.

Only the first four members are there if the state is not `ready`.

`POST /api/v1/sites/{site}/loads` reads the site's files again, and replies with
the same as above. It has no body. If the database has edits that are not in the
files yet, it keeps them, reads nothing, and replies with a 409.

## Lists

Lists of pages and terms are given in parts:

| Parameter | Meaning |
| --- | --- |
| `limit` | How many to give, 1 to 500; default 50 |
| `offset` | How many to skip; default 0 |
| `sort` | What to sort by, with a dash in front for the reverse: `sort=-date`. Entries without a value come last either way |
| `q` | Words that must all be in the title or name, in any order, anywhere in a word. Upper and lower case count as the same only for A to Z |

The reply is `{"total": 38, "items": […]}`, where `total` is how many there are
in all parts.

### Pages

`GET /api/v1/sites/{site}/pages` lists content files, and has these parameters
too:

| Parameter | Meaning |
| --- | --- |
| `kind` | Hugo's kind: `home`, `section`, `taxonomy`, `term`, `page`; or `resource`, a content file inside another page's folder. Without it, all are listed |
| `type` | Hugo's type: `type` in the front matter, or else the section, or else `page` |
| `section` | The first folder of the page |
| `language` | Name of a language |
| `term` | Id of a term that the page has |
| `archived` | `true` or `false` |
| `draft` | `true` or `false` |

`sort` is `date`, `lastmod`, `title` or `path`; default `-date`.

```json
{"total": 38, "items": [{
  "id": 18, "path": "content/ice/cream.md", "language": "en", "kind": "page",
  "section": "ice", "type": "ice", "slug": "cream", "title": "Cream",
  "date": "2023-10-11T22:58:57Z", "lastmod": null, "description": null,
  "draft": false, "archived": false
}]}
```

`title`, `date`, `lastmod` and `description` are null if the front matter does
not have them.

`GET /api/v1/sites/{site}/pages/{id}` gives one. It has the members above and:

```json
{
  "format": "yaml",
  "version": "78769855eb35…",
  "fields": {"title": "Cream", "date": "2023-10-11T22:58:57Z", "rating": 5},
  "terms": {"flavours": [{"id": 1, "slug": "mint", "name": "Fresh Mint", "label": "mint"}], "moods": []},
  "body": "Text.\n"
}
```

- `format` is the language of the front matter: `yaml`, `toml`, `json`, or empty
  if there is none.
- `version` identifies the content of the file as it was loaded. It is also in
  the `ETag` header, in quotes.
- `fields` is the front matter in the order of the file, except the terms and
  `archived: true`, which are members of their own.
- `terms` has every taxonomy of the page's language, and the terms in the page's
  order. `label` is how the page writes the term, and `name` is what Hugo shows.

The URL of a page is not given, as the engine does not know it.

### Terms

`GET /api/v1/sites/{site}/terms` lists the terms of all taxonomies. It has the
parameters `taxonomy` and `language` too. `sort` is `name`, `slug`,
`current_pages` or `archived_pages`; default `name`.

```json
{"total": 7, "items": [{
  "id": 1, "language": "en", "taxonomy": "flavours", "slug": "mint", "name": "Fresh Mint",
  "url": "/flavours/mint/", "same_url": 0, "current_pages": 12, "archived_pages": 3
}]}
```

`current_pages` are those that are not archived. `url` is a path on the site, or
null if it is not known, or if the term has no page. `same_url` is how many other
terms have the same URL; Hugo publishes only one of them.

`GET /api/v1/sites/{site}/terms/{id}` gives one, with `page_id`: the id of the
term's own content file, or null.

`GET /api/v1/sites/{site}/taxonomies` gives `{"items": […]}`, with the same
entries as in the site.

`GET /api/v1/sites/{site}/types` gives the types of the site's regular pages, so
those of kind `page`:

```json
{"items": [{"type": "ice", "current_pages": 28, "archived_pages": 4}]}
```
