package userstate

import (
	"errors"
)

var (
	ErrFolder     = errors.New("Javert's own folder cannot be used")
	ErrNotPrivate = errors.New("other users of this computer can open the folder; make it private, or choose another")
	ErrReading    = errors.New("one of Javert's own files cannot be read")
	ErrWriting    = errors.New("one of Javert's own files cannot be written")
	ErrLocking    = errors.New("Javert's own files are in use by another Javert")
)
