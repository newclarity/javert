package javert

import (
	"strings"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/internal/owner"
	"github.com/newclarity/javert/pageedit"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitehistory/localgit"
	"github.com/newclarity/javert/sitequery"
)

// PageRemoval says how to delete a page.
type PageRemoval struct {
	Site, Reason string
	// RedirectTo is the id or path of the page that the old URL is to lead to.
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
		err = w.describe(args, page, may.Delete)
		if err != nil {
			goto end
		}
		if may.Delete.Err != nil || r.EraseCopy || r.EraseGit {
			err = owner.Confirm(args.Context, "delete "+page.Path)
			if err != nil {
				goto end
			}
			removal.Override = may.Delete.Err != nil
		}
		removal.Reason, err = a.reason(r.Reason)
		if err != nil {
			goto end
		}
		err = a.oldURL(&r, may.Delete.Publication)
		if err != nil {
			goto end
		}
		err = w.oldURL(args, r, &removal)
		if err != nil {
			goto end
		}
		err = a.erasing(r, traces)
		if err != nil {
			goto end
		}
		if !r.Yes {
			err = a.agree("Delete this page?", "delete", "--yes")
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
			args.Writer.Printf("Erased Javert's own copy. The deletion cannot be undone.\n")
		}
		if r.EraseGit || r.EraseCopy {
			args.Writer.Printf("%s", elsewhereText)
		}
	end:
		return err
	})
}

// describe says what would be deleted.
func (w *workspace) describe(args Args, page sitequery.PageDetail, a engine.Allowance) (err error) {
	var files []pageedit.File

	files, err = w.Files(args.Context, page.ID)
	if err != nil {
		goto end
	}
	args.Writer.Printf("%s\n%s, a %s page. %s\n", textOf(page.Title), page.Path, stateOf(page.Page), publishedText(a.Publication))
	if len(files) > 0 {
		args.Writer.Printf("Its folder has %d other files.\n", len(files))
	}
	if a.Err != nil {
		args.Writer.Printf("Archiving it instead keeps its URL: javert page archive %d\n", page.ID)
	}
end:
	return err
}

// reason asks why, unless the user said so.
func (a *asker) reason(given string) (reason string, err error) {
	reason = strings.TrimSpace(given)
	if reason == "" {
		reason, err = a.ask("Why? This is kept in the history:", "--reason")
	}
	if err == nil && reason == "" {
		err = NewErr(ErrNoReason)
	}
	return reason, err
}

// oldURL asks what is to be at the URL of a page that was published.
func (a *asker) oldURL(r *PageRemoval, p engine.Publication) (err error) {
	var answer string
	var chosen int

	for _, given := range []bool{r.RedirectTo != "", r.Gone, r.NoRedirect} {
		if given {
			chosen++
		}
	}
	if chosen > 1 {
		err = NewErr(ErrBadFlag, "reason", "give only one of --redirect-to, --gone and --no-redirect")
		goto end
	}
	if chosen == 1 || p.State == engine.NeverPublished {
		goto end
	}
	a.args.Writer.Printf("Its URL will stop working. Instead, it can\n  1  lead to another page\n  2  say that the page was removed\n  3  give an error, like any wrong URL\n")
	answer, err = a.ask("Which?", "--redirect-to, --gone or --no-redirect")
	if err != nil {
		goto end
	}
	switch answer {
	case "1":
		r.RedirectTo, err = a.ask("The id or file of the other page:", "--redirect-to")
		if err == nil && r.RedirectTo == "" {
			err = NewErr(ErrCancelled)
		}
	case "2":
		r.Gone = true
	case "3":
		r.NoRedirect = true
	default:
		err = NewErr(ErrCancelled)
	}
end:
	return err
}

// oldURL prepares what is to be at the old URL.
func (w *workspace) oldURL(args Args, r PageRemoval, removal *pageedit.Removal) (err error) {
	var target sitequery.PageDetail

	if r.RedirectTo == "" && !r.Gone {
		goto end
	}
	removal.Gone = r.Gone
	if r.RedirectTo != "" {
		target, err = w.find(args.Context, r.RedirectTo)
		if err != nil {
			goto end
		}
		removal.RedirectTo = target.ID
	}
	// Only Hugo knows the URLs.
	err = w.Site.LoadURLs(args.Context)
	if err == nil && r.Gone {
		args.Writer.Printf("Most web hosts will send that page with the status 200, and not 410 (Gone).\n")
	}
end:
	return err
}

const eraseCopyText = `
Erasing Javert's own copy: the page's text and files go from Javert's history
for good, and so do all plans that were not carried out. The deletion can then
NOT be undone. Who deleted the page, when and why stays.
`

const elsewhereText = `
The page can still be in these places, which are up to you:
- the published site, until you publish it again, and a "public" folder that
  Hugo made on this computer
- a preview that is open in the browser, until you stop "javert serve"
- backups, such as those of Time Machine
`

const eraseGitText = `
Removing the page from the site's Git history:
- Every commit since the page was first added is made anew, on every branch and
  tag of this computer, and loses its signature if it has one.
- It counts only after a forced push, which Javert does not do. It will tell you
  the command.
- Everyone else who has the repository must clone it again. If someone pushes
  from an old clone, the page is back.
- Forks, pull requests, search engines, web archives and GitHub's own caches can
  still have the text. GitHub's support can remove what GitHub keeps.
- Messages of commits stay as they are, even if they mention the page.
`

// erasing explains what erasing does, and asks about each kind by itself.
func (a *asker) erasing(r PageRemoval, traces localgit.Traces) (err error) {
	// These cannot be answered with a flag, on purpose.
	const inPerson = "a terminal to answer in"

	if r.EraseCopy {
		a.args.Writer.Printf("%s", eraseCopyText)
		err = a.agree("Erase Javert's own copy?", "erase", inPerson)
		if err != nil {
			goto end
		}
	}
	if !r.EraseGit {
		goto end
	}
	a.args.Writer.Printf("%s\nThese files go from the history:\n  %s\n", eraseGitText, strings.Join(traces.Files, "\n  "))
	if len(traces.StillUsed) > 0 {
		a.args.Writer.Printf("The page had these names too, but another file has them now, so their history stays:\n  %s\n",
			strings.Join(traces.StillUsed, "\n  "))
	}
	err = a.agree("Remove the page from the Git history?", "rewrite", inPerson)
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
func (w *workspace) confirmDraft(args Args, page sitequery.PageDetail, yes bool, p *pageedit.Permission) (err error) {
	var may pageedit.Allowances

	a := newAsker(args)
	may, err = w.MayTakeDown(args.Context, page)
	if err != nil || may.MakeDraft.Err == nil {
		goto end
	}
	args.Writer.Printf("%s\n%s\nAs a draft its URL stops working. Archiving it keeps the URL: javert page archive %d\n", page.Path,
		publishedText(may.MakeDraft.Publication), page.ID)
	err = owner.Confirm(args.Context, "make "+page.Path+" a draft")
	if err != nil {
		goto end
	}
	p.Override = true
	p.Reason, err = a.reason(p.Reason)
	if err == nil && !yes {
		err = a.agree("Make this page a draft?", "draft", "--yes")
	}
end:
	return err
}
