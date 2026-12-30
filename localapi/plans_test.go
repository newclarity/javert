package localapi

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/newclarity/javert/internal/testgit"
)

// newPlannable is a site in a Git repository that Hugo can build.
func newPlannable(t *testing.T) (e *editable) {
	t.Helper()
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	s := startService(t, newTestFolder(t))
	e = &editable{dir: s.addSite("ice", map[string]string{
		"hugo.yaml":                       "baseURL: https://ice.test/\ntitle: Ice\ntaxonomies: {flavour: flavours, mood: moods}\n",
		"layouts/all.html":                "x",
		"content/a.md":                    "---\ntitle: A\nflavours: [mint, Lime]\n---\nSee [mint](/flavours/mint/).\n",
		"content/b.md":                    "---\ntitle: B\nflavours: [Lime]\n---\n",
		"content/flavours/mint/_index.md": "---\ntitle: Fresh Mint\n---\n",
	})}
	testgit.New(t, e.dir).Commit(9 * time.Hour)
	e.paired = s.pair(s.newCode(), extension)
	e.waitFor("ice", ready)
	return e
}

// term returns the id of the term with a slug.
func (e *editable) term(slug string) int {
	e.t.Helper()
	for _, item := range e.do("GET", "/sites/ice/terms").items() {
		if item.(object)["slug"] == slug {
			return int(item.(object)["id"].(float64))
		}
	}
	e.t.Fatalf("no term %s", slug)
	return 0
}

func (e *editable) plan(body string, args ...any) reply {
	e.t.Helper()
	r := e.with("POST", "/sites/ice/plans", fmt.Sprintf(body, args...))
	e.want(r, 201, "")
	return r
}

func (e *editable) carryOut(plan reply) reply {
	e.t.Helper()
	return e.with("POST", "/sites/ice/changes", fmt.Sprintf(`{"plan": %q, "reason": "tidy"}`, plan.json["id"]))
}

func has(o object, name string) bool {
	_, there := o[name]
	return there
}

func TestPlanAndChange(t *testing.T) {
	t.Parallel()
	e := newPlannable(t)
	original := e.read("content/a.md")
	plan := e.plan(`{"kind": "rename_term", "term": %d, "name": "Mint?"}`, e.term("mint"))
	if e.read("content/a.md") != original {
		t.Error("making a plan changed a file")
	}
	files := plan.json["files"].(object)
	if files["total"] != 3.0 || plan.json["change"] != nil || plan.json["redirects"] == nil {
		t.Errorf("the plan is %s", plan.text)
	}
	first := files["items"].([]any)[0].(object)
	if first["path"] != "content/a.md" || first["page"] == nil || has(first, "term") || first["text_changed"] != false {
		t.Errorf("the first file is %v", first)
	}

	location := strings.TrimPrefix(plan.Header.Get("Location"), basePath)
	part := e.do("GET", location+"?limit=1&offset=2").json["files"].(object)
	if items := part["items"].([]any); part["total"] != 3.0 || len(items) != 1 || items[0].(object)["path"] != "content/flavours/mint?/_index.md" {
		t.Errorf("part of the plan is %v", part)
	}
	e.want(e.do("GET", location+"?limit=0"), 400, CodeBadRequest)

	done := e.carryOut(plan)
	e.want(done, 201, "")
	if got := e.read("content/a.md"); got != "---\ntitle: A\nflavours: ['mint?', Lime]\n---\nSee [mint](/flavours/mint/).\n" && !strings.Contains(got, "mint?") {
		t.Errorf("the page is\n%s", got)
	}
	source := done.json["source"].(object)
	if done.json["reason"] != "tidy" || source["kind"] != "browser" || source["name"] == "" || done.json["message"] != plan.json["summary"] || len(done.json["files"].([]any)) != 3 {
		t.Errorf("the change is %s", done.text)
	}
	again := e.carryOut(plan)
	if again.StatusCode != http.StatusOK || again.text != done.text {
		t.Errorf("again: %d %s", again.StatusCode, again.text)
	}
	if got := e.do("GET", location).json; got["change"] != done.json["id"] || got["files"].(object)["total"] != 3.0 {
		t.Errorf("afterwards the plan is %v", got)
	}

	// Look at an undo first, then do it, and then undo that directly.
	undo := e.plan(`{"kind": "undo", "change": %v}`, done.json["id"])
	undone := e.carryOut(undo)
	if e.read("content/a.md") != original || undone.json["undoes"] != done.json["id"] {
		t.Errorf("undone: %s", undone.text)
	}
	r := e.with("POST", "/sites/ice/changes", fmt.Sprintf(`{"undo": %v}`, done.json["id"]))
	e.want(r, 409, CodeAlreadyUndone)
	r = e.with("POST", "/sites/ice/changes", fmt.Sprintf(`{"undo": %v}`, undone.json["id"]))
	e.want(r, 201, "")
	if e.read("content/a.md") == original {
		t.Error("the undo was not undone")
	}
	list := e.do("GET", "/sites/ice/changes?limit=2&offset=1")
	var ids []any
	for _, item := range list.items() {
		ids = append(ids, item.(object)["id"])
	}
	if list.json["total"] != 3.0 || !slices.Equal(ids, []any{undone.json["id"], done.json["id"]}) {
		t.Errorf("the history is %s", list.text)
	}
}

