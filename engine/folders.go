package engine

import (
	"context"
	"slices"

	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/sitefiles"
)

// MaterialFolders returns the folders that the site's content, images and data are
// in, as its Hugo config has them now.
func (s *Site) MaterialFolders(ctx context.Context) (folders []sitefiles.Path, err error) {
	config, err := hugoconf.Load(ctx, s.store, s.environment)
	if err != nil {
		goto end
	}
	for _, root := range config.Roots {
		folders = append(folders, root.Source)
	}
	folders = append(folders, config.DataDir, config.StaticDir, config.AssetDir)
	slices.Sort(folders)
	folders = slices.DeleteFunc(slices.Compact(folders), func(dir sitefiles.Path) bool { return !dir.Valid() })
end:
	return folders, err
}
