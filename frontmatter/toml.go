package frontmatter

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
	"gopkg.in/yaml.v3"
)

type tomlSyntax struct{}

var _ syntax = tomlSyntax{}

var (
	bareKeyPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	arrayItemPattern = regexp.MustCompile(`\n([ \t]+)[^ \t\r\n]`)
)

// tomlIndexer walks a TOML document's expressions, collecting its top-level
// keys.
type tomlIndexer struct {
	d      *Doc
	parser *unstable.Parser
	fields []field
	// current is the table that keys now go into, and top the index of its
	// top-level field, or -1 before the first table.
	current *yaml.Node
	top     int
}

func (tomlSyntax) index(d *Doc) (fields []field, err error) {
	var all map[string]any

	x := &tomlIndexer{d: d, parser: &unstable.Parser{}, top: -1}
	// Unmarshal checks what the parser does not, such as repeated keys.
	err = toml.Unmarshal([]byte(d.text), &all)
	if err != nil {
		err = NewErr(ErrInvalid, "format", TOML, err)
		goto end
	}
	x.parser.Reset([]byte(d.text))
	for x.parser.NextExpression() {
		x.expression(x.parser.Expression())
	}
	err = x.parser.Error()
	if err != nil {
		err = NewErr(ErrInvalid, "format", TOML, err)
		goto end
	}
	fields = x.fields
end:
	return fields, err
}

func (x *tomlIndexer) expression(e *unstable.Node) {
	var path []string
	var start, end int
	var parent *yaml.Node
	var simple bool

	if e.Kind != unstable.KeyValue && e.Kind != unstable.Table && e.Kind != unstable.ArrayTable {
		return
	}
	path, start, end = x.path(e)
	if e.Kind != unstable.KeyValue {
		// [name] or [[name]]
		x.top = x.field(path[0], true)
		x.addSpan(x.top, lineSpan(x.d.text, start, end))
		if len(path) == 1 {
			x.current = x.fields[x.top].node
			if e.Kind == unstable.ArrayTable {
				x.fields[x.top].node.Kind, x.fields[x.top].node.Tag = yaml.SequenceNode, seqTag
				x.current = appendTable(x.fields[x.top].node)
			}
			return
		}
		x.current = descend(lastTable(x.fields[x.top].node), path[1:], e.Kind == unstable.ArrayTable)
		return
	}
	valueStart := x.valueStart(end)
	end = int(e.Raw.Offset + e.Raw.Length)
	value := x.value(e.Value())
	if x.top >= 0 {
		x.addSpan(x.top, lineSpan(x.d.text, start, end))
		parent = descend(x.current, path[:len(path)-1], false)
		parent.Content = append(parent.Content, scalar(strTag, path[len(path)-1]), value)
		return
	}
	simple = len(path) == 1
	i := x.field(path[0], false)
	x.addSpan(i, lineSpan(x.d.text, start, end))
	if simple {
		x.fields[i].node = value
		x.fields[i].val = span{valueStart, end}
		if strings.Contains(x.d.text[valueStart:end], "\n") {
			return
		}
		if value.Kind != yaml.ScalarNode {
			value.Style = yaml.FlowStyle
		}
		return
	}
	parent = descend(x.fields[i].node, path[1:len(path)-1], false)
	parent.Content = append(parent.Content, scalar(strTag, path[len(path)-1]), value)
}

// path returns the parts of an expression's key, and where the key starts
// and ends.
func (x *tomlIndexer) path(e *unstable.Node) (path []string, start, end int) {
	start = -1
	keys := e.Key()
	for keys.Next() {
		k := keys.Node()
		if start < 0 {
			start = int(k.Raw.Offset)
		}
		end = int(k.Raw.Offset + k.Raw.Length)
		path = append(path, string(k.Data))
	}
	return path, start, end
}

// valueStart returns where the value after a key ending at pos begins.
func (x *tomlIndexer) valueStart(pos int) int {
	pos += strings.IndexByte(x.d.text[pos:], '=') + 1
	return pos + len(x.d.text[pos:]) - len(strings.TrimLeft(x.d.text[pos:], " \t"))
}

// field returns the index of the top-level key name, adding it if new.
func (x *tomlIndexer) field(name string, table bool) (i int) {
	for i = range x.fields {
		if x.fields[i].name == name {
			return i
		}
	}
	x.fields = append(x.fields, field{
		name:  name,
		node:  &yaml.Node{Kind: yaml.MappingNode, Tag: mapTag},
		table: table,
	})
	return len(x.fields) - 1
}

