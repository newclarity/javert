package javert

import (
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/pageedit"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitequery"
)

// anyKind makes ListPages list all kinds of pages.
const anyKind = "any"

// PageList says which pages to list.
type PageList struct {
	Site                                  string
	Kind, Type, Section, Language, Words  string
	Sort                                  string
	Drafts, Live, Archived, Current, JSON bool
	Limit, Offset                         int
}

// ListPages prints a list of pages.
func ListPages(args Args, l PageList) error {
	return withSite(args, l.Site, func(w *workspace) (err error) {
		var list sitequery.PageList
		var rows [][]any

		filter := sitequery.PageFilter{Kind: l.Kind, Type: l.Type, Section: l.Section, Language: l.Language, Title: l.Words}
		if l.Kind == anyKind {
			filter.Kind = ""
		}
		if l.Drafts != l.Live {
			filter.Draft = &l.Drafts
		}
		if l.Archived != l.Current {
			filter.Archived = &l.Archived
		}
		err = sitequery.Snapshot(args.Context, w.Site.DB(), func(q sitequery.Querier) (err error) {
			list, err = sitequery.Pages(args.Context, q, filter, sitequery.Window{Sort: l.Sort, Limit: l.Limit, Offset: l.Offset})
			return err
		})
		if err != nil {
			goto end
		}
		if l.JSON {
			err = printJSON(args, list)
			goto end
		}
		for _, page := range list.Items {
			rows = append(rows, []any{page.ID, textOf(page.Date), stateOf(page), textOf(page.Title), page.Path})
		}
		err = printTable(args.Writer, []any{"ID", "DATE", "STATE", "TITLE", "FILE"}, rows)
		if err == nil && len(list.Items) < list.Total {
			args.Writer.Printf("These are %d of %d. See more with --limit and --offset.\n", len(list.Items), list.Total)
		}
	end:
		return err
	})
}

func textOf(text *string) (shown string) {
	shown = "-"
	if text != nil && *text != "" {
		// A line break would break the table.
		shown = strings.Join(strings.Fields(*text), " ")
	}
	return shown
}

func stateOf(page sitequery.Page) (state string) {
	var words []string

	if page.Draft {
		words = append(words, "draft")
	}
	if page.Archived {
		words = append(words, "archived")
	}
	state = strings.Join(words, ", ")
	if state == "" {
		state = "live"
	}
	return state
}

func printJSON(args Args, v any) (err error) {
	var data []byte

	data, err = json.MarshalIndent(v, "", "  ")
	if err == nil {
		args.Writer.Printf("%s\n", data)
	}
	return err
}

// ShowPage prints a page, whole.
func ShowPage(args Args, site, which string, asJSON bool) error {
	return withPage(args, site, which, func(w *workspace, page sitequery.PageDetail) (err error) {
		var may pageedit.Allowances
		var data []byte

		if asJSON {
			err = printJSON(args, page)
			goto end
		}
		may, err = w.MayTakeDown(args.Context, page)
		if err != nil {
			goto end
		}
		data, err = w.Store.Read(args.Context, sitefiles.Path(page.Path))
		if err != nil {
			goto end
		}
		args.Writer.Printf("Page %d, %s: %s %s in %s\n%s\n\n%s", page.ID, page.Path, stateOf(page.Page), page.Kind, page.Language,
			publishedText(may.Delete.Publication), data)
		if !strings.HasSuffix(string(data), "\n") {
			args.Writer.Printf("\n")
		}
	end:
		return err
	})
}

// publishedText says when a page was published, as far as that is known.
func publishedText(p engine.Publication) (text string) {
	switch p.State {
	case engine.PublishedOnce:
		text = "First published on " + p.First.Local().Format("2 January 2006 at 15:04")
		if !p.Exact {
			text += ", or earlier: " + p.Reason
		}
	case engine.NeverPublished:
		text = "Never published"
	default:
		text = "It is not known whether it was published: " + p.Reason
	}
	return text + "."
}

// PageEdit has what a user can say about a page on the command line.
type PageEdit struct {
	Site, Title string
	// Fields holds key=value, and Terms taxonomy=name.
	Fields, Terms []string
	RemoveFields  []string
	ClearTerms    []string
	// BodyFile is a file with the text, or - for the standard input.
	BodyFile       string
	Draft, Publish bool
	// Redirect and NoRedirect say what is to be at a URL that changes.
	Redirect, NoRedirect bool
	Reason               string
	Yes                  bool
}

