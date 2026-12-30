package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*TermRenameCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewTermRenameCmd, &TermCmd{})
}

// TermRenameCmd is `javert term rename`.
type TermRenameCmd struct {
	*cliutil.CmdBase
	term, name, language string
	flags                javert.ChangeFlags
}

// NewTermRenameCmd builds the command.
func NewTermRenameCmd() cliutil.Command {
	c := &TermRenameCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "rename",
		Usage:       "term rename <term> --to <name> [flags]",
		Description: "Give a term another name, on all pages; if a term has that name, they become one",
		Order:       1,
		ArgDefs: []*cliutil.ArgDef{
			{Name: "term", Usage: "The term, as taxonomy/name", Required: true, String: &c.term, Example: "flavours/mint"},
		},
		FlagSets: []*cliutil.FlagSet{{Name: "term-rename", FlagDefs: []cliutil.FlagDef{
			{Name: "to", Usage: "The new name", Required: true, String: &c.name, Example: "Peppermint"},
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
func (c *TermRenameCmd) Handle(args cliutil.HandleArgs) error {
	return javert.RenameTerm(argsOf(args), c.term, c.language, c.name, c.flags)
}
