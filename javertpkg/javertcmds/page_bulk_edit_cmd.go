package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PageBulkEditCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPageBulkEditCmd, &PageCmd{})
}

// PageBulkEditCmd is `javert page bulk-edit`.
type PageBulkEditCmd struct {
	*cliutil.CmdBase
	edit  javert.PagesEdit
	flags javert.ChangeFlags
}

// NewPageBulkEditCmd builds the command.
func NewPageBulkEditCmd() cliutil.Command {
	c := &PageBulkEditCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "bulk-edit",
		Usage:       "page bulk-edit [<page>...] [flags]",
		Description: "Change the front matter of several pages at once",
		Order:       9,
		ArgDefs: []*cliutil.ArgDef{
			{Name: "page", Usage: "Ids of pages, or their files from the site's root", Strings: &c.edit.Pages, Example: "12"},
		},
		FlagSets: []*cliutil.FlagSet{{Name: "page-bulk-edit", FlagDefs: []cliutil.FlagDef{
			{Name: "section", Usage: "All pages of a section", String: &c.edit.Section},
			{Name: "type", Usage: "All pages of a type", String: &c.edit.Type},
			{Name: "with-term", Usage: "All pages with a term, as taxonomy/name", String: &c.edit.Term, Example: "flavours/mint"},
			{Name: "language", Usage: "Only pages in a language", String: &c.edit.Language, Example: "de"},
			{Name: "set", Usage: "A front matter key to set, as key=value; the value can be JSON. Repeat it for more", Strings: &c.edit.Set},
			{Name: "unset", Usage: "A front matter key to remove. Repeat it for more", Strings: &c.edit.Unset},
			{Name: "add-term", Usage: "A term to add, as taxonomy=name. Repeat it for more", Strings: &c.edit.AddTerms},
			{Name: "remove-term", Usage: "A term to take off, as taxonomy/name. Repeat it for more", Strings: &c.edit.RemoveTerms},
			{Name: "archive", Usage: "Archive the pages", Bool: &c.edit.Archive},
			{Name: "unarchive", Usage: "Make archived pages current again", Bool: &c.edit.Unarchive},
			siteFlag(&c.flags.Site),
			{Name: "yes", Shortcut: 'y', Usage: "Make the change without asking", Bool: &c.flags.Yes},
			{Name: "plan-only", Usage: "Only show the change, and keep it for `javert change save`", Bool: &c.flags.PlanOnly},
			{Name: "reason", Usage: "Why, for the history", String: &c.flags.Reason},
			{Name: "no-redirects", Usage: "Leave nothing at addresses that go away; links are still changed", Bool: &c.flags.NoRedirects},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *PageBulkEditCmd) Handle(args cliutil.HandleArgs) error {
	return javert.EditPages(argsOf(args), c.edit, c.flags)
}
