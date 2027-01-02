package engine

import (
	"context"
	"fmt"

	"github.com/newclarity/javert/sitefiles"
)

// Restore saves files as they were in a backup, as a change that can be undone.
// The rules for published pages are the same as for any other change. redirect has
// old addresses lead to the new ones.
func (s *Site) Restore(ctx context.Context, by By, edits []sitefiles.Edit, redirect bool) (saved Saved, err error) {
	var revision Revision

	message := fmt.Sprintf("Restore %d files from a backup", len(edits))
	if len(edits) == 1 {
		message = "Restore " + string(edits[0].Path) + " from a backup"
	}
	revision, err = readRevision(ctx, s.db)
	if err == nil {
		// Each edit says which version of its file it was made from.
		saved, err = s.Save(ctx, Request{By: by, Message: message, Base: Base{Revision: revision}, Files: edits, KeepURLs: redirect})
	}
	return saved, err
}
