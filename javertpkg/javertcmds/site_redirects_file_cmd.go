package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*SiteRedirectsFileCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewSiteRedirectsFileCmd, &SiteCmd{})
}

// SiteRedirectsFileCmd is `javert site redirects-file`.
type SiteRedirectsFileCmd struct {
	*cliutil.CmdBase
	remove bool
	flags  javert.ChangeFlags
}

// NewSiteRedirectsFileCmd builds the command.
func NewSiteRedirectsFileCmd() cliutil.Command {
	c := &SiteRedirectsFileCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "redirects-file",
		Usage:       "site redirects-file [flags]",
		Description: "Have Hugo write a _redirects file with the site's old addresses, for hosts that read one",
		Order:       5,
		FlagSets: []*cliutil.FlagSet{{Name: "site-redirects-file", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.flags.Site),
			{Name: "remove", Usage: "No longer write the file", Bool: &c.remove},
			{Name: "yes", Shortcut: 'y', Usage: "Make the change without asking", Bool: &c.flags.Yes},
			{Name: "plan-only", Usage: "Only show the change, and keep it for `javert change save`", Bool: &c.flags.PlanOnly},
			{Name: "reason", Usage: "Why, for the history", String: &c.flags.Reason},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *SiteRedirectsFileCmd) Handle(args cliutil.HandleArgs) error {
	return javert.RedirectsFile(argsOf(args), c.remove, c.flags)
}
