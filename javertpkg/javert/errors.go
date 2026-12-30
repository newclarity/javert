package javert

import (
	"errors"
)

var (
	ErrNoHome     = errors.New("your home folder is not known; say where to keep Javert's files with --state-dir")
	ErrNotRunning = errors.New("the service is not running; start it with `javert serve` in another terminal")
	ErrStartingUp = errors.New("the service is just starting; try again")
)
