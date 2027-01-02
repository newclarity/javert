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
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls"
)

// The name of a folder in it starts with an underscore.
//
//go:embed all:module
var module embed.FS

// listName is what the module calls its page, layout and output format.
const listName = "javertpages"

// Source is a siteurls.Source.
type Source struct {
	// Dir is the root of the Hugo site.
	Dir dt.DirPath
	// Hugo is the program to run, by default the hugo in the PATH.
	Hugo dt.Filepath
	// Environment is the one to build for, by default production.
	Environment string
	// Base is used in place of the base URL in the site's config, if it is set.
	Base string
	// Modules makes Stamp faster from the second time on. It can be nil.
	Modules *ModuleCache
}

var _ siteurls.Source = Source{}

// Pages asks Hugo for every page of the site. A page that a content adapter
// makes with `list: never` is missing, because Hugo tells nobody about it.
func (s Source) Pages(ctx context.Context) ([]siteurls.Page, error) {
	return s.PagesAfter(ctx, nil)
}

// PagesAfter is Pages for the site as it would be after some edits. Hugo reads
// a copy of the site with the edits in it.
func (s Source) PagesAfter(ctx context.Context, edits []sitefiles.Edit) (pages []siteurls.Page, err error) {
	var temp string
	var source = s

	temp, err = os.MkdirTemp("", "javert-hugo-")
	if err != nil {
		goto end
	}
	if len(edits) > 0 {
		source, err = s.edited(temp, edits)
	}
	if err != nil {
		goto end
	}
	pages, err = source.ask(ctx, temp)
end:
	if temp != "" {
		err = errors.Join(err, os.RemoveAll(temp))
	}
	if err != nil {
		pages = nil
		err = NewErr(siteurls.ErrUnknown, "site", s.Dir, err)
	}
	return pages, err
}

// ask has Hugo list the pages, with everything it writes in the folder temp.
func (s Source) ask(ctx context.Context, temp string) (pages []siteurls.Page, err error) {
	var overlay string
	var data []byte
	var site config

	err = os.CopyFS(temp, module)
	if err != nil {
		goto end
	}
	site, err = s.readConfig(ctx)
	if err != nil {
		goto end
	}
	err = s.writeListPage(ctx, temp)
	if err != nil {
		goto end
	}
	overlay, err = writeOverlay(temp, site)
	if err != nil {
		goto end
	}
	_, err = s.run(ctx, "--config", strings.Join(append(s.rootConfig(), overlay), ","),
		"--destination", filepath.Join(temp, "public"),
		"--buildDrafts", "--buildExpired", "--buildFuture", "--noBuildLock", "--logLevel", "error")
	if err != nil {
		goto end
	}
	data, err = findList(filepath.Join(temp, "public"), listName)
	if err != nil {
		goto end
	}
	pages, err = s.readPages(data, site)
end:
	return pages, err
}

// config holds the settings of the site that the overlay adds to, and those
// that say which pages are built. A list in a later config file replaces the
// one before it.
type config struct {
	BuildDrafts  bool `json:"builddrafts"`
	BuildFuture  bool `json:"buildfuture"`
	BuildExpired bool `json:"buildexpired"`
	Theme        any  `json:"theme"`

	BaseURL         string         `json:"baseurl"`
	CacheDir        string         `json:"cachedir"`
	DefaultLanguage string         `json:"defaultcontentlanguage"`
	Languages       map[string]any `json:"languages"`

	Module struct {
		// Mounts are the site's own, or else those that Hugo has by default.
		Mounts       []map[string]any `json:"mounts"`
		Imports      []any            `json:"imports"`
		Replacements any              `json:"replacements"`
	} `json:"module"`
}

// BaseURL returns the base URL in the site's config.
func (s Source) BaseURL(ctx context.Context) (base string, err error) {
	var site config

	site, err = s.readConfig(ctx)
	return site.BaseURL, err
}

// languages returns the names of the site's languages, in lowercase.
func (c config) languages() (names []string) {
	names = []string{strings.ToLower(c.DefaultLanguage)}
	for name := range c.Languages {
		names = append(names, strings.ToLower(name))
	}
	return names
}

func (s Source) readConfig(ctx context.Context) (site config, err error) {
	var data []byte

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
end:
	return site, err
}

// writeListPage writes the page that the list is on, with the names of the
// content files for the layout to look up.
func (s Source) writeListPage(ctx context.Context, temp string) (err error) {
	var names []string
	var data []byte
	var dir = filepath.Join(temp, "module", "content")

	names, err = s.contentNames(ctx)
	if err != nil {
		goto end
	}
	data, err = json.Marshal(map[string]any{
		"title": "Javert's list of pages", "layout": listName, "outputs": []string{listName},
		"build": map[string]any{"list": "never"}, "names": names,
	})
	if err != nil {
		goto end
	}
	err = os.MkdirAll(dir, 0o700)
	if err != nil {
		goto end
	}
	err = os.WriteFile(filepath.Join(dir, listName+".md"), data, 0o600)
end:
	return err
}

// writeOverlay writes the config file that adds the module and keeps the
// build out of the site's folder.
func writeOverlay(temp string, site config) (file string, err error) {
	var module map[string]any
	var data []byte
	var replacements []string

	replacements = append(texts(site.Module.Replacements), listName+" -> "+filepath.Join(temp, "module"))
	module = map[string]any{
		"imports":      append(site.Module.Imports, map[string]any{"path": listName}),
		"replacements": replacements,
	}
	data, err = json.Marshal(map[string]any{
		"module": module,
		"outputFormats": map[string]any{listName: map[string]any{
			"mediaType": "application/json", "baseName": listName, "isPlainText": true, "notAlternative": true,
		}},
		"segments":       map[string]any{listName: map[string]any{"includes": []any{map[string]any{"output": listName}}}},
		"renderSegments": []string{listName},
		"resourceDir":    filepath.Join(temp, "resources"),
		// The list has a JSON object per line, which Hugo cannot minify.
		"minify": map[string]any{"minifyOutput": false},
		"build":  map[string]any{"buildStats": map[string]any{"enable": false}},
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
	return s.runWith(ctx, nil, args...)
}

// runWith is run with more environment variables. What Hugo says has the names
// of the site's files from the site's folder.
func (s Source) runWith(ctx context.Context, env []string, args ...string) (out []byte, err error) {
	var failed *exec.ExitError
	var message string

	args = append(args, "--environment", cmp.Or(s.Environment, hugoconf.Production))
	if s.Base != "" {
		args = append(args, "--baseURL", s.Base)
	}
	cmd := exec.CommandContext(ctx, cmp.Or(string(s.Hugo), "hugo"), args...)
	cmd.Dir = string(s.Dir)
	cmd.Env = append(os.Environ(), env...)
	out, err = cmd.Output()
	if errors.As(err, &failed) {
		message = strings.TrimSpace(cmp.Or(string(failed.Stderr), string(out)))
		message = strings.ReplaceAll(message, filepath.Clean(string(s.Dir))+string(os.PathSeparator), "")
	}
	if err != nil {
		err = NewErr(ErrRunning, "message", message, errors.Join(ctx.Err(), err))
	}
	return out, err
}

// findList reads the list that a module published under name. Its folder depends on
// the site's languages.
func findList(public, list string) (data []byte, err error) {
	var found string

	err = filepath.WalkDir(public, func(name string, e fs.DirEntry, err error) error {
		if err == nil && e.Name() == list+".json" {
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
