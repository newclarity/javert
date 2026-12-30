package pairing

import (
	"errors"
)

// ErrRefused is all that the one asking may be told. The errors with it say
// why, for the log.
var ErrRefused = errors.New("the code cannot be used")

var (
	ErrUnknownCode   = errors.New("no such code is open, or it expired")
	ErrTooManyWrong  = errors.New("too many wrong codes, so every open code is void")
	ErrOtherOrigin   = errors.New("the code was used from another origin")
	ErrOriginKind    = errors.New("a code of this kind cannot be used from this origin")
	ErrInvalidOrigin = errors.New("not the origin of a browser extension")
	ErrInvalidName   = errors.New("a pairing's name is 1 to 100 characters, without control characters")
	ErrInvalidPlace  = errors.New("not a place in the list of ports")
	ErrNoPairing     = errors.New("no such pairing")
	ErrBadSecret     = errors.New("the pairing's secret cannot be read")
)
