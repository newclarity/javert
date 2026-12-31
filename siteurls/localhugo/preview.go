package localhugo

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/frontmatter"
)

//go:embed previewmodule
var previewModule embed.FS

// previewName is what the preview's module calls its page, layout and output
// format, and the front matter key that says which text a draft holds.
const previewName = "javertpreview"

// previewEnvironment is the one that `hugo server` has by default, so that a
// preview does not count as a visit to the site.
const previewEnvironment = "development"

const (
	// tempPrefix starts the name of every temporary folder for drafts.
	tempPrefix = "javert-preview-"
	// overlayName is the config file in it.
	overlayName = "overlay.json"
)

// Draft is a text to preview in place of a content file.
type Draft struct {
	// File is the content file, from the site's root with slashes.
	File string
	Text []byte
	// Revision tells one text of the file from another.
	Revision int64
}

// Shown is what the preview has for a draft.
type Shown struct {
	Revision int64
	// URL is the path of the page, or "" if the page has none.
	URL string
}

// Preview shows a site with drafts in place of some of its files. It builds
// only the pages of those files, and writes nothing to the site.
type Preview struct {
	Source
	// Work is a folder for this preview alone, where Hugo keeps what it can use
	// again. The drafts go in a temporary folder.
	Work dt.DirPath
	// Host is where browsers get the preview, as in http://localhost:1234.
	Host string
	// home has the home pages built too, and leaves out what is not public.
	home bool
}

// layout is how the drafts are laid over a site. The drafts folder is mounted
// before the site's own content, so that Hugo finds a draft first.
type layout struct {
	preview Preview
	// dir holds all that is made for this layout.
	dir string
	// config lists the config files for Hugo.
	config string
	// base is the path of the site's base URL, with a slash at the end.
	base string
	// language is where the list can be if it is not at the top.
	language string
	files    []string
	// added is how many lines the mark adds to each draft.
	added map[string]int
	// static are the mounts that Hugo does not have to copy, for a home page.
	static []staticMount
}

func (l *layout) draftFile(file string) string {
	return filepath.Join(l.dir, "drafts", filepath.FromSlash(file))
}

// arrange lays drafts over the site.
func (p Preview) arrange(ctx context.Context, drafts []Draft) (l *layout, err error) {
	var site config
	var names, paths []string
	var mounts []map[string]any
	var data []byte
	var baseURL *url.URL

	l = &layout{preview: p, added: map[string]int{}}
	// Hugo takes a comma in the name of a config file for the start of another
	// one, so this is not in Work, whose name can have one.
	l.dir, err = os.MkdirTemp("", tempPrefix)
	if err != nil {
		goto end
	}
	// Hugo gives the names of files without symbolic links in them.
	l.dir, err = filepath.EvalSymlinks(l.dir)
	if err != nil {
		goto end
	}
	err = os.CopyFS(l.dir, previewModule)
	if err != nil {
		goto end
	}
	site, err = p.readConfig(ctx)
	if err != nil {
		goto end
	}
	baseURL, err = url.Parse(site.BaseURL)
	if err != nil {
		goto end
	}
	l.base = path.Join("/", baseURL.EscapedPath())
	if l.base != "/" {
		l.base += "/"
	}
	l.language = strings.ToLower(site.DefaultLanguage)
	for _, d := range drafts {
		var name string
		name, mounts, err = overlay(d.File, filepath.Join(l.dir, "drafts"), site.Module.Mounts, mounts)
		if err != nil {
			goto end
		}
		names = append(names, name)
		paths = append(paths, pagePaths(name, site.languages())...)
		l.files = append(l.files, d.File)
		err = l.write(d)
		if err != nil {
			goto end
		}
	}
	if p.home {
		paths = append(paths, "/")
		err = l.leaveStatic(&site)
		if err != nil {
			goto end
		}
	}
	err = os.MkdirAll(filepath.Join(l.dir, "previewmodule", "content"), 0o700)
	if err != nil {
		goto end
	}
	data, err = json.Marshal(map[string]any{
		"title": "Javert's drafts", "layout": previewName, "outputs": []string{previewName},
		"build": map[string]any{"list": "never"}, "names": names,
	})
	if err != nil {
		goto end
	}
	err = os.WriteFile(filepath.Join(l.dir, "previewmodule", "content", previewName+".md"), data, 0o600)
	if err != nil {
		goto end
	}
	err = l.writeConfig(site, append(mounts, site.Module.Mounts...), append(paths, "/"+previewName))
end:
	if err != nil && l.dir != "" {
		err = errors.Join(err, os.RemoveAll(l.dir))
	}
	return l, err
}

