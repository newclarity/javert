package localhugo

import (
	"errors"
)

var (
	ErrRunning = errors.New("Hugo could not be run, or failed")
	ErrNoList  = errors.New("Hugo did not publish the list of pages")
)
