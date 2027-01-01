// Package datafile finds and changes texts in a site's data files, and leaves
// everything else in them as it is, comments and layout included.
package datafile

import (
	"bytes"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

var (
	ErrUnreadable = errors.New("the data file cannot be read")
	ErrNotThere   = errors.New("the data file has nothing at that key")
	// ErrUnsure means that the change cannot be made without the risk of
	// changing something else.
	ErrUnsure = errors.New("the data file has the term in a way that cannot be changed safely")
)

// anyKey stands for every item of a list, or every value of a map.
const anyKey = "*"

// CanChange reports whether files with this name can be changed.
func CanChange(name string) bool {
	return slices.Contains([]string{".yaml", ".yml", ".json"}, strings.ToLower(path.Ext(name)))
}

// Entry is what to write for a term: its slug or name, and, in a map that has
// the names as its values, the name.
type Entry struct {
	Text, Value string
}

// Change is what becomes of a term in a file.
type Change struct {
	// Key leads to the place, as in site.menu or authors.*.topic. What is there
	// is a list of terms, a map with terms as its keys, or one term. It is ""
	// for the whole file.
	Key string
	// Is reports whether a text is the term.
	Is func(text string) bool
	// Same reports whether two texts are one term.
	Same func(a, b string) bool
	// Into are the ones to put in its place. Those that are there already are
	// not added.
	Into []Entry
	// Values reports whether the values of a map are names.
	Values bool
}

// splice puts a text in the place of part of another one.
type splice struct {
	start, end int
	text       string
}

// file is a file that was read.
type file struct {
	src  string
	root *yaml.Node
	// lines has the offset at which each line starts.
	lines []int
	// flat has all nodes in order.
	flat []*yaml.Node
}

func read(src []byte) (f *file, err error) {
	var doc yaml.Node

	f = &file{src: string(src), lines: []int{0}, root: &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null"}}
	err = yaml.Unmarshal(src, &doc)
	if err != nil {
		err = NewErr(ErrUnreadable, err)
		goto end
	}
	if len(doc.Content) > 0 {
		f.root = doc.Content[0]
	}
	for i, c := range f.src {
		if c == '\n' {
			f.lines = append(f.lines, i+1)
		}
	}
	f.flat = flatten(f.root, nil)
end:
	return f, err
}

func flatten(n *yaml.Node, list []*yaml.Node) []*yaml.Node {
	list = append(list, n)
	for _, c := range n.Content {
		list = flatten(c, list)
	}
	return list
}

// Apply makes a change, and returns the file as it is after it.
func Apply(src []byte, c Change) (changed []byte, err error) {
	var f, again *file
	var places []*yaml.Node
	var splices, more []splice

	changed = src
	f, err = read(src)
	if err != nil {
		goto end
	}
	places = find([]*yaml.Node{f.root}, c.Key)
	if len(places) == 0 {
		err = NewErr(ErrNotThere, "key", c.Key)
		goto end
	}
	for _, place := range places {
		more, err = f.change(place, c)
		if err != nil {
			goto end
		}
		splices = append(splices, more...)
	}
	if len(splices) == 0 {
		goto end
	}
	slices.SortStableFunc(splices, func(a, b splice) int { return b.start - a.start })
	{
		text := f.src
		for _, s := range splices {
			text = text[:s.start] + s.text + text[s.end:]
		}
		// The nodes have the change too, so the text must give the same ones.
		again, err = read([]byte(text))
		if err != nil || meaning(again.root) != meaning(f.root) {
			err = NewErr(ErrUnsure, "key", c.Key)
			goto end
		}
		changed = []byte(text)
	}
end:
	return changed, err
}

// meaning is the same for nodes that hold the same. A list that lost its last
// item can be nothing at all.
func meaning(n *yaml.Node) string {
	var sb strings.Builder
	var write func(n *yaml.Node)

	write = func(n *yaml.Node) {
		if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" || n.Kind != yaml.ScalarNode && n.Kind != yaml.AliasNode && len(n.Content) == 0 {
			sb.WriteString("~;")
			return
		}
		sb.WriteString(string(rune('0'+n.Kind)) + n.ShortTag() + n.Anchor + quote(n.Value) + "(")
		for _, c := range n.Content {
			write(c)
		}
		sb.WriteString(")")
	}
	write(n)
	return sb.String()
}

// find returns the nodes that a key leads to.
func find(from []*yaml.Node, key string) (found []*yaml.Node) {
	found = from
	if key == "" {
		return found
	}
	for part := range strings.SplitSeq(key, ".") {
		var next []*yaml.Node
		for _, n := range found {
			switch {
			case n.Kind == yaml.SequenceNode && part == anyKey:
				next = append(next, n.Content...)
			case n.Kind == yaml.MappingNode:
				for i := 0; i+1 < len(n.Content); i += 2 {
					if part == anyKey || n.Content[i].Value == part {
						next = append(next, n.Content[i+1])
					}
				}
			}
		}
		found = next
	}
	return found
}

// change works out the splices for one place, and changes its nodes alike.
func (f *file) change(place *yaml.Node, c Change) (splices []splice, err error) {
	var step = 1
	var added []Entry
	var i int
	var s splice

	isTerm := func(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.ShortTag() != "!!null" && c.Is(n.Value) }
	if place.Kind == yaml.ScalarNode {
		if !isTerm(place) {
			goto end
		}
		if len(c.Into) != 1 {
			err = NewErr(ErrUnsure, "key", c.Key, "line", place.Line)
			goto end
		}
		splices, err = f.replace(place, c.Into[0].Text)
		goto end
	}
	if place.Kind == yaml.MappingNode {
		step = 2
	}
	for i = 0; i < len(place.Content) && !isTerm(place.Content[i]); i += step {
	}
	if i >= len(place.Content) {
		goto end
	}
	for _, e := range c.Into {
		there := false
		for n := 0; n < len(place.Content); n += step {
			there = there || n != i && place.Content[n].Kind == yaml.ScalarNode && c.Same(place.Content[n].Value, e.Text)
		}
		if !there {
			added = append(added, e)
		}
	}
	switch len(added) {
	case 0:
		s, err = f.remove(place, i, step)
		if err != nil {
			goto end
		}
		splices = []splice{s}
		place.Content = slices.Delete(place.Content, i, i+step)
	default:
		splices, err = f.fill(place, i, step, added, c.Values)
	}
end:
	return splices, err
}

// replace changes one text where it is.
func (f *file) replace(n *yaml.Node, text string) (splices []splice, err error) {
	var start, end int

	if n.Value == text {
		goto end
	}
	start, end, err = f.scalar(n)
	if err != nil {
		goto end
	}
	splices = []splice{{start, end, f.write(n, text)}}
	n.Value = text
	n.Tag = "!!str"
end:
	return splices, err
}

// fill puts one or more entries in the place of one.
func (f *file) fill(place *yaml.Node, i, step int, entries []Entry, values bool) (splices []splice, err error) {
	var start, end, keyStart, keyEnd int
	var more []splice
	var whole, between string
	var filled []*yaml.Node

	key := place.Content[i]
	if len(entries) == 1 {
		splices, err = f.replace(key, entries[0].Text)
		if err == nil && step == 2 && values && place.Content[i+1].Kind == yaml.ScalarNode {
			more, err = f.replace(place.Content[i+1], entries[0].Value)
			splices = append(splices, more...)
		}
		goto end
	}
	keyStart, keyEnd, err = f.scalar(key)
	if err != nil {
		goto end
	}
	start, end, err = f.extent(place, i, step)
	if err != nil {
		goto end
	}
	between = f.between(place, i, step)
	for n, e := range entries {
		rest := f.src[keyEnd:end]
		k := *key
		k.Value, k.Tag = e.Text, "!!str"
		filled = append(filled, &k)
		if step == 2 {
			v := *place.Content[i+1]
			if values && v.Kind == yaml.ScalarNode {
				valueStart, valueEnd, scalarErr := f.scalar(&v)
				if scalarErr != nil {
					err = scalarErr
					goto end
				}
				rest = f.src[keyEnd:valueStart] + f.write(&v, e.Value) + f.src[valueEnd:end]
				v.Value, v.Tag = e.Value, "!!str"
			}
			filled = append(filled, &v)
		}
		if n > 0 {
			whole += between
		}
		whole += f.src[start:keyStart] + f.write(key, e.Text) + rest
	}
	splices = []splice{{start, end, whole}}
	place.Content = slices.Concat(place.Content[:i], filled, place.Content[i+step:])
end:
	return splices, err
}

func isFlow(n *yaml.Node) bool { return n.Style&yaml.FlowStyle != 0 }

// extent returns where an entry of a list or map starts and ends. In a block it
// has whole lines, without the end of the last one.
func (f *file) extent(place *yaml.Node, i, step int) (start, end int, err error) {
	var last = place.Content[i+step-1]

	start = f.offset(place.Content[i])
	if isFlow(place) {
		switch {
		case last.Kind == yaml.ScalarNode:
			_, end, err = f.scalar(last)
		default:
			end, err = f.closing(f.offset(last))
		}
		goto end
	}
	start = f.lines[place.Content[i].Line-1]
	end = len(f.src)
	{
		next := slices.Index(f.flat, last) + len(flatten(last, nil))
		if next < len(f.flat) {
			end = f.lines[f.flat[next].Line-1]
		}
	}
	for end > start {
		line := strings.LastIndexByte(strings.TrimSuffix(f.src[start:end], "\n"), '\n') + 1 + start
		text := strings.TrimSpace(f.src[line:end])
		if text != "" && !strings.HasPrefix(text, "#") && text != "..." || line == start {
			break
		}
		end = line
	}
	end = start + len(strings.TrimRight(f.src[start:end], "\r\n"))
end:
	return start, end, err
}

// between returns what separates two entries.
func (f *file) between(place *yaml.Node, i, step int) (text string) {
	text = ", "
	if !isFlow(place) {
		text = f.lineEnd()
		goto end
	}
	for _, n := range []int{i, i - step} {
		if n < 0 || n+step >= len(place.Content) {
			continue
		}
		_, before, err := f.extent(place, n, step)
		if err == nil {
			text = f.src[before:f.offset(place.Content[n+step])]
			break
		}
	}
end:
	return text
}

func (f *file) lineEnd() (text string) {
	text = "\n"
	if strings.Contains(f.src, "\r\n") {
		text = "\r\n"
	}
	return text
}

// remove takes an entry out, with the comma or line end that goes with it.
func (f *file) remove(place *yaml.Node, i, step int) (s splice, err error) {
	s.start, s.end, err = f.extent(place, i, step)
	if err != nil {
		goto end
	}
	switch {
	case !isFlow(place):
		rest := f.src[s.end:]
		s.end += len(rest) - len(strings.TrimPrefix(strings.TrimPrefix(rest, "\r"), "\n"))
	case i+step < len(place.Content):
		s.end = f.offset(place.Content[i+step])
	case i > 0:
		_, s.start, err = f.extent(place, i-step, step)
	}
end:
	return s, err
}

// offset returns where a node starts.
func (f *file) offset(n *yaml.Node) (at int) {
	at = f.lines[n.Line-1]
	for range n.Column - 1 {
		_, size := utf8.DecodeRuneInString(f.src[at:])
		at += size
	}
	return at
}

// scalar returns where a text starts and ends, with its quotes.
func (f *file) scalar(n *yaml.Node) (start, end int, err error) {
	var ok bool

	start = f.offset(n)
	rest := f.src[start:]
	switch {
	case n.Style&yaml.DoubleQuotedStyle != 0 && strings.HasPrefix(rest, `"`):
		end, ok = start+quotedLen(rest), true
	case n.Style&yaml.SingleQuotedStyle != 0 && strings.HasPrefix(rest, `'`):
		end, ok = start+quotedLen(rest), true
	case n.Style&^yaml.TaggedStyle == 0 && n.Value != "" && strings.HasPrefix(rest, n.Value):
		end, ok = start+len(n.Value), true
	}
	if !ok {
		err = NewErr(ErrUnsure, "line", n.Line)
	}
	return start, end, err
}

// quotedLen returns the length of the quoted text that s starts with.
func quotedLen(s string) (n int) {
	for n = 1; n < len(s); n++ {
		switch {
		case s[0] == '"' && s[n] == '\\':
			n++
		case s[n] == s[0] && s[0] == '\'' && strings.HasPrefix(s[n+1:], "'"):
			n++
		case s[n] == s[0]:
			return n + 1
		}
	}
	return len(s)
}

// closing returns where the list or map in brackets ends that starts at a place.
func (f *file) closing(start int) (end int, err error) {
	var depth int

	for end = start; end < len(f.src); end++ {
		switch f.src[end] {
		case '"', '\'':
			end += quotedLen(f.src[end:]) - 1
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		}
		if depth <= 0 {
			break
		}
	}
	end++
	if depth != 0 || end-start < 2 {
		err = NewErr(ErrUnsure)
	}
	return end, err
}

// write returns a text in the quotes that another one has.
func (f *file) write(like *yaml.Node, text string) (written string) {
	var plain []byte
	var err error

	switch {
	case like.Style&yaml.DoubleQuotedStyle != 0:
		written = quote(text)
	case like.Style&yaml.SingleQuotedStyle != 0:
		written = "'" + strings.ReplaceAll(text, "'", "''") + "'"
	default:
		plain, err = yaml.Marshal(text)
		written = strings.TrimSuffix(string(plain), "\n")
		if err != nil || written != text || strings.ContainsAny(text, ",[]{}") {
			written = quote(text)
		}
	}
	return written
}

func quote(text string) string {
	var out bytes.Buffer

	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	err := enc.Encode(text)
	if err != nil {
		// A text always can be written.
		panic(err)
	}
	return strings.TrimSuffix(out.String(), "\n")
}
