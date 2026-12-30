package frontmatter

import (
	"bytes"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

type yamlSyntax struct{}

var _ syntax = yamlSyntax{}

const defaultIndent = 2

var (
	dashPattern     = regexp.MustCompile(`(?m)^( *)-(?: |\r?$)`)
	childPattern    = regexp.MustCompile(`(?m)^( +)[^ \r\n#]`)
	blockKeyPattern = regexp.MustCompile(`^[^\r\n]*:[ \t]*(?:#[^\r\n]*)?\r?\n`)
)

func (yamlSyntax) index(d *Doc) (fields []field, err error) {
	var root yaml.Node
	var m *yaml.Node
	var starts []int

	if strings.TrimSpace(d.text) == "" {
		goto end
	}
	err = yaml.Unmarshal([]byte(d.text), &root)
	if err != nil {
		err = NewErr(ErrInvalid, "format", YAML, err)
		goto end
	}
	if len(root.Content) == 0 {
		goto end
	}
	m = root.Content[0]
	if m.Kind != yaml.MappingNode {
		err = NewErr(ErrInvalid, "format", YAML, "reason", "it is not a list of keys and values")
		goto end
	}
	starts = lineStarts(d.text)
	for i := 0; i+1 < len(m.Content); i += 2 {
		fields = append(fields, field{
			name:  m.Content[i].Value,
			node:  m.Content[i+1],
			spans: []span{{start: starts[m.Content[i].Line-1]}},
		})
	}
	for i := range fields {
		s := &fields[i].spans[0]
		s.end = len(d.text)
		if i+1 < len(fields) {
			s.end = fields[i+1].spans[0].start
		}
		// Blank lines and comments after a value belong to what follows.
		for s.end > s.start {
			last := strings.LastIndexByte(strings.TrimSuffix(d.text[s.start:s.end], "\n"), '\n')
			if last < 0 || !isFiller(d.text[s.start+last+1:s.end]) {
				break
			}
			s.end = s.start + last + 1
		}
	}
end:
	return fields, err
}

func isFiller(line string) bool {
	return strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#")
}

func lineStarts(text string) (starts []int) {
	starts = []int{0}
	for i, c := range []byte(text) {
		if c == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

func (s yamlSyntax) replace(d *Doc, f field, n *yaml.Node) (text string, err error) {
	var rendered, first string

	old := d.text[f.spans[0].start:f.spans[0].end]
	rendered, err = s.render(d, f.name, n, old)
	if err != nil {
		goto end
	}
	// A `key:` line above a list or map stays, with any comment on it.
	first = blockKeyPattern.FindString(old)
	if first != "" && isBlock(n) && isBlock(resolve(f.node)) {
		rendered = first + rendered[len(firstLine(rendered)):]
	}
	text = splice(d.text, f.spans[0], rendered)
end:
	return text, err
}

func (s yamlSyntax) insert(d *Doc, name string, n *yaml.Node) (text string, err error) {
	var rendered string

	at := len(d.text)
	f, after, ok := d.neighbor(name)
	switch {
	case ok && after:
		at = f.spans[0].end
	case ok:
		at = f.spans[0].start
	case len(d.fields) > 0:
		at = d.fields[len(d.fields)-1].spans[0].end
	}
	rendered, err = s.render(d, name, n, "")
	if err != nil {
		goto end
	}
	text = splice(d.text, span{at, at}, rendered)
end:
	return text, err
}

func (yamlSyntax) remove(d *Doc, f field) string {
	return cut(d.text, f.spans)
}

// isBlock reports whether a node is written over several indented lines.
func isBlock(n *yaml.Node) bool {
	return n.Kind != yaml.ScalarNode && n.Style&yaml.FlowStyle == 0 && len(n.Content) > 0
}

// render writes one key and its value. old is the text it replaces, which
// shows how far to indent.
func (yamlSyntax) render(d *Doc, name string, n *yaml.Node, old string) (text string, err error) {
	var indent string

	n = withoutComments(n, true)
	if !isBlock(n) {
		text, err = encodeYAML(&yaml.Node{Kind: yaml.MappingNode, Tag: mapTag, Content: []*yaml.Node{scalar(strTag, name), n}})
		if err != nil {
			goto end
		}
		text = d.lines(text)
		goto end
	}
	text, err = encodeYAML(n)
	if err != nil {
		goto end
	}
	indent = strings.Repeat(" ", indentOf(n, old, d.text))
	text = indent + strings.ReplaceAll(strings.TrimSuffix(text, "\n"), "\n", "\n"+indent)
	{
		key, keyErr := encodeYAML(&yaml.Node{Kind: yaml.MappingNode, Tag: mapTag, Content: []*yaml.Node{scalar(strTag, name), scalar(nullTag, "")}})
		if keyErr != nil {
			err = keyErr
			goto end
		}
		text = d.lines(strings.TrimRight(key, " \n") + "\n" + text)
	}
end:
	return text, err
}

// indentOf returns how far the file indents lists or maps under a key.
func indentOf(n *yaml.Node, texts ...string) (indent int) {
	pattern := childPattern
	if n.Kind == yaml.SequenceNode {
		pattern = dashPattern
	}
	indent = defaultIndent
	for _, text := range texts {
		m := pattern.FindStringSubmatch(text)
		if m != nil {
			indent = len(m[1])
			break
		}
	}
	return indent
}

// withoutComments copies a node without the comments that lie outside the
// lines being replaced, which would otherwise be written twice.
func withoutComments(n *yaml.Node, top bool) *yaml.Node {
	c := *n
	c.FootComment = ""
	if top {
		c.HeadComment = ""
	}
	if c.Kind == yaml.AliasNode {
		return &c
	}
	c.Content = nil
	for _, child := range n.Content {
		c.Content = append(c.Content, withoutComments(child, false))
	}
	return &c
}

func encodeYAML(n *yaml.Node) (text string, err error) {
	var buf bytes.Buffer

	n, restore := hideAstral(n)
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(defaultIndent)
	err = enc.Encode(n)
	if err != nil {
		err = NewErr(ErrRendering, "format", YAML, err)
		goto end
	}
	err = enc.Close()
	if err != nil {
		err = NewErr(ErrRendering, "format", YAML, err)
		goto end
	}
	text = restore.Replace(buf.String())
end:
	return text, err
}

// hideAstral swaps characters beyond U+FFFF, such as emoji, for private ones
// while the encoder runs, because it would write them as \U escapes.
func hideAstral(n *yaml.Node) (_ *yaml.Node, restore *strings.Replacer) {
	var all strings.Builder
	var hide, show []string

	collectText(n, &all)
	stand := '\ue000'
	for _, r := range all.String() {
		if r <= 0xffff || strings.Contains(strings.Join(show, ""), string(r)) {
			continue
		}
		for strings.ContainsRune(all.String(), stand) {
			stand++
		}
		hide = append(hide, string(r), string(stand))
		show = append(show, string(stand), string(r))
		stand++
	}
	if len(hide) > 0 {
		n = mapText(n, strings.NewReplacer(hide...))
	}
	return n, strings.NewReplacer(show...)
}

func collectText(n *yaml.Node, sb *strings.Builder) {
	sb.WriteString(n.Value + n.HeadComment + n.LineComment)
	for _, child := range n.Content {
		collectText(child, sb)
	}
}

func mapText(n *yaml.Node, r *strings.Replacer) *yaml.Node {
	c := *n
	c.Value, c.HeadComment, c.LineComment = r.Replace(n.Value), r.Replace(n.HeadComment), r.Replace(n.LineComment)
	c.Content = nil
	for _, child := range n.Content {
		c.Content = append(c.Content, mapText(child, r))
	}
	return &c
}
