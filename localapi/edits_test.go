package localapi

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/internal/testgit"
	"github.com/newclarity/javert/pageedit"
)

// with sends a request with a body, and more headers.
func (p *paired) with(method, path, body string, headers ...string) reply {
	p.t.Helper()
	return p.send(method, basePath+path, body, append([]string{"Authorization", "Bearer " + p.token, "Origin", p.origin}, headers...)...)
}

// editable is a site in a Git repository.
type editable struct {
	*paired
	dir string
}

func newEditable(t *testing.T) (e *editable, r testgit.Repo) {
	t.Helper()
	s := startService(t, newTestFolder(t))
	e = &editable{dir: s.addSite("ice", map[string]string{
		"hugo.yaml":                    "baseURL: https://ice.test/\ntitle: Ice\ntaxonomies: {flavour: flavours}\n",
		"content/_index.md":            "---\ntitle: Home\n---\n",
		"content/old.md":               "---\ntitle: Old # sweet\nflavours: [Mint]\n---\nText.\n",
		"content/draft.md":             "---\ntitle: Draft\ndraft: true\n---\n",
		"content/cone/index.md":        "---\ntitle: Cone\ndraft: true\n---\n",
		"content/cone/picture.svg":     "<svg><script>alert(1)</script></svg>",
		"content/cone/deep/readme.txt": "Read me.\n",
	})}
	r = testgit.New(t, e.dir)
	r.Commit(9 * time.Hour)
	r.Write("content/recent.md", "---\ntitle: Recent\n---\n")
	r.Commit(time.Hour)
	e.paired = s.pair(s.newCode(), extension)
	e.waitFor("ice", ready)
	return e, r
}

// page returns the path and the ETag of the page with a title.
func (e *editable) page(title string) (path, etag string) {
	e.t.Helper()
	items := e.do("GET", "/sites/ice/pages?q="+title).items()
	if len(items) != 1 {
		e.t.Fatalf("%d pages with the title %s", len(items), title)
	}
	path = "/sites/ice/pages/" + strconv.Itoa(int(items[0].(object)["id"].(float64)))
	return path, e.do("GET", path).Header.Get("ETag")
}

func (e *editable) read(name string) string {
	e.t.Helper()
	data, err := os.ReadFile(filepath.Join(e.dir, name))
	if err != nil && !os.IsNotExist(err) {
		e.t.Fatal(err)
	}
	return string(data)
}

func detail(r reply, name string) any {
	details, _ := r.json["details"].(object)
	return details[name]
}

// allowed returns what a page's reply says about one way to take it down.
func allowed(r reply, what string) (ok bool, code any, until any) {
	may, _ := r.json["take_down"].(object)[what].(object)
	ok, _ = may["allowed"].(bool)
	return ok, may["code"], may["until"]
}

func TestCreateChangeDelete(t *testing.T) {
	e, _ := newEditable(t)
	r := e.with("POST", "/sites/ice/pages", `{"section": "cups", "fields": {"title": "Two Cups", "rating": 4}, "terms": {"flavours": ["Lime"]}, "body": "Hello.\n"}`)
	e.want(r, 201, "")
	const file = "content/cups/two-cups/index.md"
	if got := e.read(file); got != "---\ntitle: Two Cups\ndraft: true\nrating: 4\nflavours:\n  - Lime\n---\nHello.\n" {
		t.Errorf("the file is %s", got)
	}
	path := strings.TrimPrefix(r.Header.Get("Location"), basePath)
	if got := e.do("GET", path); got.json["path"] != file || got.Header.Get("ETag") != r.Header.Get("ETag") {
		t.Errorf("at %s: %s", path, got.text)
	}
	e.want(e.with("POST", "/sites/ice/pages", `{"section": "cups", "slug": "two-cups"}`), 409, CodeAlreadyExists)

	r = e.with("PATCH", path, `{"fields": {"rating": null}, "archived": true}`, "If-Match", r.Header.Get("ETag"))
	e.want(r, 200, "")
	if got := e.read(file); got != "---\ntitle: Two Cups\ndraft: true\narchived: true\nflavours:\n  - Lime\n---\nHello.\n" {
		t.Errorf("the file is %s", got)
	}
	same := e.with("PATCH", path, `{"archived": true}`, "If-Match", r.Header.Get("ETag"))
	if same.StatusCode != 200 || same.json["change"] != nil {
		t.Errorf("nothing to change: %s", same.text)
	}
	r = e.with("DELETE", path, `{"reason": "Broken"}`, "If-Match", r.Header.Get("ETag"))
	e.want(r, 200, "")
	e.want(e.do("GET", path), 404, CodeNotFound)
	if e.read(file) != "" {
		t.Error("the file is still there")
	}
	// The history says who, through what and why.
	site, err := e.shelf.find("ice")
	if err != nil {
		t.Fatal(err)
	}
	history, err := site.engine.History(t.Context())
	want := engine.By{Author: "Ann Author", Source: engine.Source{Kind: engine.SourceBrowser, ID: e.id, Name: "Test"}}
	if err != nil || len(history) != 3 || history[0].By != want || history[0].Reason != "Broken" || float64(history[0].ID) != r.json["change"] {
		t.Errorf("%+v, %v", history, err)
	}
	_, err = site.engine.Undo(t.Context(), history[0].ID, engine.UndoRequest{By: want})
	if err != nil {
		t.Fatal(err)
	}
	if e.do("GET", path).json["path"] != file {
		t.Error("the page is not back with its id")
	}
}

