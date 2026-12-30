package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*TermSplitCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewTermSplitCmd, &TermCmd{})
}

// TermSplitCmd is `javert term split`.
type TermSplitCmd struct {
	*cliutil.CmdBase
	term, language, redirectTo string
	names                      []string
	flags                      javert.ChangeFlags
}

// NewTermSplitCmd builds the command.
func NewTermSplitCmd() cliutil.Command {
	c := &TermSplitCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "split",
		Usage:       "term split <term> --into <name> --into <name>... [flags]",
		Description: "Put several terms in the place of one; every page gets them all",
		Order:       3,
		ArgDefs: []*cliutil.ArgDef{
			{Name: "term", Usage: "The term, as taxonomy/name", Required: true, String: &c.term, Example: "flavours/mint"},
		},
		FlagSets: []*cliutil.FlagSet{{Name: "term-split", FlagDefs: []cliutil.FlagDef{
			{Name: "into", Usage: "The name of a new term, or of one that exists; repeat it for each, at least twice", Required: true, Strings: &c.names, Example: "Peppermint"},
			{Name: "redirect-to", Usage: "The name that the old address leads to; by default the first", String: &c.redirectTo},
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
func (c *TermSplitCmd) Handle(args cliutil.HandleArgs) error {
	return javert.SplitTerm(argsOf(args), c.term, c.language, c.names, c.redirectTo, c.flags)
}
