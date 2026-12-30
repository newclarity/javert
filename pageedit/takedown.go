package pageedit

import (
	"context"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitequery"
)

// Allowances says what may be done to a page without an override. It is only
// advice: a save checks again.
type Allowances struct {
	Delete, MakeDraft engine.Allowance
}

// MayTakeDown returns the allowances of a page.
func (e Editor) MayTakeDown(ctx context.Context, page sitequery.PageDetail) (a Allowances, err error) {
	if page.Kind == engine.KindResource {
		a.Delete.Err = NewErr(ErrNotDeletable)
		goto end
	}
	a.Delete, err = e.Site.MayTakeDown(ctx, sitefiles.Path(page.Path))
	if err != nil {
		goto end
	}
	a.MakeDraft = a.Delete
	if page.Draft {
		// It is one already.
		a.MakeDraft = engine.Allowance{Publication: a.Delete.Publication}
	}
	if page.Kind != engine.KindPage {
		a.Delete = engine.Allowance{Err: NewErr(ErrNotDeletable), Publication: a.Delete.Publication}
	}
end:
	return a, err
}
