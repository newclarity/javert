package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PageDeleteCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPageDeleteCmd, &PageCmd{})
}

// PageDeleteCmd is `javert page delete`.
type PageDeleteCmd struct {
	*cliutil.CmdBase
	page    string
	removal javert.PageRemoval
}

// NewPageDeleteCmd builds the command.
func NewPageDeleteCmd() cliutil.Command {
	c := &PageDeleteCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "delete",
		Usage:       "page delete <page> [flags]",
		Description: "Delete a page and the files in its folder",
		Order:       7,
		ArgDefs:     pageArg(&c.page),
		FlagSets: []*cliutil.FlagSet{{Name: "page-delete", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.removal.Site),
			{Name: "reason", Usage: "Why, for the history; asked for if left out", String: &c.removal.Reason},
			{Name: "redirect-to", Usage: "Redirect the old URL to this page, given like <page>", String: &c.removal.RedirectTo},
			{Name: "gone", Usage: "Put a page at the old URL that says \"This page was removed.\" (most web hosts send it with the status 200, not 410)", Bool: &c.removal.Gone},
			{Name: "no-redirect", Usage: "Leave nothing at the old URL: it returns 404 (Not Found) on most web hosts", Bool: &c.removal.NoRedirect},
			{Name: "yes", Usage: "Do not ask whether to delete; you may still have to show who you are", Bool: &c.removal.Yes},
			{Name: "erase-copy", Usage: "For legal reasons: also erase the copy in Javert's database, so that this cannot be undone", Bool: &c.removal.EraseCopy},
			{Name: "erase-git-history", Usage: "For legal reasons: also rewrite the Git history on this computer without the page", Bool: &c.removal.EraseGit},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *PageDeleteCmd) Handle(args cliutil.HandleArgs) error {
	return javert.DeletePage(argsOf(args), c.page, c.removal)
}
