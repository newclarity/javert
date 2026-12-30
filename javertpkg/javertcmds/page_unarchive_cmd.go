package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PageUnarchiveCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPageUnarchiveCmd, &PageCmd{})
}

// PageUnarchiveCmd is `javert page unarchive`.
type PageUnarchiveCmd struct {
	*cliutil.CmdBase
	site, page string
}

// NewPageUnarchiveCmd builds the command.
func NewPageUnarchiveCmd() cliutil.Command {
	c := &PageUnarchiveCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "unarchive",
		Usage:       "page unarchive <page>",
		Description: "Mark a page as no longer archived",
		Order:       6,
		ArgDefs:     pageArg(&c.page),
		FlagSets: []*cliutil.FlagSet{{Name: "page-unarchive", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.site),
		}}},
	})
	return c
}

// Handle runs the command.
func (c *PageUnarchiveCmd) Handle(args cliutil.HandleArgs) error {
	return javert.ArchivePage(argsOf(args), c.site, c.page, false)
}
