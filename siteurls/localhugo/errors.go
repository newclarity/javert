package localhugo

import (
	"errors"
)

var (
	ErrRunning = errors.New("Hugo could not be run, or failed")
	ErrStaging = errors.New("the content could not be copied for Hugo to read")
	ErrNoList  = errors.New("Hugo did not publish the list of pages")
)
