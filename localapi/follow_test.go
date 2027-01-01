package localapi

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/sitequery"
)

// quickly is how often the tests look at the files. The service does not look
// more than once a second.
const quickly = 500 * time.Millisecond

// watched is a site that a client has open, with its files.
type watched struct {
	*paired
	site *openSite
	dir  string
	last string
}

// watch opens the site, and waits until Hugo was asked for the URLs.
func watch(t *testing.T) (w *watched) {
	t.Helper()
	p, site := openIce(t)
	w = &watched{paired: p, site: site, dir: string(site.listed.Folder)}
	site.loading.Lock()
	site.outsideWork.every = quickly
	site.loading.Unlock()
	w.hugoAnswered()
	w.settle()
	return w
}

// hugoAnswered waits until Hugo was asked for the URLs, after which the version
// changes once more. That can take longer than settle waits.
func (w *watched) hugoAnswered() {
	w.t.Helper()
	w.waitFor("ice", func(r reply) bool { return r.json["urls_error"] != engine.URLsNotAsked })
}

func (w *watched) version() string {
	w.t.Helper()
	r := w.do("GET", "/sites/ice/version")
	text, _ := r.json["version"].(string)
	if r.StatusCode != 200 || text == "" {
		w.t.Fatalf("the version: %d %s", r.StatusCode, r.text)
	}
	return text
}

// settle waits until the version stays the same, and remembers it.
func (w *watched) settle() {
	w.t.Helper()
	for still := time.Now(); time.Since(still) < time.Second; time.Sleep(50 * time.Millisecond) {
		if now := w.version(); now != w.last {
			w.last, still = now, time.Now()
		}
	}
}

func (w *watched) write(file, text string) {
	w.t.Helper()
	err := os.WriteFile(filepath.Join(w.dir, file), []byte(text), 0o644)
	if err != nil {
		w.t.Fatal(err)
	}
}

// until asks for the version as the GUI does until done, which then must be
// because the version is another one. All the while the site can be used.
func (w *watched) until(what string, done func() bool) {
	w.t.Helper()
	for end := time.Now().Add(40 * time.Second); !done(); time.Sleep(50 * time.Millisecond) {
		w.version()
		if r := w.do("GET", "/sites/ice/pages"); r.StatusCode != 200 {
			w.t.Fatalf("%s: the pages meanwhile: %s", what, r.text)
		}
		if time.Now().After(end) {
			w.t.Fatalf("%s: not noticed; %s", what, w.do("GET", "/sites/ice").text)
		}
	}
	if w.version() == w.last {
		w.t.Errorf("%s: the version is the same", what)
	}
	w.settle()
}

// page returns the page that has a file, or nil.
func (w *watched) page(file string) object {
	items := w.do("GET", "/sites/ice/pages").items()
	i := slices.IndexFunc(items, func(i any) bool { return i.(object)["path"] == file })
	if i < 0 {
		return nil
	}
	return items[i].(object)
}

func (w *watched) loads() int {
	return strings.Count(w.logged.String(), "files changed, and the site was loaded again")
}

func TestChangesOutsideJavert(t *testing.T) {
	t.Parallel()
	w := watch(t)
	w.write("content/new.md", "---\ntitle: New\n---\n")
	w.until("a new page", func() bool { return w.page("content/new.md") != nil })
	id := w.page("content/new.md")["id"]
	address := fmt.Sprintf("/sites/ice/pages/%v", id)
	opened := w.do("GET", address)

	w.write("content/new.md", "---\ntitle: Newer\n---\n")
	w.until("an edit", func() bool { return w.page("content/new.md")["title"] == "Newer" })
	if got := w.page("content/new.md")["id"]; got != id {
		t.Errorf("the page has the id %v, and had %v", got, id)
	}

	// What a client opened before must not go over it.
	r := w.with("PATCH", address, `{"fields": {"title": "Mine"}}`, "If-Match", opened.Header.Get("ETag"))
	data, err := os.ReadFile(filepath.Join(w.dir, "content/new.md"))
	if r.StatusCode != 412 || err != nil || string(data) != "---\ntitle: Newer\n---\n" {
		t.Errorf("a save of the old page: %d %s; the file is %s", r.StatusCode, r.text, data)
	}

	// Halfway through typing: the page stays as it was, until it is mended.
	loads := w.loads()
	w.write("content/new.md", "---\ntitle: [Newest\n---\n")
	w.until("a page that is broken", func() bool {
		return strings.Contains(w.do("GET", "/sites/ice").json["load_error"].(string), "content/new.md")
	})
	if got := w.page("content/new.md"); got == nil || got["title"] != "Newer" || w.loads() != loads {
		t.Errorf("the broken page is %v", got)
	}
	w.write("content/new.md", "---\ntitle: Newest\n---\n")
	w.until("a page that is mended", func() bool { return w.page("content/new.md")["title"] == "Newest" })
	if r = w.do("GET", "/sites/ice"); r.json["load_error"] != "" {
		t.Errorf("after mending: %s", r.text)
	}

	w.write("hugo.yaml", iceSite["hugo.yaml"]+"x: [\n")
	w.until("a config that is broken", func() bool { return w.do("GET", "/sites/ice").json["load_error"] != "" })
	revision := w.do("GET", "/sites/ice").json["revision"]
	w.write("hugo.yaml", strings.Replace(iceSite["hugo.yaml"], "title: Ice", "title: Snow", 1))
	w.until("a new config", func() bool {
		r := w.do("GET", "/sites/ice")
		return r.json["title"] == "Snow" && r.json["load_error"] == ""
	})

	if got := w.do("GET", "/sites/ice").json["revision"]; got == revision {
		t.Error("the revision is the same after a change of the config")
	}

	err = os.Remove(filepath.Join(w.dir, "content/new.md"))
	if err != nil {
		t.Fatal(err)
	}
	w.until("a page that is deleted", func() bool { return w.page("content/new.md") == nil })
	w.want(w.do("GET", address), 404, CodeNotFound)
}

