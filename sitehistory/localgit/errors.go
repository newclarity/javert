package localgit

import (
	"errors"
)

var (
	ErrRunning = errors.New("Git could not be run, or failed")
	ErrOutput  = errors.New("Git printed something unexpected")
)
