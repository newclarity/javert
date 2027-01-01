package localhugo

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/siteurls"
)

// ModuleCache remembers the modules of a site for as long as no config file
// changes, so that Hugo need not be asked for them. The zero value is ready for
// use, by several goroutines, and for one site.
type ModuleCache struct {
	mu      sync.Mutex
	config  siteurls.Stamp
	modules []hugoModule
}

// Stamp returns the files that Hugo reads for the site's pages: the config, and
// the content, layouts, data, assets and translations, those of themes and
// other modules too. It does not notice what a layout gets in another way, as
// with readFile from elsewhere or from the web. It reads no file itself.
func (s Source) Stamp(ctx context.Context) (stamp siteurls.Stamp, err error) {
	var modules []hugoModule
	var config siteurls.Stamp

	config, modules, err = s.cachedModules(ctx)
	if err != nil {
		goto end
	}
	stamp = maps.Clone(config)
	for _, module := range modules {
		err = module.eachMount(func(source, target string) (err error) {
			top, _, _ := strings.Cut(target, "/")
			if top != "static" && top != "archetypes" {
				err = addFiles(stamp, source, top == contentTarget)
			}
			return err
		})
		if err != nil {
			goto end
		}
	}
end:
	return stamp, err
}

// cachedModules returns the site's modules and their config files. If Hugo
// cannot read the config there are no modules, as only a change of the config
// can help then.
func (s Source) cachedModules(ctx context.Context) (config siteurls.Stamp, modules []hugoModule, err error) {
	var cache = s.Modules

	if cache == nil {
		cache = &ModuleCache{}
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	config, err = s.configFiles(cache.modules)
	if err != nil {
		goto end
	}
	if cache.modules != nil && maps.Equal(config, cache.config) {
		modules = cache.modules
		goto end
	}
	cache.modules = nil
	// A change from here on must count as one.
	config, err = s.configFiles(nil)
	if err != nil {
		goto end
	}
	modules, err = s.modules(ctx)
	if ctx.Err() != nil {
		err = NewErr(siteurls.ErrUnknown, "site", s.Dir, err)
		goto end
	}
	if err != nil {
		modules, err = nil, nil
		goto end
	}
	for _, module := range modules {
		err = addConfig(config, module.Dir)
		if err != nil {
			goto end
		}
	}
	cache.config, cache.modules = config, modules
end:
	return config, modules, err
}

func (s Source) configFiles(modules []hugoModule) (stamp siteurls.Stamp, err error) {
	stamp = siteurls.Stamp{}
	err = addConfig(stamp, string(s.Dir))
	for _, module := range modules {
		if err != nil {
			break
		}
		err = addConfig(stamp, module.Dir)
	}
	return stamp, err
}

// addConfig adds the files in a module's folder that Hugo reads before others.
func addConfig(stamp siteurls.Stamp, dir string) (err error) {
	for _, name := range hugoconf.Names() {
		err = addFiles(stamp, filepath.Join(dir, name), false)
		if err != nil {
			break
		}
	}
	return err
}

// addFiles adds a file, or the files in a folder. In a content folder only
// those count that Hugo makes pages from, and not for example pictures.
func addFiles(stamp siteurls.Stamp, source string, isContent bool) error {
	// WalkDir does not follow a link, and a theme can be one.
	return filepath.WalkDir(realName(source), func(name string, e fs.DirEntry, err error) error {
		var info fs.FileInfo

		if err == nil && (e.IsDir() || isContent && !makesPages(name)) {
			goto end
		}
		if err == nil {
			info, err = e.Info()
		}
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			stamp[name] = "unreadable"
		default:
			stamp[name] = fmt.Sprint(info.Size(), info.ModTime().UnixNano(), info.Mode())
		}
		err = nil
	end:
		return err
	})
}

func makesPages(name string) bool {
	return hugoconf.IsContent(name) || strings.HasPrefix(path.Base(filepath.ToSlash(name)), adapterName+".")
}
