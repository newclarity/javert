package sitefiles

import (
	"errors"
)

var (
	ErrNotFound     = errors.New("the site has no such file")
	ErrInvalidPath  = errors.New("not a path inside the site")
	ErrFileChanged  = errors.New("the file changed since the save was worked out")
	ErrInvalidBatch = errors.New("the change cannot be saved as given")
	ErrReading      = errors.New("the site's files cannot be read")
)
