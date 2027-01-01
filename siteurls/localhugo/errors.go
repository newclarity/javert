package localhugo

import (
	"errors"
)

var (
	ErrRunning         = errors.New("Hugo could not be run, or failed")
	ErrStaging         = errors.New("the content could not be copied for Hugo to read")
	ErrLinked          = errors.New("the file is behind a symbolic link, so its edit cannot be tried out")
	ErrNoList          = errors.New("Hugo did not publish the list of pages")
	ErrNotContent      = errors.New("the file is in none of the site's content folders")
	ErrNotShown        = errors.New("Hugo did not show the draft in time")
	ErrStopped         = errors.New("Hugo's server has ended")
	ErrHostPerLanguage = errors.New("a site with a domain for each language cannot be previewed yet")
)
