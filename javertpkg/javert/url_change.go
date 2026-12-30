package javert

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/internal/owner"
	"github.com/newclarity/javert/pageedit"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitequery"
	"github.com/newclarity/javert/siteurls"
)

const (
	choiceKeep  = "1"
	choiceBreak = "2"
)

// oldURLs says what is to be at URLs that change, if the user said so already.
type oldURLs struct {
	redirect, noRedirect bool
	// yes takes the redirect without asking.
	yes bool
}

func (o oldURLs) check() (err error) {
	if o.redirect && o.noRedirect {
		err = NewErr(ErrBadFlag, "reason", "give only one of --redirect and --no-redirect")
	}
	return err
}

// confirmURLs shows what an edit does to URLs that are live, and asks what it
// takes to go on.
func (w *workspace) confirmURLs(a *asker, page sitequery.PageDetail, old oldURLs, c *pageedit.Change) (err error) {
	var changes, moves, gone []engine.URLChange
	var refused bool

	changes, err = w.URLs(a.args.Context, page.ID, versionOf(page), *c)
	if errors.Is(err, engine.ErrURLsUnknown) {
		err = w.goBlind(a, page, old, c, err)
		goto end
	}
	if err != nil {
		goto end
	}
	for _, change := range changes {
		switch {
		case change.Redirected:
		case change.To != "":
			moves = append(moves, change)
		default:
			gone = append(gone, change)
			refused = refused || change.Err != nil
		}
	}
	if len(moves) > 0 {
		c.Redirect, err = w.askMoves(a, moves, old)
		if err != nil {
			goto end
		}
		if !c.Redirect {
			gone, refused = append(gone, moves...), refused || anyRefused(moves)
		}
	}
	w.showGone(a, gone)
	if !refused {
		goto end
	}
	if !c.Override {
		err = a.showOwner("break the URL of a published page")
		if err != nil {
			goto end
		}
		c.Override = true
		c.Reason, err = a.reason(c.Reason, "breaking "+plural(len(gone), "this URL", "these URLs"), "")
		if err != nil {
			goto end
		}
	}
	for _, change := range gone {
		c.Pages = append(c.Pages, change.Path)
	}
	if !old.yes {
		err = a.agree("Save this, and break "+plural(len(gone), "the URL", "the URLs")+"?", "break", "--yes")
	}
end:
	return err
}

// goBlind asks what it takes to save an edit though Hugo cannot say what it does
// to the URL, as when the edit is to repair what Hugo fails on.
func (w *workspace) goBlind(a *asker, page sitequery.PageDetail, old oldURLs, c *pageedit.Change, unknown error) (err error) {
	if !old.noRedirect {
		err = NewErr(ErrURLUnknown, unknown)
		goto end
	}
	a.args.Writer.Printf("Hugo cannot say whether this changes the URL of %s:\n%v\n", page.Path, unknown)
	if !c.Override {
		err = a.showOwner("change a published page without knowing its URL")
		if err != nil {
			goto end
		}
		c.Override = true
		c.Reason, err = a.reason(c.Reason, "saving this without knowing the URL", "")
	}
	if err == nil && !old.yes {
		err = a.agree("Save this, though it may break the URL?", "break", "--yes")
	}
end:
	return err
}

func anyRefused(changes []engine.URLChange) bool {
	return slices.ContainsFunc(changes, func(c engine.URLChange) bool { return c.Err != nil })
}

func plural(n int, one, more string) (word string) {
	word = more
	if n == 1 {
		word = one
	}
	return word
}

func (a *asker) showOwner(doing string) error {
	a.args.Writer.Printf("%s\n", ownerText)
	return owner.Confirm(a.args.Context, doing)
}

