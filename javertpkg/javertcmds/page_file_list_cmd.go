package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PageFileListCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPageFileListCmd, &PageFileCmd{})
}

// PageFileListCmd is `javert page file list`.
type PageFileListCmd struct {
	*cliutil.CmdBase
	site, page string
}

// NewPageFileListCmd builds the command.
func NewPageFileListCmd() cliutil.Command {
	c := &PageFileListCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "list",
		Usage:       "page file list <page>",
		Description: "List the files of a page",
		Order:       1,
		ArgDefs:     pageArg(&c.page),
		FlagSets: []*cliutil.FlagSet{{Name: "page-file-list", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.site),
		}}},
	})
	return c
}

// Handle runs the command.
func (c *PageFileListCmd) Handle(args cliutil.HandleArgs) error {
	return javert.ListPageFiles(argsOf(args), c.site, c.page)
}
