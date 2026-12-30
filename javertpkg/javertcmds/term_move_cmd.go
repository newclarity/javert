package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*TermMoveCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewTermMoveCmd, &TermCmd{})
}

// TermMoveCmd is `javert term move`.
type TermMoveCmd struct {
	*cliutil.CmdBase
	from, to, language string
	terms              []string
	flags              javert.ChangeFlags
}

// NewTermMoveCmd builds the command.
func NewTermMoveCmd() cliutil.Command {
	c := &TermMoveCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "move",
		Usage:       "term move <taxonomy> --to <taxonomy> [flags]",
		Description: "Move terms to another taxonomy that the Hugo config has",
		Order:       5,
		ArgDefs: []*cliutil.ArgDef{
			{Name: "taxonomy", Usage: "The taxonomy they are in", Required: true, String: &c.from, Example: "flavours"},
		},
		FlagSets: []*cliutil.FlagSet{{Name: "term-move", FlagDefs: []cliutil.FlagDef{
			{Name: "to", Usage: "The other taxonomy", Required: true, String: &c.to, Example: "tastes"},
			{Name: "term", Usage: "The name of a term to move; repeat it for more. By default all are moved", Strings: &c.terms},
			{Name: "language", Usage: "The language of the term; by default the site's main one", String: &c.language, Example: "de"},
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
func (c *TermMoveCmd) Handle(args cliutil.HandleArgs) error {
	return javert.MoveTerms(argsOf(args), c.from, c.to, c.language, c.terms, c.flags)
}
