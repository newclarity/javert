package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*SiteRemoveCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewSiteRemoveCmd, &SiteCmd{})
}

// SiteRemoveCmd takes a site off the list.
type SiteRemoveCmd struct {
	*cliutil.CmdBase
	name string
}

// NewSiteRemoveCmd builds the site remove command.
func NewSiteRemoveCmd() cliutil.Command {
	c := &SiteRemoveCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "remove",
		Usage:       "site remove <name>",
		Description: "Forget a site; its files stay as they are",
		Order:       3,
		ArgDefs: []*cliutil.ArgDef{
			{Name: "name", Usage: "The site's name in the list", Required: true, String: &c.name, Example: "example.com"},
		},
	})
	return c
}

// Handle takes the site off the list.
func (c *SiteRemoveCmd) Handle(args cliutil.HandleArgs) error {
	return javert.RemoveSite(argsOf(args), c.name)
}
