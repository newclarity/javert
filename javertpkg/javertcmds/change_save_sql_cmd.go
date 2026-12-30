package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*ChangeSaveSQLCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewChangeSaveSQLCmd, &ChangeCmd{})
}

// ChangeSaveSQLCmd is `javert change save-sql`.
type ChangeSaveSQLCmd struct {
	*cliutil.CmdBase
	flags javert.ChangeFlags
}

// NewChangeSaveSQLCmd builds the command.
func NewChangeSaveSQLCmd() cliutil.Command {
	c := &ChangeSaveSQLCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "save-sql",
		Usage:       "change save-sql [flags]",
		Description: "Save what you changed in the site's database with SQL",
		Order:       4,
		FlagSets: []*cliutil.FlagSet{{Name: "change-save-sql", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.flags.Site),
			{Name: "yes", Shortcut: 'y', Usage: "Make the change without asking", Bool: &c.flags.Yes},
			{Name: "plan-only", Usage: "Only show the change, and keep it for `javert change save`", Bool: &c.flags.PlanOnly},
			{Name: "reason", Usage: "Why, for the history", String: &c.flags.Reason},
			{Name: "no-redirects", Usage: "Leave nothing at addresses that go away; links are still changed", Bool: &c.flags.NoRedirects},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *ChangeSaveSQLCmd) Handle(args cliutil.HandleArgs) error {
	return javert.SaveDatabaseEdits(argsOf(args), c.flags)
}
