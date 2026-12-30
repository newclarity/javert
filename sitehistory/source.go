// Package sitehistory is how the engine learns what a site's files held in
// the past. The site's Git history knows, and where that is, is up to the
// Source.
package sitehistory

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/newclarity/javert/sitefiles"
)

// ErrUnknown means that the history could not be read. Nothing is known then;
// a Source never guesses.
var ErrUnknown = errors.New("the site's Git history cannot be read")

// Version is what a file held after one commit.
type Version struct {
	// Path is the file's. What a file held before it was renamed is given
	// under each name that it had from then on.
	Path sitefiles.Path
	// Time is when the commit was made. Git does not know when it was pushed.
	Time time.Time
	Data []byte
}

// Coverage says how much of the past a Source could see.
type Coverage struct {
	// Missing is why the history does not go back to the start, or "".
	Missing string
	// Elsewhere lists folders that have a Git repository of their own, whose
	// history was not read.
	Elsewhere []sitefiles.Path
}

// Gap returns why the history of one file is not all there, or "".
func (c Coverage) Gap(file sitefiles.Path) (reason string) {
	reason = c.Missing
	for _, dir := range c.Elsewhere {
		if strings.HasPrefix(string(file), string(dir)+"/") {
			reason = "the folder " + string(dir) + " has a Git repository of its own"
			break
		}
	}
	return reason
}

// Source knows the past of one site.
type Source interface {
	// Versions calls each with every version that a commit on any branch or
	// tag gave to a file that is wanted, in no particular order. A file that
	// is gone counts too, and the same content can come more than once. It
	// returns ErrUnknown if it cannot find out.
	Versions(ctx context.Context, wanted func(sitefiles.Path) bool, each func(Version) error) (Coverage, error)
}
