package publish

import (
	"errors"
)

var (
	ErrGit         = errors.New("Git could not be run, or failed")
	ErrBuild       = errors.New("Hugo could not build the site")
	ErrCommand     = errors.New("the command failed")
	ErrAlready     = errors.New("the site is being published already")
	ErrNotStopping = errors.New("this cannot be published")
)