// askMoves finds out whether the old URLs are to redirect.
func (w *workspace) askMoves(a *asker, moves []engine.URLChange, old oldURLs) (redirect bool, err error) {
	const flags = "--redirect or --no-redirect"
	var answer string

	a.args.Writer.Printf("This changes %s:\n", plural(len(moves), "the URL of a published page", "the URLs of published pages"))
	for _, m := range moves {
		a.args.Writer.Printf("  from  %s\n  to    %s\n", w.address(a.args.Context, m.From), w.address(a.args.Context, m.To))
	}
	redirect = !old.noRedirect
	if old.redirect || old.noRedirect || old.yes {
		goto end
	}
	for answer != wordYes {
		a.args.Writer.Printf("\nWhat should %s do?\n  1  redirect to the new one (recommended)\n  2  return 404 (Not Found) on most web hosts\n",
			plural(len(moves), "the old URL", "each old URL"))
		answer, err = a.choose("Type 1 or 2, or only press Return for 1 (Ctrl-C to cancel):", flags, "", choiceKeep, choiceBreak)
		redirect = answer != choiceBreak
		if err != nil || redirect || !anyRefused(moves) {
			goto end
		}
		a.args.Writer.Printf("\nThe page was published too long ago for that to be free, or nobody knows when. It\nneeds a reason, and Touch ID or your password.\n")
		answer, err = a.choose("Type yes to go on with this, or back to choose again (Ctrl-C to cancel):", flags, wordYes, wordBack)
		if err != nil {
			goto end
		}
	}
end:
	return redirect, err
}

// unbuiltTexts says why Hugo leaves a page out of the site.
var unbuiltTexts = map[siteurls.Unbuilt]string{
	siteurls.Draft:         "it would be a draft",
	siteurls.Future:        "its date would be in the future",
	siteurls.Expired:       "its expiry date would be in the past",
	siteurls.NeverRendered: "its settings would tell Hugo not to make it",
	siteurls.LinkOnly:      "its settings would tell Hugo not to make it",
}

func (w *workspace) showGone(a *asker, gone []engine.URLChange) {
	for _, g := range gone {
		because := ""
		if text, known := unbuiltTexts[g.Unbuilt]; known && g.To == "" {
			because = ", because " + text
		}
		a.args.Writer.Printf("%s will return 404 (Not Found) on most web hosts%s.\n%s\n", w.address(a.args.Context, g.From), because,
			publishedText(g.Publication))
	}
}

// address returns the whole URL of a path that Hugo gave.
func (w *workspace) address(ctx context.Context, name string) (address string) {
	var baseURL string

	address = name
	err := w.Site.DB().QueryRowContext(ctx, `SELECT base_url FROM site`).Scan(&baseURL)
	if err != nil {
		goto end
	}
	{
		base, err := url.Parse(baseURL)
		if err == nil && base.Host != "" {
			address = base.Scheme + "://" + base.Host + name
		}
	}
end:
	return address
}

// showExpiry says when a page's URL will stop working, if the edit set that.
func (w *workspace) showExpiry(args Args, page sitequery.PageDetail, set pageedit.Fields) {
	for _, field := range set {
		if !slices.ContainsFunc([]string{"expirydate", "unpublishdate"}, func(key string) bool { return strings.EqualFold(key, field.Key) }) {
			continue
		}
		at, ok := timeOf(frontmatter.Value(field.Value))
		if ok && at.After(time.Now()) {
			args.Writer.Printf("The page expires on %s. Once the site is published after that, its URL returns 404 (Not Found) on\nmost web hosts.\n",
				at.Local().Format("2 January 2006 at 15:04"))
		}
	}
}

func timeOf(v frontmatter.Value) (at time.Time, ok bool) {
	texts, _ := v.Texts()
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", time.DateTime, time.DateOnly} {
		if len(texts) != 1 || ok {
			break
		}
		parsed, err := time.Parse(layout, texts[0])
		if err == nil {
			at, ok = parsed, true
		}
	}
	return at, ok
}

// movesOf returns the URLs that made a change be refused, or nothing if there
// was another reason as well.
func movesOf(err error) (moves []engine.URLChange) {
	var refused *engine.RefusedError

	if !errors.As(err, &refused) {
		goto end
	}
	for _, r := range refused.Refusals {
		if !errors.Is(r.Err, engine.ErrURLChange) {
			moves = nil
			goto end
		}
		moves = append(moves, engine.URLChange{Path: r.Path, From: r.From, To: r.To, Publication: r.Publication, Err: r.Err})
	}
end:
	return moves
}

// overrideFor asks what it takes to break URLs that an undo moves.
func (a *asker) overrideFor(moves []engine.URLChange, flags *ChangeFlags) (err error) {
	var pages []sitefiles.Path

	err = a.showOwner("break the URL of a published page")
	if err != nil {
		goto end
	}
	flags.Reason, err = a.reason(flags.Reason, "breaking "+plural(len(moves), "this URL", "these URLs"), "")
	if err != nil {
		goto end
	}
	for _, m := range moves {
		pages = append(pages, m.Path)
	}
	flags.override = &engine.Override{Pages: pages}
end:
	return err
}