func TestPreconditions(t *testing.T) {
	e, r := newEditable(t)
	path, etag := e.page("Old")
	const change = `{"fields": {"rating": 1}}`
	for _, method := range []string{"PATCH", "DELETE"} {
		body := map[string]string{"PATCH": change}[method]
		e.want(e.with(method, path, body), 428, CodeVersionMissing)
		for _, bad := range []string{"*", "abc", `W/"abc"`, `"a", "b"`, `""`, ""} {
			e.want(e.with(method, path, body, "If-Match", bad), 400, CodeBadRequest)
		}
		e.want(e.with(method, path, body, "If-Match", etag, "If-Match", etag), 400, CodeBadRequest)
		e.want(e.with(method, path, body, "If-Match", etag, "If-None-Match", "*"), 400, CodeBadRequest)
		got := e.with(method, path, body, "If-Match", `"other"`)
		e.want(got, 412, CodePageChanged)
		if detail(got, "current_etag") != etag {
			t.Errorf("%s: the current version is %v, not %s", method, detail(got, "current_etag"), etag)
		}
	}
	// Edited outside Javert, in another key, and not loaded since.
	edited := "---\ntitle: Old # sweet\nflavours: [Mint, Lime]\n---\nText.\n"
	r.Write("content/old.md", edited)
	got := e.with("PATCH", path, change, "If-Match", etag)
	e.want(got, 412, CodePageChanged)
	now, _ := detail(got, "current_etag").(string)
	if now == etag || e.read("content/old.md") != edited {
		t.Errorf("the current version is %s; the file is %s", now, e.read("content/old.md"))
	}
	// The page is loaded again, so the client can go on from there.
	if page := e.do("GET", path); page.Header.Get("ETag") != now || len(page.json["terms"].(object)["flavours"].([]any)) != 2 {
		t.Errorf("the page is %s", page.text)
	}
	e.want(e.with("PATCH", path, change, "If-Match", now), 200, "")
	// Deleted outside Javert.
	path, etag = e.page("Draft")
	err := os.Remove(filepath.Join(e.dir, "content/draft.md"))
	if err != nil {
		t.Fatal(err)
	}
	got = e.with("DELETE", path, "", "If-Match", etag)
	e.want(got, 412, CodePageChanged)
	if value, there := got.json["details"].(object)["current_etag"]; !there || value != nil {
		t.Errorf("the current version is %v", value)
	}
}

