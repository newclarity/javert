package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*SiteAddCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewSiteAddCmd, &SiteCmd{})
}

// SiteAddCmd puts a site in the list.
type SiteAddCmd struct {
	*cliutil.CmdBase
	folder, name string
}

// NewSiteAddCmd builds the site add command.
func NewSiteAddCmd() cliutil.Command {
	c := &SiteAddCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "add",
		Usage:       "site add [--name <name>] <folder>",
		Description: "Add the Hugo site in a folder; nothing in the folder changes",
		Order:       1,
		ArgDefs: []*cliutil.ArgDef{
			{Name: "folder", Usage: "The site's root, where its Hugo config is", Required: true, String: &c.folder, Example: "~/sites/example.com"},
		},
		FlagSets: []*cliutil.FlagSet{{Name: "site-add", FlagDefs: []cliutil.FlagDef{
			{Name: "name", Shortcut: 'n', Usage: "Short name; default the host of the site's base URL, or else the folder's name", String: &c.name, Example: "example.com"},
		}}},
	})
	return c
}

// Handle adds the site.
func (c *SiteAddCmd) Handle(args cliutil.HandleArgs) error {
	return javert.AddSite(argsOf(args), c.folder, c.name)
}
