package engine

import (
	"cmp"
	"context"
	"database/sql"
	"net/url"
	"slices"
	"strings"

	"github.com/newclarity/javert/sitecheck"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls"
)

// Trial builds the site with edits that were not made yet.
type Trial interface {
	// Problems returns the serious problems that the edits cause. before and
	// after are the site's pages without and with them. It writes nothing to
	// the site. An error means that nothing could be found out.
	Problems(ctx context.Context, edits []sitefiles.Edit, before, after []siteurls.Page) ([]sitecheck.Problem, error)
}

// gone warns that nothing will be at an address.
func (d *draft) gone(address, message string, file sitefiles.Path) {
	d.lost = append(d.lost, address)
	d.warn(WarnAddressGone, message, file)
}

// warnOfLost finds the addresses that go away with pages that have no file and
// are not about a term that Javert knows, such as those that a content adapter
// makes. Nothing can redirect there, as such a page has no place for an alias.
func (d *draft) warnOfLost(before, after *addresses, redirects []Redirect) {
	var live = map[string]bool{}
	var lost []string

	for _, p := range after.all {
		if isLivePage(p) {
			live[p.URL] = true
		}
	}
	for _, r := range redirects {
		live[r.From] = true
	}
	for _, p := range before.all {
		if p.File == "" && p.Kind != KindTerm && isLivePage(p) && !live[p.URL] && !slices.Contains(lost, p.URL) && !slices.Contains(d.lost, p.URL) {
			lost = append(lost, p.URL)
		}
	}
	slices.Sort(lost)
	for _, address := range lost {
		message := "Nothing will be at " + address + "."
		next := d.newAddress(address, before, after, live)
		if next != "" {
			message += " The page seems to move to " + next + "."
		}
		d.gone(address, message, "")
	}
}

// newAddress guesses where a page without a file went: to the address in which
// the term that took over has the place of the old one. It is "" if nothing is
// there.
func (d *draft) newAddress(address string, before, after *addresses, live map[string]bool) (next string) {
	for _, key := range d.leaving {
		heir := d.heirs[key]
		from, to := segments(before.of(key).URL), segments(after.of(heir).URL)
		if heir.slug == "" {
			continue
		}
		// With the folder above it, for a term that goes to another taxonomy.
		for n := 2; n > 0; n-- {
			if len(from) < n || len(to) < n {
				continue
			}
			old, now := "/"+strings.Join(from[len(from)-n:], "/")+"/", "/"+strings.Join(to[len(to)-n:], "/")+"/"
			guess := strings.Replace(address, old, now, 1)
			if guess != address && live[guess] {
				next = guess
				goto end
			}
		}
	}
end:
	return next
}

func segments(address string) []string {
	return strings.FieldsFunc(address, func(r rune) bool { return r == '/' })
}

// wantsTrial reports whether an edit can break the site in ways that only a
// build shows. A template or a data file can go by the name of a term, even if
// no address changes. Other edits matter if an address goes away. An undo brings
// back what was there.
func (s *Site) wantsTrial(ctx context.Context, edit Edit, before, after *addresses) (wants bool, err error) {
	var settings Settings

	if s.trial == nil || before == nil || after == nil {
		goto end
	}
	switch edit.(type) {
	case UndoChange:
	case EditPages:
		wants = slices.ContainsFunc(before.all, func(p siteurls.Page) bool { return isLivePage(p) && after.pages[p.URL] == 0 })
	default:
		wants = true
	}
	if !wants {
		goto end
	}
	settings, err = loadSettings(ctx, s.store)
	wants = err == nil && (settings.TrialBuild == nil || *settings.TrialBuild)
end:
	return wants, err
}

// tryOut builds the site with the draft's edits, and adds what goes wrong to
// the proposal. It can take long, so others can use the database meanwhile.
func (s *Site) tryOut(ctx context.Context, d *draft, before, after *addresses, p *Proposal) (err error) {
	var problems []sitecheck.Problem

	problems, err = s.trial.Problems(ctx, p.edits, before.all, after.all)
	if ctx.Err() != nil {
		err = ctx.Err()
		goto end
	}
	if err != nil {
		reason, _ := ErrValue[string](err, "message")
		reason, _, _ = strings.Cut(cmp.Or(reason, err.Error()), "\n")
		d.warn(WarnNotTried, "The change could not be tried out, so it may break something: "+reason, "")
		err = nil
	}
	for _, found := range problems {
		d.warnOfProblem(found)
	}
	p.Warnings = d.warnings
end:
	return err
}

// warnOfProblem passes on what a trial found, unless the user is told already.
func (d *draft) warnOfProblem(p sitecheck.Problem) {
	var about string
	var file = sitefiles.Path(p.Path)

	if file == "" && p.URL != "" {
		about = p.URL + ": "
	}
	switch p.Check {
	case sitecheck.Failed:
		d.warn(WarnBuildFails, "Hugo could not build the site any more: "+p.Message, "")
	case sitecheck.LostURLs:
		known := slices.ContainsFunc(d.lost, func(address string) bool { return samePath(address, p.URL) })
		if !known {
			d.gone(p.URL, "Nothing will be at "+p.URL+".", "")
		}
	case sitecheck.Links:
		d.warn(WarnLinksLeft, about+p.Message, file)
	default:
		d.warn(WarnSiteProblem, about+p.Message, file)
	}
}

// samePath compares an address as Hugo escapes it with a plain path.
func samePath(address, plain string) bool {
	unescaped, err := url.PathUnescape(address)
	return address == plain || err == nil && unescaped == plain
}

// keepUnchanged does what keep does, if the site is still what the proposal was
// worked out from.
func (s *Site) keepUnchanged(ctx context.Context, p *Proposal, keep func(tx *sql.Tx, p *Proposal) error) error {
	return s.inTx(ctx, func(tx *sql.Tx) (err error) {
		var now string

		now, _, err = s.fingerprint(ctx, tx)
		if err == nil && now != p.madeFrom {
			err = NewErr(ErrStale)
		}
		if err == nil {
			err = keep(tx, p)
		}
		return err
	})
}
