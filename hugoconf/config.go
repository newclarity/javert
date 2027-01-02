// Package hugoconf reads the parts of a Hugo site's own config that say how
// its content is organized: its taxonomies, whatever they are called, where
// its content files are, and its languages.
package hugoconf

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"

	"github.com/newclarity/javert/internal/glob"
	"github.com/newclarity/javert/sitefiles"
)

// Production is the environment `hugo` builds for by default.
const Production = "production"

const (
	defaultContentDir = "content"
	defaultLanguage   = "en"
	defaultPagerPath  = "page"
)

// ConfigDir is the folder at the root of a site for config in several files.
const ConfigDir = "config"

// contentExts are the extensions of the files Hugo reads as content.
var contentExts = []string{".md", ".markdown", ".mdown", ".html", ".htm", ".adoc", ".asciidoc",
	".ad", ".rst", ".pandoc", ".pdc", ".org"}

// IsContent reports whether Hugo reads a file as content, going by its name.
func IsContent(file string) bool {
	return slices.Contains(contentExts, strings.ToLower(path.Ext(file)))
}

// Hugo's own taxonomies, for a site whose config names none.
var defaultTaxonomies = map[string]any{"category": "categories", "tag": "tags"}

var configNames = []string{"hugo", "config"}
var configExts = []string{".toml", ".yaml", ".yml", ".json"}

// RootFiles returns the names of the config file at the root of a site, the
// one that Hugo prefers first.
func RootFiles() (names []string) {
	for _, name := range configNames {
		for _, ext := range configExts {
			names = append(names, name+ext)
		}
	}
	return names
}

// Names returns the names that a file or folder with config can have in the
// root of a site or module, those of Go included.
func Names() []string {
	return append(RootFiles(), ConfigDir, "go.mod", "go.sum", "go.work")
}

// Taxonomy is one way the site groups its pages, in one language. Hugo keeps
// a set of terms per language, even where the taxonomies are the same.
type Taxonomy struct {
	Language string
	// Name is the plural, which is the front matter key and the URL.
	Name     string
	Singular string
}

// Root is a folder that holds content files.
type Root struct {
	Source sitefiles.Path
	// Target is where its files go in the content tree, "" for the top.
	Target string
	// Language is what its files are in unless their names say otherwise.
	Language string
	only     glob.Set
	except   glob.Set
}

// Config is what the engine needs from a site's Hugo config.
type Config struct {
	Title           string
	BaseURL         string
	Taxonomies      []Taxonomy
	Roots           []Root
	Languages       []string
	DefaultLanguage string
	// Permalinks holds the config's permalinks section as JSON, or "".
	Permalinks string
	// PagerPath is the part of a URL before the number of a list's later parts,
	// as in /news/page/2/.
	PagerPath string
	// DataDir and LayoutDir are the folders of the site's own data files and
	// layouts, or "" if they are outside the site.
	DataDir, LayoutDir sitefiles.Path
	// StaticDir is the folder of files that are published as they are, or "", and
	// AssetDir that of files that templates use, such as images.
	StaticDir, AssetDir sitefiles.Path
	// DisableAliases is set if Hugo makes no pages for aliases.
	DisableAliases bool
	// Warnings lists settings that are not supported.
	Warnings []string
	ignore   []*regexp.Regexp
}

// table is a section of the config, with lowercase keys.
type table = map[string]any

// Load reads the config of the site in store as Hugo would for environment.
func Load(ctx context.Context, store sitefiles.Store, environment string) (c *Config, err error) {
	var settings table

	settings, err = readAll(ctx, store, environment)
	if err != nil {
		goto end
	}
	c = &Config{
		Title:           text(settings["title"]),
		BaseURL:         text(settings["baseurl"]),
		DefaultLanguage: strings.ToLower(cmp.Or(text(settings["defaultcontentlanguage"]), defaultLanguage)),
	}
	c.readPagerPath(settings)
	c.readRoots(settings)
	c.DataDir = folder(settings, "datadir", "data")
	c.LayoutDir = folder(settings, "layoutdir", "layouts")
	c.StaticDir = folder(settings, "staticdir", "static")
	c.AssetDir = folder(settings, "assetdir", "assets")
	c.DisableAliases, _ = settings["disablealiases"].(bool)
	c.readTaxonomies(settings)
	err = c.readIgnored(settings)
	if err != nil {
		goto end
	}
	err = c.readPermalinks(settings)
end:
	return c, err
}

