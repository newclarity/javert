package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PairRemoveCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPairRemoveCmd, &PairCmd{})
}

// PairRemoveCmd ends a pairing.
type PairRemoveCmd struct {
	*cliutil.CmdBase
	id string
}

// NewPairRemoveCmd builds the pair remove command.
func NewPairRemoveCmd() cliutil.Command {
	c := &PairRemoveCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "remove",
		Usage:       "pair remove <id>",
		Description: "Stop a browser from using Javert",
		Order:       2,
		ArgDefs: []*cliutil.ArgDef{
			{Name: "id", Usage: "The pairing's id, from `javert pair list`", Required: true, String: &c.id},
		},
	})
	return c
}

// Handle ends the pairing.
func (c *PairRemoveCmd) Handle(args cliutil.HandleArgs) error {
	return javert.RemovePairing(argsOf(args), c.id)
}
