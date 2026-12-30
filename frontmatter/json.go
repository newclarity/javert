package frontmatter

import (
	"encoding/json"
	"strings"

	"gopkg.in/yaml.v3"
)

type jsonSyntax struct{}

var _ syntax = jsonSyntax{}

// splitJSON finds where the JSON object at the start of rest ends.
func (d *Doc) splitJSON(rest string) (err error) {
	var raw json.RawMessage
	var end int

	dec := json.NewDecoder(strings.NewReader(rest))
	err = dec.Decode(&raw)
	if err != nil {
		err = NewErr(ErrInvalid, "format", JSON, err)
		goto end
	}
	end = int(dec.InputOffset())
	d.text = rest[:end]
	d.tail = firstLine(rest[end:])
	if strings.TrimSpace(d.tail) != "" {
		d.tail = ""
	}
	d.body = rest[end+len(d.tail):]
end:
	return err
}

func (jsonSyntax) index(d *Doc) (fields []field, err error) {
	var tok json.Token
	var raw json.RawMessage
	var n *yaml.Node

	dec := json.NewDecoder(strings.NewReader(d.text))
	_, err = dec.Token()
	for err == nil && dec.More() {
		start := int(dec.InputOffset())
		start += strings.IndexByte(d.text[start:], '"')
		tok, err = dec.Token()
		if err != nil {
			break
		}
		err = dec.Decode(&raw)
		if err != nil {
			break
		}
		end := int(dec.InputOffset())
		n, err = toNode(string(raw))
		if err != nil {
			break
		}
		name, _ := tok.(string)
		fields = append(fields, field{
			name:  name,
			node:  n,
			spans: []span{{start, end}},
			val:   span{end - len(raw), end},
		})
	}
	if err != nil {
		err = NewErr(ErrInvalid, "format", JSON, err)
	}
	return fields, err
}

func (s jsonSyntax) replace(d *Doc, f field, n *yaml.Node) (text string, err error) {
	var rendered string

	rendered, err = s.render(d, n, d.text[f.val.start:f.val.end])
	if err != nil {
		goto end
	}
	text = splice(d.text, f.val, rendered)
end:
	return text, err
}

func (s jsonSyntax) insert(d *Doc, name string, n *yaml.Node) (text string, err error) {
	var value, member, gap, colon string
	var first field

	value, err = s.render(d, n, "")
	if err != nil {
		goto end
	}
	if len(d.fields) == 0 {
		text = "{" + d.eol + "  " + quoteJSON(name) + ": " + value + d.eol + "}"
		goto end
	}
	// Copy the spacing of the first member.
	first = d.fields[0]
	gap = d.text[strings.IndexByte(d.text, '{')+1 : first.spans[0].start]
	colon = d.text[first.spans[0].start:first.val.start]
	colon = colon[strings.LastIndexByte(colon, '"')+1:]
	member = quoteJSON(name) + colon + value
	{
		f, after, ok := d.neighbor(name)
		if ok && !after {
			at := f.spans[0].start
			text = splice(d.text, span{at, at}, member+","+gap)
			goto end
		}
		if !ok {
			f = d.fields[len(d.fields)-1]
		}
		at := f.spans[0].end
		text = splice(d.text, span{at, at}, ","+gap+member)
	}
end:
	return text, err
}

func (jsonSyntax) remove(d *Doc, f field) string {
	s := f.spans[0]
	for i := range d.fields {
		if d.fields[i].name != f.name {
			continue
		}
		switch {
		case i > 0:
			s.start = d.fields[i-1].spans[0].end
		case len(d.fields) > 1:
			s.end = d.fields[1].spans[0].start
		}
	}
	return splice(d.text, s, "")
}

// render writes a value over several lines if the one it replaces was.
func (jsonSyntax) render(d *Doc, n *yaml.Node, old string) (text string, err error) {
	var v Value
	var items []Value
	var isList bool
	var data []byte
	var line, indent, step string
	var parts []string

	v, err = toValue(n)
	if err != nil {
		goto end
	}
	text = string(v)
	if strings.Contains(old, "\n") {
		// The closing bracket's indentation is the member's own.
		line = old[strings.LastIndexByte(old, '\n')+1:]
		indent = line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		line = old[strings.IndexByte(old, '\n')+1:]
		step = strings.TrimPrefix(line[:len(line)-len(strings.TrimLeft(line, " \t"))], indent)
		data, err = json.MarshalIndent(json.RawMessage(text), indent, step)
		if err != nil {
			err = NewErr(ErrRendering, "format", JSON, err)
			goto end
		}
		text = strings.ReplaceAll(string(data), "\n", d.eol)
		goto end
	}
	items, isList = v.Items()
	if isList && (old == "" || strings.Contains(old, ", ") || !strings.Contains(old, ",")) {
		for _, item := range items {
			parts = append(parts, string(item))
		}
		text = "[" + strings.Join(parts, ", ") + "]"
	}
end:
	return text, err
}