// readAll merges the site's config files, later ones winning: the one at the
// root, then config/_default, then config/<environment>.
func readAll(ctx context.Context, store sitefiles.Store, environment string) (settings table, err error) {
	var files []sitefiles.Path
	var part table

	settings = table{}
	files, err = Files(ctx, store, environment)
	if err != nil {
		goto end
	}
	if len(files) == 0 {
		err = NewErr(ErrNoConfig)
		goto end
	}
	for _, file := range files {
		part, err = readFile(ctx, store, file)
		if err != nil {
			goto end
		}
		merge(settings, part)
	}
end:
	return settings, err
}

// Files returns the config files that Load reads, in that order.
func Files(ctx context.Context, store sitefiles.Store, environment string) (files []sitefiles.Path, err error) {
	var found []sitefiles.Path

	for _, name := range RootFiles() {
		file := sitefiles.Path(name)
		_, err = store.Read(ctx, file)
		if err == nil {
			files = append(files, file)
			break
		}
		if !errors.Is(err, sitefiles.ErrNotFound) {
			err = NewErr(ErrReading, "file", file, err)
			goto end
		}
	}
	for _, dir := range []string{"_default", environment} {
		found, err = store.List(ctx, sitefiles.Path(path.Join(ConfigDir, dir)))
		if err != nil {
			err = NewErr(ErrReading, "dir", dir, err)
			goto end
		}
		for _, file := range found {
			if slices.Contains(configExts, path.Ext(string(file))) {
				files = append(files, file)
			}
		}
	}
end:
	return files, err
}

// readFile reads one config file. In a config folder, a file named after a
// section holds that section: menus.toml, or languages.en.toml.
func readFile(ctx context.Context, store sitefiles.Store, file sitefiles.Path) (settings table, err error) {
	var data []byte
	var raw map[string]any
	var section []string

	data, err = store.Read(ctx, file)
	if err != nil {
		err = NewErr(ErrReading, "file", file, err)
		goto end
	}
	switch path.Ext(string(file)) {
	case ".toml":
		err = toml.Unmarshal(data, &raw)
	case ".json":
		err = json.Unmarshal(data, &raw)
	default:
		err = yaml.Unmarshal(data, &raw)
	}
	if err != nil {
		err = NewErr(ErrInvalid, "file", file, err)
		goto end
	}
	settings = lower(raw)
	section = strings.Split(strings.ToLower(strings.TrimSuffix(path.Base(string(file)), path.Ext(string(file)))), ".")
	if slices.Contains(configNames, section[0]) {
		goto end
	}
	if len(section) == 2 && section[0] != "languages" {
		// params.en.toml is the params of one language.
		section = []string{"languages", section[1], section[0]}
	}
	for _, name := range slices.Backward(section) {
		settings = table{name: settings}
	}
end:
	return settings, err
}

// merge copies from's settings over to's, section by section.
func merge(to, from table) {
	for key, val := range from {
		fromTable, isTable := val.(table)
		toTable, wasTable := to[key].(table)
		if isTable && wasTable {
			merge(toTable, fromTable)
			continue
		}
		to[key] = val
	}
}

// lower returns a copy of t with lowercase keys; Hugo ignores their case.
func lower(t map[string]any) table {
	out := table{}
	for key, val := range t {
		out[strings.ToLower(key)] = lowerValue(val)
	}
	return out
}

func lowerValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		v = lower(t)
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = lowerValue(item)
		}
		v = out
	}
	return v
}

