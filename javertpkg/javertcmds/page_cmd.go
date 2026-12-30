package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"
)

func init() {
	cliutil.RegisterCommand(NewPageCmd)
}

// PageCmd groups the commands for pages.
type PageCmd struct {
	*cliutil.CmdBase
}

// NewPageCmd builds the page command.
func NewPageCmd() cliutil.Command {
	return &PageCmd{cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "page",
		Usage:       "page <list|show|create|edit|archive|unarchive|delete|file|bulk-edit>",
		Description: "Read and change the pages of a site",
		Order:       4,
	})}
}

// pageArg is the argument that says which page.
func pageArg(which *string) []*cliutil.ArgDef {
	return []*cliutil.ArgDef{{Name: "page", Usage: "The page's id, as `javert page list` shows it, or its file: absolute, or relative to the site's folder", Required: true, String: which, Example: "12"}}
}

// siteFlag says which site.
func siteFlag(site *string) cliutil.FlagDef {
	return cliutil.FlagDef{Name: "site", Usage: "The site's name in the list; not needed if there is only one", String: site, Example: "example.com"}
}
