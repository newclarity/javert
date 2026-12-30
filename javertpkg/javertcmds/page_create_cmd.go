package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PageCreateCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPageCreateCmd, &PageCmd{})
}

// PageCreateCmd is `javert page create --title`.
type PageCreateCmd struct {
	*cliutil.CmdBase
	page javert.PageNew
}

// NewPageCreateCmd builds the command.
func NewPageCreateCmd() cliutil.Command {
	c := &PageCreateCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "create",
		Usage:       "page create --title <title> [flags]",
		Description: "Create a page, as a draft unless you say otherwise",
		Order:       3,
		FlagSets: []*cliutil.FlagSet{{Name: "page-create---title", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.page.Site),
			{Name: "title", Usage: "The title", String: &c.page.Title},
			{Name: "field", Usage: "A front matter key to set, as key=value; the value can be JSON. Repeat it for more", Strings: &c.page.Fields},
			{Name: "term", Usage: "A term of the page, as taxonomy=name. Repeat it for more", Strings: &c.page.Terms},
			{Name: "body-file", Usage: "A file with the text, or - for the standard input", String: &c.page.BodyFile},
			{Name: "section", Usage: "The folder it goes in, such as a or a/b", String: &c.page.Section},
			{Name: "slug", Usage: "The name of its folder or file; made from the title if left out", String: &c.page.Slug},
			{Name: "language", Usage: "Name of a language", String: &c.page.Language},
			{Name: "path", Usage: "The whole path of the file, in place of section, slug and language", String: &c.page.Path},
			{Name: "format", Usage: "Language of the front matter: yaml, toml or json", String: &c.page.Format},
			{Name: "single-file", Usage: "Make one file, without a folder for pictures", Bool: &c.page.Single},
			{Name: "publish", Usage: "Do not make it a draft", Bool: &c.page.Publish},
			{Name: "archived", Usage: "Make it archived", Bool: &c.page.Archived},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *PageCreateCmd) Handle(args cliutil.HandleArgs) error {
	return javert.CreatePage(argsOf(args), c.page)
}
