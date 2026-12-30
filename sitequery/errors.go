package sitequery

import (
	"errors"
)

var (
	ErrQuerying    = errors.New("the site's database cannot be read")
	ErrNotFound    = errors.New("the site has no such page or term")
	ErrInvalidSort = errors.New("not something to sort by")
)