func TestEveryKindOfPlan(t *testing.T) {
	t.Parallel()
	e := newPlannable(t)
	mint, lime := e.term("mint"), e.term("lime")
	a, _ := e.page("A")
	page := strings.TrimPrefix(a, "/sites/ice/pages/")
	for _, tt := range []struct{ body, file, want string }{
		{fmt.Sprintf(`{"kind": "rename_term", "term": %d, "name": "Peppermint", "redirects": false}`, mint), "content/a.md", "](/flavours/peppermint/)"},
		{fmt.Sprintf(`{"kind": "merge_terms", "terms": [%d], "into": %d}`, mint, lime), "content/a.md", "[Lime]"},
		{fmt.Sprintf(`{"kind": "split_term", "term": %d, "into": ["One", "Two"], "pages": [{"page": %s, "into": ["Two"]}], "redirect_to": "Two"}`, mint, page), "content/a.md", "[two, Lime]"},
		{fmt.Sprintf(`{"kind": "remove_term", "term": %d}`, mint), "content/flavours/_index.md", "/flavours/mint/"},
		{fmt.Sprintf(`{"kind": "remove_term", "term": %d, "redirect_to": %d}`, mint, lime), "content/flavours/lime/_index.md", "/flavours/mint/"},
		{`{"kind": "move_terms", "language": "en", "from": "flavours", "to": "moods"}`, "content/b.md", "moods:"},
		{fmt.Sprintf(`{"kind": "edit_pages", "pages": {"filter": {"term": %d}}, "set": {"rating": 5}, "archived": true, "add_terms": {"moods": ["Calm"]}, "remove_terms": [%d]}`, lime, mint), "content/b.md", "rating: 5"},
	} {
		plan := e.plan("%s", tt.body)
		done := e.carryOut(plan)
		e.want(done, 201, "")
		if got := e.read(tt.file); !strings.Contains(strings.ReplaceAll(got, "'", ""), tt.want) {
			t.Errorf("%s\nmade %s\n%s", tt.body, tt.file, got)
		}
		e.want(e.with("POST", "/sites/ice/changes", fmt.Sprintf(`{"undo": %v}`, done.json["id"])), 201, "")
	}
	site, err := e.shelf.find("ice")
	if err != nil {
		t.Fatal(err)
	}
	_, err = site.engine.DB().ExecContext(t.Context(), `UPDATE terms SET label = 'Lemon' WHERE slug = 'lime'`)
	if err != nil {
		t.Fatal(err)
	}
	e.want(e.with("POST", "/sites/ice/plans", fmt.Sprintf(`{"kind": "remove_term", "term": %d}`, mint)), 409, CodeUnsavedEdits)
	e.want(e.carryOut(e.plan(`{"kind": "database_edits"}`)), 201, "")
	if got := e.read("content/b.md"); !strings.Contains(got, "Lemon") {
		t.Errorf("the edit in the database made\n%s", got)
	}
}

