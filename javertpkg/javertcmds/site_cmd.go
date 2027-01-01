package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"
)

func init() {
	cliutil.RegisterCommand(NewSiteCmd)
}

// SiteCmd groups the commands for the list of sites.
type SiteCmd struct {
	*cliutil.CmdBase
}

// NewSiteCmd builds the site command.
func NewSiteCmd() cliutil.Command {
	return &SiteCmd{cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "site",
		Usage:       "site <add|list|remove|check-links|redirects-file>",
		Description: "Say which Hugo sites Javert manages",
		Order:       2,
	})}
}
