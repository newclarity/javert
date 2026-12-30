package sitequery

import (
	"errors"
)

var (
	ErrQuerying    = errors.New("the site's database cannot be read")
	ErrNotFound    = errors.New("the site has no such page or term")
	ErrURLsUnknown = errors.New("the site's URLs are unknown")
	ErrInvalidSort = errors.New("not something to sort by")
)
