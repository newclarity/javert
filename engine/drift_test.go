package engine

import (
	"errors"
	"path"
	"testing"
)

func TestDriftOf(t *testing.T) {
	var late = path.Dir(cream) + "/late.md"
	ts := newTestSite(t, oddSite)
	ts.mustSave(setField, cream, "rating", "1")
	ts.write(late, "---\ntitle: Late\n---\n")
	for _, tt := range []struct {
		name  string
		files []string
		want  Drift
	}{
		{"nothing", nil, NoDrift},
		{"a file that Javert saved", []string{cream}, NoDrift},
		{"a new page", []string{cream, late}, Drifted},
		{"a page that came and went", []string{path.Dir(cream) + "/gone.md"}, NoDrift},
		{"a layout", []string{"layouts/all.html", cream}, URLDrift},
		{"a theme elsewhere", []string{"/themes/a/layouts/all.html", "../b.html"}, URLDrift},
		{"the config", []string{"hugo.yaml"}, Drifted},
		{"a folder of config", []string{"config/_default/params.yaml"}, Drifted},
		{"the settings", []string{string(SettingsFile)}, Drifted},
	} {
		got, err := ts.DriftOf(t.Context(), tt.files)
		if err != nil || got != tt.want {
			t.Errorf("%s: %d, %v, want %d", tt.name, got, err, tt.want)
		}
	}
	// A page that was never loaded is not lost by a load.
	const broken = "---\ntitle: [\n---\n"
	ts.write(late, broken)
	got, err := ts.DriftOf(t.Context(), []string{late})
	if err != nil || got != Drifted {
		t.Errorf("a new page that is broken: %d, %v", got, err)
	}
	ts.write(cream, broken)
	_, err = ts.DriftOf(t.Context(), []string{"hugo.yaml", cream})
	if !errors.Is(err, ErrPageUnreadable) {
		t.Errorf("a page that was broken: %v", err)
	}
}
