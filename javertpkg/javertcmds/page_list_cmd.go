package javertcmds

import (
	"github.com/mikeschinkel/go-cliutil"

	"github.com/newclarity/javert/javertpkg/javert"
)

var _ cliutil.CommandHandler = (*PageListCmd)(nil)

func init() {
	cliutil.RegisterCommand(NewPageListCmd, &PageCmd{})
}

// PageListCmd is `javert page list`.
type PageListCmd struct {
	*cliutil.CmdBase
	list javert.PageList
}

// NewPageListCmd builds the command.
func NewPageListCmd() cliutil.Command {
	c := &PageListCmd{}
	c.CmdBase = cliutil.NewCmdBase(cliutil.CmdArgs{
		Name:        "list",
		Usage:       "page list",
		Description: "List pages",
		Order:       1,
		FlagSets: []*cliutil.FlagSet{{Name: "page-list", FlagDefs: []cliutil.FlagDef{
			siteFlag(&c.list.Site),
			{Name: "kind", Usage: "Kind of page: page, home, section, taxonomy, term, resource, or any for all", String: &c.list.Kind, DefaultString: "page"},
			{Name: "type", Usage: "Hugo's type of the page", String: &c.list.Type},
			{Name: "section", Usage: "First folder of the page", String: &c.list.Section},
			{Name: "language", Usage: "Name of a language", String: &c.list.Language},
			{Name: "title", Usage: "Words that are all in the title", String: &c.list.Words},
			{Name: "drafts", Usage: "Only drafts", Bool: &c.list.Drafts},
			{Name: "live", Usage: "Only pages that are not drafts", Bool: &c.list.Live},
			{Name: "archived", Usage: "Only archived pages", Bool: &c.list.Archived},
			{Name: "current", Usage: "Only pages that are not archived", Bool: &c.list.Current},
			{Name: "sort", Usage: "What to sort by: date, lastmod, title or path, with a dash in front for the reverse", String: &c.list.Sort, DefaultString: "-date"},
			{Name: "limit", Usage: "How many to list", Int: &c.list.Limit, DefaultInt: 50},
			{Name: "offset", Usage: "How many to skip", Int: &c.list.Offset, DefaultInt: 0},
			{Name: "json", Usage: "Print JSON", Bool: &c.list.JSON},
		}}},
	})
	return c
}

// Handle runs the command.
func (c *PageListCmd) Handle(args cliutil.HandleArgs) error {
	return javert.ListPages(argsOf(args), c.list)
}