func (p PageEdit) fields() (fields pageedit.Fields, err error) {
	add := func(key string, value frontmatter.Value) {
		if slices.ContainsFunc(fields, func(f sitequery.Field) bool { return strings.EqualFold(f.Key, key) }) {
			err = NewErr(ErrBadFlag, "key", key, "reason", "it is there twice")
			return
		}
		fields = append(fields, sitequery.Field{Key: key, Value: json.RawMessage(value)})
	}
	if p.Draft && p.Publish {
		err = NewErr(ErrBadFlag, "reason", "a page is either a draft or published")
		goto end
	}
	if p.Title != "" {
		add("title", frontmatter.StringValue(p.Title))
	}
	if p.Draft || p.Publish {
		value := frontmatter.Value("true")
		if p.Publish {
			value = "false"
		}
		add("draft", value)
	}
	for _, field := range p.Fields {
		key, text, ok := strings.Cut(field, "=")
		if !ok || key == "" {
			err = NewErr(ErrBadFlag, "field", field, "reason", "write it as key=value")
			goto end
		}
		value := frontmatter.Value(text)
		if text == "" || !json.Valid([]byte(text)) || text == "null" {
			value = frontmatter.StringValue(text)
		}
		add(key, value)
	}
	for _, key := range p.RemoveFields {
		add(key, "null")
	}
end:
	return fields, err
}

func (p PageEdit) terms() (terms map[string][]string, err error) {
	terms = map[string][]string{}
	for _, name := range p.ClearTerms {
		terms[name] = []string{}
	}
	for _, term := range p.Terms {
		taxonomy, name, ok := strings.Cut(term, "=")
		if !ok {
			err = NewErr(ErrBadFlag, "term", term, "reason", "write it as taxonomy=name")
			break
		}
		terms[taxonomy] = append(terms[taxonomy], name)
	}
	return terms, err
}

// body returns the text that the user gives, or nil.
func (p PageEdit) body(args Args) (body *string, err error) {
	var data []byte

	switch p.BodyFile {
	case "":
		goto end
	case "-":
		data, err = io.ReadAll(args.Input)
	default:
		data, err = os.ReadFile(p.BodyFile)
	}
	if err == nil {
		body = new(string(data))
	}
end:
	return body, err
}

// PageNew is a page to create.
type PageNew struct {
	PageEdit
	Path, Section, Slug, Language, Format string
	Single, Archived                      bool
}

// CreatePage makes a page.
func CreatePage(args Args, p PageNew) error {
	return withSite(args, p.Site, func(w *workspace) (err error) {
		var body *string
		var done pageedit.Done

		n := pageedit.New{Path: sitefiles.Path(p.Path), Section: p.Section, Slug: p.Slug, Language: p.Language, Single: p.Single,
			Format: frontmatter.Format(p.Format), Archived: p.Archived}
		n.Fields, err = p.fields()
		if err != nil {
			goto end
		}
		n.Terms, err = p.terms()
		if err != nil {
			goto end
		}
		body, err = p.body(args)
		if err != nil {
			goto end
		}
		if body != nil {
			n.Body = *body
		}
		done, err = w.Create(args.Context, n)
		if err != nil {
			goto end
		}
		args.Writer.Printf("Created page %d, a %s: %s (change %d)\n", done.Page.ID, map[bool]string{true: "draft", false: "live page"}[done.Page.Draft],
			done.Page.Path, done.Change)
	end:
		return err
	})
}

// EditPage changes parts of a page.
func EditPage(args Args, which string, p PageEdit) error {
	return withPage(args, p.Site, which, func(w *workspace, page sitequery.PageDetail) (err error) {
		var c pageedit.Change
		var old = oldURLs{redirect: p.Redirect, noRedirect: p.NoRedirect, yes: p.Yes}

		a := newAsker(args)
		err = old.check()
		if err != nil {
			goto end
		}
		c.Fields, err = p.fields()
		if err != nil {
			goto end
		}
		c.Terms, err = p.terms()
		if err != nil {
			goto end
		}
		c.Body, err = p.body(args)
		if err != nil {
			goto end
		}
		c.Reason = p.Reason
		if p.Draft && !page.Draft {
			err = w.confirmDraft(a, page, p.Yes, &c.Permission)
			if err != nil {
				goto end
			}
		}
		err = w.confirmURLs(a, page, old, &c)
		if err != nil {
			goto end
		}
		err = w.change(args, page, c)
		if err == nil {
			w.showExpiry(args, page, c.Fields)
		}
	end:
		return err
	})
}

// ArchivePage says that a page is archived, or no longer.
func ArchivePage(args Args, site, which string, archived bool) error {
	return withPage(args, site, which, func(w *workspace, page sitequery.PageDetail) error {
		return w.change(args, page, pageedit.Change{Archived: &archived})
	})
}

func (w *workspace) change(args Args, page sitequery.PageDetail, c pageedit.Change) (err error) {
	var done pageedit.Done

	done, err = w.Change(args.Context, page.ID, versionOf(page), c)
	switch {
	case err != nil:
	case done.Change == 0:
		args.Writer.Printf("Nothing to change: %s has these values already.\n", page.Path)
	default:
		args.Writer.Printf("Saved %s (change %d)\n", page.Path, done.Change)
		for _, r := range done.Redirects {
			args.Writer.Printf("%s redirects to %s\n", w.address(args.Context, r.From), w.address(args.Context, r.To))
		}
	}
	return err
}