// readTaxonomies works out the taxonomies of each language: its own if its
// section of the config names any, which then replace the site's, or else the
// site's.
func (c *Config) readTaxonomies(settings table) {
	sites, exists := section(settings, "taxonomies")
	if !exists {
		sites = defaultTaxonomies
	}
	languages, _ := section(settings, "languages")
	for _, name := range c.Languages {
		language, _ := section(languages, name)
		own, hasOwn := section(language, "taxonomies")
		if !hasOwn {
			own = sites
		}
		c.addTaxonomies(name, own)
	}
	slices.SortFunc(c.Taxonomies, func(a, b Taxonomy) int {
		return cmp.Or(cmp.Compare(a.Language, b.Language), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Singular, b.Singular))
	})
	c.Taxonomies = slices.CompactFunc(c.Taxonomies, func(a, b Taxonomy) bool {
		return a.Language == b.Language && a.Name == b.Name
	})
}

func (c *Config) addTaxonomies(language string, named table) {
	for singular, plural := range named {
		if singular == "_merge" {
			c.warn("taxonomies: _merge is not supported; taxonomies from themes are not loaded")
			continue
		}
		name := strings.ToLower(text(plural))
		if name == "" {
			continue
		}
		c.Taxonomies = append(c.Taxonomies, Taxonomy{Language: language, Name: name, Singular: singular})
	}
}

// warn adds a warning, once.
func (c *Config) warn(warning string) {
	if !slices.Contains(c.Warnings, warning) {
		c.Warnings = append(c.Warnings, warning)
	}
}

// readRoots works out the content folders: the module mounts, if any are for
// content, or else each language's content folder.
func (c *Config) readRoots(settings table) {
	users := map[string][]string{}
	contentDir := cmp.Or(text(settings["contentdir"]), defaultContentDir)
	languages, _ := section(settings, "languages")
	c.Languages = slices.Sorted(maps.Keys(languages))
	if len(c.Languages) == 0 {
		c.Languages = []string{c.DefaultLanguage}
	}
	c.readMounts(settings)
	if len(c.Roots) > 0 {
		return
	}
	for _, name := range c.Languages {
		language, _ := section(languages, name)
		dir := cmp.Or(text(language["contentdir"]), contentDir)
		users[dir] = append(users[dir], name)
	}
	for _, dir := range slices.Sorted(maps.Keys(users)) {
		language := c.DefaultLanguage
		if len(users[dir]) == 1 {
			language = users[dir][0]
		}
		c.addRoot(dir, "", language, nil)
	}
}

func (c *Config) readMounts(settings table) {
	module, _ := section(settings, "module")
	mounts, _ := module["mounts"].([]any)
	for _, m := range mounts {
		mount, _ := m.(table)
		target := path.Clean(text(mount["target"]))
		rest, isContent := strings.CutPrefix(target+"/", defaultContentDir+"/")
		if !isContent {
			continue
		}
		languages := texts(mount["lang"])
		sites, _ := section(mount, "sites")
		matrix, _ := section(sites, "matrix")
		languages = append(languages, texts(matrix["languages"])...)
		language := c.DefaultLanguage
		if len(languages) == 1 && slices.Contains(c.Languages, strings.ToLower(languages[0])) {
			language = strings.ToLower(languages[0])
		}
		if len(languages) > 1 || (len(languages) == 1 && strings.ContainsAny(languages[0], "*?[{!")) {
			c.warn("several languages share the content folder " + text(mount["source"]) + "; its files are loaded as " + language + " only")
		}
		filters := slices.Concat(texts(mount["files"]), texts(mount["includefiles"]))
		for _, pattern := range texts(mount["excludefiles"]) {
			filters = append(filters, "!"+pattern)
		}
		c.addRoot(text(mount["source"]), strings.TrimSuffix(rest, "/"), language, filters)
	}
}

