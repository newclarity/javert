// Package siteurls is how the engine learns the addresses of a site's pages.
// Only Hugo knows them for certain, and where Hugo runs is up to the Source.
package siteurls

import (
	"context"
	"errors"
)

// ErrUnknown means that Hugo could not be asked. Nothing is known then; a
// Source never guesses.
var ErrUnknown = errors.New("the site's addresses are unknown, because Hugo could not be asked")

// Term is a taxonomy term that has a page of its own.
type Term struct {
	// Language is the site's name for it, in lowercase.
	Language string `json:"language"`
	// Taxonomy is the plural, in any case.
	Taxonomy string `json:"taxonomy"`
	// Text is the term as one of its pages writes it, or as its content
	// folder is named.
	Text string `json:"text"`
	// URL is the path of the term's page, starting at the host and escaped as
	// in a link. Terms can share one: C and C# are both at /tags/c/. It is ""
	// if the page is not published.
	URL string `json:"url"`
}

// Source asks Hugo about one site.
type Source interface {
	// Terms returns the terms of the site's files as they are now, those of
	// drafts, expired and future pages included. It returns ErrUnknown if it
	// cannot find out.
	Terms(ctx context.Context) ([]Term, error)
}