// TestOwnSavesAreNoChange: only what others do is loaded.
func TestOwnSavesAreNoChange(t *testing.T) {
	t.Parallel()
	w := watch(t)
	err := w.site.write(t.Context(), saveTitle("Saved"))
	if err != nil {
		t.Fatal(err)
	}
	w.hugoAnswered()
	w.settle()
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if w.version() != w.last {
			t.Fatal("the version changed after the save")
		}
	}
	if w.loads() != 0 {
		t.Errorf("the site was loaded again after a save")
	}
}

func TestChangesOutsideWithUnsavedEdits(t *testing.T) {
	t.Parallel()
	w := watch(t)
	edit := func(query string) {
		t.Helper()
		_, err := w.site.engine.DB().ExecContext(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
	}
	edit(`INSERT INTO fields (page_id, key, value, ord) SELECT min(id), 'mine', '1', 99 FROM pages`)
	w.write("content/new.md", "---\ntitle: New\n---\n")
	unsaved := func() bool { return w.do("GET", "/sites/ice").json["unsaved_edits"] == true }
	w.until("unsaved edits", unsaved)
	if w.page("content/new.md") != nil {
		t.Error("the files were read over unsaved edits")
	}
	edit(`DELETE FROM fields WHERE key = 'mine'`)
	w.until("no more edits", func() bool { return !unsaved() })
	if w.page("content/new.md") == nil {
		t.Error("the change was not taken up afterwards")
	}
}

// TestSiteCanBeUsedWhileItLoads has a load that goes on for as long as needed.
func TestSiteCanBeUsedWhileItLoads(t *testing.T) {
	t.Parallel()
	w := watch(t)
	before := w.do("GET", "/sites/ice/pages").text
	w.site.loading.Lock()
	defer w.site.loading.Unlock()
	tx, err := w.site.engine.DB().BeginTx(t.Context(), nil)
	if err == nil {
		_, err = tx.ExecContext(t.Context(), `UPDATE site SET loaded = 0, revision = 'x'; DELETE FROM page_terms; DELETE FROM fields; DELETE FROM pages`)
	}
	if err != nil {
		t.Fatal(err)
	}
	if got := w.do("GET", "/sites/ice/pages"); got.StatusCode != 200 || got.text != before {
		t.Errorf("the pages during a load: %s", got.text)
	}
	if w.version() != w.last {
		t.Error("the version changed before the load was done")
	}
	err = tx.Rollback()
	if err != nil {
		t.Fatal(err)
	}
}

// TestVersionStartsNothing: a site that is asleep is not loaded, and the files
// of one that nobody has open are not looked at.
func TestVersionStartsNothing(t *testing.T) {
	t.Parallel()
	w := watch(t)
	w.want(w.do("GET", "/sites/none/version"), 404, CodeNotFound)
	w.site.asked.Store(time.Now().Add(-openFor).UnixNano())
	w.write("content/new.md", "---\ntitle: New\n---\n")
	time.Sleep(4 * time.Second)
	if w.loads() != 0 {
		t.Error("the files of a site that nobody has open were looked at")
	}
	w.want(w.with("PATCH", "/sites/ice", `{"archived":true}`), 200, "")
	w.stop()
	again := startService(t, w.folder)
	p := &paired{testService: again, token: w.token, origin: w.origin}
	site, err := p.shelf.look("ice")
	for range 20 {
		r := p.do("GET", "/sites/ice/version")
		if err != nil || r.StatusCode != 200 {
			t.Fatalf("asleep: %v, %s", err, r.text)
		}
	}
	state, _ := site.status()
	if state != Asleep {
		t.Errorf("asking for the version made the site %s", state)
	}
}

// TestLayoutChangesAreTakenUp: a layout can have a say in the addresses, so Hugo
// is asked again, and the old ones stay until it has answered.
func TestLayoutChangesAreTakenUp(t *testing.T) {
	t.Parallel()
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	w := watch(t)
	address := func() (url string) {
		err := w.site.read(t.Context(), func(q sitequery.Querier) error {
			return q.QueryRowContext(t.Context(), `SELECT coalesce(max(url), '') FROM hugo_pages WHERE made_from = 'generated'`).Scan(&url)
		})
		if err != nil {
			t.Fatal(err)
		}
		return url
	}
	for _, dir := range []string{"content/made", "layouts/_partials"} {
		err = os.MkdirAll(filepath.Join(w.dir, dir), 0o755)
		if err != nil {
			t.Fatal(err)
		}
	}
	w.write("layouts/_partials/path.html", "old")
	w.write("content/made/_content.gotmpl", `{{ $.AddPage (dict "path" (partial "path.html" .) "title" "M") }}`)
	w.until("a content adapter", func() bool { return address() == "/made/old/" })
	w.write("layouts/_partials/path.html", "new")
	w.until("a layout", func() bool {
		now := address()
		if now == "" {
			t.Error("the address was unknown meanwhile")
		}
		return now == "/made/new/"
	})
	if w.loads() != 0 {
		t.Error("the site was loaded again for a layout")
	}
}
