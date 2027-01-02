package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*BackupOffCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewBackupOffCmd, &BackupCmd{})
}

// BackupOffCmd is `javert backup off`.
type BackupOffCmd struct {
	*cliutil.CmdBase
	site string
}

// NewBackupOffCmd builds the command.
func NewBackupOffCmd() cliutil.Command {
	c := &BackupOffCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "off",
		Usage:       "backup off [flags]",
		Description: "No longer back up automatically",
		Order:       6,
		FlagSets: []*cliutil.FlagSet{{Name: "backup-off", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.site),
		}}},
	})
	return c
}

// Handle runs the command.
func (c *BackupOffCmd) Handle(args cliutil.HandleArgs) error {
	return javert.TurnBackups(argsOf(args), c.site, false)
}
