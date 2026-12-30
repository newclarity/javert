package frontmatter

import (
	"strings"
	"testing"
)

// edit is one Set call.
type edit struct {
	key string
	val Value
}

func TestEditChangesOnlyItsKey(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		edits []edit
		want  string
	}{
		{
			name: "yaml keeps comments, quoting and other keys",
			src:  "---\ntitle: About\n# a comment\ndate: 2026-12-20T09:00:00-05:00\ntags: [hugo, go]\nnoComments: true\n# trailing note\n---\nbody\n",
			edits: []edit{
				{"tags", `["hugo","golang","go"]`},
				{"date", `"2026-12-21T09:00:00-05:00"`},
				{"aliases", `["/2026/old/"]`},
				{"noComments", Absent},
			},
			want: "---\ntitle: About\n# a comment\ndate: 2026-12-21T09:00:00-05:00\naliases:\n  - /2026/old/\ntags: [hugo, golang, go]\n# trailing note\n---\nbody\n",
		},
		{
			name:  "yaml quoted date stays quoted",
			src:   "---\ndate: \"2019-03-31T20:08:40Z\"\n---\n",
			edits: []edit{{"date", `"2019-04-01T00:00:00Z"`}},
			want:  "---\ndate: \"2019-04-01T00:00:00Z\"\n---\n",
		},
		{
			name:  "yaml list without indentation",
			src:   "---\ntags:\n- a\n- 'b'\nx: 1\n---\n",
			edits: []edit{{"tags", `["a","b","c"]`}},
			want:  "---\ntags:\n- a\n- 'b'\n- c\nx: 1\n---\n",
		},
		{
			name:  "yaml list indented by four, with comments",
			src:   "---\ntags: # the tags\n    # first\n    - a\n    - b # second\n\n# about x\nx: 1\n---\n",
			edits: []edit{{"tags", `["a","b","c"]`}},
			want:  "---\ntags: # the tags\n    # first\n    - a\n    - b # second\n    - c\n\n# about x\nx: 1\n---\n",
		},
		{
			name:  "yaml line comment and emoji",
			src:   "---\ntitle: Party 🎉 # really\nx: 1\n---\n",
			edits: []edit{{"title", `"Big party 🎉🎈"`}},
			want:  "---\ntitle: Big party 🎉🎈 # really\nx: 1\n---\n",
		},
		{
			name:  "yaml with Windows line breaks",
			src:   "---\r\ntitle: A\r\ntags:\r\n  - x\r\n---\r\nbody\r\n",
			edits: []edit{{"title", `"B"`}, {"tags", `["x","y"]`}, {"draft", "true"}},
			want:  "---\r\ntitle: B\r\ndraft: true\r\ntags:\r\n  - x\r\n  - y\r\n---\r\nbody\r\n",
		},
		{
			name:  "yaml nested map keeps what did not change",
			src:   "---\nbuild:\n    render: 'never' # no page\n    list: false\nmenu:\n    main:\n        weight: 5\n---\n",
			edits: []edit{{"build", `{"render":"never","list":true}`}},
			want:  "---\nbuild:\n    render: 'never' # no page\n    list: true\nmenu:\n    main:\n        weight: 5\n---\n",
		},
		{
			name:  "yaml string that looks like something else gets quotes",
			src:   "---\ntitle: A\n---\n",
			edits: []edit{{"title", `"true"`}, {"slug", `"2020"`}},
			want:  "---\ntitle: \"true\"\nslug: \"2020\"\n---\n",
		},
		{
			name:  "no front matter gets some",
			src:   "Just text\n",
			edits: []edit{{"title", `"T"`}},
			want:  "---\ntitle: T\n---\nJust text\n",
		},
		{
			name:  "toml keeps comments, tables and quoting",
			src:   "+++\ntitle = 'About' # c\ndate = 2026-12-20T09:00:00-05:00\ntags = [\"a\", 'b']\n\n# params\n[params]\n  x = 1\n[params.deep]\n  y = 2\n+++\nbody\n",
			edits: []edit{{"title", `"It"`}, {"date", `"2026-12-21"`}, {"tags", `["a","b","c"]`}, {"draft", "true"}},
			want:  "+++\ntitle = 'It' # c\ndate = 2026-12-21\ndraft = true\ntags = [\"a\", 'b', \"c\"]\n\n# params\n[params]\n  x = 1\n[params.deep]\n  y = 2\n+++\nbody\n",
		},
		{
			name:  "toml array over several lines",
			src:   "+++\ntags = [\n  \"a\",\n  \"b\",\n]\n+++\n",
			edits: []edit{{"tags", `["a","c"]`}},
			want:  "+++\ntags = [\n  \"a\",\n  \"c\",\n]\n+++\n",
		},
		{
			name:  "toml new key goes above the tables",
			src:   "+++\n[params]\nx = 1\n+++\n",
			edits: []edit{{"title", `"T"`}},
			want:  "+++\ntitle = \"T\"\n[params]\nx = 1\n+++\n",
		},
		{
			name:  "toml table changed and removed",
			src:   "+++\na = 1\n[params]\nx = 1\n[params.deep]\ny = 2\n[other]\nz = 3\n+++\n",
			edits: []edit{{"params", `{"x":5}`}, {"other", Absent}},
			want:  "+++\na = 1\n[params]\nx = 5\n+++\n",
		},
		{
			name:  "json keeps its layout",
			src:   "{\n  \"title\": \"About\",\n  \"tags\": [\"a\", \"b\"],\n  \"n\": 1\n}\n\nbody\n",
			edits: []edit{{"tags", `["a","c"]`}, {"date", `"2026-12-21"`}, {"n", Absent}},
			want:  "{\n  \"title\": \"About\",\n  \"date\": \"2026-12-21\",\n  \"tags\": [\"a\", \"c\"]\n}\n\nbody\n",
		},
		{
			name:  "json list over several lines, first key removed",
			src:   "{\n\t\"x\": 1,\n\t\"tags\": [\n\t\t\"a\"\n\t]\n}\n",
			edits: []edit{{"tags", `["a","b"]`}, {"x", Absent}},
			want:  "{\n\t\"tags\": [\n\t\t\"a\",\n\t\t\"b\"\n\t]\n}\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := parse(t, tt.src)
			for _, e := range tt.edits {
				err := d.Set(e.key, e.val)
				if err != nil {
					t.Fatalf("Set(%s): %v", e.key, err)
				}
			}
			got := string(d.Bytes())
			if got != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
	}
}

