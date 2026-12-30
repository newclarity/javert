package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PageFilePutCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPageFilePutCmd, &PageFileCmd{})
}

// PageFilePutCmd is `javert page file put`.
type PageFilePutCmd struct {
	*cliutil.CmdBase
	site, name string
	replace    bool
	words      []string
}

// NewPageFilePutCmd builds the command.
func NewPageFilePutCmd() cliutil.Command {
	c := &PageFilePutCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "put",
		Usage:       "page file put <page> <file>",
		Description: "Put a file from this computer in the folder of a page",
		Order:       3,
		ArgDefs:     pageAndFile(&c.words, "the file to put there"),
		FlagSets: []*cliutil.FlagSet{{Name: "page-file-put", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.site),
			{Name: "name", Usage: "What to call it in the page's folder; default its own name", String: &c.name},
			{Name: "replace", Usage: "Replace the file that is there", Bool: &c.replace},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *PageFilePutCmd) Handle(args cliutil.HandleArgs) error {
	return javert.PutPageFile(argsOf(args), c.site, c.words[0], c.words[1], c.name, c.replace)
}
