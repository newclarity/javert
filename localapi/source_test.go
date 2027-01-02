package localapi

import (
	"errors"
	"net/url"
	"os/exec"
	"strings"
	"testing"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/sitequery"
	"github.com/newclarity/javert/siteurls/localhugo"
)

// waitForURLs waits until Hugo has said what the URLs are. Without Hugo the
// test is skipped.
func (p *paired) waitForURLs(site string) {
	p.t.Helper()
	_, err := exec.LookPath("hugo")
	if err != nil {
		p.t.Skip("Hugo is not installed")
	}
	p.waitFor(site, func(r reply) bool { return ready(r) && r.json["urls_error"] == "" })
}

func TestSource(t *testing.T) {
	s := startService(t, newTestFolder(t))
	s.addSite("ice", map[string]string{
		"hugo.yaml":                    "baseURL: https://ice.test/shop/\ntitle: Ice\ntaxonomies: {flavour: flavours}\npagination: {pagerSize: 1, path: teil}\n",
		".javert/config.yaml":          "live_urls: [https://www.ice.test/]\nignore: [content/hidden.md]\n",
		"content/cones/one.md":         "---\ntitle: One\nflavours: [Mint]\n---\n",
		"content/cones/größe.md":       "---\ntitle: Two\n---\n",
		"content/cones/draft.md":       "---\ntitle: Three\ndraft: true\n---\n",
		"content/cups/_index.md":       "---\ntitle: Cups\n---\n",
		"content/hidden.md":            "---\ntitle: Hidden\n---\n",
		"content/data/_content.gotmpl": `{{ .AddPage (dict "path" "made" "title" "Made" "kind" "page") }}`,
		"layouts/_default/single.html": "{{ .Title }}",
		"layouts/_default/list.html":   "{{ range (.Paginate .RegularPages).Pages }}{{ .Title }}{{ end }}",
	})
	p := s.pair(s.newCode(), extension)
	p.waitForURLs("ice")
	for address, want := range map[string]string{
		"https://ice.test/shop/cones/one/":             "page content/cones/one.md",
		"https://ice.test/shop/cones/one/?a=b#c":       "page content/cones/one.md",
		"https://ice.test/shop/cones/one":              "page content/cones/one.md",
		"https://ice.test/shop/cones/one/index.html":   "page content/cones/one.md",
		"https://www.ice.test/cones/one/":              "page content/cones/one.md",
		"http://localhost:1313/shop/cones/one/":        "page content/cones/one.md",
		"https://ice.test/shop/cones/gr%C3%B6%C3%9Fe/": "page content/cones/größe.md",
		"https://ice.test/shop/cones/draft/":           "page content/cones/draft.md",
		"https://ice.test/shop/cups/":                  "page content/cups/_index.md",
		"https://ice.test/shop/":                       "list home",
		"https://ice.test/shop/cones/":                 "list section",
		"https://ice.test/shop/cones/teil/2/":          "list section",
		"https://ice.test/shop/cones/page/2/":          "unknown",
		"https://ice.test/shop/flavours/":              "list taxonomy",
		"https://ice.test/shop/flavours/mint/":         "list term",
		"https://ice.test/shop/data/made/":             "generated page",
		"https://ice.test/shop/hidden/":                "elsewhere page",
		"https://ice.test/shop/index.xml":              "file",
		"https://ice.test/shop/nothing/":               "unknown",
		"https://ice.test/cones/one/":                  "other_site",
		"https://other.test/shop/cones/one/":           "other_site",
		"chrome://extensions/":                         "other_site",
	} {
		r := p.do("GET", "/sites/ice/source?url="+url.QueryEscape(address))
		p.want(r, 200, "")
		got, _ := r.json["source"].(string)
		pages, _ := r.json["pages"].([]any)
		if len(pages) > 0 {
			page := pages[0].(map[string]any)
			more, _ := page["kind"].(string)
			if got == "page" {
				more, _ = page["file"].(string)
				if page["page_id"] == nil {
					t.Errorf("%s has no page_id: %s", address, r.text)
				}
			}
			got += " " + more
		}
		if got != want {
			t.Errorf("%s is %q, want %q: %s", address, got, want, r.text)
		}
	}
	p.want(p.do("GET", "/sites/ice/source"), 400, CodeBadRequest)
	p.want(p.do("GET", "/sites/ice/source?url="), 400, CodeBadRequest)
	p.want(p.do("GET", "/sites/none/source?url=https://ice.test/"), 404, CodeNotFound)
	if strings.Contains(s.logged.String(), "gr%C3%B6") {
		t.Error("the log has the addresses that the user looked at")
	}
}

func TestHugoErrorInReplies(t *testing.T) {
	s := &openSite{scrub: newScrubber("/sites/ice")}
	unknown := func(reason string) error { return sitequery.NewErr(sitequery.ErrURLsUnknown, "reason", reason) }
	for name, tt := range map[string]struct {
		cause error
		want  string
	}{
		"not asked yet": {unknown(engine.URLsNotAsked), ""},
		"noted before":  {unknown("ERROR in /sites/ice/hugo.yaml"), "ERROR in hugo.yaml"},
		"from Hugo":     {errors.Join(engine.ErrURLsUnknown, localhugo.NewErr(localhugo.ErrRunning, "message", "ERROR a\nERROR b", errors.New("exit status 1"))), "ERROR a\nERROR b"},
		"no Hugo":       {errors.New("hugo: not found"), "hugo: not found"},
		"very long":     {unknown(strings.Repeat("é", maxHugoError+1)), strings.Repeat("é", maxHugoError-1) + "…"},
	} {
		var p *Problem
		if !errors.As(s.asProblem(newProblem(CodeURLsUnknown, "", tt.cause)), &p) {
			t.Fatal("no problem")
		}
		got, _ := p.Details["hugo_error"].(*string)
		if (got == nil) != (tt.want == "") || got != nil && *got != tt.want {
			t.Errorf("%s: %v, want %q", name, p.Details, tt.want)
		}
	}
}
