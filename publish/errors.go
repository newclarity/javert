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
	ErrNoSnapshot        = errors.New("there is no such backup, or it does not have that file")
	ErrStillInBackups    = errors.New("the page may still be in the backups, as they could not be changed")
	ErrNotBackup         = errors.New("this is not one of Javert's backups")
	ErrDownload          = errors.New("the file could not be downloaded")
	ErrStagingURL        = errors.New("this cannot be the address of a staging site")
	ErrStagingLive       = errors.New("the address is that of the live site")
	ErrRepositoryUsed    = errors.New("the repository is used for something else")
	ErrStagingRepository = errors.New("this cannot be the repository of a staging site")
)