// writeConfig writes the config file that goes on top of the site's own.
func (l *layout) writeConfig(site config, mounts []map[string]any, paths []string) (err error) {
	var data []byte
	var settings map[string]any

	includes := []any{}
	for _, name := range paths {
		includes = append(includes, map[string]any{"path": name})
	}
	settings = map[string]any{
		"module": map[string]any{
			"mounts":       mounts,
			"imports":      append(site.Module.Imports, map[string]any{"path": previewName}),
			"replacements": append(texts(site.Module.Replacements), previewName+" -> "+filepath.Join(l.dir, "previewmodule")),
		},
		"outputFormats": map[string]any{previewName: map[string]any{
			"mediaType": "application/json", "baseName": previewName, "isPlainText": true, "notAlternative": true,
		}},
		"segments":       map[string]any{previewName: map[string]any{"includes": includes}},
		"renderSegments": []string{previewName},
		// What Hugo makes of images is kept from one run to the next.
		"resourceDir": filepath.Join(string(l.preview.Work), "resources"),
		"minify":      map[string]any{"minifyOutput": false},
		"build":       map[string]any{"buildStats": map[string]any{"enable": false}},
	}
	if within(string(l.preview.Dir), site.CacheDir) {
		settings["cacheDir"] = filepath.Join(string(l.preview.Work), "cache")
	}
	data, err = json.Marshal(settings)
	if err != nil {
		goto end
	}
	l.config = filepath.Join(l.dir, overlayName)
	err = os.WriteFile(l.config, data, 0o600)
	l.config = strings.Join(append(l.preview.rootConfig(), l.config), ",")
end:
	return err
}

var newline = []byte("\n")

// within reports whether a folder is dir, or in it.
func within(dir, folder string) bool {
	rel, err := filepath.Rel(dir, folder)
	return err == nil && filepath.IsAbs(folder) && filepath.IsLocal(rel)
}

// overlay returns the name that Hugo's GetPage knows a file by, and mounts
// with one that puts the drafts folder over the mount the file is in.
func overlay(file, drafts string, all, mounts []map[string]any) (name string, _ []map[string]any, err error) {
	var found map[string]any
	var source string

	for _, mount := range all {
		from, _ := mount["source"].(string)
		target, _ := mount["target"].(string)
		target = path.Clean(filepath.ToSlash(target))
		from = path.Clean(filepath.ToSlash(from))
		rel, inside := strings.CutPrefix(file, from+"/")
		if from == "." {
			rel, inside = file, true
		}
		if from == file {
			rel, inside = "", true
		}
		isContent := target == contentTarget || strings.HasPrefix(target, contentTarget+"/")
		if !inside || !isContent || len(from) < len(source) {
			continue
		}
		found, source = mount, from
		name = path.Join("/", strings.TrimPrefix(target, contentTarget), rel)
	}
	if found == nil {
		err = NewErr(ErrNotContent, "file", file)
		goto end
	}
	found = maps.Clone(found)
	found["source"] = filepath.Join(drafts, filepath.FromSlash(source))
	if !slices.ContainsFunc(mounts, func(m map[string]any) bool { return m["source"] == found["source"] && m["target"] == found["target"] }) {
		mounts = append(mounts, found)
	}
end:
	return name, mounts, err
}

