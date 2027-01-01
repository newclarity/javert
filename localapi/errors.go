package localapi

import (
	"errors"
)

var (
	ErrRunning     = errors.New("Javert is already running")
	ErrStarting    = errors.New("the service could not start")
	ErrNoPort      = errors.New("every port that Javert may use is taken")
	ErrServing     = errors.New("the service stopped because of an error")
	ErrSiteOpening = errors.New("the site could not be opened")
	ErrSiteClosed  = errors.New("the site was removed from the list")
	ErrSiteReading = errors.New("the site's files could not be read again")
	ErrBadToken    = errors.New("the token is missing, or belongs to no pairing")
	ErrBadOrigin   = errors.New("the request does not come from the origin that was paired")
	ErrNoName      = errors.New("a name is empty")
	ErrBadHost     = errors.New("the request names another host")
)
