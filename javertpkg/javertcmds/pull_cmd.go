package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PullCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPullCmd)
}

// PullCmd gets what is new on a site's remote.
type PullCmd struct {
	*cliutil.CmdBase
	site string
}

// NewPullCmd builds the pull command.
func NewPullCmd() cliutil.Command {
	c := &PullCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "pull",
		Usage:       "pull [flags]",
		Description: "Get the newer commits of a site from its remote, if that needs no merge",
		Order:       9,
		FlagSets:    []*cliutil.FlagSet{{Name: "pull", FlagDefs: []cliutil.FlagDef{siteFlag(&c.site)}}},
	})
	return c
}

// Handle pulls.
func (c *PullCmd) Handle(args cliutil.HandleArgs) error {
	return javert.Pull(argsOf(args), c.site)
}
