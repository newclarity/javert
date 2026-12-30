package localhugo

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/internal/testsites"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/siteurls"
)

func edit(name, text string) sitefiles.Edit {
	return sitefiles.Edit{Path: sitefiles.Path(name), After: sitefiles.Content{Exists: text != "", Data: []byte(text)}}
}

// TestPagesAfter compares the answer for edits with the one for a site that
// has them, in the ways that a site can have its content folders.
func TestPagesAfter(t *testing.T) {
	needHugo(t)
	const base = "baseURL: https://after.test/sub/\npermalinks: {term: {tags: '/t/:slug/'}}\n"
	for name, tt := range map[string]struct{ config, en, de string }{
		"by file name": {base + "languages: {en: {weight: 1}, de: {weight: 2}}\n", "content/%.md", "content/%.de.md"},
		"by folder": {base + "languages: {en: {weight: 1, contentDir: content/en}, de: {weight: 2, contentDir: content/de}}\n",
			"content/en/%.md", "content/de/%.md"},
		"by mount": {base + "languages: {en: {weight: 1}, de: {weight: 2}}\nmodule: {mounts: [{source: texts/en, target: content, sites: {matrix: {languages: [en]}}}, " +
			"{source: texts/de, target: content, sites: {matrix: {languages: [de]}}}, {source: layouts, target: layouts}]}\n", "texts/en/%.md", "texts/de/%.md"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			at := func(pattern, name string) string { return strings.Replace(pattern, "%", name, 1) }
			before := map[string]string{
				"hugo.yaml": tt.config, "layouts/all.html": "x",
				at(tt.en, "a"): "---\ntags: ['C#', Old]\n---\n", at(tt.de, "a"): "---\ntags: [Old]\n---\n", at(tt.en, "gone"): "---\ntags: [Gone]\n---\n",
			}
			changes := map[string]string{
				at(tt.en, "a"): "---\ntags: ['What?', Old]\n---\n", at(tt.en, "gone"): "",
				at(tt.en, "tags/what?/_index"): "---\ntitle: A Question\n---\n", at(tt.de, "tags/old/_index"): "---\ntitle: Größe\n---\n",
			}
			after := maps.Clone(before)
			maps.Copy(after, changes)
			maps.DeleteFunc(after, func(_, text string) bool { return text == "" })
			var edits []sitefiles.Edit
			for name, text := range changes {
				edits = append(edits, edit(name, text))
			}
			dir := newSite(t, before)
			original := tree(t, dir)
			got, err := Source{Dir: dt.DirPath(dir)}.PagesAfter(t.Context(), edits)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(tree(t, dir), original) {
				t.Error("the site has changed")
			}
			want, err := Source{Dir: dt.DirPath(newSite(t, after))}.Pages(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			wantSamePages(t, got, want)
			if !slices.ContainsFunc(got, func(p siteurls.Page) bool { return p.URL == "/sub/de/t/gr%C3%B6%C3%9Fe/" && p.Term != "" }) {
				t.Errorf("the pages are %+v", got)
			}
		})
	}
}

func wantSamePages(t *testing.T, got, want []siteurls.Page) {
	t.Helper()
	count := map[siteurls.Page]int{}
	for _, p := range got {
		count[p]++
	}
	for _, p := range want {
		count[p]--
	}
	for p, n := range count {
		if n != 0 {
			t.Errorf("%+d times %+v", n, p)
		}
	}
}

// TestPagesAfterOnSites makes an edit that changes nothing, so that Hugo must
// say of the copy of a real site what it says of the site.
func TestPagesAfterOnSites(t *testing.T) {
	needHugo(t)
	for _, site := range testsites.All(t) {
		t.Run(site.Name, func(t *testing.T) {
			t.Parallel()
			source := Source{Dir: dt.DirPath(site.Copy(t))}
			want, err := source.Pages(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			got, err := source.PagesAfter(t.Context(), []sitefiles.Edit{edit("elsewhere/x.md", "x")})
			if err != nil {
				t.Fatal(err)
			}
			wantSamePages(t, got, want)
			t.Logf("%d pages", len(got))
		})
	}
}
