package engine

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/sitefiles"
)

// Drift is what the database lacks after files changed.
type Drift int

const (
	// NoDrift means that it has the files as they are, as after a save.
	NoDrift Drift = iota
	// URLDrift means that only the URLs can differ; see LoadURLs.
	URLDrift
	// Drifted means that the site has to be loaded again.
	Drifted
)

// DriftOf finds out what it means for the database that these files changed.
// They are paths from the site's root with slashes. One outside the site, as in
// a theme elsewhere, starts with a slash or "..". Only changed content is read.
//
// If a page that is loaded has front matter now that cannot be read, as halfway
// through typing it, the error is ErrPageUnreadable: a load would drop the page.
func (s *Site) DriftOf(ctx context.Context, files []string) (drift Drift, err error) {
	var config *hugoconf.Config
	var configErr error

	config, configErr = hugoconf.Load(ctx, s.store, s.environment)
	if configErr != nil {
		// A load says what is wrong.
		drift = Drifted
		goto end
	}
	for _, file := range files {
		var c sitefiles.Content
		var loaded sitefiles.Version
		p := sitefiles.Path(file)
		first, _, _ := strings.Cut(file, "/")
		switch {
		case !filepath.IsLocal(file) || !p.Valid():
			drift = max(drift, URLDrift)
			continue
		case p == SettingsFile || slices.Contains(hugoconf.Names(), first):
			drift = Drifted
			continue
		}
		loaded, err = s.FileVersion(ctx, p)
		if err != nil {
			goto end
		}
		if loaded == sitefiles.NoFile && !isBelow(config.Roots, p) {
			drift = max(drift, URLDrift)
			continue
		}
		c, err = read(ctx, s.store, p)
		if err != nil {
			goto end
		}
		if c.Version() != loaded {
			drift = Drifted
			err = s.checkReadable(ctx, p, c)
		}
		if err != nil {
			goto end
		}
	}
end:
	return drift, err
}

// isBelow reports whether file can be content by its name and folder. Layouts
// have the same extensions.
func isBelow(roots []hugoconf.Root, file sitefiles.Path) bool {
	return isContent(file) && slices.ContainsFunc(roots, func(r hugoconf.Root) bool {
		return strings.HasPrefix(string(file), string(r.Source)+"/")
	})
}

// checkReadable returns ErrPageUnreadable if file is a page in the database, and
// would not be one with this content.
func (s *Site) checkReadable(ctx context.Context, file sitefiles.Path, c sitefiles.Content) (err error) {
	var isPage bool
	var parseErr error

	if !c.Exists {
		goto end
	}
	_, parseErr = frontmatter.Parse(c.Data)
	if parseErr == nil {
		goto end
	}
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pages WHERE path = ?)`, string(file)).Scan(&isPage)
	if err != nil {
		err = NewErr(ErrDatabase, err)
		goto end
	}
	if isPage {
		err = NewErr(ErrPageUnreadable, "path", file, parseErr)
	}
end:
	return err
}
