package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"
)

func init() {
	cliutil.RegisterCommand(NewPageFileCmd, &PageCmd{})
}

// PageFileCmd groups the commands for the files of a page.
type PageFileCmd struct {
	*cliutil.CmdBase
}

// NewPageFileCmd builds the page file command.
func NewPageFileCmd() cliutil.Command {
	return &PageFileCmd{cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "file",
		Usage:       "page file <list|get|put|delete>",
		Description: "Read and change the files in a page's folder, such as its pictures",
		Order:       8,
	})}
}

// pageAndFile are the arguments that say which page, and which file.
func pageAndFile(words *[]string, file string) []*cliutil.ArgDef {
	return []*cliutil.ArgDef{{Name: "page-and-file", Usage: "The page's id or file, and then " + file, Required: true, MinCount: 2, MaxCount: 2, Strings: words}}
}
