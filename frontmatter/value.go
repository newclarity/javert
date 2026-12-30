package frontmatter

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	strTag   = "!!str"
	intTag   = "!!int"
	floatTag = "!!float"
	boolTag  = "!!bool"
	nullTag  = "!!null"
	timeTag  = "!!timestamp"
	seqTag   = "!!seq"
	mapTag   = "!!map"
	mergeTag = "!!merge"
)

const (
	maxDepth = 100
	maxNodes = 1_000_000
)

// Value is a front matter value as JSON text, whatever format the file uses.
// Dates are JSON strings. The empty Value means the key is absent.
type Value string

// Absent is the Value of a key that is not there.
const Absent Value = ""

// StringValue returns the Value of a string.
func StringValue(s string) Value {
	return Value(quoteJSON(s))
}

// ListValue returns the Value of a list of strings.
func ListValue(items []string) Value {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = quoteJSON(s)
	}
	return Value("[" + strings.Join(quoted, ",") + "]")
}

// Canonical returns v in the one form that equal values share: no optional
// whitespace, and map keys sorted. Text that is not JSON is returned as is.
func (v Value) Canonical() Value {
	var data []byte
	var parsed any
	var err error

	if v == Absent {
		goto end
	}
	parsed, err = parseAny(string(v))
	if err != nil {
		goto end
	}
	data, err = marshal(parsed)
	if err != nil {
		goto end
	}
	v = Value(data)
end:
	return v
}

// Equal reports whether v and other hold the same value.
func (v Value) Equal(other Value) bool {
	return v == other || v.Canonical() == other.Canonical()
}

// Items returns the values in a list; ok is false when v is not a list. An
// absent value is an empty list.
func (v Value) Items() (items []Value, ok bool) {
	var raw []json.RawMessage
	var err error

	if v == Absent {
		ok = true
		goto end
	}
	if !strings.HasPrefix(strings.TrimSpace(string(v)), "[") {
		goto end
	}
	err = json.Unmarshal([]byte(v), &raw)
	if err != nil {
		goto end
	}
	ok = true
	for _, item := range raw {
		items = append(items, Value(item))
	}
end:
	return items, ok
}

// Text returns a scalar as plain text: a string without its quotes, or a
// number or boolean as written. ok is false for null, lists and maps.
func (v Value) Text() (text string, ok bool) {
	var parsed any
	var err error

	parsed, err = parseAny(string(v))
	if err != nil {
		goto end
	}
	switch t := parsed.(type) {
	case string:
		text, ok = t, true
	case json.Number:
		text, ok = t.String(), true
	case bool:
		text, ok = strconv.FormatBool(t), true
	}
end:
	return text, ok
}

// Texts returns a list of scalars, or a lone scalar, as plain text. ok is
// false when v holds anything else. An absent value is an empty list.
func (v Value) Texts() (texts []string, ok bool) {
	var items []Value
	var text string

	items, ok = v.Items()
	if !ok {
		text, ok = v.Text()
		if ok {
			texts = []string{text}
		}
		goto end
	}
	for _, item := range items {
		text, ok = item.Text()
		if !ok {
			texts = nil
			goto end
		}
		texts = append(texts, text)
	}
end:
	return texts, ok
}

// Valid reports whether v is absent or valid JSON.
func (v Value) Valid() bool {
	return v == Absent || json.Valid([]byte(v))
}

func parseAny(text string) (parsed any, err error) {
	var dec *json.Decoder

	if !json.Valid([]byte(text)) {
		err = NewErr(ErrInvalidValue, "value", text)
		goto end
	}
	dec = json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	err = dec.Decode(&parsed)
end:
	return parsed, err
}

func marshal(v any) (_ []byte, err error) {
	var buf bytes.Buffer

	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err = enc.Encode(v)
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), err
}

// quoteJSON quotes s. Marshalling a string cannot fail.
func quoteJSON(s string) string {
	data, err := marshal(s)
	if err != nil {
		panic(err)
	}
	return string(data)
}

