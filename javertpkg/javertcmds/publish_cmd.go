package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PublishCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPublishCmd)
}

// PublishCmd puts a site online.
type PublishCmd struct {
	*cliutil.CmdBase
	site string
}

// NewPublishCmd builds the publish command.
func NewPublishCmd() cliutil.Command {
	c := &PublishCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "publish",
		Usage:       "publish [flags]",
		Description: "Build a site, commit what Javert changed in it, and push it to where it is deployed from",
		Order:       7,
		FlagSets:    []*cliutil.FlagSet{{Name: "publish", FlagDefs: []cliutil.FlagDef{siteFlag(&c.site)}}},
	})
	return c
}

// Handle publishes the site.
func (c *PublishCmd) Handle(args cliutil.HandleArgs) error {
	return javert.Publish(argsOf(args), c.site)
}
