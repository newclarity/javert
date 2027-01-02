package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*StagingFolderCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewStagingFolderCmd, &StagingCmd{})
}

// StagingFolderCmd is `javert staging folder`.
type StagingFolderCmd struct {
	*cliutil.CmdBase
	dir   string
	usual bool
}

// NewStagingFolderCmd builds the command.
func NewStagingFolderCmd() cliutil.Command {
	c := &StagingFolderCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "folder",
		Usage:       "staging folder [dir] [flags]",
		Description: "Show where staging sites are built, or choose another folder for that",
		Order:       4,
		ArgDefs: []*cliutil.ArgDef{
			{Name: "dir", Usage: "The folder to use from now on, such as one on a large disk", String: &c.dir},
		},
		FlagSets: []*cliutil.FlagSet{{Name: "staging-folder", FlagDefs: []cliutil.FlagDef{
			{Name: "usual", Usage: "Use the folder in Javert's own again", Bool: &c.usual},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *StagingFolderCmd) Handle(args cliutil.HandleArgs) error {
	return javert.StagingFolder(argsOf(args), c.dir, c.usual)
}
