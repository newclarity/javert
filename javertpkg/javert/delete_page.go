package javert

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/pageedit"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitehistory/localgit"
	"github.com/newclarity/javert/sitequery"
)

// PageRemoval says how to delete a page.
type PageRemoval struct {
	Site, Reason string
	// RedirectTo is the id or file of the page that the old URL is to lead to.
	RedirectTo string
	Gone       bool
	// NoRedirect leaves nothing at the old URL, without asking.
	NoRedirect bool
	// Yes skips the last question, but neither the one for the password nor
	// those about erasing.
	Yes bool
	// EraseCopy and EraseGit are for pages that may not be kept.
	EraseCopy, EraseGit bool
}

// DeletePage deletes a page after asking whatever the user did not say yet.
func DeletePage(args Args, which string, r PageRemoval) error {
	return withPage(args, r.Site, which, func(w *workspace, page sitequery.PageDetail) (err error) {
		var may pageedit.Allowances
		var belongs func(sitefiles.Path) bool
		var folder bool
		var files []pageedit.File
		var traces localgit.Traces
		var removal pageedit.Removal
		var done pageedit.Done

		a := newAsker(args)
		may, err = w.MayTakeDown(args.Context, page)
		if err != nil {
			goto end
		}
		if page.Kind != engine.KindPage {
			err = may.Delete.Err
			goto end
		}
		belongs, folder, err = w.Belongs(args.Context, page)
		if err != nil {
			goto end
		}
		if r.EraseGit {
			// Better to find out now than after the page is gone.
			traces, err = w.git.Trace(args.Context, sitefiles.Path(page.Path), folder)
			if err != nil {
				goto end
			}
		}
		files, err = w.Files(args.Context, page.ID)
		if err != nil {
			goto end
		}
		describe(args, page, may.Delete)
		if may.Delete.Err != nil || r.EraseCopy || r.EraseGit {
			err = a.showOwner("delete " + page.Path)
			if err != nil {
				goto end
			}
			removal.Override = may.Delete.Err != nil
		}
		if r.EraseCopy || r.EraseGit {
			removal.Reason, err = a.reason(r.Reason, "erasing this page for good", erasedReasonText)
		} else {
			removal.Reason, err = a.reason(r.Reason, "deleting this page", "")
		}
		if err != nil {
			goto end
		}
		err = w.oldURL(a, page, r, may.Delete.Publication, &removal)
		if err != nil {
			goto end
		}
		err = w.erasing(a, r, traces)
		if err != nil {
			goto end
		}
		if !r.Yes {
			err = a.agree("Delete "+page.Path+withFiles(files)+"?", "delete", "--yes")
			if err != nil {
				goto end
			}
		}
		done, err = w.Delete(args.Context, page.ID, versionOf(page), removal)
		if err != nil {
			goto end
		}
		args.Writer.Printf("Deleted %s (change %d)\n", page.Path, done.Change)
		if r.EraseGit {
			err = w.eraseGit(args, traces)
			if err != nil {
				goto end
			}
		}
		if r.EraseCopy {
			err = w.Site.Erase(args.Context, belongs)
			if err != nil {
				goto end
			}
			args.Writer.Printf("Erased the copy in Javert's database. The deletion cannot be undone.\n")
		}
		if r.EraseGit || r.EraseCopy {
			// Last, so that the rest is done if the remote cannot be asked.
			err = w.eraseBackups(args, belongs)
			args.Writer.Printf("%s", elsewhereText)
		}
	end:
		return err
	})
}

// describe says what would be deleted.
func describe(args Args, page sitequery.PageDetail, a engine.Allowance) {
	args.Writer.Printf("%s\n%s, a %s page. %s\n", textOf(page.Title), page.Path, stateOf(page.Page), publishedText(a.Publication))
	if a.Err != nil {
		args.Writer.Printf("Archiving it instead keeps its URL: javert page archive %d\n", page.ID)
	}
}

// withFiles says how many files go with a page.
func withFiles(files []pageedit.File) (text string) {
	switch len(files) {
	case 0:
	case 1:
		text = " and the 1 other file in its folder"
	default:
		text = fmt.Sprintf(" and the %d other files in its folder", len(files))
	}
	return text
}

const ownerText = "This needs Touch ID or your password, to show that it is you."

const erasedReasonText = "It stays there after the erasing, so do not repeat what has to go.\n"

// reason asks why, unless the user said so. doing is what the reason is for,
// and more, if any, is a line of its own.
func (a *asker) reason(given, doing, more string) (reason string, err error) {
	reason = strings.TrimSpace(given)
	if reason != "" {
		goto end
	}
	a.args.Writer.Printf("\nPlease provide a reason for %s.\nThis is kept in history. (Ctrl-C to cancel)\n%s", doing, more)
	for reason == "" {
		reason, err = a.ask("Reason:", "--reason")
		if err != nil {
			goto end
		}
		if reason == "" {
			a.args.Writer.Printf("The reason cannot be empty.\n")
		}
	}
end:
	return reason, err
}

