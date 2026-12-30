package hugoconf

import (
	"errors"
)

var (
	ErrNoConfig = errors.New("no Hugo config file; is this the root of a Hugo site?")
	ErrInvalid  = errors.New("the Hugo config cannot be read")
	ErrReading  = errors.New("reading the Hugo config")
)
