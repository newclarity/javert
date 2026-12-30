package preview

import (
	"errors"
)

var (
	ErrClosed    = errors.New("the previews of this site have ended")
	ErrListening = errors.New("the previews of this site have no address")
)
