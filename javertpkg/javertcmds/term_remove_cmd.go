package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*TermRemoveCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewTermRemoveCmd, &TermCmd{})
}

// TermRemoveCmd is `javert term remove`.
type TermRemoveCmd struct {
	*cliutil.CmdBase
	term, language, redirectTo string
	flags                      javert.ChangeFlags
}

// NewTermRemoveCmd builds the command.
func NewTermRemoveCmd() cliutil.Command {
	c := &TermRemoveCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "remove",
		Usage:       "term remove <term> [flags]",
		Description: "Take a term off all pages",
		Order:       4,
		ArgDefs: []*cliutil.ArgDef{
			{Name: "term", Usage: "The term, as taxonomy/name", Required: true, String: &c.term, Example: "flavours/mint"},
		},
		FlagSets: []*cliutil.FlagSet{{Name: "term-remove", FlagDefs: []cliutil.FlagDef{
			{Name: "redirect-to", Usage: "The term that the old address leads to; by default the page of the taxonomy", String: &c.redirectTo, Example: "flavours/peppermint"},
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
func (c *TermRemoveCmd) Handle(args cliutil.HandleArgs) error {
	return javert.RemoveTerm(argsOf(args), c.term, c.language, c.redirectTo, c.flags)
}
