package preview

import (
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/siteurls/localhugo"
)

const bad = "{{< nothing >}}"

type testSite struct {
	*Site
	t   *testing.T
	dir string
}

func newTestSite(t *testing.T, idle time.Duration, more map[string]string) *testSite {
	t.Helper()
	t.Parallel()
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	ts := &testSite{t: t, dir: t.TempDir()}
	files := map[string]string{"hugo.yaml": "baseURL: https://x.test/sub/\n", "layouts/all.html": "{{ .Title }}|{{ .Content | plainify | strings.TrimSpace }}"}
	for _, name := range []string{"a", "b", "c"} {
		files["content/"+name+".md"] = "---\ntitle: Old\n---\n"
	}
	maps.Copy(files, more)
	for name, text := range files {
		ts.write(name, text)
	}
	ts.Site = NewSite(Args{Hugo: localhugo.Preview{Source: localhugo.Source{Dir: dt.DirPath(ts.dir)}, Work: dt.DirPath(filepath.Join(t.TempDir(), "work"))},
		Logger: slog.New(slog.DiscardHandler), Idle: idle})
	t.Cleanup(ts.close)
	return ts
}

func (ts *testSite) close() {
	err := ts.Close()
	if err != nil {
		ts.t.Error(err)
	}
}

func (ts *testSite) write(name, text string) {
	ts.t.Helper()
	name = filepath.Join(ts.dir, name)
	err := os.MkdirAll(filepath.Dir(name), 0o755)
	if err == nil {
		err = os.WriteFile(name, []byte(text), 0o644)
	}
	if err != nil {
		ts.t.Fatal(err)
	}
}

// put sends a text for the post that is called a, b or c.
func (ts *testSite) put(name, text string) Status {
	ts.t.Helper()
	started := time.Now()
	status, err := ts.Put(int64(name[0]), "content/"+name+".md", []byte("---\ntitle: New\n---\n"+text+"\n"))
	if err != nil {
		ts.t.Fatal(err)
	}
	if took := time.Since(started); took > 100*time.Millisecond {
		ts.t.Errorf("Put took %v", took)
	}
	return status
}

// wait waits until the last text was shown or has failed.
func (ts *testSite) wait(name string) (status Status) {
	ts.t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		status, _ = ts.Status(int64(name[0]))
		if status.UpToDate() || status.FailedRevision == status.Revision {
			return status
		}
	}
	ts.t.Fatalf("%s: waited too long: %+v", name, status)
	return status
}

func (ts *testSite) shows(name, text string) {
	ts.t.Helper()
	status := ts.wait(name)
	if !status.UpToDate() || status.Failure != nil {
		ts.t.Errorf("%s: %+v", name, status)
	}
	if got := ts.get(status.URL); got != "New|"+text {
		ts.t.Errorf("%s shows %q, want %q", name, got, text)
	}
}

func (ts *testSite) fails(name, good string) {
	ts.t.Helper()
	status := ts.wait(name)
	if status.UpToDate() || status.Failure == nil || !strings.Contains(status.Failure.Error(), "nothing") {
		ts.t.Errorf("%s: %+v", name, status)
	}
	if good != "" {
		if got := ts.get(status.URL); got != "New|"+good {
			ts.t.Errorf("%s shows %q, want the last good %q", name, got, good)
		}
	}
}

// get returns what a browser gets.
func (ts *testSite) get(url string) string {
	ts.t.Helper()
	text, err := fetch(url)
	if err != nil {
		ts.t.Fatal(err)
	}
	return text
}

func fetch(url string) (text string, err error) {
	r, err := http.Get(url)
	if err != nil {
		return "", err
	}
	data, err := io.ReadAll(r.Body)
	if r.StatusCode != http.StatusOK {
		text = r.Status + " "
	}
	for name := range r.Header {
		if strings.HasPrefix(name, "Access-Control-") {
			text += name + " "
		}
	}
	if !strings.Contains(r.Header.Get("Cache-Control"), "no-store") {
		text += "can be cached "
	}
	page := scriptTag.ReplaceAllString(string(data), "")
	if r.StatusCode == http.StatusOK && page == string(data) {
		text += "without the script "
	}
	return text + page, err
}

