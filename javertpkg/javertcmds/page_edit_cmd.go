package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PageEditCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPageEditCmd, &PageCmd{})
}

// PageEditCmd is `javert page edit`.
type PageEditCmd struct {
	*cliutil.CmdBase
	page string
	edit javert.PageEdit
}

// NewPageEditCmd builds the command.
func NewPageEditCmd() cliutil.Command {
	c := &PageEditCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "edit",
		Usage:       "page edit <page> [flags]",
		Description: "Change parts of a page; the rest of its file stays as it is",
		Order:       4,
		ArgDefs:     pageArg(&c.page),
		FlagSets: []*cliutil.FlagSet{{Name: "page-edit", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.edit.Site),
			{Name: "title", Usage: "The title", String: &c.edit.Title},
			{Name: "field", Usage: "A front matter key to set, as key=value; the value can be JSON. Repeat it for more", Strings: &c.edit.Fields},
			{Name: "term", Usage: "A term of the page, as taxonomy=name. Repeat it for more", Strings: &c.edit.Terms},
			{Name: "body-file", Usage: "A file with the text, or - for the standard input", String: &c.edit.BodyFile},
			{Name: "remove-field", Usage: "A front matter key to remove", Strings: &c.edit.RemoveFields},
			{Name: "no-terms", Usage: "A taxonomy in which the page is to have no terms", Strings: &c.edit.ClearTerms},
			{Name: "draft", Usage: "Make it a draft; its URL then returns 404 (Not Found) on most web hosts", Bool: &c.edit.Draft},
			{Name: "publish", Usage: "Make it live", Bool: &c.edit.Publish},
			{Name: "reason", Usage: "Why, for the history", String: &c.edit.Reason},
			{Name: "redirect", Usage: "If the URL of a published page changes: redirect the old one to the new one", Bool: &c.edit.Redirect},
			{Name: "no-redirect", Usage: "If the URL of a published page changes: let the old one return 404 (Not Found) on most web hosts", Bool: &c.edit.NoRedirect},
			{Name: "yes", Usage: "Ask nothing, and redirect a URL that changes; you may still have to show who you are", Bool: &c.edit.Yes},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *PageEditCmd) Handle(args cliutil.HandleArgs) error {
	return javert.EditPage(argsOf(args), c.page, c.edit)
}
