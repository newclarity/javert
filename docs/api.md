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
   types it in the extension. It works for 10 minutes.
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
- A site with a base URL for each language cannot be previewed yet; `error` says
  so.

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
