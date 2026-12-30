package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*TermMergeCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewTermMergeCmd, &TermCmd{})
}

// TermMergeCmd is `javert term merge`.
type TermMergeCmd struct {
	*cliutil.CmdBase
	terms          []string
	into, language string
	flags          javert.ChangeFlags
}

// NewTermMergeCmd builds the command.
func NewTermMergeCmd() cliutil.Command {
	c := &TermMergeCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "merge",
		Usage:       "term merge <term>... --into <term> [flags]",
		Description: "Put one term in the place of others",
		Order:       2,
		ArgDefs: []*cliutil.ArgDef{
			{Name: "term", Usage: "The terms that go away, as taxonomy/name", Required: true, Strings: &c.terms, Example: "flavours/mint"},
		},
		FlagSets: []*cliutil.FlagSet{{Name: "term-merge", FlagDefs: []cliutil.FlagDef{
			{Name: "into", Usage: "The term that stays, as taxonomy/name", Required: true, String: &c.into, Example: "flavours/peppermint"},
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
func (c *TermMergeCmd) Handle(args cliutil.HandleArgs) error {
	return javert.MergeTerms(argsOf(args), c.terms, c.language, c.into, c.flags)
}
