package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*StagingShowCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewStagingShowCmd, &StagingCmd{})
}

// StagingShowCmd is `javert staging show`.
type StagingShowCmd struct {
	*cliutil.CmdBase
	site string
}

// NewStagingShowCmd builds the command.
func NewStagingShowCmd() cliutil.Command {
	c := &StagingShowCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "show",
		Usage:       "staging show [flags]",
		Description: "See how far the setup of the staging site is, and how to go on",
		Order:       1,
		FlagSets: []*cliutil.FlagSet{{Name: "staging-show", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.site),
		}}},
	})
	return c
}

// Handle runs the command.
func (c *StagingShowCmd) Handle(args cliutil.HandleArgs) error {
	return javert.ShowStaging(argsOf(args), c.site)
}
