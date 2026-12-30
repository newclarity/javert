package localgit

import (
	"errors"
)

var (
	ErrRunning       = errors.New("Git could not be run, or failed")
	ErrOutput        = errors.New("Git printed something unexpected")
	ErrCannotRewrite = errors.New("the Git history cannot be changed here")
	ErrStillThere    = errors.New("the Git history still has the files")
)
