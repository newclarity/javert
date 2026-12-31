package thumbnail

import (
	"errors"
)

var (
	ErrNoBrowser  = errors.New("no browser was found that can make a picture")
	ErrNoHome     = errors.New("the site has no home page")
	ErrBrowser    = errors.New("the browser could not make a picture")
	ErrNotPicture = errors.New("the browser made something that is no picture")
)
