// Package localhugo asks the Hugo installed on this computer about a site in
// a folder. It adds a small module to the build, from outside the site, whose
// one page lists what is asked for, and has Hugo publish only that page, to a
// temporary folder. Nothing is written to the site.
package localhugo

import (
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/siteurls"
)

//go:embed module
var module embed.FS

// listName is what the module calls its page, layout and output format.
const listName = "javertterms"

// Source is a siteurls.Source.
type Source struct {
	// Dir is the root of the Hugo site.
	Dir dt.DirPath
	// Hugo is the program to run, by default the hugo in the PATH.
	Hugo dt.Filepath
	// Environment is the one to build for, by default production.
	Environment string
}

var _ siteurls.Source = Source{}

// Terms asks Hugo for every term of the site.
func (s Source) Terms(ctx context.Context) (terms []siteurls.Term, err error) {
	var temp, overlay string
	var data []byte

	temp, err = os.MkdirTemp("", "javert-hugo-")
	if err != nil {
		goto end
	}
	err = os.CopyFS(temp, module)
	if err != nil {
		goto end
	}
	overlay, err = s.writeOverlay(ctx, temp)
	if err != nil {
		goto end
	}
	_, err = s.run(ctx, "--config", strings.Join(append(s.rootConfig(), overlay), ","),
		"--destination", filepath.Join(temp, "public"),
		"--buildDrafts", "--buildExpired", "--buildFuture", "--noBuildLock", "--logLevel", "error")
	if err != nil {
		goto end
	}
	data, err = findList(filepath.Join(temp, "public"))
	if err != nil {
		goto end
	}
	err = json.Unmarshal(data, &terms)
end:
	if temp != "" {
		err = errors.Join(err, os.RemoveAll(temp))
	}
	if err != nil {
		terms = nil
		err = NewErr(siteurls.ErrUnknown, "site", s.Dir, err)
	}
	return terms, err
}

// config holds the settings of the site that the overlay adds to. A list in a
// later config file replaces the one before it.
type config struct {
	Theme  any `json:"theme"`
	Module struct {
		Imports      []any `json:"imports"`
		Replacements any   `json:"replacements"`
	} `json:"module"`
}

// writeOverlay writes the config file that adds the module and keeps the
// build out of the site's folder.
func (s Source) writeOverlay(ctx context.Context, temp string) (file string, err error) {
	var data []byte
	var site config
	var replacements []string

	if len(s.rootConfig()) == 0 && !isDir(filepath.Join(string(s.Dir), hugoconf.ConfigDir)) {
		// Hugo would build an empty site.
		err = NewErr(hugoconf.ErrNoConfig)
		goto end
	}
	data, err = s.run(ctx, "config", "--format", "json")
	if err != nil {
		goto end
	}
	err = json.Unmarshal(data, &site)
	if err != nil {
		goto end
	}
	replacements = append(texts(site.Module.Replacements), listName+" -> "+filepath.Join(temp, "module"))
	data, err = json.Marshal(map[string]any{
		"module": map[string]any{
			"imports":      append(site.Module.Imports, map[string]any{"path": listName}),
			"replacements": replacements,
		},
		"outputFormats": map[string]any{listName: map[string]any{
			"mediaType": "application/json", "baseName": listName, "isPlainText": true, "notAlternative": true,
		}},
		"segments":       map[string]any{listName: map[string]any{"includes": []any{map[string]any{"output": listName}}}},
		"renderSegments": []string{listName},
		"resourceDir":    filepath.Join(temp, "resources"),
		"build":          map[string]any{"buildStats": map[string]any{"enable": false}},
	})
	if err != nil {
		goto end
	}
	file = filepath.Join(temp, "overlay.json")
	err = os.WriteFile(file, data, 0o600)
end:
	return file, err
}

// rootConfig returns the config file at the root of the site, if it has one.
// Hugo looks for it only when it is not given --config.
func (s Source) rootConfig() (files []string) {
	for _, name := range hugoconf.RootFiles() {
		_, err := os.Stat(filepath.Join(string(s.Dir), name))
		if err == nil {
			files = []string{name}
			break
		}
	}
	return files
}

func isDir(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.IsDir()
}

// run runs Hugo in the site's folder and returns what it prints.
func (s Source) run(ctx context.Context, args ...string) (out []byte, err error) {
	var failed *exec.ExitError
	var message string

	args = append(args, "--environment", cmp.Or(s.Environment, hugoconf.Production))
	cmd := exec.CommandContext(ctx, cmp.Or(string(s.Hugo), "hugo"), args...)
	cmd.Dir = string(s.Dir)
	out, err = cmd.Output()
	if errors.As(err, &failed) {
		message = strings.TrimSpace(cmp.Or(string(failed.Stderr), string(out)))
	}
	if err != nil {
		err = NewErr(ErrRunning, "message", message, errors.Join(ctx.Err(), err))
	}
	return out, err
}

// findList reads the list that the module published. Its folder depends on
// the site's languages.
func findList(public string) (data []byte, err error) {
	var found string

	err = filepath.WalkDir(public, func(name string, e fs.DirEntry, err error) error {
		if err == nil && e.Name() == listName+".json" {
			found = name
			err = fs.SkipAll
		}
		return err
	})
	if err != nil {
		goto end
	}
	if found == "" {
		err = NewErr(ErrNoList)
		goto end
	}
	data, err = os.ReadFile(found)
end:
	return data, err
}

// texts reads a setting that is a list, or a text with commas.
func texts(v any) (list []string) {
	switch t := v.(type) {
	case string:
		if t != "" {
			list = strings.Split(t, ",")
		}
	case []any:
		for _, item := range t {
			s, ok := item.(string)
			if ok {
				list = append(list, s)
			}
		}
	}
	return list
}
