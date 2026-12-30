package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*SiteCheckLinksCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewSiteCheckLinksCmd, &SiteCmd{})
}

// SiteCheckLinksCmd is `javert site check-links`.
type SiteCheckLinksCmd struct {
	*cliutil.CmdBase
	site string
}

// NewSiteCheckLinksCmd builds the command.
func NewSiteCheckLinksCmd() cliutil.Command {
	c := &SiteCheckLinksCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "check-links",
		Usage:       "site check-links [flags]",
		Description: "Ask other sites whether the site's links to them still work, and list those that do not",
		Order:       4,
		FlagSets:    []*cliutil.FlagSet{{Name: "site-check-links", FlagDefs: []cliutil.FlagDef{siteFlag(&c.site)}}},
	})
	return c
}

// Handle runs the command.
func (c *SiteCheckLinksCmd) Handle(args cliutil.HandleArgs) error {
	return javert.CheckLinks(argsOf(args), c.site)
}