// TestTakeDowns checks that a browser cannot break the URL of a page that was
// published for long, and that the page says so beforehand.
func TestTakeDowns(t *testing.T) {
	e, r := newEditable(t)
	const makeDraft = `{"fields": {"draft": true}}`
	path, etag := e.page("Old")
	page := e.do("GET", path)
	for _, what := range []string{"delete", "make_draft"} {
		if ok, code, until := allowed(page, what); ok || code != CodeWasPublished || until != nil {
			t.Errorf("%s: %v, %v, %v", what, ok, code, until)
		}
	}
	for method, body := range map[string]string{"PATCH": makeDraft, "DELETE": ""} {
		got := e.with(method, path, body, "If-Match", etag)
		e.want(got, 409, CodeWasPublished)
		pages, _ := detail(got, "refused_pages").([]any)
		if len(pages) != 1 || pages[0].(object)["path"] != "content/old.md" || pages[0].(object)["first_published"] == nil || detail(got, "grace_seconds") != 14400.0 {
			t.Errorf("%s: %s", method, got.text)
		}
	}
	e.want(e.with("PATCH", path, `{"archived": true}`, "If-Match", etag), 200, "")

	path, etag = e.page("Recent")
	page = e.do("GET", path)
	ok, code, until := allowed(page, "delete")
	at, err := time.Parse(time.RFC3339, until.(string))
	if !ok || code != nil || err != nil || time.Until(at) < 2*time.Hour || time.Until(at) > 3*time.Hour {
		t.Errorf("recent: %v, %v, %v", ok, code, until)
	}
	got := e.with("PATCH", path, makeDraft, "If-Match", etag)
	e.want(got, 200, "")
	e.want(e.with("DELETE", path, "", "If-Match", got.Header.Get("ETag")), 200, "")

	path, etag = e.page("Home")
	if ok, code, _ := allowed(e.do("GET", path), "delete"); ok || code != CodeNotDeletable {
		t.Errorf("home: %v, %v", ok, code)
	}
	e.want(e.with("DELETE", path, "", "If-Match", etag), 409, CodeNotDeletable)
	e.want(e.with("PATCH", path, makeDraft, "If-Match", etag), 409, CodeWasPublished)

	// Nobody can tell without the history.
	path, etag = e.page("Draft")
	err = os.Rename(filepath.Join(r.Dir, ".git"), filepath.Join(t.TempDir(), "moved"))
	if err != nil {
		t.Fatal(err)
	}
	if ok, code, _ := allowed(e.do("GET", path), "delete"); ok || code != CodePublicationUnknown {
		t.Errorf("unknown: %v, %v", ok, code)
	}
	e.want(e.with("DELETE", path, "", "If-Match", etag), 409, CodePublicationUnknown)
	if e.read("content/draft.md") == "" {
		t.Error("the page was deleted")
	}
}

func TestURLChanges(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	e, _ := newEditable(t)
	path, etag := e.page("Old")
	const move = `{"fields": {"slug": "new"}}`
	// Which version it is comes before what happens to the URL.
	e.want(e.with("PATCH", path, move, "If-Match", `"other"`), 412, CodePageChanged)
	got := e.with("PATCH", path, move, "If-Match", etag)
	e.want(got, 409, CodeURLWouldChange)
	pages, _ := detail(got, "refused_pages").([]any)
	if len(pages) != 1 {
		t.Fatalf("refused: %s", got.text)
	}
	if p := pages[0].(object); p["old_url"] != "/old/" || p["new_url"] != "/new/" || p["path"] != "content/old.md" || p["code"] != CodeURLWouldChange || p["first_published"] == nil {
		t.Errorf("refused: %s", got.text)
	}
	got = e.with("PATCH", path, `{"fields": {"expiryDate": "2020-01-01"}, "redirect": true}`, "If-Match", etag)
	e.want(got, 409, CodeWasPublished)
	if p := detail(got, "refused_pages").([]any)[0].(object); p["old_url"] != "/old/" || p["new_url"] != nil {
		t.Errorf("expired: %s", got.text)
	}
	got = e.with("PATCH", path, `{"fields": {"slug": "recent"}, "redirect": true}`, "If-Match", etag)
	e.want(got, 409, CodeURLTaken)
	if detail(got, "taken_by") != "content/recent.md" || detail(got, "url") != "/recent/" || detail(got, "path") != "content/old.md" {
		t.Errorf("taken: %s", got.text)
	}
	got = e.with("PATCH", path, `{"fields": {"slug": "new"}, "redirect": true}`, "If-Match", etag)
	e.want(got, 200, "")
	if !strings.Contains(got.text, `"redirects":[{"from":"/old/","to":"/new/"}]`) || !strings.Contains(e.read("content/old.md"), "- /old/") {
		t.Errorf("redirect: %s", got.text)
	}

	// Long after, an undo would break the newer URL.
	site, err := e.shelf.find("ice")
	if err != nil {
		t.Fatal(err)
	}
	_, err = site.engine.DB().ExecContext(t.Context(), `UPDATE changes SET saved_at = '2020-01-01T00:00:00Z'`)
	if err != nil {
		t.Fatal(err)
	}
	change := got.json["change"]
	e.want(e.with("POST", "/sites/ice/changes", fmt.Sprintf(`{"undo": %v}`, change)), 409, CodeURLWouldChange)
	e.want(e.with("POST", "/sites/ice/plans", fmt.Sprintf(`{"kind": "undo", "change": %v}`, change)), 409, CodeURLWouldChange)
	plan := e.with("POST", "/sites/ice/plans", fmt.Sprintf(`{"kind": "undo", "change": %v, "redirect": true}`, change))
	e.want(plan, 201, "")
	if !strings.Contains(plan.text, `"redirects":[{"from":"/new/","to":"/old/"}]`) {
		t.Errorf("the plan: %s", plan.text)
	}
	done := e.with("POST", "/sites/ice/changes", fmt.Sprintf(`{"plan": %q}`, plan.json["id"]))
	e.want(done, 201, "")
	if text := e.read("content/old.md"); !strings.Contains(text, "- /new/") || strings.Contains(text, "slug") {
		t.Errorf("undone:\n%s", text)
	}
	// And the same without a plan.
	_, err = site.engine.DB().ExecContext(t.Context(), `UPDATE changes SET saved_at = '2020-01-01T00:00:00Z'`)
	if err != nil {
		t.Fatal(err)
	}
	again := e.with("POST", "/sites/ice/changes", fmt.Sprintf(`{"undo": %v, "redirect": true}`, done.json["id"]))
	e.want(again, 201, "")
	if text := e.read("content/old.md"); !strings.Contains(text, "- /old/") || !strings.Contains(text, "slug: new") || strings.Contains(text, "- /new/") {
		t.Errorf("done again:\n%s", text)
	}
}

