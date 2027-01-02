package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"
)

func init() {
	cliutil.RegisterCommand(NewStagingCmd)
}

// StagingCmd groups the commands for the staging site.
type StagingCmd struct {
	*cliutil.CmdBase
}

// NewStagingCmd builds the staging command.
func NewStagingCmd() cliutil.Command {
	return &StagingCmd{cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "staging",
		Usage:       "staging <show|set|publish|folder>",
		Description: "Show a copy of a site to others before it is published",
		Order:       8,
	})}
}