var globEscaper = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`, `{`, `\{`, `}`, `\}`)

// pagePaths returns patterns for the path that Hugo gives the page of a
// content file. A name such as a.fr.md can mean two things, so it has two.
func pagePaths(name string, languages []string) (paths []string) {
	dir, base := path.Split(strings.ReplaceAll(strings.ToLower(name), " ", "-"))
	base = strings.TrimSuffix(base, path.Ext(base))
	bases := []string{base}
	suffix := path.Ext(base)
	if suffix != "" && slices.Contains(languages, suffix[1:]) {
		bases = append(bases, strings.TrimSuffix(base, suffix))
	}
	for _, base = range bases {
		if base == "index" || base == "_index" {
			base = ""
		}
		paths = append(paths, globEscaper.Replace(path.Join("/", dir, base)))
	}
	return paths
}

// write puts a draft in its place, whole, marked with its revision.
func (l *layout) write(d Draft) (err error) {
	var doc *frontmatter.Doc

	name := l.draftFile(d.File)
	temp := filepath.Join(l.dir, "draft.tmp")
	doc, err = frontmatter.Parse(d.Text)
	if err != nil {
		goto end
	}
	err = doc.Set(previewName, frontmatter.Value(strconv.FormatInt(d.Revision, 10)))
	if err != nil {
		goto end
	}
	l.added[d.File] = bytes.Count(doc.Bytes(), newline) - bytes.Count(d.Text, newline)
	err = os.MkdirAll(filepath.Dir(name), 0o700)
	if err != nil {
		goto end
	}
	err = os.WriteFile(temp, doc.Bytes(), 0o600)
	if err != nil {
		goto end
	}
	err = os.Rename(temp, name)
end:
	return err
}

// explain puts a message from Hugo in terms of the site's own files.
func (l *layout) explain(message string) string {
	message = strings.TrimPrefix(message, "ERROR ")
	for _, file := range l.files {
		place := regexp.MustCompile(regexp.QuoteMeta(l.draftFile(file)) + `(:\d+)?`)
		message = place.ReplaceAllStringFunc(message, func(found string) string {
			found = strings.TrimPrefix(found, l.draftFile(file))
			line, err := strconv.Atoi(strings.TrimPrefix(found, ":"))
			if err == nil {
				found = ":" + strconv.Itoa(max(1, line-l.added[file]))
			}
			return file + found
		})
	}
	return message
}

// Message returns what Hugo said, if that is what the error is about, or else
// the error's own text.
func Message(err error) (message string) {
	message, ok := ErrValue[string](err, "message")
	if !ok || message == "" {
		message = err.Error()
	}
	return message
}

func (l *layout) remove(file string) (err error) {
	err = os.Remove(l.draftFile(file))
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return err
}

func (l *layout) holds(file string) bool {
	return slices.Contains(l.files, file)
}

// args returns the arguments that a server and a single run have in common.
func (l *layout) args() (args []string) {
	args = []string{"--config", l.config, "--baseURL", strings.TrimSuffix(l.preview.Host, "/") + l.base, "--noBuildLock"}
	if !l.preview.home {
		args = append(args, "--buildDrafts", "--buildExpired", "--buildFuture")
	}
	return args
}

// readShown reads the list that the module published.
func (l *layout) readShown(data []byte) (shown map[string]Shown, err error) {
	shown = map[string]Shown{}
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var line struct {
			File      string `json:"file"`
			URL       string `json:"url"`
			Revision  int64  `json:"revision"`
			Multihost bool   `json:"multihost"`
		}
		err = dec.Decode(&line)
		if errors.Is(err, io.EOF) {
			err = nil
			break
		}
		if err != nil {
			break
		}
		if line.Multihost {
			err = NewErr(ErrHostPerLanguage)
			break
		}
		for _, file := range l.files {
			_, already := shown[file]
			if line.File == l.draftFile(file) && !already {
				shown[file] = Shown{Revision: line.Revision, URL: line.URL}
			}
		}
	}
	return shown, err
}

// hasAll reports whether every draft is shown.
func hasAll(shown map[string]Shown, drafts []Draft) bool {
	return !slices.ContainsFunc(drafts, func(d Draft) bool { return shown[d.File].Revision != d.Revision })
}
