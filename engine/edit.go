package engine

import (
	"context"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitefiles"
)

// Edit is a change that the engine can work out by itself: one of the types
// below. Terms and pages are given by their ids. The terms of one edit are
// all in one language and one taxonomy.
type Edit interface {
	// Kind is what the edit is called in a Proposal.
	Kind() string
	draw(ctx context.Context, d *draft) error
}

// RenameTerm gives a term another name. If a term with that name exists, the
// two become one.
type RenameTerm struct {
	Term int64
	Name string
}

// MergeTerms puts one term in the place of others.
type MergeTerms struct {
	Terms []int64
	Into  int64
}

// SplitTerm puts several terms, by name, in the place of one.
type SplitTerm struct {
	Term int64
	Into []string
	// Pages says which of the names a page gets. Pages not in it get all.
	Pages map[int64][]string
	// RedirectTo is the name that the old address leads to, by default the
	// first.
	RedirectTo string
}

// RemoveTerm takes a term off all pages.
type RemoveTerm struct {
	Term int64
	// RedirectTo is the term that the old address leads to. If it is 0, that
	// is the taxonomy's own page.
	RedirectTo int64
}

// MoveTerms moves terms to another taxonomy that the Hugo config has. A term
// that exists there already takes the moved one in.
type MoveTerms struct {
	Language, From, To string
	// Terms are the ones to move, or all if it is empty.
	Terms []int64
}

// EditPages changes the front matter of several pages.
type EditPages struct {
	Pages []int64
	Set   map[string]frontmatter.Value
	Unset []string
	// Archived is what the setting becomes, or nil to leave it.
	Archived *bool
	// AddTerms holds names of terms, by taxonomy.
	AddTerms    map[string][]string
	RemoveTerms []int64
}

// DatabaseEdits is what someone changed in the database with SQL and did not
// save. A term whose label was changed is renamed.
type DatabaseEdits struct{}

// UndoChange takes back a change in the history, as Undo does.
type UndoChange struct {
	Change int64
	// KeepURLs is as in UndoRequest. ProposeOptions.NoRedirects does not matter
	// to an undo.
	KeepURLs bool
}

func (DatabaseEdits) Kind() string { return "database_edits" }
func (UndoChange) Kind() string    { return "undo" }

func (RenameTerm) Kind() string { return "rename_term" }
func (MergeTerms) Kind() string { return "merge_terms" }
func (SplitTerm) Kind() string  { return "split_term" }
func (RemoveTerm) Kind() string { return "remove_term" }
func (MoveTerms) Kind() string  { return "move_terms" }
func (EditPages) Kind() string  { return "edit_pages" }

// Proposal is an edit worked out: every file it would change, and how. Making
// one changes nothing.
type Proposal struct {
	Kind string
	// Summary says in a few words what the edit does, and becomes the message
	// in the history. It has names of terms, but nothing else that is in a
	// page.
	Summary   string
	Files     []ProposedFile
	Redirects []Redirect
	Warnings  []Warning

	edits []sitefiles.Edit
	// urls has the URLs of published pages that change.
	urls []URLChange
	// undoes is the batch that an undo takes back.
	undoes string
	// madeFrom identifies what the site was like.
	madeFrom string
}

// The things that can happen to a file.
const (
	FileCreated = "created"
	FileChanged = "changed"
	FileDeleted = "deleted"
)

// ProposedFile is one file that an edit would change.
type ProposedFile struct {
	Path   sitefiles.Path
	Action string
	// Page and Term are the id of the page that the file is, or else of the
	// term whose page it is; 0 if there is none yet.
	Page, Term int64
	Keys       []KeyChange
	// TextChanged reports whether what is below the front matter changes.
	TextChanged bool
}

// KeyChange is a front matter key before and after an edit.
type KeyChange struct {
	Key           string
	Before, After frontmatter.Value
}

// Redirect is an address that will lead to another one. Both are paths on the
// site's host, escaped as in a link.
type Redirect struct {
	From, To string
}

// Warning is something about an edit that the user should know.
type Warning struct {
	Code, Message string
	// Path is the file it is about, or "".
	Path sitefiles.Path
}

// Codes of warnings. A program can rely on them; the texts can change.
const (
	// WarnSharedAddress: several pages have this address, and Hugo publishes
	// only one of them.
	WarnSharedAddress = "shared_address"
	// WarnAddressGone: nothing will be at this address.
	WarnAddressGone = "address_gone"
	// WarnTextDropped: a term's page is deleted, and it had more than a title.
	WarnTextDropped = "text_dropped"
	// WarnFilesLeft: other files stay in the folder of a term that goes away.
	WarnFilesLeft = "files_left"
	// WarnNoTermPage: Hugo ignores the folder that the term's page would be
	// in, so the term has none.
	WarnNoTermPage = "no_term_page"
	// WarnLinksLeft: a page links to an address that changes, and the link
	// stays as it is.
	WarnLinksLeft = "links_left"
	// WarnAddressesUnknown: Hugo could not be asked, so neither redirects nor
	// links were looked at.
	WarnAddressesUnknown = "addresses_unknown"
	// WarnPageMayMove: a key changes that a page's address can depend on.
	WarnPageMayMove = "page_may_move"
	// WarnFilesChanged: the files changed since the edits in the database were
	// begun, and what is new in them was not looked at.
	WarnFilesChanged = "files_changed"
	// WarnTermInData: a data file still has the slug or name that goes away.
	WarnTermInData = "term_in_data"
	// WarnTermListFailed: a place that the settings name as a term list could
	// not be changed.
	WarnTermListFailed = "term_list_failed"
	// WarnAliasPages: Hugo makes a page for each alias, which some hosts take
	// over the rules in a _redirects file.
	WarnAliasPages = "alias_pages"
	// WarnBuildFails: Hugo cannot build the site after the edit.
	WarnBuildFails = "build_fails"
	// WarnSiteProblem: a build of the site after the edit has a serious problem
	// that it did not have before.
	WarnSiteProblem = "site_problem"
	// WarnNotTried: the edit could not be tried out, as when Hugo cannot build
	// the site as it is now.
	WarnNotTried = "not_tried"
)

// ProposeOptions says how to work out an edit.
type ProposeOptions struct {
	// NoRedirects leaves out the aliases for addresses that change. Hugo is
	// still asked for the addresses, but it is no error if it cannot answer.
	NoRedirects bool
	// By, Reason and Override are as in Request. They matter to whether the
	// edit may take down pages.
	By       By
	Reason   string
	Override *Override
}
