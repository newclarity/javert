package frontmatter

import (
	"errors"
)

var (
	ErrUnterminated  = errors.New("the front matter has no closing line")
	ErrInvalid       = errors.New("the front matter cannot be read")
	ErrDuplicateKey  = errors.New("the front matter has the same key twice")
	ErrOrgMode       = errors.New("Org mode front matter is not supported")
	ErrInvalidValue  = errors.New("not a valid JSON value")
	ErrTooComplex    = errors.New("the front matter nests or repeats too much")
	ErrUnsafeEdit    = errors.New("the edit would change more than the key it is for")
	ErrInvalidKey    = errors.New("not a valid front matter key")
	ErrRendering     = errors.New("the value cannot be written as front matter")
	ErrNullUnwritten = errors.New("TOML has no null value")
)
