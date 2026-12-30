package engine

import (
	"errors"
)

var (
	ErrDatabase        = errors.New("the database cannot be used")
	ErrOtherSchema     = errors.New("the database was made by another version of Javert; delete it to have it rebuilt from the site's files (edits not saved yet, and the undo history, go with it)")
	ErrUpgrading       = errors.New("the database of an older version of Javert could not be brought up to date; it is as it was")
	ErrLoading         = errors.New("the site could not be loaded")
	ErrInvalidSettings = errors.New("the site's settings file cannot be read")
	ErrNoAuthor        = errors.New("a change needs an author")
	ErrNoBase          = errors.New("a save must say which version it started from")
	ErrStale           = errors.New("the site changed since this edit was started")
	ErrUnlistedFile    = errors.New("the edit changes a file whose starting version was not given")
	ErrUnsavedEdits    = errors.New("the database holds edits that are not saved yet")
	ErrConflict        = errors.New("both the database and the site's files changed the same thing")
	ErrEditing         = errors.New("the edit could not be made")
	ErrSaving          = errors.New("nothing was saved")
	ErrSavedNotLoaded  = errors.New("the change was saved to the site's files, but the database could not be updated; it will be on the next load")
	ErrNoChange        = errors.New("no such change")
	ErrAlreadyUndone   = errors.New("the change was already undone")
	ErrNothingToUndo   = errors.New("the files already are as they were before the change")
)
