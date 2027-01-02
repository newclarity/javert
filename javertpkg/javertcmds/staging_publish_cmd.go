package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*StagingPublishCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewStagingPublishCmd, &StagingCmd{})
}

// StagingPublishCmd is `javert staging publish`.
type StagingPublishCmd struct {
	*cliutil.CmdBase
	site    string
	include []string
}

// NewStagingPublishCmd builds the command.
func NewStagingPublishCmd() cliutil.Command {
	c := &StagingPublishCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "publish",
		Usage:       "staging publish [flags]",
		Description: "Build the site for its staging site, and push the pages there",
		Order:       3,
		FlagSets: []*cliutil.FlagSet{{Name: "staging-publish", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.site),
			{Name: "include", Usage: "The file of a draft or a page with a future date to show too; can be repeated", Strings: &c.include},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *StagingPublishCmd) Handle(args cliutil.HandleArgs) error {
	return javert.PublishStaging(argsOf(args), c.site, c.include)
}
