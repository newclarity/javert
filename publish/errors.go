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

var (
	ErrNoTools           = errors.New("there is no folder for the programs that Javert fetches")
	ErrDownload          = errors.New("the file could not be downloaded")
	ErrStagingURL        = errors.New("this cannot be the address of a staging site")
	ErrStagingRepository = errors.New("this cannot be the repository of a staging site")
)