var scriptTag = regexp.MustCompile(`<script src="/_javert/scroll.js" nonce="\w+"></script>`)

func (ts *testSite) current() builder {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.builder
}

func (ts *testSite) server() *localhugo.Server {
	ts.t.Helper()
	server, ok := ts.current().(*localhugo.Server)
	if !ok {
		ts.t.Fatal("there is no server")
	}
	return server
}

func running(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

func TestPostsStayOpen(t *testing.T) {
	ts := newTestSite(t, 0, nil)
	first := ts.put("a", "a1")
	if first.Shown != 0 || first.URL != "" || first.UpToDate() {
		t.Errorf("at first: %+v", first)
	}
	ts.shows("a", "a1")
	status := ts.wait("a")
	if !strings.HasPrefix(status.URL, "http://localhost:") || !strings.HasSuffix(status.URL, "/sub/a/") {
		t.Errorf("URL %s", status.URL)
	}
	pid := ts.server().PID()

	// The first post stays there while a second is opened.
	var gaps atomic.Int32
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				text, err := fetch(status.URL)
				if err != nil || text != "New|a1" {
					gaps.Add(1)
				}
			}
		}
	}()
	ts.put("b", "b1")
	ts.shows("b", "b1")
	time.Sleep(200 * time.Millisecond)
	close(stop)
	<-stopped
	if gaps.Load() > 0 {
		t.Errorf("the first preview was away %d times", gaps.Load())
	}
	if again := ts.wait("a"); again.URL != status.URL {
		t.Errorf("the URL changed to %s", again.URL)
	}
	now := ts.server().PID()
	if now == pid || running(pid) {
		t.Error("the old server still runs")
	}
	// From here on, no more restarts.
	ts.put("a", "a2")
	ts.shows("a", "a2")
	ts.shows("b", "b1")
	for i := range 20 {
		ts.put("b", fmt.Sprintf("many %d", i))
	}
	ts.shows("b", "many 19")
	if ts.server().PID() != now {
		t.Error("the server was started again")
	}
	if !ts.Drop('a') || ts.Drop('a') {
		t.Error("a was not dropped once")
	}
	if _, ok := ts.Status('a'); ok {
		t.Error("a is still open")
	}
	ts.shows("b", "many 19")
	ts.put("a", "a again")
	ts.shows("a", "a again")
	ts.Drop('a')
	ts.Drop('b')
	for end := time.Now().Add(10 * time.Second); running(now) && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	if running(now) {
		t.Error("the server runs without open posts")
	}
}

func TestErrorsStayWithTheirPost(t *testing.T) {
	ts := newTestSite(t, 0, nil)
	ts.put("a", "a1")
	ts.shows("a", "a1")
	ts.put("a", bad)
	ts.fails("a", "a1")
	// A post that is opened with an error keeps no other from being shown.
	ts.put("b", bad)
	ts.fails("b", "")
	ts.put("c", "c1")
	ts.shows("c", "c1")
	ts.fails("a", "a1")
	ts.put("c", "c2")
	ts.shows("c", "c2")
	ts.put("a", "a2")
	ts.shows("a", "a2")
	ts.put("b", "b2")
	ts.shows("b", "b2")
	// One good and one bad at the same time.
	ts.put("a", "a3")
	ts.put("b", bad)
	ts.put("c", "c3")
	ts.shows("a", "a3")
	ts.fails("b", "b2")
	ts.shows("c", "c3")
}

func TestFirstPostWithAnError(t *testing.T) {
	ts := newTestSite(t, 0, nil)
	ts.put("a", bad)
	ts.fails("a", "")
	ts.put("b", "b1")
	ts.shows("b", "b1")
	ts.put("a", "a1")
	ts.shows("a", "a1")
}

