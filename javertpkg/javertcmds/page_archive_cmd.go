package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PageArchiveCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPageArchiveCmd, &PageCmd{})
}

// PageArchiveCmd is `javert page archive`.
type PageArchiveCmd struct {
	*cliutil.CmdBase
	site, page string
}

// NewPageArchiveCmd builds the command.
func NewPageArchiveCmd() cliutil.Command {
	c := &PageArchiveCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "archive",
		Usage:       "page archive <page>",
		Description: "Mark a page as archived; its URL keeps working",
		Order:       5,
		ArgDefs:     pageArg(&c.page),
		FlagSets: []*cliutil.FlagSet{{Name: "page-archive", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.site),
		}}},
	})
	return c
}

// Handle runs the command.
func (c *PageArchiveCmd) Handle(args cliutil.HandleArgs) error {
	return javert.ArchivePage(argsOf(args), c.site, c.page, true)
}
