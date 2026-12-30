package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PairListCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPairListCmd, &PairCmd{})
}

// PairListCmd prints the pairings.
type PairListCmd struct {
	*cliutil.CmdBase
}

// NewPairListCmd builds the pair list command.
func NewPairListCmd() cliutil.Command {
	return &PairListCmd{cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "list",
		Usage:       "pair list",
		Description: "Show the browsers that are paired",
		Order:       1,
	})}
}

// Handle prints the pairings.
func (c *PairListCmd) Handle(args cliutil.HandleArgs) error {
	return javert.ListPairings(argsOf(args))
}
