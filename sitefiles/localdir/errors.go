package localdir

import (
	"errors"
)

var (
	ErrOpening      = errors.New("the site's folder cannot be opened")
	ErrSaving       = errors.New("the change was not saved, and every file is as it was")
	ErrRollingBack  = errors.New("a save that was cut off could not be taken back yet")
	ErrFileInTheWay = errors.New("a file was changed by hand after a save was cut off; make it match one of the two saved copies, then try again")
	ErrNotRegular   = errors.New("only regular files can be edited, not links or folders")
	ErrLocking      = errors.New("the site is locked by another save")
	ErrJournal      = errors.New("the record of the last save cannot be read or written")
)