func TestBadEdits(t *testing.T) {
	e, _ := newEditable(t)
	path, etag := e.page("Old")
	for _, body := range []string{"", "{}", "[]", `{"title": "x"}`, `{"fields": {"flavours": ["x"]}}`, `{"fields": {"archived": true}}`, `{"fields": {"a": 1, "A": 2}}`,
		`{"fields": {"a: b": 1}}`, `{"terms": {"nothing": ["x"]}}`, `{"terms": {"flavours": [""]}}`, `{"terms": {"flavours": "x"}}`, `{"fields": []}`, `{"body": 1}`} {
		e.want(e.with("PATCH", path, body, "If-Match", etag), 400, CodeBadRequest)
	}
	for _, body := range []string{"", "{}", `{"slug": "../x"}`, `{"slug": "x", "language": "de"}`, `{"path": "/etc/x.md"}`, `{"path": "layouts/x.md"}`,
		`{"path": ".git/x.md"}`, `{"slug": "x", "format": "org"}`, `{"slug": "x", "unknown": 1}`} {
		e.want(e.with("POST", "/sites/ice/pages", body), 400, CodeBadRequest)
	}
	e.want(e.with("PATCH", "/sites/ice/pages/9999", `{"archived": true}`, "If-Match", etag), 404, CodeNotFound)
	e.want(e.with("DELETE", "/sites/ice/pages/9999", "", "If-Match", etag), 404, CodeNotFound)
	e.want(e.with("DELETE", path, `{"why": "x"}`, "If-Match", etag), 400, CodeBadRequest)
	large := e.with("PATCH", path, `{"body": "`+strings.Repeat("x", maxPageBody)+`"}`, "If-Match", etag)
	e.want(large, 413, CodeTooLarge)
	if e.read("content/old.md") != "---\ntitle: Old # sweet\nflavours: [Mint]\n---\nText.\n" {
		t.Errorf("the page changed: %s", e.read("content/old.md"))
	}
}