// addSpan records more lines for a key, joining them to the last ones when
// only blank lines and comments lie between.
func (x *tomlIndexer) addSpan(i int, s span) {
	f := &x.fields[i]
	last := len(f.spans) - 1
	if last >= 0 && onlyFiller(x.d.text[f.spans[last].end:s.start]) {
		f.spans[last].end = s.end
		return
	}
	f.spans = append(f.spans, s)
}

func onlyFiller(text string) (only bool) {
	only = true
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			only = false
			break
		}
	}
	return only
}

func appendTable(list *yaml.Node) (table *yaml.Node) {
	table = &yaml.Node{Kind: yaml.MappingNode, Tag: mapTag}
	list.Content = append(list.Content, table)
	return table
}

// lastTable returns the table that a key now refers to: itself, or the last
// one of an array of tables.
func lastTable(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.SequenceNode && len(n.Content) > 0 {
		n = n.Content[len(n.Content)-1]
	}
	return n
}

// descend returns the table at path below n, adding what is missing. With
// array set, the last part names an array of tables that gets a new one.
func descend(n *yaml.Node, path []string, array bool) *yaml.Node {
	for i, name := range path {
		child := (*yaml.Node)(nil)
		for j := 0; j+1 < len(n.Content); j += 2 {
			if n.Content[j].Value == name {
				child = n.Content[j+1]
			}
		}
		if child == nil {
			child = &yaml.Node{Kind: yaml.MappingNode, Tag: mapTag}
			if array && i == len(path)-1 {
				child.Kind, child.Tag = yaml.SequenceNode, seqTag
			}
			n.Content = append(n.Content, scalar(strTag, name), child)
		}
		if array && i == len(path)-1 {
			child = appendTable(child)
		}
		n = lastTable(child)
	}
	return n
}

func (x *tomlIndexer) value(v *unstable.Node) (n *yaml.Node) {
	var raw string

	switch v.Kind {
	case unstable.String:
		n = scalar(strTag, string(v.Data))
		raw = string(x.parser.Raw(v.Raw))
		n.Style = yaml.DoubleQuotedStyle
		switch {
		case strings.HasPrefix(raw, `"""`), strings.HasPrefix(raw, "'''"):
			n.Style = yaml.LiteralStyle
		case strings.HasPrefix(raw, "'"):
			n.Style = yaml.SingleQuotedStyle
		}
	case unstable.Bool:
		n = scalar(boolTag, string(v.Data))
	case unstable.Integer:
		n = scalar(intTag, string(v.Data))
	case unstable.Float:
		n = scalar(floatTag, string(v.Data))
	case unstable.Array:
		n = &yaml.Node{Kind: yaml.SequenceNode, Tag: seqTag}
		items := v.Children()
		for items.Next() {
			if items.Node().Kind == unstable.Comment {
				continue
			}
			n.Content = append(n.Content, x.value(items.Node()))
		}
	case unstable.InlineTable:
		n = &yaml.Node{Kind: yaml.MappingNode, Tag: mapTag}
		pairs := v.Children()
		for pairs.Next() {
			if pairs.Node().Kind == unstable.Comment {
				continue
			}
			path, _, _ := x.path(pairs.Node())
			parent := descend(n, path[:len(path)-1], false)
			parent.Content = append(parent.Content, scalar(strTag, path[len(path)-1]), x.value(pairs.Node().Value()))
		}
	default:
		// Dates and times.
		n = scalar(timeTag, string(v.Data))
	}
	return n
}

func (s tomlSyntax) replace(d *Doc, f field, n *yaml.Node) (text string, err error) {
	var rendered string

	if f.val.end > f.val.start {
		rendered, err = renderTOML(n, d.text[f.val.start:f.val.end], d.eol)
		if err != nil {
			goto end
		}
		text = splice(d.text, f.val, rendered)
		goto end
	}
	if f.table && n.Kind == yaml.MappingNode {
		rendered, err = s.table(f.name, n)
		if err != nil {
			goto end
		}
		text = cut(d.text, f.spans[1:])
		text = splice(text, f.spans[0], d.lines(rendered))
		goto end
	}
	{
		// A table or dotted key gives way to a plain one, above any table.
		without := *d
		without.text = s.remove(d, f)
		err = without.reindex()
		if err != nil {
			goto end
		}
		text, err = s.insert(&without, f.name, n)
	}
end:
	return text, err
}

