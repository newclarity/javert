package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PairCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPairCmd)
}

// PairCmd prints a code to pair a browser with.
type PairCmd struct {
	*cliutil.CmdBase
}

// NewPairCmd builds the pair command.
func NewPairCmd() cliutil.Command {
	return &PairCmd{cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "pair",
		Usage:       "pair [list|remove]",
		Description: "Show a one-time code that lets a browser use Javert",
		Order:       3,
	})}
}

// Handle prints a code.
func (c *PairCmd) Handle(args cliutil.HandleArgs) error {
	return javert.Pair(argsOf(args))
}