const (
	choiceRedirect = "1"
	choiceGone     = "2"
	choiceNothing  = "3"

	wordYes  = "yes"
	wordBack = "back"
)

const oldURLText = `
%s will stop working. What should be there instead?
  1  a redirect to another page
  2  a page that says "This page was removed."
  3  nothing: it returns 404 (Not Found) on most web hosts
`

const goneText = `
Most web hosts will send that page with the status 200 (OK), and not
410 (Gone), because the files of a static site cannot set the status.
`

const targetText = `
Which page should it redirect to? Give one of these:
- its id, from the column id of the SQLite table pages, which "javert page list"
  shows too (the database is %s)
- its file, as an absolute path or relative to the site's folder,
  %s
`

// oldURL finds out what is to be at the URL of a page that was published: what
// the flags say, or else what the user chooses.
func (w *workspace) oldURL(a *asker, page sitequery.PageDetail, r PageRemoval, p engine.Publication, removal *pageedit.Removal) (err error) {
	var chosen int
	var askErr error

	for _, given := range []bool{r.RedirectTo != "", r.Gone, r.NoRedirect} {
		if given {
			chosen++
		}
	}
	if chosen > 1 {
		err = NewErr(ErrBadFlag, "reason", "give only one of --redirect-to, --gone and --no-redirect")
		goto end
	}
	if r.NoRedirect || chosen == 0 && p.State == engine.NeverPublished {
		goto end
	}
	// Only Hugo knows the URLs.
	askErr = w.Site.LoadURLs(a.args.Context)
	if chosen == 0 {
		err = w.chooseOldURL(a, page, askErr, removal)
		goto end
	}
	err = askErr
	if err == nil && r.RedirectTo != "" {
		_, err = w.redirectTo(a.args.Context, page, r.RedirectTo, removal)
	}
	if err == nil && r.Gone {
		removal.Gone = true
		a.args.Writer.Printf("%s", goneText)
	}
end:
	return err
}

// chooseOldURL asks what is to be at the old URL. Whoever learns something new
// after choosing can go back. askErr is why the URLs are unknown, if they are.
func (w *workspace) chooseOldURL(a *asker, page sitequery.PageDetail, askErr error, removal *pageedit.Removal) (err error) {
	const flags = "--redirect-to, --gone or --no-redirect"
	var answer string
	var address = "Its URL"

	if askErr == nil {
		// Without a URL the redirect and the other page are refused below.
		address, askErr = w.Address(a.args.Context, page)
		if askErr != nil {
			address = "Its URL"
		}
	}
	for answer != wordYes {
		removal.RedirectTo, removal.Gone = 0, false
		a.args.Writer.Printf(oldURLText, address)
		answer, err = a.choose("Type 1, 2 or 3 (Ctrl-C to cancel):", flags, choiceRedirect, choiceGone, choiceNothing)
		if err != nil || answer == choiceNothing {
			goto end
		}
		if askErr != nil {
			a.args.Writer.Printf("\nThat cannot be done, because the page's URL is not known: %v\n", askErr)
			continue
		}
		if answer == choiceGone {
			removal.Gone = true
			a.args.Writer.Printf("%s", goneText)
		} else {
			answer, err = w.askTarget(a, page, removal)
		}
		if err != nil {
			goto end
		}
		if answer == wordBack {
			continue
		}
		answer, err = a.choose("Type yes to go on with this, or back to choose again (Ctrl-C to cancel):", flags, wordYes, wordBack)
		if err != nil {
			goto end
		}
	}
end:
	return err
}

// askTarget asks for the page to redirect to until there is one that will do.
// The answer is wordBack if the user would rather choose something else.
func (w *workspace) askTarget(a *asker, page sitequery.PageDetail, removal *pageedit.Removal) (answer string, err error) {
	var said string

	a.args.Writer.Printf(targetText, w.database, w.listed.Folder)
	for {
		answer, err = a.ask("Page, or back to choose again (Ctrl-C to cancel):", "--redirect-to")
		if err != nil || strings.EqualFold(answer, wordBack) {
			answer = strings.ToLower(answer)
			goto end
		}
		if answer == "" {
			continue
		}
		said, err = w.redirectTo(a.args.Context, page, answer, removal)
		if err == nil {
			a.args.Writer.Printf("\nThe old URL will redirect to %s\n", said)
			goto end
		}
		if !errors.Is(err, ErrNoPage) && !errors.Is(err, pageedit.ErrBadRedirect) {
			goto end
		}
		a.args.Writer.Printf("%v\n", err)
	}
end:
	return answer, err
}

