package localhugo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"io/fs"
	"path/filepath"

	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/siteurls"
)

// Stamp identifies the files that Hugo reads for the site's pages, by their
// names, sizes and times: the config, and the content, layouts, data, assets
// and translations, those of themes and other modules too. It does not notice
// what a layout gets in another way, as with readFile from elsewhere or from
// the web.
func (s Source) Stamp(ctx context.Context) (stamp string, err error) {
	var modules []hugoModule
	var sum = sha256.New()

	err = addConfig(sum, string(s.Dir))
	if err != nil {
		goto end
	}
	modules, err = s.modules(ctx)
	if ctx.Err() != nil {
		err = NewErr(siteurls.ErrUnknown, "site", s.Dir, err)
		goto end
	}
	// If Hugo cannot read the config, only a change of that can help.
	err = nil
	for _, module := range modules {
		err = addConfig(sum, module.Dir)
		if err != nil {
			goto end
		}
		err = module.eachMount(func(source, target string) (err error) {
			if target != "static" && target != "archetypes" {
				err = addFiles(sum, source)
			}
			return err
		})
		if err != nil {
			goto end
		}
	}
	stamp = hex.EncodeToString(sum.Sum(nil))
end:
	return stamp, err
}

// addConfig adds the files in a module's folder that Hugo reads before others.
func addConfig(sum hash.Hash, dir string) (err error) {
	for _, name := range append(hugoconf.RootFiles(), hugoconf.ConfigDir, "go.mod", "go.sum", "go.work") {
		err = addFiles(sum, filepath.Join(dir, name))
		if err != nil {
			break
		}
	}
	return err
}

// addFiles adds a file, or the files in a folder. One that cannot be looked at
// counts as such, and so does one that is not there.
func addFiles(sum hash.Hash, source string) error {
	// WalkDir does not follow a link, and a theme can be one.
	return filepath.WalkDir(realName(source), func(name string, e fs.DirEntry, err error) error {
		var info fs.FileInfo

		if err == nil {
			info, err = e.Info()
		}
		switch {
		case err != nil:
			_, err = fmt.Fprintf(sum, "%q cannot be read\n", name)
		case info.IsDir():
			// Its time changes with files that Hugo does not read.
			_, err = fmt.Fprintf(sum, "%q\n", name)
		default:
			_, err = fmt.Fprintf(sum, "%q %d %d %s\n", name, info.Size(), info.ModTime().UnixNano(), info.Mode())
		}
		return err
	})
}
