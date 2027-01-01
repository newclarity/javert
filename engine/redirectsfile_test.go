package engine

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestRedirectsFile(t *testing.T) {
	t.Parallel()
	files := maps.Clone(feedSite)
	files["content/b.md"] = "---\ntitle: B\naliases: [/b é/, /old.html, near]\n---\n"
	ts := openWithHugo(t, files)
	ts.edit(RenameTerm{Term: ts.term("en", "tags", "old-café"), Name: "Brand New"})
	ts.edit(RenameTerm{Term: ts.term("pt-br", "tags", "old-café"), Name: "Novo"})
	before := ts.tree()
	plan, err := ts.MakePlan(t.Context(), RedirectsFile{}, ProposeOptions{By: bob})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(plan.codes(), []string{WarnAliasPages}) {
		t.Errorf("warnings are %v", plan.Warnings)
	}
	added := ts.carryOut(plan.ID).ID
	ts.write("hugo.yaml", files["hugo.yaml"]+"disableAliases: true\n")
	public := ts.build()
	want := `/sub/all/old-caf%C3%A9 /sub/all/brand-new/ 301
/sub/all/old-caf%C3%A9/ /sub/all/brand-new/ 301
/sub/b%20%C3%A9 /sub/b/ 301
/sub/b%20%C3%A9/ /sub/b/ 301
/sub/near /sub/b/ 301
/sub/near/ /sub/b/ 301
/sub/old.html /sub/b/ 301
/sub/pt-br/tags/old-caf%C3%A9 /sub/pt-br/tags/novo/ 301
/sub/pt-br/tags/old-caf%C3%A9/ /sub/pt-br/tags/novo/ 301
/sub/tags/old-caf%C3%A9 /sub/tags/brand-new/ 301
/sub/tags/old-caf%C3%A9/ /sub/tags/brand-new/ 301
`
	if public[hostFile] != want {
		t.Errorf("the file is\n%s\nwant\n%s", public[hostFile], want)
	}
	// Feeds have no other way, and nothing else may be at the old addresses.
	wantFeed(t, public, "tags/old-café/index.xml", "tags/brand-new/index.xml")
	for name := range public {
		if strings.Contains(name, "javert") || strings.HasSuffix(name, "old-café/index.html") {
			t.Errorf("the site has %s", name)
		}
	}
	ts.write("hugo.yaml", files["hugo.yaml"])
	_, err = ts.Undo(t.Context(), added, UndoRequest{By: bob})
	if err != nil || !maps.Equal(ts.tree(), before) {
		t.Errorf("after the undo: %v", err)
	}
	ts.edit(RedirectsFile{})
	ts.edit(RedirectsFile{Remove: true})
	if !maps.Equal(ts.tree(), before) {
		t.Error("not all was removed")
	}
	_, err = ts.Propose(t.Context(), RedirectsFile{Remove: true}, ProposeOptions{})
	if !errors.Is(err, ErrNothingToChange) {
		t.Errorf("removing it again: %v", err)
	}
	ts.write("static/_redirects", "/x /y 301\n")
	_, err = ts.Propose(t.Context(), RedirectsFile{}, ProposeOptions{})
	if !errors.Is(err, ErrFileInTheWay) {
		t.Errorf("with a file of the site's own: %v", err)
	}
}
