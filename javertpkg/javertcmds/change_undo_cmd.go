package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*ChangeUndoCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewChangeUndoCmd, &ChangeCmd{})
}

// ChangeUndoCmd is `javert change undo`.
type ChangeUndoCmd struct {
	*cliutil.CmdBase
	id                   string
	redirect, noRedirect bool
	flags                javert.ChangeFlags
}

// NewChangeUndoCmd builds the command.
func NewChangeUndoCmd() cliutil.Command {
	c := &ChangeUndoCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "undo",
		Usage:       "change undo <id> [flags]",
		Description: "Take back a change; this can be undone too",
		Order:       2,
		ArgDefs: []*cliutil.ArgDef{
			{Name: "id", Usage: "The change's id in `javert change list`", Required: true, String: &c.id, Example: "7"},
		},
		FlagSets: []*cliutil.FlagSet{{Name: "change-undo", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.flags.Site),
			{Name: "yes", Shortcut: 'y', Usage: "Make the change without asking", Bool: &c.flags.Yes},
			{Name: "plan-only", Usage: "Only show the change, and keep it for `javert change save`", Bool: &c.flags.PlanOnly},
			{Name: "reason", Usage: "Why, for the history", String: &c.flags.Reason},
			{Name: "redirect", Usage: "If the URL of a published page changes: redirect the old one to the new one", Bool: &c.redirect},
			{Name: "no-redirect", Usage: "If the URL of a published page changes: let the old one return 404 (Not Found) on most web hosts; you may have to show who you are", Bool: &c.noRedirect},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *ChangeUndoCmd) Handle(args cliutil.HandleArgs) error {
	return javert.UndoChange(argsOf(args), c.id, c.redirect, c.noRedirect, c.flags)
}
