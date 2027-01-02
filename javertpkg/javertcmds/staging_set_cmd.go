package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*StagingSetCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewStagingSetCmd, &StagingCmd{})
}

// StagingSetCmd is `javert staging set`.
type StagingSetCmd struct {
	*cliutil.CmdBase
	site, url, repository string
}

// NewStagingSetCmd builds the command.
func NewStagingSetCmd() cliutil.Command {
	c := &StagingSetCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "set",
		Usage:       "staging set [flags]",
		Description: "Say where the staging site goes",
		Order:       2,
		FlagSets: []*cliutil.FlagSet{{Name: "staging-set", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.site),
			{Name: "url", Usage: "The address of the staging site, on a host of its own", String: &c.url},
			{Name: "repository", Usage: "The Git repository for its finished pages, and for nothing else", String: &c.repository},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *StagingSetCmd) Handle(args cliutil.HandleArgs) error {
	return javert.SetStaging(argsOf(args), c.site, c.url, c.repository)
}
