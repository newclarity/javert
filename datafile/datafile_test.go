package datafile

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func slug(s string) string { return strings.ReplaceAll(strings.ToLower(s), " ", "-") }

func to(key string, values bool, into ...Entry) Change {
	return Change{Key: key, Is: func(s string) bool { return slug(s) == "old" }, Same: func(a, b string) bool { return slug(a) == slug(b) }, Into: into, Values: values}
}

func TestApply(t *testing.T) {
	neu, other := Entry{"new", "New"}, Entry{"other", "Other"}
	for name, tt := range map[string]struct {
		src    string
		change Change
		want   string
		err    error
	}{
		"block list":                 {"# top\ncurrent:\n  - a   # first\n  - old # why\n  # about b\n  - b\n", to("current", false, neu), "# top\ncurrent:\n  - a   # first\n  - new # why\n  # about b\n  - b\n", nil},
		"removed from a block":       {"current:\n  - a\n  - old\n  # about b\n  - b\nx: 1\n", to("current", false), "current:\n  - a\n  # about b\n  - b\nx: 1\n", nil},
		"the last of a block":        {"current:\n  - a\n  - old\n\n# about x\nx: 1\n", to("current", false), "current:\n  - a\n\n# about x\nx: 1\n", nil},
		"the only one":               {"current:\n  - old\nx: 1\n", to("current", false), "current:\nx: 1\n", nil},
		"at the end, no line end":    {"- a\n- old", to("", false, neu, other), "- a\n- new\n- other", nil},
		"split in a block":           {"c:\n- a\n- old # why\n- b\n", to("c", false, neu, other), "c:\n- a\n- new # why\n- other # why\n- b\n", nil},
		"split, one is there":        {"c:\n- other\n- old\n", to("c", false, neu, other), "c:\n- other\n- new\n", nil},
		"merged":                     {"c: [new, 'old', b]\n", to("c", false, neu), "c: [new, b]\n", nil},
		"flow":                       {"c: [a, 'old', b]\n", to("c", false, Entry{Text: "it's"}), "c: [a, 'it''s', b]\n", nil},
		"flow, last":                 {"c: [a, \"old\"]\n", to("c", false), "c: [a]\n", nil},
		"flow, split":                {"c: [a, \"old\"]\n", to("c", false, neu, other), "c: [a, \"new\", \"other\"]\n", nil},
		"a name that needs quotes":   {"c: [a, Old]\n", to("c", false, Entry{Text: "C, D: E"}), "c: [a, \"C, D: E\"]\n", nil},
		"not a number":               {"c:\n- old\n", to("c", false, Entry{Text: "2024"}), "c:\n- \"2024\"\n", nil},
		"json":                       {"{\n \"c\": [\n  \"a\",\n  \"old\"\n ]\n}\n", to("c", false), "{\n \"c\": [\n  \"a\"\n ]\n}\n", nil},
		"json, split":                {"{\n \"c\": [\n  \"a\",\n  \"old\"\n ]\n}\n", to("c", false, neu, other), "{\n \"c\": [\n  \"a\",\n  \"new\",\n  \"other\"\n ]\n}\n", nil},
		"json map":                   {"{\n \"t\": {\n  \"a\": \"A\",\n  \"old\": \"Old\",\n  \"z\": \"é <b>\"\n }\n}\n", to("t", true, neu), "{\n \"t\": {\n  \"a\": \"A\",\n  \"new\": \"New\",\n  \"z\": \"é <b>\"\n }\n}\n", nil},
		"json map, split":            {"{\"t\": {\"old\": \"Old\", \"z\": {\"y\": [1, \"]\"]}}}", to("t", true, neu, other), "{\"t\": {\"new\": \"New\", \"other\": \"Other\", \"z\": {\"y\": [1, \"]\"]}}}", nil},
		"json map, removed":          {"{\"t\": {\"old\": {\"y\": [1, \"]\"]}, \"z\": 1}}", to("t", false), "{\"t\": {\"z\": 1}}", nil},
		"map of maps":                {"a:\n  n: 1\nold:\n  # inside\n  n: 2\n\n# about b\nb:\n  n: 3\n", to("", false, neu), "a:\n  n: 1\nnew:\n  # inside\n  n: 2\n\n# about b\nb:\n  n: 3\n", nil},
		"map of maps, removed":       {"a:\n  n: 1\nold:\n  # inside\n  n: 2\n\n# about b\nb:\n  n: 3\n", to("", false), "a:\n  n: 1\n\n# about b\nb:\n  n: 3\n", nil},
		"values stay unless names":   {"old: Old\n", to("", false, neu), "new: Old\n", nil},
		"only the value":             {"old: 'Old'\n", to("", true, Entry{"old", "OLD"}), "old: 'OLD'\n", nil},
		"each of a list":             {"p:\n- {topic: old, n: old}\n- {topic: a}\n- topic: Old\n", to("p.*.topic", false, neu), "p:\n- {topic: new, n: old}\n- {topic: a}\n- topic: new\n", nil},
		"one text cannot go":         {"topic: old\n", to("topic", false), "", ErrUnsure},
		"one text cannot be two":     {"topic: old\n", to("topic", false, neu, other), "", ErrUnsure},
		"nothing there":              {"topic: old\n", to("topics", false, neu), "", ErrNotThere},
		"not in it":                  {"c: [a, b]\n", to("c", false, neu), "c: [a, b]\n", nil},
		"broken":                     {"c: [a\n", to("c", false, neu), "", ErrUnreadable},
		"windows":                    {"c:\r\n- a\r\n- old\r\n- b\r\n", to("c", false, neu, other), "c:\r\n- a\r\n- new\r\n- other\r\n- b\r\n", nil},
		"accents before it":          {"c: [é, ü, old, b]\n", to("c", false), "c: [é, ü, b]\n", nil},
		"an anchor that is used":     {"a: &x old\nc: [b, old]\nd: *x\n", to("a", false, neu), "", ErrUnsure},
		"an anchor in another place": {"a: &x y\nc: [b, old]\nd: *x\n", to("c", false, neu), "a: &x y\nc: [b, new]\nd: *x\n", nil},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Apply([]byte(tt.src), tt.change)
			if !errors.Is(err, tt.err) {
				t.Fatalf("error %v, want %v", err, tt.err)
			}
			if err == nil && string(got) != tt.want {
				t.Errorf("got\n%s\nwant\n%s", got, tt.want)
			}
			if err != nil && string(got) != tt.src {
				t.Errorf("it changed to\n%s", got)
			}
		})
	}
}

