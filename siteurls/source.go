// Package siteurls is how the engine learns the addresses of a site's pages.
// Only Hugo knows them for certain, and where Hugo runs is up to the Source.
package siteurls

import (
	"context"
	"errors"

	"github.com/newclarity/javert/sitefiles"
)

// ErrUnknown means that Hugo could not be asked. Nothing is known then; a
// Source never guesses.
var ErrUnknown = errors.New("the site's addresses are unknown, because Hugo could not be asked")

// ErrChanging means that files of the site changed each time that Hugo was
// reading them.
var ErrChanging = errors.New("files of the site kept changing while Hugo read them; load the site again once they no longer do")

// MadeFrom is what Hugo made a page from.
type MadeFrom string

const (
	// FromFile means that the page has a content file.
	FromFile MadeFrom = "file"
	// Generated means that a content adapter made the page, for example from
	// data files. Which entry of them it is about is not known.
	Generated MadeFrom = "generated"
	// Automatic means that Hugo made the page by itself, as it does for a
	// section, a taxonomy, a term or the home page without a content file.
	Automatic MadeFrom = "automatic"
)

// Unbuilt is why Hugo, with the site's own settings, leaves a page out of
// the site. It is about the page itself: a term that only drafts have is not
// built either.
type Unbuilt string

const (
	// Built means that nothing keeps the page out.
	Built   Unbuilt = ""
	Draft   Unbuilt = "draft"
	Future  Unbuilt = "future"
	Expired Unbuilt = "expired"
	// NeverRendered means `render: never`, which includes headless pages.
	// Only these have no URL.
	NeverRendered Unbuilt = "never"
	// LinkOnly means `render: link`: there is a URL with nothing at it.
	LinkOnly Unbuilt = "link"
)

// Page is a page that Hugo has for the site.
type Page struct {
	// Language is the site's name for it, in lowercase.
	Language string
	// Kind is home, section, taxonomy, term or page.
	Kind string
	// Title is as Hugo has it, which for a page without a content file is one
	// that it made up.
	Title string
	// Home is where the page's language starts, as in /sub/fr/, whether or not
	// there is a home page. An alias that starts with a slash is below it.
	Home string
	// URL is the path of the page, starting at the host and escaped as in a
	// link. Pages can share one: the terms C and C# are both at /tags/c/. It
	// is "" if the page has none.
	URL      string
	MadeFrom MadeFrom
	// File is the content file, as a path from the site's root with slashes.
	// It is "" if there is none, or if it is outside the site's folder, as in
	// a module.
	File    string
	Unbuilt Unbuilt
	// Taxonomy is the plural, in any case, and Term the term as one of its
	// pages writes it, or as its content folder is named. Taxonomy is set for
	// a taxonomy and a term, and Term for a term only.
	Taxonomy, Term string
}

// Source asks Hugo about one site.
type Source interface {
	// Pages returns the pages of the site's files as they are now, those of
	// drafts, expired and future pages included. It returns ErrUnknown if it
	// cannot find out.
	Pages(ctx context.Context) ([]Page, error)

	// Stamp returns a text that is another one once a file changed that Hugo may
	// make the pages from, such as its config, a layout or a content file. It
	// is much faster than Pages.
	Stamp(ctx context.Context) (string, error)

	// PagesAfter returns the pages that there would be after some edits of
	// content files. It writes nothing to the site.
	PagesAfter(ctx context.Context, edits []sitefiles.Edit) ([]Page, error)
}
