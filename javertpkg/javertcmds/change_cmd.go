package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"
)

func init() {
	cliutil.RegisterCommand(NewChangeCmd)
}

// ChangeCmd groups the commands for the history.
type ChangeCmd struct {
	*cliutil.CmdBase
}

// NewChangeCmd builds the change command.
func NewChangeCmd() cliutil.Command {
	return &ChangeCmd{cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "change",
		Usage:       "change <list|undo|save|save-sql>",
		Description: "Show what was changed, and take it back",
		Order:       6,
	})}
}
