package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"
)

func init() {
	cliutil.RegisterCommand(NewBackupCmd)
}

// BackupCmd groups the commands for the backups.
type BackupCmd struct {
	*cliutil.CmdBase
}

// NewBackupCmd builds the backup command.
func NewBackupCmd() cliutil.Command {
	return &BackupCmd{cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "backup",
		Usage:       "backup <now|list|show|restore|on|off>",
		Description: "Keep what is not published yet in the site's own repository",
		Order:       10,
	})}
}