func TestPageFiles(t *testing.T) {
	e, _ := newEditable(t)
	path, _ := e.page("Cone")
	files := path + "/files"
	list := e.do("GET", files)
	if list.json["total"] != 2.0 || !strings.Contains(list.text, `"name":"deep/readme.txt"`) || !strings.Contains(list.text, `"content_type":"image/svg+xml"`) {
		t.Errorf("files: %s", list.text)
	}
	if part := e.do("GET", files+"?limit=1&offset=1"); part.json["total"] != 2.0 || len(part.items()) != 1 || part.items()[0].(object)["name"] != "picture.svg" {
		t.Errorf("a part: %s", part.text)
	}
	// What could run as a page never comes as one.
	svg := e.do("GET", files+"/picture.svg")
	if svg.text != e.read("content/cone/picture.svg") || svg.Header.Get("Content-Type") != "application/octet-stream" ||
		svg.Header.Get("Content-Security-Policy") != "default-src 'none'; sandbox" || svg.Header.Get("Content-Disposition") != "attachment" {
		t.Errorf("%v %s", svg.Header, svg.text)
	}
	etag := svg.Header.Get("ETag")
	if list.items()[1].(object)["etag"] != etag {
		t.Errorf("the list has another version than %s: %s", etag, list.text)
	}
	const name = "/deep%2Fnew.png"
	e.want(e.with("PUT", files+name, "x"), 428, CodeVersionMissing)
	added := e.with("PUT", files+name, "\x89PNG\x00", "If-None-Match", "*")
	e.want(added, 201, "")
	if e.read("content/cone/deep/new.png") != "\x89PNG\x00" || added.json["name"] != "deep/new.png" {
		t.Errorf("added: %s", added.text)
	}
	taken := e.with("PUT", files+name, "x", "If-None-Match", "*")
	e.want(taken, 409, CodeAlreadyExists)
	if detail(taken, "current_etag") != added.Header.Get("ETag") {
		t.Errorf("taken: %s", taken.text)
	}
	changed := e.with("PUT", files+name, "x", "If-Match", etag)
	e.want(changed, 412, CodeFileChanged)
	if detail(changed, "current_etag") != added.Header.Get("ETag") {
		t.Errorf("changed: %s", changed.text)
	}
	replaced := e.with("PUT", files+name, "x", "If-Match", added.Header.Get("ETag"))
	e.want(replaced, 200, "")
	// Changed outside Javert, which does not load pictures.
	err := os.WriteFile(filepath.Join(e.dir, "content/cone/deep/new.png"), []byte("mine"), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	for method, body := range map[string]string{"PUT": "x", "DELETE": ""} {
		e.want(e.with(method, files+name, body, "If-Match", replaced.Header.Get("ETag")), 412, CodeFileChanged)
	}
	mine := e.do("GET", files+name)
	e.want(e.with("DELETE", files+name, ""), 428, CodeVersionMissing)
	e.want(e.with("DELETE", files+name, "", "If-Match", mine.Header.Get("ETag")), 200, "")
	e.want(e.do("GET", files+name), 404, CodeNotFound)
	e.want(e.with("DELETE", files+name, "", "If-Match", mine.Header.Get("ETag")), 404, CodeNotFound)
	e.want(e.with("PUT", files+name, "x", "If-Match", mine.Header.Get("ETag")), 412, CodeFileChanged)

	single, _ := e.page("Old")
	if r := e.do("GET", single+"/files"); r.StatusCode != 200 || r.json["total"] != 0.0 {
		t.Errorf("a page without a folder: %s", r.text)
	}
	e.want(e.with("PUT", single+"/files/x.png", "x", "If-None-Match", "*"), 409, CodeNoFolder)
	e.want(e.do("GET", single+"/files/x.png"), 409, CodeNoFolder)
}

// TestFilesStayInTheirFolder tries to reach other files through a page.
func TestFilesStayInTheirFolder(t *testing.T) {
	e, _ := newEditable(t)
	path, etag := e.page("Cone")
	secret := filepath.Join(t.TempDir(), "secret.txt")
	err := os.WriteFile(secret, []byte("secret"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]string{"link.txt": secret, "outside": filepath.Dir(secret), "inside": "../../.git"} {
		err := os.Symlink(to, filepath.Join(e.dir, "content/cone", name))
		if err != nil {
			t.Skip("no links here:", err)
		}
	}
	config := e.read(".git/config")
	for _, name := range []string{"..%2Fold.md", "%2E%2E%2Fold.md", "deep%2F..%2F..%2Fold.md", "%2Fetc%2Fpasswd", "..%5Cold.md", "index.md", "INDEX.md", "_index.md",
		"index.fr.md", ".git%2Fconfig", ".hidden", "a%00b", "link.txt", "outside%2Fsecret.txt", "outside%2Fnew.txt", "inside%2Fconfig", "inside%2Fhooks%2Fpre-commit"} {
		for method, headers := range map[string][]string{"GET": nil, "PUT": {"If-None-Match", "*"}, "DELETE": {"If-Match", etag}} {
			r := e.with(method, path+"/files/"+name, "", headers...)
			if r.StatusCode != 400 && r.StatusCode != 404 || strings.Contains(r.text, "secret") {
				t.Errorf("%s %s: %d %s", method, name, r.StatusCode, r.text)
			}
		}
	}
	data, err := os.ReadFile(secret)
	if err != nil || string(data) != "secret" || e.read(".git/config") != config || e.read("content/old.md") == "" {
		t.Error("a file outside the page's folder changed")
	}
}

func TestLargeFiles(t *testing.T) {
	e, _ := newEditable(t)
	path, _ := e.page("Cone")
	fits := e.with("PUT", path+"/files/big.bin", strings.Repeat("x", pageedit.MaxFile), "If-None-Match", "*")
	e.want(fits, http.StatusCreated, "")
	over := e.with("PUT", path+"/files/bigger.bin", strings.Repeat("x", pageedit.MaxFile+1), "If-None-Match", "*")
	e.want(over, 413, CodeTooLarge)
	if detail(over, "limit") != float64(pageedit.MaxFile) || e.read("content/cone/bigger.bin") != "" {
		t.Errorf("over the limit: %s", over.text)
	}
}
