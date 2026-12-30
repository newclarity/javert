package engine

import (
	"errors"
	"maps"
	"testing"
)

func TestExternalLinksSetting(t *testing.T) {
	for text, want := range map[string]bool{"": true, "external_links: daily\n": true, "external_links: hourly\n": false, "external_links: yes\n": false} {
		files := maps.Clone(oddSite)
		ts := newTestSite(t, files)
		ts.write(string(SettingsFile), text)
		settings, err := ts.Settings(t.Context())
		if (err == nil) != want || !want && !errors.Is(err, ErrInvalidSettings) || want && (settings.ExternalLinks != "") != (text != "") {
			t.Errorf("%q: %+v, %v", text, settings, err)
		}
	}
}