func TestGetReadsEveryFormatAlike(t *testing.T) {
	want := map[string]Value{
		"title":  `"T"`,
		"n":      "16",
		"f":      "1.5",
		"on":     "true",
		"date":   `"2026-12-20"`,
		"list":   `["a",1]`,
		"params": `{"deep":{"y":2},"x":1}`,
		"tables": `[{"a":1},{"a":2}]`,
		"gone":   Absent,
	}
	sources := map[Format]string{
		YAML: "---\nTitle: T\nn: 0x10\nf: 1.5\non: True\ndate: 2026-12-20\nlist: [a, 1]\nbase: &b {x: 1}\nparams:\n  <<: *b\n  deep: {y: 2}\ntables: [{a: 1}, {a: 2}]\n---\n",
		TOML: "+++\nTitle = \"T\"\nn = 0x10\nf = 1.5\non = true\ndate = 2026-12-20\nlist = [\"a\", 1]\nparams.x = 1\nparams.deep = {y = 2}\n[[tables]]\na = 1\n[[tables]]\na = 2\n+++\n",
		JSON: `{"Title":"T","n":16,"f":1.5,"on":true,"date":"2026-12-20","list":["a",1],"params":{"x":1,"deep":{"y":2}},"tables":[{"a":1},{"a":2}]}`,
	}
	for format, src := range sources {
		t.Run(string(format), func(t *testing.T) {
			d := parse(t, src)
			if d.Format() != format {
				t.Errorf("format = %q", d.Format())
			}
			for key, val := range want {
				if !d.Get(key).Equal(val) {
					t.Errorf("%s = %s, want %s", key, d.Get(key), val)
				}
			}
		})
	}
}

func TestUnreadableFrontMatter(t *testing.T) {
	for name, src := range map[string]string{
		"unterminated":    "---\ntitle: A\n",
		"bad yaml":        "---\ntitle: [\n---\n",
		"not a map":       "---\n- a\n---\n",
		"repeated key":    "---\ntitle: A\nTitle: B\n---\n",
		"bad toml":        "+++\ntitle = \n+++\n",
		"bad json":        "{\"title\": }\n",
		"org":             "#+title: A\n",
		"contains itself": "---\na: &a [*a]\n---\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(src))
			if err == nil {
				t.Error("no error")
			}
		})
	}
}

func TestSetRefusesAnEditThatReachesOtherKeys(t *testing.T) {
	src := "---\nbase: &b [x]\nother: *b\n---\n"
	d := parse(t, src)
	err := d.Set("base", `["y"]`)
	if err == nil {
		t.Fatal("no error")
	}
	if string(d.Bytes()) != src {
		t.Errorf("the document changed:\n%s", d.Bytes())
	}
}

func parse(t *testing.T, src string) *Doc {
	t.Helper()
	d, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if string(d.Bytes()) != src {
		t.Fatalf("reading changed the file:\n%s", d.Bytes())
	}
	return d
}

func FuzzSet(f *testing.F) {
	f.Add("---\ntitle: A # c\ntags:\n- a\n# x\nz: |\n  text\n---\nbody", "tags", "new")
	f.Add("+++\ntitle = 'A'\n[p]\nx = 1\n[[q]]\ny = [\n1,\n]\n+++\n", "p", "it's\n\"q\"")
	f.Add("{\"a\": 1,\n \"b\": [1, 2]}\nbody", "b", "\\n")
	f.Add("---\r\n{a: 1, b: 2}\r\n---\r\n", "a", "🎉")
	f.Fuzz(func(t *testing.T, src, key, text string) {
		d, err := Parse([]byte(src))
		if err != nil {
			return
		}
		if string(d.Bytes()) != src {
			t.Fatalf("reading changed the file: %q", d.Bytes())
		}
		text = strings.ToValidUTF8(text, "")
		for _, v := range []Value{StringValue(text), ListValue([]string{"a", text}), Absent} {
			before := string(d.Bytes())
			err = d.Set(key, v)
			if err != nil {
				if string(d.Bytes()) != before {
					t.Fatalf("a failed edit changed the file: %v", err)
				}
				continue
			}
			again, err := Parse(d.Bytes())
			if err != nil {
				t.Fatalf("Set(%q, %s) left an unreadable file: %v\n%q", key, v, err, d.Bytes())
			}
			if !again.Get(key).Equal(v) {
				t.Fatalf("Set(%q, %s) reads back as %s\n%q", key, v, again.Get(key), d.Bytes())
			}
			if again.Body() != d.Body() {
				t.Fatalf("the body changed: %q", again.Body())
			}
		}
	})
}
