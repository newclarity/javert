package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PageFileGetCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPageFileGetCmd, &PageFileCmd{})
}

// PageFileGetCmd is `javert page file get`.
type PageFileGetCmd struct {
	*cliutil.CmdBase
	site, to string
	words    []string
}

// NewPageFileGetCmd builds the command.
func NewPageFileGetCmd() cliutil.Command {
	c := &PageFileGetCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "get",
		Usage:       "page file get <page> <name>",
		Description: "Write a file of a page to another file",
		Order:       2,
		ArgDefs:     pageAndFile(&c.words, "the name of the file in the page's folder"),
		FlagSets: []*cliutil.FlagSet{{Name: "page-file-get", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.site),
			{Name: "to", Usage: "Where to write it, or - for the standard output; default its own name, here", String: &c.to},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *PageFileGetCmd) Handle(args cliutil.HandleArgs) error {
	return javert.GetPageFile(argsOf(args), c.site, c.words[0], c.words[1], c.to)
}
