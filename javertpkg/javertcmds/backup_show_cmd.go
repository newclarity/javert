package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*BackupShowCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewBackupShowCmd, &BackupCmd{})
}

// BackupShowCmd is `javert backup show`.
type BackupShowCmd struct {
	*cliutil.CmdBase
	site, id, file string
}

// NewBackupShowCmd builds the command.
func NewBackupShowCmd() cliutil.Command {
	c := &BackupShowCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "show",
		Usage:       "backup show <id> [flags]",
		Description: "Compare a backup with the site, or one file of it",
		Order:       3,
		ArgDefs: []*cliutil.ArgDef{
			{Name: "id", Usage: "The beginning of the backup's id", Required: true, String: &c.id, Example: "7324988efd"},
		},
		FlagSets: []*cliutil.FlagSet{{Name: "backup-show", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.site),
			{Name: "file", Usage: "Show this file, as it is now and as it was", String: &c.file},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *BackupShowCmd) Handle(args cliutil.HandleArgs) error {
	return javert.ShowBackup(argsOf(args), c.site, c.id, c.file)
}
