package engine

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"

	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/internal/glob"
	"github.com/newclarity/javert/sitefiles"
)

// newPageExt is the extension of a new page.
const newPageExt = ".md"

// PageName is what a new page is to be called.
type PageName struct {
	// Section is the folder it goes in, such as a or a/b, or "" for the top.
	Section string
	// Slug is the name of its file or folder.
	Slug string
	// Language is one of the site's, or "" for the main one.
	Language string
	// Folder gives the page a folder of its own, for its pictures.
	Folder bool
}

// Place is what a content file is, going by its path alone.
type Place struct {
	Kind, Language, Section, Slug string
}

// PathOf returns the path for a new page. Nothing is made, and there can be a
// file there.
func (s *Site) PathOf(ctx context.Context, n PageName) (file sitefiles.Path, err error) {
	var config *hugoconf.Config
	var i int
	var suffix string

	config, err = hugoconf.Load(ctx, s.store, s.environment)
	if err != nil {
		goto end
	}
	n.Language = strings.ToLower(cmp.Or(n.Language, config.DefaultLanguage))
	if !slices.Contains(config.Languages, n.Language) {
		err = NewErr(ErrNoLanguage, "language", n.Language, "allowed", strings.Join(config.Languages, ", "))
		goto end
	}
	i = slices.IndexFunc(config.Roots, func(r hugoconf.Root) bool { return r.Target == "" && r.Language == n.Language })
	if i < 0 {
		// The languages share a folder, and the file's name says which it is.
		i = slices.IndexFunc(config.Roots, func(r hugoconf.Root) bool { return r.Target == "" })
		suffix = "." + n.Language
	}
	if i < 0 {
		err = NewErr(ErrNoPlace, "language", n.Language)
		goto end
	}
	file = sitefiles.Path(path.Join(string(config.Roots[i].Source), n.Section, n.Slug+suffix+newPageExt))
	if n.Folder {
		file = sitefiles.Path(path.Join(string(config.Roots[i].Source), n.Section, n.Slug, leafName+suffix+newPageExt))
	}
end:
	return file, err
}

// PlaceOf returns what a content file at a path is, or would be if there were
// one. If the site does not read files there, the error is ErrNoPlace.
func (s *Site) PlaceOf(ctx context.Context, file sitefiles.Path) (p Place, err error) {
	var config *hugoconf.Config
	var settings Settings
	var files []sitefiles.Path

	config, err = hugoconf.Load(ctx, s.store, s.environment)
	if err != nil {
		goto end
	}
	settings, err = loadSettings(ctx, s.store)
	if err != nil {
		goto end
	}
	err = NewErr(ErrNoPlace, "path", file)
	if !file.Valid() || !isContent(file) || glob.Compile(settings.Ignore).Match(string(file)) {
		goto end
	}
	for _, root := range config.Roots {
		rel, below := strings.CutPrefix(string(file), string(root.Source)+"/")
		if !below || !config.Holds(root, rel) {
			continue
		}
		files, err = s.store.List(ctx, root.Source)
		if err != nil {
			goto end
		}
		bundles := map[string]bool{}
		for _, other := range append(files, file) {
			otherRel := strings.TrimPrefix(string(other), string(root.Source)+"/")
			name, _ := splitName(config, otherRel)
			if isContent(other) && name == leafName && path.Dir(otherRel) != "." {
				bundles[path.Dir(otherRel)] = true
			}
		}
		found := placeOf(config, root, rel, bundles)
		p = Place{Kind: found.kind, Language: found.language, Section: found.section, Slug: found.slug}
		break
	}
end:
	return p, err
}

// IsIndex reports whether a file is the one that makes its folder a page, in
// any language. Such a file is the page, and not one of the page's files.
func IsIndex(file sitefiles.Path) bool {
	name, _, _ := strings.Cut(path.Base(string(file)), ".")
	return isContent(file) && (strings.EqualFold(name, leafName) || strings.EqualFold(name, branchName))
}

// IsLeafIndex reports whether a file makes its folder the folder of one page,
// rather than a section with others in it.
func IsLeafIndex(file sitefiles.Path) bool {
	name, _, _ := strings.Cut(path.Base(string(file)), ".")
	return IsIndex(file) && strings.EqualFold(name, leafName)
}
