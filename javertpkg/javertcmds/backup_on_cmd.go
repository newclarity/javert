package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*BackupOnCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewBackupOnCmd, &BackupCmd{})
}

// BackupOnCmd is `javert backup on`.
type BackupOnCmd struct {
	*cliutil.CmdBase
	site string
}

// NewBackupOnCmd builds the command.
func NewBackupOnCmd() cliutil.Command {
	c := &BackupOnCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "on",
		Usage:       "backup on [flags]",
		Description: "Back up automatically while `javert serve` runs",
		Order:       5,
		FlagSets: []*cliutil.FlagSet{{Name: "backup-on", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.site),
		}}},
	})
	return c
}

// Handle runs the command.
func (c *BackupOnCmd) Handle(args cliutil.HandleArgs) error {
	return javert.TurnBackups(argsOf(args), c.site, true)
}
