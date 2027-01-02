package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*BackupNowCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewBackupNowCmd, &BackupCmd{})
}

// BackupNowCmd is `javert backup now`.
type BackupNowCmd struct {
	*cliutil.CmdBase
	site string
}

// NewBackupNowCmd builds the command.
func NewBackupNowCmd() cliutil.Command {
	c := &BackupNowCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "now",
		Usage:       "backup now [flags]",
		Description: "Back up the files that are not published yet",
		Order:       1,
		FlagSets: []*cliutil.FlagSet{{Name: "backup-now", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.site),
		}}},
	})
	return c
}

// Handle runs the command.
func (c *BackupNowCmd) Handle(args cliutil.HandleArgs) error {
	return javert.BackUpNow(argsOf(args), c.site)
}
