package engine

import (
	"context"

	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/webaddress"
)

// Address returns what has to be known to find a page of the site by the
// address that a browser shows. It is from the site's Hugo config and settings
// as the files are now.
func (s *Site) Address(ctx context.Context) (a webaddress.Site, err error) {
	var config *hugoconf.Config
	var settings Settings

	config, err = hugoconf.Load(ctx, s.store, s.environment)
	if err != nil {
		goto end
	}
	settings, err = loadSettings(ctx, s.store)
	if err != nil {
		goto end
	}
	a = webaddress.Site{BaseURL: config.BaseURL, LiveURLs: settings.LiveURLs, PagerPath: config.PagerPath}
end:
	return a, err
}
