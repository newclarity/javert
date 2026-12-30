package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*ServeCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewServeCmd)
}

// ServeCmd runs the service.
type ServeCmd struct {
	*cliutil.CmdBase
}

// NewServeCmd builds the serve command.
func NewServeCmd() cliutil.Command {
	return &ServeCmd{cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "serve",
		Usage:       "serve",
		Description: "Run the service that the browser extension uses, until you press Ctrl+C",
		Order:       1,
	})}
}

// Handle runs the service.
func (c *ServeCmd) Handle(args cliutil.HandleArgs) error {
	return javert.Serve(argsOf(args))
}
