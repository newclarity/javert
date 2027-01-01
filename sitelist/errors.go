package sitelist

import (
	"errors"
)

var (
	ErrAdding      = errors.New("the site was not added")
	ErrNotFolder   = errors.New("not a folder")
	ErrInvalidName = errors.New("a site's name is 1 to 63 lowercase letters, digits, dots, dashes or underscores, starting with a letter or digit; choose one with --name")
	ErrNameTaken   = errors.New("another site has that name; choose one with --name")
	ErrListed      = errors.New("the folder is in the list already")
	ErrNoPlace     = errors.New("no other site has the name of the one to go before")
	ErrNoSite      = errors.New("no site has that name; `javert site list` shows them")
)
