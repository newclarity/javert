// Package frontmatter reads the front matter of a Hugo content file, in YAML,
// TOML or JSON, and edits one key at a time. An edit rewrites only the lines
// of the key it is for; every other byte of the file, comments and quoting
// included, stays as it was.
package frontmatter

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Format is the language the front matter is written in.
type Format string

const (
	None Format = ""
	YAML Format = "yaml"
	TOML Format = "toml"
	JSON Format = "json"
)

const (
	yamlFence = "---"
	tomlFence = "+++"
	bom       = "\ufeff"
)

// Doc is a content file split into its front matter and its body.
type Doc struct {
	format Format
	head   string // everything up to and including the opening fence line
	text   string // the front matter, without its fences
	tail   string // the closing fence line
	body   string
	eol    string
	fields []field
	syntax syntax
}

// field is one top-level key.
type field struct {
	name string
	node *yaml.Node
	// spans holds the key's whole lines, or for JSON its member. TOML can
	// spread one key over several places.
	spans []span
	// val holds just the value, where the format allows replacing it alone.
	val span
	// table is true for a TOML key written as a [table].
	table bool
}

type span struct {
	start, end int
}

// syntax is what differs between the formats.
type syntax interface {
	// index finds the top-level keys in d.text.
	index(d *Doc) (fields []field, err error)
	// replace returns d.text with f holding n.
	replace(d *Doc, f field, n *yaml.Node) (text string, err error)
	// insert returns d.text with a new key holding n.
	insert(d *Doc, name string, n *yaml.Node) (text string, err error)
	// remove returns d.text without f.
	remove(d *Doc, f field) (text string)
}

// placement is the order common keys usually come in. It decides where a
// key goes that is new to a file; other keys go last.
var placement = []string{"title", "linktitle", "date", "lastmod", "publishdate", "expirydate",
	"draft", "archived", "description", "summary", "slug", "url", "aliases"}

// dateKeys are the keys Hugo reads as dates.
var dateKeys = []string{"date", "lastmod", "publishdate", "expirydate"}

var keyPattern = regexp.MustCompile(`^[^\s\x00-\x1f"'\[\]{}#&*!|>%@,:][^\x00-\x1f"':#]*$`)

// Parse reads a content file. A file without front matter is all body.
func Parse(src []byte) (d *Doc, err error) {
	var fence, line string

	d = &Doc{eol: "\n"}
	text := string(src)
	rest := strings.TrimLeft(strings.TrimPrefix(text, bom), " \t\r\n")
	start := len(text) - len(rest)
	switch {
	case strings.HasPrefix(rest, yamlFence):
		d.format, d.syntax, fence = YAML, yamlSyntax{}, yamlFence
	case strings.HasPrefix(rest, tomlFence):
		d.format, d.syntax, fence = TOML, tomlSyntax{}, tomlFence
	case strings.HasPrefix(rest, "{") && !strings.HasPrefix(rest, "{{"):
		d.format, d.syntax = JSON, jsonSyntax{}
	case strings.HasPrefix(rest, "#+"):
		err = NewErr(ErrOrgMode)
		goto end
	}
	if strings.Contains(firstLine(rest), "\r\n") {
		d.eol = "\r\n"
	}
	if d.format == None {
		d.body = text
		goto end
	}
	if d.format == JSON {
		d.head = text[:start]
		err = d.splitJSON(rest)
		if err != nil {
			goto end
		}
		err = d.reindex()
		goto end
	}
	line = firstLine(rest)
	if strings.TrimSpace(line) != fence {
		// Such as a horizontal rule of four dashes.
		d.format, d.syntax, d.body = None, nil, text
		goto end
	}
	d.head = text[:start+len(line)]
	rest = rest[len(line):]
	for {
		if rest == "" {
			err = NewErr(ErrUnterminated, "fence", fence)
			goto end
		}
		line = firstLine(rest)
		rest = rest[len(line):]
		if strings.HasPrefix(line, fence) && strings.TrimSpace(line) == fence {
			d.tail = line
			break
		}
		d.text += line
	}
	d.body = rest
	err = d.reindex()
end:
	return d, err
}

// firstLine returns s up to and including its first line break.
func firstLine(s string) string {
	i := strings.IndexByte(s, '\n')
	if i < 0 {
		return s
	}
	return s[:i+1]
}

// Bytes returns the whole file.
func (d *Doc) Bytes() []byte {
	return []byte(d.head + d.text + d.tail + d.body)
}

// Format returns the language of the front matter.
func (d *Doc) Format() Format {
	return d.format
}

// Body returns everything after the front matter.
func (d *Doc) Body() string {
	return d.body
}

// SetBody replaces everything after the front matter.
func (d *Doc) SetBody(body string) {
	if d.format != None && body != "" && !strings.HasSuffix(d.head+d.text+d.tail, "\n") {
		d.tail += d.eol
	}
	d.body = body
}

// Keys returns the top-level keys in file order, as written.
func (d *Doc) Keys() (keys []string) {
	for _, f := range d.fields {
		keys = append(keys, f.name)
	}
	return keys
}

// Get returns a key's value. Hugo ignores the case of keys, and so does Get.
func (d *Doc) Get(key string) (v Value) {
	var err error

	f, ok := d.find(key)
	if !ok {
		goto end
	}
	// index has already converted every value once, so this cannot fail.
	v, err = toValue(f.node)
	if err != nil {
		v = Absent
	}
end:
	return v
}

