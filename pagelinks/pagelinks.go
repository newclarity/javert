// Package pagelinks changes the links in a page's text from one address to
// another, and leaves every other byte alone.
//
// It does not guess what is a link. It puts a mark in place of each address
// it finds, has the Markdown parser that Hugo uses read the text, and looks
// where the marks end up: only one that is where a link leads is replaced.
package pagelinks

import (
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// Move is an address that changes. Both are paths on the site's host as Hugo
// gives them, escaped as in a link.
type Move struct {
	From, To string
}

// Markup is the language of a page's text.
type Markup int

const (
	Markdown Markup = iota
	HTML
	// Other is one that this package cannot read. Links in it are reported
	// and left alone.
	Other
)

// MarkupOf tells the markup from the name of a content file.
func MarkupOf(file string) (m Markup) {
	switch strings.ToLower(path.Ext(file)) {
	case ".md", ".markdown", ".mdown":
		m = Markdown
	case ".html", ".htm":
		m = HTML
	default:
		m = Other
	}
	return m
}

// Result is what became of a text.
type Result struct {
	Text string
	// Changed is how many links were changed.
	Changed int
	// Unsure holds the old addresses that are in places where they may be
	// links but cannot be changed safely, such as in a shortcode.
	Unsure []string
}

// Rewriter changes the links to some addresses of one site.
type Rewriter struct {
	moves []move
}

type move struct {
	Move
	pattern *regexp.Regexp
	ref     *regexp.Regexp
}

// NewRewriter prepares for rewriting. baseURL is the site's, as in its Hugo
// config, and home is the path of the home page of the addresses' language.
func NewRewriter(baseURL, home string, moves []Move) (r *Rewriter) {
	var host string

	r = &Rewriter{}
	base, err := url.Parse(baseURL)
	if err == nil && base.Host != "" {
		host = `(?:(?i:https?:)?//(?i:` + regexp.QuoteMeta(base.Host) + `))?`
	}
	for _, m := range moves {
		if m.From == "" || m.To == "" || m.From == m.To {
			continue
		}
		plain := unescape(strings.TrimSuffix(m.From, "/"))
		inSite := strings.Trim(strings.TrimPrefix(unescape(m.From), home), "/")
		r.moves = append(r.moves, move{
			Move: m,
			// The address, with or without the slash, as a whole: what is
			// before it and after it is checked in find.
			pattern: regexp.MustCompile(host + `(` + anySpelling(plain) + `/?)`),
			ref:     regexp.MustCompile(`(?i)\{\{[<%]\s*(?:rel)?ref\s[^}]*["'\x60/\s]` + regexp.QuoteMeta(inSite) + `(?:/|/_index(?:\.[\w-]+)*)?["'\x60#\s]`),
		})
	}
	return r
}

func unescape(address string) (plain string) {
	plain, err := url.PathUnescape(address)
	if err != nil {
		plain = address
	}
	return plain
}

// anySpelling matches a path whichever of its characters are escaped.
func anySpelling(plain string) string {
	var out strings.Builder
	for _, c := range plain {
		escaped := ""
		for _, b := range []byte(string(c)) {
			escaped += "%" + strings.ToUpper(string("0123456789abcdef"[b>>4])+string("0123456789abcdef"[b&15]))
		}
		out.WriteString(`(?:` + regexp.QuoteMeta(string(c)) + `|(?i:` + escaped + `))`)
	}
	return out.String()
}

// found is an address in the text.
type found struct {
	start, end int
	move       int
}

// Rewrite changes the links in a page's text.
func (r *Rewriter) Rewrite(body string, markup Markup) (result Result) {
	var all []found
	var guarded []span
	var isLink map[int]bool
	var out strings.Builder
	var last int

	result.Text = body
	all = r.find(body)
	if markup == Markdown {
		guarded = shortcodes(body)
	}
	switch {
	case len(all) == 0:
	case markup == Markdown:
		isLink = linksInMarkdown(mark(body, all), len(all))
	case markup == HTML:
		isLink = map[int]bool{}
		linksInHTML(mark(body, all), isLink)
	}
	for i, f := range all {
		from := r.moves[f.move].From
		in := slices.IndexFunc(guarded, func(s span) bool { return s.start <= f.start && f.end <= s.end })
		switch {
		case markup == Other, in >= 0 && !guarded[in].code:
			result.unsure(from)
			continue
		case in >= 0, !isLink[i]:
			continue
		}
		out.WriteString(body[last:f.start])
		out.WriteString(spell(r.moves[f.move].To, body[f.start:f.end]))
		last = f.end
		result.Changed++
	}
	if result.Changed > 0 {
		out.WriteString(body[last:])
		result.Text = out.String()
	}
	for _, m := range r.moves {
		if m.ref.MatchString(body) {
			result.unsure(m.From)
		}
	}
	return result
}

func (r *Result) unsure(address string) {
	if !slices.Contains(r.Unsure, address) {
		r.Unsure = append(r.Unsure, address)
	}
}

// spell writes an address the way another one was written: with or without
// the slash at the end, and escaped or not.
func spell(address, like string) string {
	if strings.IndexFunc(like, func(c rune) bool { return c > 127 }) >= 0 {
		address = unescape(address)
	}
	if !strings.HasSuffix(like, "/") {
		address = strings.TrimSuffix(address, "/")
	}
	return address
}

// find returns the places in the text that hold one of the addresses, and
// not a part of a longer one, in order.
func (r *Rewriter) find(body string) (all []found) {
	for i, m := range r.moves {
		for _, at := range m.pattern.FindAllStringSubmatchIndex(body, -1) {
			if startsHere(body, at[0]) && endsHere(body, at[1]) {
				all = append(all, found{start: at[2], end: at[3], move: i})
			}
		}
	}
	slices.SortFunc(all, func(a, b found) int { return a.start - b.start })
	return all
}

func startsHere(body string, at int) bool {
	return at == 0 || strings.IndexByte(" \t\r\n\"'`(<>[]=*_:|,;", body[at-1]) >= 0
}

// endsHere reports whether an address that ends at a place does not go on. A
// dot can be the end of a sentence.
func endsHere(body string, at int) bool {
	rest := strings.TrimLeft(body[at:], ".")
	if rest == "" {
		return true
	}
	return strings.IndexByte(" \t\r\n\"'`()<>[]?#*|,;:!\\{}", rest[0]) >= 0
}

const (
	markStart = "/jvrt"
	markEnd   = "jvrt/"
)

var markPattern = regexp.MustCompile(markStart + `(\d+)` + markEnd)

// mark puts a mark in place of every address.
func mark(body string, all []found) string {
	var out strings.Builder
	last := 0
	for i, f := range all {
		out.WriteString(body[last:f.start] + markStart + strconv.Itoa(i) + markEnd)
		last = f.end
	}
	return out.String() + body[last:]
}

// note adds the marks in an address that something links to.
func note(address string, isLink map[int]bool) {
	for _, m := range markPattern.FindAllStringSubmatch(address, -1) {
		i, err := strconv.Atoi(m[1])
		if err == nil {
			isLink[i] = true
		}
	}
}

// markdown reads what Hugo does by default.
var markdown = goldmark.New(goldmark.WithExtensions(extension.GFM, extension.Footnote, extension.DefinitionList))

// linksInMarkdown returns the marks that are where a link leads.
func linksInMarkdown(body string, n int) (isLink map[int]bool) {
	isLink = make(map[int]bool, n)
	source := []byte(body)
	pc := parser.NewContext()
	doc := markdown.Parser().Parse(text.NewReader(source), parser.WithContext(pc))
	for _, ref := range pc.References() {
		note(string(ref.Destination()), isLink)
	}
	linksBelow(doc, source, isLink)
	return isLink
}

// linksBelow adds the marks that a node, or one below it, links to.
func linksBelow(n ast.Node, source []byte, isLink map[int]bool) {
	switch t := n.(type) {
	case *ast.Link:
		note(string(t.Destination), isLink)
	case *ast.Image:
		note(string(t.Destination), isLink)
	case *ast.AutoLink:
		note(string(t.URL(source)), isLink)
	case *ast.RawHTML:
		linksInHTML(string(t.Segments.Value(source)), isLink)
	case *ast.HTMLBlock:
		html := string(t.Lines().Value(source))
		if t.HasClosure() {
			html += string(t.ClosureLine.Value(source))
		}
		linksInHTML(html, isLink)
	}
	for child := n.FirstChild(); child != nil; child = child.NextSibling() {
		linksBelow(child, source, isLink)
	}
}

var (
	hidden = regexp.MustCompile(`(?is)<!--.*?-->|<(script|style)\b.*?</(script|style)\s*>`)
	anchor = regexp.MustCompile(`(?is)<[a-z][^<>]*?\shref\s*=\s*("[^"]*"|'[^']*'|[^\s"'>]+)`)
)

func linksInHTML(html string, isLink map[int]bool) {
	for _, m := range anchor.FindAllStringSubmatch(hidden.ReplaceAllString(html, ""), -1) {
		note(m[1], isLink)
	}
}

// span is a part of the text that belongs to a shortcode. code says that it
// holds code, which stays as it is.
type span struct {
	start, end int
	code       bool
}

var shortcode = regexp.MustCompile("(?s)\\{\\{([<%])\\s*(/?)\\s*([\\w./-]+)(?:\"[^\"]*\"|`[^`]*`|[^\"`])*?[>%]\\}\\}")

// shortcodes returns the shortcodes in the text, with what is between the two
// halves of one. What is between {{% and its end is Markdown like the rest.
func shortcodes(body string) (spans []span) {
	type half struct {
		name  string
		start int
	}
	var open []half

	for _, at := range shortcode.FindAllStringSubmatchIndex(body, -1) {
		name := body[at[6]:at[7]]
		isMarkdown := body[at[2]:at[3]] == "%"
		spans = append(spans, span{start: at[0], end: at[1], code: name == "highlight"})
		if isMarkdown {
			continue
		}
		if at[4] == at[5] {
			open = append(open, half{name, at[0]})
			continue
		}
		i := len(open) - 1
		for i >= 0 && open[i].name != name {
			i--
		}
		if i >= 0 {
			// The outer one goes first, so that it decides.
			spans = slices.Insert(spans, 0, span{start: open[i].start, end: at[1], code: name == "highlight"})
			open = open[:i]
		}
	}
	return spans
}
