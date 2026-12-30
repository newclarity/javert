package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PageShowCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPageShowCmd, &PageCmd{})
}

// PageShowCmd is `javert page show`.
type PageShowCmd struct {
	*cliutil.CmdBase
	site, page string
	json       bool
}

// NewPageShowCmd builds the command.
func NewPageShowCmd() cliutil.Command {
	c := &PageShowCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "show",
		Usage:       "page show <page>",
		Description: "Show a page, and when it was published",
		Order:       2,
		ArgDefs:     pageArg(&c.page),
		FlagSets: []*cliutil.FlagSet{{Name: "page-show", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.site),
			{Name: "json", Usage: "Print JSON", Bool: &c.json},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *PageShowCmd) Handle(args cliutil.HandleArgs) error {
	return javert.ShowPage(argsOf(args), c.site, c.page, c.json)
}
