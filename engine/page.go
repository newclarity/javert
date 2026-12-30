package engine

import (
	"path"
	"slices"
	"strings"

	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/sitefiles"
)

// archivedKey marks a page as archived in its front matter.
const archivedKey = "archived"

const yes frontmatter.Value = "true"

// The kinds of pages.
const (
	KindHome     = "home"
	KindSection  = "section"
	KindTaxonomy = "taxonomy"
	KindTerm     = "term"
	KindPage     = "page"
	KindResource = "resource"
)

const (
	leafName   = "index"
	branchName = "_index"
)

// contentExts are the extensions of the files Hugo reads as content.
var contentExts = []string{".md", ".markdown", ".mdown", ".html", ".htm", ".adoc", ".asciidoc",
	".ad", ".rst", ".pandoc", ".pdc", ".org"}

func isContent(file sitefiles.Path) bool {
	return slices.Contains(contentExts, strings.ToLower(path.Ext(string(file))))
}

// isHTML reports whether a file is HTML, which Hugo copies as it is unless it
// has front matter.
func isHTML(file sitefiles.Path) bool {
	return slices.Contains([]string{".html", ".htm"}, strings.ToLower(path.Ext(string(file))))
}

// place is what a page's path says about it.
type place struct {
	language string
	kind     string
	section  string
	slug     string
	// taxonomy and term are set for the page of a term.
	taxonomy string
	term     string
}

// splitName takes a content file's name apart: index.fr.md is index, in fr.
func splitName(c *hugoconf.Config, file string) (name, language string) {
	name = strings.TrimSuffix(path.Base(file), path.Ext(file))
	suffix := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	if suffix != "" && slices.Contains(c.Languages, suffix) {
		language = suffix
		name = strings.TrimSuffix(name, path.Ext(name))
	}
	return name, language
}

// placeOf works out what the content file at rel, below root, is. bundles
// holds the folders with an index file, whose other files belong to it.
func placeOf(c *hugoconf.Config, root hugoconf.Root, rel string, bundles map[string]bool) (p place) {
	var t hugoconf.Taxonomy
	var ok bool

	name, language := splitName(c, rel)
	p.language = language
	if language == "" {
		p.language = root.Language
	}
	dir := path.Join(root.Target, path.Dir(rel))
	first, rest, _ := strings.Cut(dir, "/")
	p.section = sectionOf(dir)
	if name == leafName {
		// The folder is the page.
		p.section = sectionOf(path.Dir(dir))
	}
	p.kind = KindPage
	p.slug = name
	if name == leafName || name == branchName {
		p.slug = path.Base(dir)
	}
	for above := path.Dir(rel); above != "."; above = path.Dir(above) {
		if bundles[above] && (above != path.Dir(rel) || name != leafName) {
			p.kind, p.slug = KindResource, name
			p.section = sectionOf(path.Dir(path.Join(root.Target, above)))
			goto end
		}
	}
	if name != branchName {
		goto end
	}
	p.kind = KindSection
	t, ok = c.Taxonomy(p.language, first)
	switch {
	case dir == ".":
		p.kind, p.slug = KindHome, ""
	case ok && rest == "":
		p.kind = KindTaxonomy
	case ok:
		p.kind, p.taxonomy, p.term = KindTerm, t.Name, TermSlug(rest)
	}
end:
	return p
}

// sectionOf returns the first folder of dir, or "" at the top.
func sectionOf(dir string) (section string) {
	if dir != "." {
		section, _, _ = strings.Cut(dir, "/")
	}
	return section
}

// TermSlug returns what Hugo tells terms apart by, given the text in a page's
// front matter: texts with the same slug are one term. It is not the term's
// URL. C and C# are two terms, and Hugo gives both the same URL.
func TermSlug(label string) string {
	return strings.ReplaceAll(strings.ToLower(label), " ", "-")
}

// termLabels returns a page's terms in one taxonomy, as written. ok is false
// if the value is not text or a list of texts, and then it is an ordinary
// field. Labels for the same term count once.
func termLabels(v frontmatter.Value) (labels []string, ok bool) {
	var texts []string

	seen := map[string]bool{}
	texts, ok = v.Texts()
	if !ok || slices.Contains(texts, "") {
		ok = false
		goto end
	}
	for _, label := range texts {
		if seen[TermSlug(label)] {
			continue
		}
		seen[TermSlug(label)] = true
		labels = append(labels, label)
	}
end:
	return labels, ok
}