// jsonWriter turns a node into JSON text.
type jsonWriter struct {
	sb    strings.Builder
	nodes int
}

// toValue returns the node as a Value.
func toValue(n *yaml.Node) (v Value, err error) {
	w := &jsonWriter{}
	err = w.write(n, 0)
	if err != nil {
		goto end
	}
	v = Value(w.sb.String())
end:
	return v, err
}

func (w *jsonWriter) write(n *yaml.Node, depth int) (err error) {
	var pairs [][2]*yaml.Node

	w.nodes++
	if depth > maxDepth || w.nodes > maxNodes {
		err = NewErr(ErrTooComplex, "line", n.Line)
		goto end
	}
	switch n.Kind {
	case yaml.AliasNode:
		err = w.write(n.Alias, depth+1)
	case yaml.SequenceNode:
		w.sb.WriteByte('[')
		for i, item := range n.Content {
			if i > 0 {
				w.sb.WriteByte(',')
			}
			err = w.write(item, depth+1)
			if err != nil {
				goto end
			}
		}
		w.sb.WriteByte(']')
	case yaml.MappingNode:
		pairs, err = mapPairs(n, depth)
		if err != nil {
			goto end
		}
		w.sb.WriteByte('{')
		for i, pair := range pairs {
			if i > 0 {
				w.sb.WriteByte(',')
			}
			w.sb.WriteString(quoteJSON(pair[0].Value))
			w.sb.WriteByte(':')
			err = w.write(pair[1], depth+1)
			if err != nil {
				goto end
			}
		}
		w.sb.WriteByte('}')
	default:
		w.sb.WriteString(scalarJSON(n))
	}
end:
	return err
}

// mapPairs returns a mapping's keys and values with YAML's `<<` merges
// carried out.
func mapPairs(n *yaml.Node, depth int) (pairs [][2]*yaml.Node, err error) {
	var merged [][2]*yaml.Node
	var sources []*yaml.Node

	if depth > maxDepth {
		err = NewErr(ErrTooComplex, "line", n.Line)
		goto end
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, val := n.Content[i], n.Content[i+1]
		if key.Kind == yaml.AliasNode {
			key = key.Alias
		}
		if key.Tag != mergeTag {
			pairs = append(pairs, [2]*yaml.Node{key, val})
			continue
		}
		val = resolve(val)
		if val.Kind == yaml.SequenceNode {
			sources = append(sources, val.Content...)
			continue
		}
		sources = append(sources, val)
	}
	for _, source := range sources {
		merged, err = mapPairs(resolve(source), depth+1)
		if err != nil {
			goto end
		}
		for _, pair := range merged {
			if !hasKey(pairs, pair[0].Value) {
				pairs = append(pairs, pair)
			}
		}
	}
end:
	return pairs, err
}

func hasKey(pairs [][2]*yaml.Node, name string) (found bool) {
	for _, pair := range pairs {
		if pair[0].Value == name {
			found = true
			break
		}
	}
	return found
}

