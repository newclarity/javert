package javert

import (
	"errors"
)

var (
	ErrNoHome         = errors.New("your home folder is not known; say where to keep Javert's files with --state-dir")
	ErrNotRunning     = errors.New("the service is not running; start it with `javert serve` in another terminal")
	ErrWhichSite      = errors.New("say which site with --site; `javert site list` shows them")
	ErrNoPage         = errors.New("the site has no such page; `javert page list` shows the ids and files")
	ErrBadFlag        = errors.New("a flag cannot be used like that")
	ErrNoAnswer       = errors.New("a question was not answered, because the input ended")
	ErrNoReason       = errors.New("nothing was changed, because no reason was given")
	ErrCancelled      = errors.New("nothing was changed")
	ErrFileThere      = errors.New("the page has a file of that name; use --replace to replace it")
	ErrGitNotErased   = errors.New("the page is deleted, but its Git history is as it was")
	ErrNoTerm         = errors.New("the site has no such term")
	ErrWhichPages     = errors.New("say which pages: some by id or file, or all with --section, --type or --with-term")
	ErrNoHugo         = errors.New("Hugo could not be asked for the site's addresses; --no-redirects does without it, and then old addresses stop working")
	ErrURLUnknown     = errors.New("this could change the page's URL, and Hugo could not be asked; --no-redirect goes on all the same, and needs a reason and your password")
	ErrSQLEdits       = errors.New("the site's database has edits that are not saved; `javert change save-sql` saves them")
	ErrPlanStale      = errors.New("the site changed after this was worked out, so nothing was done; run the command again")
	ErrStartingUp     = errors.New("the service is just starting; try again")
	ErrBadLiveCheck   = errors.New(LiveCheckEnv + " must be on or off (or true or false, or 1 or 0)")
	ErrNotBackedUp    = errors.New("nothing was backed up")
	ErrNoBackup       = errors.New("there is no such backup, or it does not have that file; `javert backup list` shows them")
	ErrNotPulled      = errors.New("nothing was pulled")
	ErrNotSetUp       = errors.New("the staging site was not set up")
	ErrNotUnpublished = errors.New("only a draft or a page with a date in the future can be included by name; all others are there anyway")
	ErrNotPublished   = errors.New("the site was not published")
)
