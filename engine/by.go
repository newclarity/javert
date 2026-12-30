package engine

import (
	"strings"

	"github.com/newclarity/javert/sitefiles"
)

// SourceKind is the kind of program that a change came through.
type SourceKind string

const (
	// SourceUnknown is that of changes from before Javert recorded it.
	SourceUnknown SourceKind = ""
	// SourceCommandLine means that someone typed a command.
	SourceCommandLine SourceKind = "command line"
	// SourceBrowser means that a paired browser asked for it.
	SourceBrowser SourceKind = "browser"
)

// Source is what a change came through.
type Source struct {
	Kind SourceKind
	// ID and Name are those of the browser's pairing, as they were then.
	ID, Name string
}

// By says who makes a change, and through what.
type By struct {
	// Author is a name, such as the one in Git's settings. Nothing checks it,
	// so it is a label and not proof.
	Author string
	Source Source
}

func (b By) check() (err error) {
	if strings.TrimSpace(b.Author) == "" {
		err = NewErr(ErrNoAuthor)
	}
	return err
}

// Override lets a change take down pages that were published too long ago, or
// may have been. It counts only for the command line, and only with a reason.
// Whoever makes one must first have made sure that it is the computer's owner
// who asks.
type Override struct {
	// Pages lists the only files it is for.
	Pages []sitefiles.Path
}