// TestSiteIsRepaired breaks something that is not a post.
func TestSiteIsRepaired(t *testing.T) {
	const layout = "layouts/all.html"
	ts := newTestSite(t, 0, nil)
	good, err := os.ReadFile(filepath.Join(ts.dir, layout))
	if err != nil {
		t.Fatal(err)
	}
	ts.put("a", "a1")
	ts.shows("a", "a1")
	ts.write(layout, "{{ nothing }}")
	time.Sleep(time.Second)
	ts.put("a", "a2")
	ts.fails("a", "a1")
	ts.write(layout, string(good))
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		status, _ := ts.Status('a')
		if status.UpToDate() {
			break
		}
	}
	ts.shows("a", "a2")
}

func TestServerDies(t *testing.T) {
	ts := newTestSite(t, 0, nil)
	ts.put("a", "a1")
	ts.shows("a", "a1")
	err := syscall.Kill(ts.server().PID(), syscall.SIGKILL)
	if err != nil {
		t.Fatal(err)
	}
	ts.put("a", "a2")
	ts.shows("a", "a2")
	if _, once := ts.current().(*localhugo.Once); !once {
		t.Errorf("shown by %T", ts.current())
	}
	ts.put("a", bad)
	ts.fails("a", "a2")
	ts.put("a", "a3")
	ts.shows("a", "a3")
	ts.put("b", "b1")
	ts.shows("b", "b1")
	ts.shows("a", "a3")
	ts.server()
}

func TestRest(t *testing.T) {
	ts := newTestSite(t, 700*time.Millisecond, nil)
	ts.put("a", "a1")
	ts.shows("a", "a1")
	url := ts.wait("a").URL
	pid := ts.server().PID()
	time.Sleep(2500 * time.Millisecond)
	if ts.current() != nil || running(pid) {
		t.Error("Hugo still runs")
	}
	// The old URL still works, as it wakes Hugo.
	if got := ts.get(url); got != "New|a1" {
		t.Errorf("after the rest: %s", got)
	}
	time.Sleep(2500 * time.Millisecond)
	if ts.current() != nil {
		t.Error("Hugo does not rest again")
	}
	ts.put("a", "a2")
	ts.shows("a", "a2")
	time.Sleep(2500 * time.Millisecond)
	if status, _ := ts.Status('a'); ts.get(status.URL) != "New|a2" {
		t.Errorf("GET after the rest: %+v", status)
	}
}

// TestNoURLWithoutAPreview breaks the site so that Hugo cannot start.
func TestNoURLWithoutAPreview(t *testing.T) {
	ts := newTestSite(t, 700*time.Millisecond, nil)
	ts.put("a", "a1")
	ts.shows("a", "a1")
	time.Sleep(2500 * time.Millisecond)
	ts.write("hugo.yaml", "baseURL: [\n")
	ts.put("a", "a2")
	status := ts.wait("a")
	if status.URL != "" || status.Shown != 0 || status.Failure == nil {
		t.Errorf("without a preview: %+v", status)
	}
}

func TestOnlyThisComputerAndNothingAfterClose(t *testing.T) {
	ts := newTestSite(t, 0, nil)
	ts.put("a", "a1")
	ts.shows("a", "a1")
	url := ts.wait("a").URL
	pid := ts.server().PID()
	for _, host := range []string{"stranger.test", strings.TrimPrefix(strings.Split(url, "/sub")[0], "http://localhost")} {
		r, err := http.NewRequest("GET", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Host = host
		got, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		if got.StatusCode != http.StatusMisdirectedRequest {
			t.Errorf("host %s: %s", host, got.Status)
		}
	}
	ts.close()
	if running(pid) {
		t.Error("Hugo still runs")
	}
	_, err := fetch(url)
	if err == nil {
		t.Error("the address still answers")
	}
	_, err = ts.Put('a', "content/a.md", nil)
	if err == nil {
		t.Error("a text was taken after the end")
	}
}
