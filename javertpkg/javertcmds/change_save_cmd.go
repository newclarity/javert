package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*ChangeSaveCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewChangeSaveCmd, &ChangeCmd{})
}

// ChangeSaveCmd is `javert change save`.
type ChangeSaveCmd struct {
	*cliutil.CmdBase
	plan  string
	flags javert.ChangeFlags
}

// NewChangeSaveCmd builds the command.
func NewChangeSaveCmd() cliutil.Command {
	c := &ChangeSaveCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "save",
		Usage:       "change save <plan> [flags]",
		Description: "Make a change that was only shown before",
		Order:       3,
		ArgDefs: []*cliutil.ArgDef{
			{Name: "plan", Usage: "The id that was given then", Required: true, String: &c.plan},
		},
		FlagSets: []*cliutil.FlagSet{{Name: "change-save", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.flags.Site),
			{Name: "yes", Shortcut: 'y', Usage: "Make the change without asking", Bool: &c.flags.Yes},
			{Name: "plan-only", Usage: "Only show the change, and keep it for `javert change save`", Bool: &c.flags.PlanOnly},
			{Name: "reason", Usage: "Why, for the history", String: &c.flags.Reason},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *ChangeSaveCmd) Handle(args cliutil.HandleArgs) error {
	return javert.SavePlan(argsOf(args), c.plan, c.flags)
}
