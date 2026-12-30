package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*ChangeListCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewChangeListCmd, &ChangeCmd{})
}

// ChangeListCmd is `javert change list`.
type ChangeListCmd struct {
	*cliutil.CmdBase
	limit, offset int
	flags         javert.ChangeFlags
}

// NewChangeListCmd builds the command.
func NewChangeListCmd() cliutil.Command {
	c := &ChangeListCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "list",
		Usage:       "change list [flags]",
		Description: "Show what was changed, newest first",
		Order:       1,
		FlagSets: []*cliutil.FlagSet{{Name: "change-list", FlagDefs: []cliutil.FlagDef{
			{Name: "limit", Usage: "How many to show", Int: &c.limit, DefaultInt: 20},
			{Name: "offset", Usage: "How many to skip", Int: &c.offset},
			siteFlag(&c.flags.Site),
		}}},
	})
	return c
}

// Handle runs the command.
func (c *ChangeListCmd) Handle(args cliutil.HandleArgs) error {
	return javert.ListChanges(argsOf(args), c.flags.Site, c.limit, c.offset)
}
