package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PageFileDeleteCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPageFileDeleteCmd, &PageFileCmd{})
}

// PageFileDeleteCmd is `javert page file delete`.
type PageFileDeleteCmd struct {
	*cliutil.CmdBase
	site  string
	words []string
}

// NewPageFileDeleteCmd builds the command.
func NewPageFileDeleteCmd() cliutil.Command {
	c := &PageFileDeleteCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "delete",
		Usage:       "page file delete <page> <name>",
		Description: "Delete a file of a page",
		Order:       4,
		ArgDefs:     pageAndFile(&c.words, "the name of the file in the page's folder"),
		FlagSets: []*cliutil.FlagSet{{Name: "page-file-delete", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.site),
		}}},
	})
	return c
}

// Handle runs the command.
func (c *PageFileDeleteCmd) Handle(args cliutil.HandleArgs) error {
	return javert.DeletePageFile(argsOf(args), c.site, c.words[0], c.words[1])
}