func resolve(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

// scalarJSON returns a scalar as JSON. A number JSON cannot hold, such as
// infinity, becomes a string.
func scalarJSON(n *yaml.Node) (text string) {
	var i int64
	var f float64
	var err error

	plain := strings.ReplaceAll(n.Value, "_", "")
	text = quoteJSON(n.Value)
	switch n.ShortTag() {
	case nullTag:
		text = "null"
	case boolTag:
		text = strings.ToLower(n.Value)
	case intTag:
		i, err = strconv.ParseInt(plain, 0, 64)
		if err == nil {
			text = strconv.FormatInt(i, 10)
		}
	case floatTag:
		if json.Valid([]byte(plain)) {
			text = plain
			goto end
		}
		f, err = strconv.ParseFloat(plain, 64)
		if err == nil && !math.IsInf(f, 0) && !math.IsNaN(f) {
			text = strconv.FormatFloat(f, 'g', -1, 64)
		}
	}
end:
	return text
}

// toNode reads JSON text into a node, keeping the order of map keys.
func toNode(text string) (n *yaml.Node, err error) {
	var dec *json.Decoder

	if !json.Valid([]byte(text)) {
		err = NewErr(ErrInvalidValue, "value", text)
		goto end
	}
	dec = json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	n, err = decodeNode(dec)
end:
	return n, err
}

func decodeNode(dec *json.Decoder) (n *yaml.Node, err error) {
	var tok json.Token
	var child *yaml.Node

	tok, err = dec.Token()
	if err != nil {
		goto end
	}
	switch t := tok.(type) {
	case nil:
		n = scalar(nullTag, "null")
	case bool:
		n = scalar(boolTag, strconv.FormatBool(t))
	case string:
		n = scalar(strTag, t)
	case json.Number:
		n = scalar(intTag, t.String())
		if strings.ContainsAny(t.String(), ".eE") {
			n.Tag = floatTag
		}
	case json.Delim:
		n = &yaml.Node{Kind: yaml.SequenceNode, Tag: seqTag}
		if t == '{' {
			n = &yaml.Node{Kind: yaml.MappingNode, Tag: mapTag}
		}
		for dec.More() {
			child, err = decodeNode(dec)
			if err != nil {
				goto end
			}
			n.Content = append(n.Content, child)
		}
		// The closing bracket.
		_, err = dec.Token()
	}
end:
	return n, err
}

func scalar(tag, value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: value}
}

// restyle returns the new value written the way the old one was: a quoted
// string stays quoted, a date stays a date, and the parts of a list or map
// that did not change keep their own form and comments.
func restyle(old, val *yaml.Node) (n *yaml.Node) {
	n = val
	if old == nil {
		goto end
	}
	if sameValue(old, val) {
		n = old
		goto end
	}
	old = resolve(old)
	if old.Kind != val.Kind {
		goto end
	}
	n = &yaml.Node{Kind: val.Kind, Tag: val.Tag, Value: val.Value, LineComment: old.LineComment}
	switch val.Kind {
	case yaml.ScalarNode:
		if old.ShortTag() == timeTag && val.Tag == strTag && isDate(val.Value) {
			n.Tag = timeTag
		}
		if old.ShortTag() == n.Tag {
			n.Style = old.Style &^ yaml.TaggedStyle
		}
	case yaml.SequenceNode:
		n.Style = old.Style
		n.HeadComment = old.HeadComment
		n.Content = restyleItems(old.Content, val.Content)
	case yaml.MappingNode:
		n.Style = old.Style
		n.HeadComment = old.HeadComment
		for i := 0; i+1 < len(val.Content); i += 2 {
			key, prev := val.Content[i], (*yaml.Node)(nil)
			for j := 0; j+1 < len(old.Content); j += 2 {
				if old.Content[j].Value == key.Value {
					key, prev = old.Content[j], old.Content[j+1]
					break
				}
			}
			n.Content = append(n.Content, key, restyle(prev, val.Content[i+1]))
		}
	}
end:
	return n
}

// restyleItems matches new list items to old ones by value, and a new item
// that matches none to the style of the first old one.
func restyleItems(old, items []*yaml.Node) (out []*yaml.Node) {
	used := make([]bool, len(old))
	for _, item := range items {
		found := (*yaml.Node)(nil)
		for i, prev := range old {
			if !used[i] && sameValue(prev, item) {
				used[i] = true
				found = prev
				break
			}
		}
		if found == nil {
			found = item
			if len(old) > 0 && old[0].Kind == yaml.ScalarNode && item.Kind == yaml.ScalarNode && old[0].ShortTag() == item.Tag {
				found.Style = old[0].Style
			}
		}
		out = append(out, found)
	}
	return out
}

func sameValue(a, b *yaml.Node) (same bool) {
	var av, bv Value
	var err error

	av, err = toValue(a)
	if err != nil {
		goto end
	}
	bv, err = toValue(b)
	if err != nil {
		goto end
	}
	same = av.Equal(bv)
end:
	return same
}