func (d *Doc) find(key string) (f field, ok bool) {
	i := slices.IndexFunc(d.fields, func(f field) bool {
		return strings.EqualFold(f.name, key)
	})
	if i >= 0 {
		f, ok = d.fields[i], true
	}
	return f, ok
}

// Set gives a key a value, or removes the key if the value is Absent. If the
// edit would change anything else, Set returns ErrUnsafeEdit and leaves the
// document alone.
func (d *Doc) Set(key string, v Value) (err error) {
	var n *yaml.Node
	var text string

	before := *d
	f, exists := d.find(key)
	switch {
	case d.Get(key).Equal(v):
		goto end
	case !v.Valid():
		err = NewErr(ErrInvalidValue)
		goto end
	case v == Absent:
		text = d.syntax.remove(d, f)
	case exists:
		n, err = toNode(string(v))
		if err != nil {
			goto end
		}
		text, err = d.syntax.replace(d, f, restyle(f.node, n))
	default:
		if !keyPattern.MatchString(key) {
			err = NewErr(ErrInvalidKey)
			goto end
		}
		n, err = toNode(string(v))
		if err != nil {
			goto end
		}
		if n.Tag == strTag && isDateKey(key) && isDate(n.Value) {
			n.Tag = timeTag
		}
		if d.format == None {
			d.begin()
		}
		text, err = d.syntax.insert(d, key, n)
	}
	if err != nil {
		goto end
	}
	d.text = text
	err = d.reindex()
	if err != nil {
		err = NewErr(ErrUnsafeEdit, err)
		goto end
	}
	err = d.verify(before, key, v)
end:
	if err != nil {
		*d = before
		err = WithErr(err, "key", key)
	}
	return err
}

// begin gives a file without front matter an empty YAML block.
func (d *Doc) begin() {
	d.format, d.syntax = YAML, yamlSyntax{}
	d.head = yamlFence + d.eol
	if strings.HasPrefix(d.body, bom) {
		d.head = bom + d.head
		d.body = strings.TrimPrefix(d.body, bom)
	}
	d.tail = yamlFence + d.eol
}

// verify checks that key now holds v and that no other key changed.
func (d *Doc) verify(before Doc, key string, v Value) (err error) {
	if !d.Get(key).Equal(v) {
		err = NewErr(ErrUnsafeEdit, "want", string(v), "got", string(d.Get(key)))
		goto end
	}
	for _, name := range slices.Concat(before.Keys(), d.Keys()) {
		if !strings.EqualFold(name, key) && !d.Get(name).Equal(before.Get(name)) {
			err = NewErr(ErrUnsafeEdit, "other_key", name)
			goto end
		}
	}
end:
	return err
}

func (d *Doc) reindex() (err error) {
	var fields []field

	seen := map[string]bool{}
	fields, err = d.syntax.index(d)
	if err != nil {
		goto end
	}
	for _, f := range fields {
		if seen[strings.ToLower(f.name)] {
			err = NewErr(ErrDuplicateKey, "key", f.name)
			goto end
		}
		seen[strings.ToLower(f.name)] = true
		_, err = toValue(f.node)
		if err != nil {
			goto end
		}
	}
	d.fields = fields
end:
	return err
}

// neighbor finds the existing key a new one goes next to: after the nearest
// one that placement puts before it, else before the nearest it puts after.
func (d *Doc) neighbor(name string) (f field, after, ok bool) {
	pos := slices.Index(placement, strings.ToLower(name))
	if pos < 0 {
		goto end
	}
	for i := pos - 1; i >= 0; i-- {
		f, ok = d.find(placement[i])
		if ok {
			after = true
			goto end
		}
	}
	for _, next := range placement[pos+1:] {
		f, ok = d.find(next)
		if ok {
			goto end
		}
	}
end:
	return f, after, ok
}

func isDateKey(key string) bool {
	return slices.Contains(dateKeys, strings.ToLower(key))
}

// isDate reports whether every format can hold s as a date.
func isDate(s string) (ok bool) {
	for _, layout := range []string{time.RFC3339Nano, time.DateOnly} {
		_, err := time.Parse(layout, s)
		if err == nil {
			ok = true
			break
		}
	}
	return ok
}

// lineSpan returns the whole lines from the one holding start to the one
// holding end, which is one past the last byte wanted.
func lineSpan(text string, start, end int) span {
	start = strings.LastIndexByte(text[:start], '\n') + 1
	return span{start: start, end: lineEnd(text, end)}
}

// lineEnd returns the offset just past the line break that follows pos.
func lineEnd(text string, pos int) int {
	i := strings.IndexByte(text[pos:], '\n')
	if i < 0 {
		return len(text)
	}
	return pos + i + 1
}

// splice returns text with s replaced by with.
func splice(text string, s span, with string) string {
	return text[:s.start] + with + text[s.end:]
}

// cut returns text without any of spans.
func cut(text string, spans []span) string {
	spans = slices.Clone(spans)
	slices.SortFunc(spans, func(a, b span) int {
		return cmp.Compare(b.start, a.start)
	})
	for _, s := range spans {
		text = splice(text, s, "")
	}
	return text
}

// lines joins rendered lines with the file's own line breaks.
func (d *Doc) lines(rendered string) string {
	rendered = strings.TrimSuffix(rendered, "\n") + "\n"
	if d.eol != "\n" {
		rendered = strings.ReplaceAll(rendered, "\n", d.eol)
	}
	return rendered
}
