package deadlinks

import (
	"errors"
)

var (
	ErrBuilding   = errors.New("Hugo could not build the site, so its links are not known")
	ErrOffline    = errors.New("no other site could be reached, so nothing is known about the links")
	ErrResults    = errors.New("the results of the last check cannot be used")
	ErrNotPublic  = errors.New("the address is not on the public internet")
	ErrInProgress = errors.New("the links are being checked by another Javert")
)
