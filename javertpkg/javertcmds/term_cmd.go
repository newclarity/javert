package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"
)

func init() {
	cliutil.RegisterCommand(NewTermCmd)
}

// TermCmd groups the commands for terms.
type TermCmd struct {
	*cliutil.CmdBase
}

// NewTermCmd builds the term command.
func NewTermCmd() cliutil.Command {
	return &TermCmd{cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "term",
		Usage:       "term <rename|merge|split|remove|move>",
		Description: "Rename, merge, split, remove and move tags and other terms",
		Order:       5,
	})}
}