// redirectTo has the old URL lead to a page, and says which one that is.
func (w *workspace) redirectTo(ctx context.Context, page sitequery.PageDetail, which string, removal *pageedit.Removal) (said string, err error) {
	var target sitequery.PageDetail
	var address string

	target, err = w.find(ctx, which)
	if err != nil {
		goto end
	}
	err = w.CheckRedirect(ctx, page, target)
	if err != nil {
		goto end
	}
	address, err = w.Address(ctx, target)
	if err != nil {
		goto end
	}
	removal.RedirectTo = target.ID
	said = fmt.Sprintf("%s\n(%s, %s)", address, textOf(target.Title), target.Path)
end:
	return said, err
}

const eraseCopyText = `
Erasing the copy in Javert's database
(%s):
- The text and files of the page are erased from the history of changes, in the
  table change_files.
- All plans that were not carried out are deleted, in the table plans.
- The deletion can then NOT be undone.
- Who deleted the page, when and why stays, in the table changes.
- The page is removed from Javert's backups too, here and in the site's repository.
`

const elsewhereText = `
The page can still be in these places, which are up to you:
- the published site, until you publish it again, and the folder that Hugo builds
  the site in on this computer, by default "public"
- a preview that is open in the browser, until you stop "javert serve"
- backups, such as those of Time Machine
`

const eraseGitText = `
Removing the page from the site's Git history:
- Every commit since the page was first added is rewritten and gets a new hash, on
  all branches and tags of this computer. Signatures of those commits are lost.
- The Git server keeps the old commits until you force-push. Javert does not do
  that; it prints the command.
- Everyone else who has the repository must clone it again. If someone pushes
  from an old clone, the page is back.
- Forks, pull requests, search engines, web archives and GitHub's own caches can
  still have the text. GitHub's support can remove what GitHub keeps.
- Commit messages stay as they are, even if they mention the page.
`

// erasing explains what erasing does, and asks about each kind by itself.
func (w *workspace) erasing(a *asker, r PageRemoval, traces localgit.Traces) (err error) {
	// These cannot be answered with a flag, on purpose.
	const inPerson = "a terminal to answer in"

	if r.EraseCopy {
		a.args.Writer.Printf(eraseCopyText, w.database)
		err = a.agree("Erase the copy in Javert's database?", "erase", inPerson)
		if err != nil {
			goto end
		}
	}
	if !r.EraseGit {
		goto end
	}
	a.args.Writer.Printf("%s\nThese files are removed from the history:\n  %s\n", eraseGitText, strings.Join(traces.Files, "\n  "))
	if len(traces.StillUsed) > 0 {
		a.args.Writer.Printf("The page once had these paths too, but another file has them now, so their history stays:\n  %s\n",
			strings.Join(traces.StillUsed, "\n  "))
	}
	err = a.agree("Rewrite the Git history without the page?", "rewrite", inPerson)
end:
	return err
}

func (w *workspace) eraseGit(args Args, traces localgit.Traces) (err error) {
	var f localgit.Forgotten

	f, err = w.git.Forget(args.Context, traces.Files)
	if err != nil {
		err = NewErr(ErrGitNotErased, err)
		goto end
	}
	if len(f.Refs) == 0 {
		args.Writer.Printf("The Git history did not have the page.\n")
		goto end
	}
	args.Writer.Printf("Removed the page from the Git history on this computer: %s\n", strings.Join(f.Refs, ", "))
	args.Writer.Printf("\nTo finish, run these in %s, in this order:\n\n  %s\n\n", w.listed.Folder, strings.Join(append(f.Push, f.CleanUp...), "\n  "))
	if len(f.Push) == 0 {
		args.Writer.Printf("No server that this repository knows has these branches, so there is nothing to push.\n")
	}
	if len(f.Remaining) > 0 {
		args.Writer.Printf("The page is still in these, which Javert left alone:\n  %s\n", strings.Join(f.Remaining, "\n  "))
	}
end:
	return err
}

// confirmDraft asks what it takes to make a live page a draft, by the same
// rules as for deleting one.
func (w *workspace) confirmDraft(a *asker, page sitequery.PageDetail, yes bool, p *pageedit.Permission) (err error) {
	var may pageedit.Allowances

	may, err = w.MayTakeDown(a.args.Context, page)
	if err != nil || may.MakeDraft.Err == nil {
		goto end
	}
	a.args.Writer.Printf("%s\n%s\nAs a draft its URL returns 404 (Not Found) on most web hosts.\nArchiving it instead keeps its URL: javert page archive %d\n", page.Path,
		publishedText(may.MakeDraft.Publication), page.ID)
	err = a.showOwner("make " + page.Path + " a draft")
	if err != nil {
		goto end
	}
	p.Override = true
	p.Reason, err = a.reason(p.Reason, "making this page a draft", "")
	if err == nil && !yes {
		err = a.agree("Make "+page.Path+" a draft?", "draft", "--yes")
	}
end:
	return err
}
