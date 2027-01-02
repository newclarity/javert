package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*BackupListCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewBackupListCmd, &BackupCmd{})
}

// BackupListCmd is `javert backup list`.
type BackupListCmd struct {
	*cliutil.CmdBase
	site   string
	others bool
}

// NewBackupListCmd builds the command.
func NewBackupListCmd() cliutil.Command {
	c := &BackupListCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "list",
		Usage:       "backup list [flags]",
		Description: "Show the backups, and when the last one worked",
		Order:       2,
		FlagSets: []*cliutil.FlagSet{{Name: "backup-list", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.site),
			{Name: "others", Usage: "Get those of your other computers first", Bool: &c.others},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *BackupListCmd) Handle(args cliutil.HandleArgs) error {
	return javert.ListBackups(argsOf(args), c.site, c.others)
}