func TestPlanProblems(t *testing.T) {
	t.Parallel()
	e := newPlannable(t)
	mint := e.term("mint")
	a, _ := e.page("A")
	page := strings.TrimPrefix(a, "/sites/ice/pages/")
	for _, tt := range []struct {
		name, body string
		status     int
		code       string
		// detail is a member of the details, and value what it holds.
		detail string
		value  any
	}{
		{"no kind", `{}`, 400, CodeBadRequest, "member", "kind"},
		{"another kind", `{"kind": "explode"}`, 400, CodeBadRequest, "member", "kind"},
		{"a member of another kind", fmt.Sprintf(`{"kind": "rename_term", "term": %d, "name": "X", "into": 3}`, mint), 400, CodeBadRequest, "", nil},
		{"redirects for an undo", `{"kind": "undo", "change": 1, "redirects": false}`, 400, CodeBadRequest, "", nil},
		{"no such term", `{"kind": "remove_term", "term": 99}`, 400, CodeBadRequest, "term", 99.0},
		{"no such page", `{"kind": "edit_pages", "pages": {"ids": [99]}, "archived": true}`, 400, CodeBadRequest, "page", 99.0},
		{"no pages", `{"kind": "edit_pages", "pages": {}, "archived": true}`, 400, CodeBadRequest, "member", "pages.ids"},
		{"a term as a key", fmt.Sprintf(`{"kind": "edit_pages", "pages": {"ids": [%s]}, "set": {"flavours": ["x"]}}`, page), 400, CodeBadRequest, "key", "flavours"},
		{"a bad name", fmt.Sprintf(`{"kind": "rename_term", "term": %d, "name": "../x"}`, mint), 400, CodeBadRequest, "", nil},
		{"no such taxonomy", `{"kind": "move_terms", "language": "en", "from": "flavours", "to": "colours"}`, 400, CodeNoTaxonomy, "taxonomy", "colours"},
		{"nothing", `{"kind": "database_edits"}`, 409, CodeNothingToChange, "", nil},
		{"no way to redirect", fmt.Sprintf(`{"kind": "rename_term", "term": %d, "name": ".NET"}`, mint), 409, CodeNoRedirect, "url", "/flavours/mint/"},
		{"no such change", `{"kind": "undo", "change": 99}`, 404, CodeNotFound, "", nil},
	} {
		r := e.with("POST", "/sites/ice/plans", tt.body)
		e.want(r, tt.status, tt.code)
		if tt.detail != "" && detail(r, tt.detail) != tt.value {
			t.Errorf("%s: %s", tt.name, r.text)
		}
	}

	// Pages published long ago have to stay, and all of them are named.
	r := e.with("POST", "/sites/ice/plans", `{"kind": "edit_pages", "pages": {"filter": {"kind": "page"}}, "set": {"draft": true}}`)
	e.want(r, 409, CodeWasPublished)
	if pages, _ := detail(r, "refused_pages").([]any); len(pages) != 2 {
		t.Errorf("refused: %s", r.text)
	}

	// Without redirects, nor may their URL change.
	r = e.with("POST", "/sites/ice/plans", fmt.Sprintf(`{"kind": "edit_pages", "pages": {"ids": [%s]}, "set": {"slug": "x"}, "redirects": false}`, page))
	e.want(r, 409, CodeURLWouldChange)
	e.want(e.with("POST", "/sites/ice/plans", fmt.Sprintf(`{"kind": "edit_pages", "pages": {"ids": [%s]}, "set": {"slug": "flavours"}}`, page)), 409, CodeURLTaken)

	for name, body := range map[string]string{"neither": `{}`, "both": `{"plan": "x", "undo": 1}`, "a redirect for a plan": `{"plan": "x", "redirect": false}`} {
		r := e.with("POST", "/sites/ice/changes", body)
		if r.StatusCode != 400 {
			t.Errorf("%s: %s", name, r.text)
		}
	}
	e.want(e.with("POST", "/sites/ice/changes", `{"plan": "NOSUCHPLAN"}`), 404, CodeNotFound)
	e.want(e.with("POST", "/sites/ice/changes", `{"undo": 99}`), 404, CodeNotFound)
	e.want(e.do("GET", "/sites/ice/plans/NOSUCHPLAN"), 404, CodeNotFound)

	// A page that is new since the plan was made.
	plan := e.plan(`{"kind": "remove_term", "term": %d}`, mint)
	write := func(name, text string) {
		t.Helper()
		err := os.WriteFile(filepath.Join(e.dir, name), []byte(text), 0o644)
		if err != nil {
			t.Fatal(err)
		}
	}
	write("content/new.md", "---\nflavours: [mint]\n---\n")
	e.want(e.carryOut(plan), 409, CodePlanStale)

	// The next plan has it, though nobody asked to load the files.
	plan = e.plan(`{"kind": "edit_pages", "pages": {"filter": {"term": %d}}, "set": {"rating": 1}}`, mint)
	if total := plan.json["files"].(object)["total"]; total != 2.0 {
		t.Errorf("the filter let %v pages through", total)
	}

	// An undo that no longer fits.
	done := e.carryOut(plan)
	write("content/new.md", "---\nflavours: [mint]\nrating: 2\n---\n")
	r = e.with("POST", "/sites/ice/changes", fmt.Sprintf(`{"undo": %v}`, done.json["id"]))
	e.want(r, 409, CodeConflict)
	if list, _ := detail(r, "conflicting").([]any); len(list) != 1 || list[0].(object)["path"] != "content/new.md" || list[0].(object)["key"] != "rating" {
		t.Errorf("conflicts: %s", r.text)
	}

	// Hugo cannot build the site.
	write("layouts/all.html", "{{ nonsense }}")
	r = e.with("POST", "/sites/ice/plans", fmt.Sprintf(`{"kind": "remove_term", "term": %d}`, mint))
	e.want(r, 503, CodeURLsUnknown)
	if strings.Contains(r.text, e.dir) {
		t.Errorf("a path leaked: %s", r.text)
	}
	said := func(r reply) string {
		text, _ := detail(r, "hugo_error").(string)
		return text
	}
	if text := said(r); !strings.Contains(text, `layouts/all.html:1`) || !strings.Contains(text, `"nonsense" not defined`) {
		t.Errorf("Hugo's error: %s", r.text)
	}
	path, etag := e.page("B")
	r = e.with("PATCH", path, `{"fields": {"slug": "x"}}`, "If-Match", etag)
	e.want(r, 503, CodeURLsUnknown)
	if !strings.Contains(said(r), `"nonsense" not defined`) {
		t.Errorf("Hugo's error for a page: %s", r.text)
	}
	if strings.Contains(r.text, e.dir) {
		t.Errorf("a path leaked: %s", r.text)
	}
	plan = e.plan(`{"kind": "remove_term", "term": %d, "redirects": false}`, mint)
	if warnings := plan.json["warnings"].([]any); len(warnings) != 1 || warnings[0].(object)["code"] != "addresses_unknown" {
		t.Errorf("warnings: %v", warnings)
	}
}

func TestLargePlanRequests(t *testing.T) {
	t.Parallel()
	e := newPlannable(t)
	a, _ := e.page("A")
	page := strings.TrimPrefix(a, "/sites/ice/pages/")
	ids := strings.TrimSuffix(strings.Repeat(page+",", 30000), ",")
	if len(ids) < maxBody {
		t.Fatal("the request is not large")
	}
	e.plan(`{"kind": "edit_pages", "pages": {"ids": [%s]}, "archived": true}`, ids)
	e.want(e.with("POST", "/sites/ice/plans", `{"kind": "rename_term", "name": "`+strings.Repeat("x", maxPlanBody)+`"}`), 413, CodeTooLarge)
}