func (s tomlSyntax) insert(d *Doc, name string, n *yaml.Node) (text string, err error) {
	var rendered string
	var at int
	var firstTable = len(d.text)

	if n.Kind == yaml.MappingNode {
		rendered, err = s.table(name, n)
		if err != nil {
			goto end
		}
		if d.text != "" {
			rendered = "\n" + rendered
		}
		text = d.text + d.lines(rendered)
		goto end
	}
	rendered, err = renderTOML(n, "", d.eol)
	if err != nil {
		goto end
	}
	rendered = tomlKey(name) + " = " + rendered + d.eol
	for _, f := range d.fields {
		if f.table {
			firstTable = min(firstTable, f.spans[0].start)
			continue
		}
		at = max(at, f.spans[len(f.spans)-1].end)
	}
	at = min(at, firstTable)
	{
		f, after, ok := d.neighbor(name)
		switch {
		case !ok || f.table:
		case after:
			at = f.spans[len(f.spans)-1].end
		default:
			at = f.spans[0].start
		}
	}
	text = splice(d.text, span{at, at}, rendered)
end:
	return text, err
}

func (tomlSyntax) remove(d *Doc, f field) string {
	return cut(d.text, f.spans)
}

// table writes a map as a [name] table.
func (tomlSyntax) table(name string, n *yaml.Node) (text string, err error) {
	var value string

	sb := strings.Builder{}
	sb.WriteString("[" + tomlKey(name) + "]\n")
	for i := 0; i+1 < len(n.Content); i += 2 {
		value, err = renderTOML(n.Content[i+1], "", "\n")
		if err != nil {
			goto end
		}
		sb.WriteString(tomlKey(n.Content[i].Value) + " = " + value + "\n")
	}
	text = sb.String()
end:
	return text, err
}

func tomlKey(name string) string {
	if bareKeyPattern.MatchString(name) {
		return name
	}
	return quoteTOML(name)
}

// renderTOML writes a value. old is the text it replaces, whose layout an
// array keeps.
func renderTOML(n *yaml.Node, old, eol string) (text string, err error) {
	var parts []string
	var part string
	var m []string

	n = resolve(n)
	switch n.Kind {
	case yaml.SequenceNode:
		for _, item := range n.Content {
			part, err = renderTOML(item, "", eol)
			if err != nil {
				goto end
			}
			parts = append(parts, part)
		}
		text = "[" + strings.Join(parts, ", ") + "]"
		m = arrayItemPattern.FindStringSubmatch(old)
		if m != nil && len(parts) > 0 {
			text = "[" + eol + m[1] + strings.Join(parts, ","+eol+m[1]) + "," + eol + "]"
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			part, err = renderTOML(n.Content[i+1], "", eol)
			if err != nil {
				goto end
			}
			parts = append(parts, tomlKey(n.Content[i].Value)+" = "+part)
		}
		text = "{ " + strings.Join(parts, ", ") + " }"
		if len(parts) == 0 {
			text = "{}"
		}
	default:
		text, err = tomlScalar(n, eol)
	}
end:
	return text, err
}

func tomlScalar(n *yaml.Node, eol string) (text string, err error) {
	text = n.Value
	switch n.Tag {
	case nullTag:
		err = NewErr(ErrRendering, ErrNullUnwritten)
	case strTag:
		text = quoteTOML(n.Value)
		switch {
		case n.Style&yaml.SingleQuotedStyle != 0 && !strings.ContainsAny(n.Value, "'\r\n") && text == `"`+strings.ReplaceAll(n.Value, `"`, `\"`)+`"`:
			text = "'" + n.Value + "'"
		case n.Style&yaml.LiteralStyle != 0 && strings.Contains(n.Value, "\n"):
			text = `"""`
			for line := range strings.SplitSeq(n.Value, "\n") {
				line = quoteTOML(line)
				text += eol + line[1:len(line)-1]
			}
			text += `"""`
		}
	}
	return text, err
}

// quoteTOML writes a basic string.
func quoteTOML(s string) string {
	sb := strings.Builder{}
	sb.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			sb.WriteByte('\\')
			sb.WriteRune(r)
		case r == '\n':
			sb.WriteString(`\n`)
		case r == '\t':
			sb.WriteString(`\t`)
		case r == '\r':
			sb.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			hex := strconv.FormatInt(int64(r), 16)
			sb.WriteString(`\u` + strings.Repeat("0", 4-len(hex)) + hex)
		default:
			sb.WriteRune(r)
		}
	}
	sb.WriteByte('"')
	return sb.String()
}
