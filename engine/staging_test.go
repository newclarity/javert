package engine

import (
	"strings"
	"testing"
)

func TestWithStaging(t *testing.T) {
	want := StagingSettings{URL: "https://staging.x.test/", Repository: "git@github.com:ann/staging.git"}
	for name, test := range map[string]struct{ before, keeps string }{
		"no file":    {"", ""},
		"others":     {"# Ours\npublish_grace: 2h # short\nlive_urls:\n  - https://x.test/\n", "# Ours\npublish_grace: 2h # short\nlive_urls:\n  - https://x.test/\n"},
		"no newline": {"publish_grace: 2h", "publish_grace: 2h\n"},
		"again":      {"staging:\n  url: https://old.test/\n  repository: /old.git\n# The end\npublish_grace: 2h\n", "# The end\npublish_grace: 2h\n"},
	} {
		got, err := withStaging([]byte(test.before), want)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		settings, err := parseSettings(got)
		if err != nil || settings.Staging != want || !strings.Contains(string(got), test.keeps) || strings.Contains(string(got), "---") {
			t.Errorf("%s: %v, %+v in\n%s", name, err, settings.Staging, got)
		}
	}
	got, err := withStaging([]byte("ignore: []\n---\nignore: []\n"), want)
	if err == nil {
		t.Errorf("a file with two parts: %s", got)
	}
}
