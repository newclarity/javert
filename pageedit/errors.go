package pageedit

import (
	"errors"
)

var (
	ErrInvalidName   = errors.New("not a name that a file can have here")
	ErrInvalidField  = errors.New("not something that the front matter can have")
	ErrNoTaxonomy    = errors.New("the site has no such taxonomy in the page's language")
	ErrExists        = errors.New("a file with that name is there already")
	ErrNotDeletable  = errors.New("only regular pages can be deleted, not those of the home page, sections, taxonomies and terms, or files that belong to another page")
	ErrNoFolder      = errors.New("the page is a single file, without a folder for other files")
	ErrPageFile      = errors.New("that file is a page, which is changed or deleted as a page")
	ErrNoFile        = errors.New("the page has no such file")
	ErrTooLarge      = errors.New("too large")
	ErrNothingToSave = errors.New("nothing to change was given")
	ErrBadRedirect   = errors.New("the old URL cannot lead to that page")
)