func TestLines(t *testing.T) {
	for name, tt := range map[string]struct {
		file, src string
		want      []int
	}{
		"yaml":        {"x.yaml", "# go\na: go\ngo: [x, go]\nb: let it go\nc: Go\n", []int{2, 3, 5}},
		"json":        {"x.json", "{\"a\": [\n\"go\"]}", []int{2}},
		"toml":        {"x.toml", "a = \"go\"\nb = \"let it go\"\n[go.x]\ngo = 1\ngopher = 1\n", []int{1, 3, 4}},
		"csv":         {"x.csv", "a,b\n1,go\nGo,2\nx,going\n", []int{2, 3}},
		"broken json": {"x.json", "{\"a\": \"go\",,}\n", []int{1}},
	} {
		if got := Lines(tt.file, []byte(tt.src), []string{"go", "Go"}); !slices.Equal(got, tt.want) {
			t.Errorf("%s: %v, want %v", name, got, tt.want)
		}
	}
}

func TestMerge(t *testing.T) {
	for name, tt := range map[string]struct {
		base, want, now, merged string
		ok                      bool
	}{
		"apart":         {"a\nb\nc\nd\ne\n", "a\nB\nc\nd\ne\n", "a\nb\nc\nD\nx\ne\n", "a\nB\nc\nD\nx\ne\n", true},
		"the same line": {"a\nb\nc\n", "a\nB\nc\n", "a\nx\nc\n", "", false},
		"side by side":  {"a\nb\nc\n", "a\nB\nc\n", "a\nb\nx\n", "", false},
		"added, gone":   {"a\nb\nc\nd\n", "a\nb\nc\nd\ne\n", "b\nc\nd\n", "b\nc\nd\ne\n", true},
		"nothing new":   {"a\nb\n", "a\n", "a\nb\n", "a\n", true},
	} {
		got, ok := Merge([]byte(tt.base), []byte(tt.want), []byte(tt.now))
		if ok != tt.ok || string(got) != tt.merged {
			t.Errorf("%s: %q, %v", name, got, ok)
		}
	}
}
