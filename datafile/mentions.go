package datafile

import (
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Lines returns the numbers of the lines on which one of the texts is a whole
// value or key. A file that is neither YAML nor JSON is searched as text, for
// what looks like one.
func Lines(name string, src []byte, texts []string) (lines []int) {
	var f *file
	var err error

	if CanChange(name) {
		f, err = read(src)
	}
	if f == nil || err != nil {
		lines = looksLike(string(src), texts)
		goto end
	}
	for _, n := range f.flat {
		if n.Kind == yaml.ScalarNode && slices.Contains(texts, n.Value) && !slices.Contains(lines, n.Line) {
			lines = append(lines, n.Line)
		}
	}
	slices.Sort(lines)
end:
	return lines
}

func looksLike(src string, texts []string) (lines []int) {
	var quoted []string

	for _, text := range texts {
		quoted = append(quoted, regexp.QuoteMeta(text))
	}
	pattern := regexp.MustCompile(`(^|["'\[.,;=\t])\s*(` + strings.Join(quoted, "|") + `)\s*(["'\].,;=:\t]|$)`)
	n := 0
	for line := range strings.Lines(src) {
		n++
		if pattern.MatchString(strings.TrimRight(line, "\r\n")) {
			lines = append(lines, n)
		}
	}
	return lines
}