// addRoot adds a content folder. A filter that starts with ! leaves files
// out; with any other filters, only files that match one are in.
func (c *Config) addRoot(dir, target, language string, filters []string) {
	var only, except []string

	source := sitefiles.Path(path.Clean(strings.TrimPrefix(dir, "./")))
	if !source.Valid() {
		c.warn("the content folder " + dir + " is outside the site, so its files are not loaded")
		return
	}
	for _, pattern := range filters {
		excluded, isExcept := strings.CutPrefix(pattern, "!")
		if isExcept {
			except = append(except, strings.TrimSpace(excluded))
			continue
		}
		only = append(only, pattern)
	}
	c.Roots = append(c.Roots, Root{
		Source:   source,
		Target:   target,
		Language: language,
		only:     glob.Compile(only),
		except:   glob.Compile(except),
	})
}

func (c *Config) readIgnored(settings table) (err error) {
	var re *regexp.Regexp

	for _, pattern := range texts(settings["ignorefiles"]) {
		re, err = regexp.Compile(pattern)
		if err != nil {
			err = NewErr(ErrInvalid, "setting", "ignoreFiles", err)
			goto end
		}
		c.ignore = append(c.ignore, re)
	}
end:
	return err
}

func (c *Config) readPermalinks(settings table) (err error) {
	var data []byte

	permalinks, exists := settings["permalinks"]
	if !exists {
		goto end
	}
	data, err = json.Marshal(permalinks)
	if err != nil {
		err = NewErr(ErrInvalid, "setting", "permalinks", err)
		goto end
	}
	c.Permalinks = string(data)
end:
	return err
}

// Taxonomy returns the taxonomy a front matter key or content folder names in
// a page in language.
func (c *Config) Taxonomy(language, name string) (t Taxonomy, ok bool) {
	i := slices.IndexFunc(c.Taxonomies, func(t Taxonomy) bool {
		return t.Language == language && strings.EqualFold(t.Name, name)
	})
	if i >= 0 {
		t, ok = c.Taxonomies[i], true
	}
	return t, ok
}

// Holds reports whether Hugo reads a file below the root's folder, given the
// file's path from there.
func (c *Config) Holds(r Root, rel string) (holds bool) {
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") || strings.HasPrefix(part, "#") || strings.HasSuffix(part, "~") {
			goto end
		}
	}
	if r.except.Match(rel) || (len(r.only) > 0 && !r.only.Match(rel)) {
		goto end
	}
	for _, re := range c.ignore {
		if re.MatchString("/" + path.Join(string(r.Source), rel)) {
			goto end
		}
	}
	for _, other := range c.Roots {
		// A folder nested in this one that is a root itself has its own say.
		nested := strings.HasPrefix(string(other.Source), string(r.Source)+"/")
		if nested && strings.HasPrefix(path.Join(string(r.Source), rel), string(other.Source)+"/") {
			goto end
		}
	}
	holds = true
end:
	return holds
}

// readPagerPath reads where the later parts of a list are. The setting had
// another name before Hugo 0.128.
func (c *Config) readPagerPath(settings table) {
	pagination, _ := section(settings, "pagination")
	c.PagerPath = strings.Trim(cmp.Or(text(pagination["path"]), text(settings["paginatepath"]), defaultPagerPath), "/")
}

// folder returns the folder that Hugo has at a target: what the site mounts
// there, or else what a setting names.
func folder(settings table, setting, target string) (dir sitefiles.Path) {
	module, _ := section(settings, "module")
	mounts, _ := module["mounts"].([]any)
	name := cmp.Or(text(settings[setting]), target)
	for _, m := range mounts {
		mount, _ := m.(table)
		if path.Clean(text(mount["target"])) == target {
			name = text(mount["source"])
			break
		}
	}
	dir = sitefiles.Path(path.Clean(strings.TrimPrefix(name, "./")))
	if !dir.Valid() {
		dir = ""
	}
	return dir
}

func section(t table, name string) (s table, ok bool) {
	s, ok = t[name].(table)
	return s, ok
}

func text(v any) string {
	s, _ := v.(string)
	return s
}

// texts reads a string or a list of strings.
func texts(v any) (list []string) {
	switch t := v.(type) {
	case string:
		list = []string{t}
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
