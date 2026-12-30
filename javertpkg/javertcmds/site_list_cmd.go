package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*SiteListCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewSiteListCmd, &SiteCmd{})
}

// SiteListCmd prints the list of sites.
type SiteListCmd struct {
	*cliutil.CmdBase
}

// NewSiteListCmd builds the site list command.
func NewSiteListCmd() cliutil.Command {
	return &SiteListCmd{cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "list",
		Usage:       "site list",
		Description: "Show the sites",
		Order:       2,
	})}
}

// Handle prints the list.
func (c *SiteListCmd) Handle(args cliutil.HandleArgs) error {
	return javert.ListSites(argsOf(args))
}
