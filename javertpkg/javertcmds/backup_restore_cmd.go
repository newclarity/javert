package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*BackupRestoreCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewBackupRestoreCmd, &BackupCmd{})
}

// BackupRestoreCmd is `javert backup restore`.
type BackupRestoreCmd struct {
	*cliutil.CmdBase
	r javert.Restoration
}

// NewBackupRestoreCmd builds the command.
func NewBackupRestoreCmd() cliutil.Command {
	c := &BackupRestoreCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "restore",
		Usage:       "backup restore <id> --file FILE [flags]",
		Description: "Bring files back as they were in a backup",
		Order:       4,
		ArgDefs: []*cliutil.ArgDef{
			{Name: "id", Usage: "The beginning of the backup's id", Required: true, String: &c.r.ID, Example: "7324988efd"},
		},
		FlagSets: []*cliutil.FlagSet{{Name: "backup-restore", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.r.Site),
			{Name: "file", Usage: "A file to bring back; can be repeated", Strings: &c.r.Files, Required: true},
			{Name: "redirect", Usage: "Have old addresses of published pages lead to the new ones", Bool: &c.r.Redirect},
			{Name: "yes", Shortcut: 'y', Usage: "Restore without asking", Bool: &c.r.Yes},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *BackupRestoreCmd) Handle(args cliutil.HandleArgs) error {
	return javert.RestoreBackup(argsOf(args), c.r)
}
