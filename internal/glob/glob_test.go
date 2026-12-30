package glob

import "testing"

func TestMatch(t *testing.T) {
	tests := []struct {
		pattern, path string
		want          bool
	}{
		{"data/*.yaml", "data/a.yaml", true},
		{"data/*.yaml", "data/x/a.yaml", false},
		{"data/**", "data/x/a.yaml", true},
		{"**/a.yaml", "a.yaml", true},
		{"**/a.yaml", "x/y/a.yaml", true},
		{"fr/**", "from/x", false},
		{"a?.md", "ab.md", true},
		{"a.md", "aXmd", false},
	}
	for _, tt := range tests {
		got := Compile([]string{tt.pattern}).Match(tt.path)
		if got != tt.want {
			t.Errorf("%s on %s = %v", tt.pattern, tt.path, got)
		}
	}
}
