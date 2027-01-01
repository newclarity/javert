package hugoconf

import "testing"

func TestFolders(t *testing.T) {
	mounts := func(source, target string) table {
		return table{"module": table{"mounts": []any{table{"source": "content", "target": "content"}, table{"source": source, "target": target}}}}
	}
	for name, tt := range map[string]struct {
		settings table
		want     string
	}{
		"by default":     {table{}, "data"},
		"a setting":      {table{"datadir": "my/facts"}, "my/facts"},
		"a mount":        {mounts("./facts", "data"), "facts"},
		"another mount":  {mounts("facts", "data/more"), "data"},
		"out of reach":   {mounts("../facts", "data"), ""},
		"the whole site": {table{"datadir": "."}, ""},
	} {
		if got := folder(tt.settings, "datadir", "data"); string(got) != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}
