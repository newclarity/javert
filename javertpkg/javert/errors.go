package javert

import (
	"errors"
)

var (
	ErrNoHome       = errors.New("your home folder is not known; say where to keep Javert's files with --state-dir")
	ErrNotRunning   = errors.New("the service is not running; start it with `javert serve` in another terminal")
	ErrWhichSite    = errors.New("say which site with --site; `javert site list` shows them")
	ErrNoPage       = errors.New("the site has no page with that id or file; `javert page list` shows them")
	ErrBadFlag      = errors.New("a flag cannot be used like that")
	ErrNoAnswer     = errors.New("there is nobody to answer")
	ErrNoReason     = errors.New("nothing was changed, because there was no reason")
	ErrCancelled    = errors.New("nothing was changed")
	ErrFileThere    = errors.New("the page has a file of that name; use --replace to replace it")
	ErrGitNotErased = errors.New("the page is deleted, but its Git history is as it was")
	ErrStartingUp   = errors.New("the service is just starting; try again")
)
