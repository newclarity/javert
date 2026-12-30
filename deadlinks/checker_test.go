package deadlinks

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"
)

func TestOnlyThePublicInternet(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "127.9.9.9", "10.1.2.3", "172.16.0.1", "172.31.255.255", "192.168.1.1", "169.254.169.254", "0.0.0.0", "0.1.2.3",
		"100.64.0.1", "192.0.0.8", "198.18.0.1", "224.0.0.1", "240.0.0.1", "255.255.255.255", "::", "::1", "fe80::1", "fe80::1%en0", "fc00::1", "fd12::1", "ff02::1",
		"::ffff:127.0.0.1", "::ffff:192.168.0.1", "64:ff9b::7f00:1", "2002:7f00:1::", "2001:db8::1", "fec0::1"} {
		host := address
		if strings.Contains(address, ":") {
			host = "[" + address + "]"
		}
		if err := checkPublic(host + ":443"); !errors.Is(err, ErrNotPublic) {
			t.Errorf("%s: %v", address, err)
		}
	}
	for _, address := range []string{"1.1.1.1:443", "172.15.0.1:80", "172.32.0.1:80", "100.63.0.1:80", "[2606:4700::1111]:443", "[::ffff:1.1.1.1]:80"} {
		if err := checkPublic(address); err != nil {
			t.Errorf("%s: %v", address, err)
		}
	}
}

// TestNeverAsksThisNetwork uses the asker as it is outside of tests.
func TestNeverAsksThisNetwork(t *testing.T) {
	var asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	defer server.Close()
	port := server.URL[strings.LastIndex(server.URL, ":"):]
	a := newAsker(false)
	for _, link := range []string{server.URL, "http://localhost" + port + "/", "http://[::ffff:127.0.0.1]" + port + "/", "http://0.0.0.0" + port + "/", "http://2130706433" + port + "/"} {
		got := a.ask(t.Context(), link)
		if got.verdict == fine || got.reached {
			t.Errorf("%s: %+v", link, got)
		}
	}
	if asked.Load() > 0 {
		t.Errorf("this computer was asked %d times", asked.Load())
	}
}

func TestVerdicts(t *testing.T) {
	var mu sync.Mutex
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods = append(methods, r.Method)
		mu.Unlock()
		if r.Header.Get("User-Agent") != "Javert" || r.Header.Get("Referer") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("the headers are %v", r.Header)
		}
		w.Header().Set("Set-Cookie", "a=b")
		var code int
		_, err := fmt.Sscanf(r.URL.Path, "/%d", &code)
		switch {
		case r.URL.Path == "/no-head" && r.Method == http.MethodHead:
			code = 405
		case r.URL.Path == "/to-ok":
			w.Header().Set("Location", "/200")
			code = 301
		case r.URL.Path == "/to-gone":
			w.Header().Set("Location", "/404")
			code = 302
		case r.URL.Path == "/loop":
			w.Header().Set("Location", "/loop")
			code = 302
		case err != nil:
			code = 200
		}
		w.WriteHeader(code)
	}))
	defer server.Close()
	a := newAsker(true)
	for path, want := range map[string]answer{
		"/200": {verdict: fine, reason: "", reached: true}, "/no-head": {verdict: fine, reason: "", reached: true}, "/to-ok": {verdict: fine, reason: "", reached: true}, "/to-gone": {verdict: missing, reason: "404 Not Found", reached: true}, "/404": {verdict: missing, reason: "404 Not Found", reached: true},
		"/410": {verdict: missing, reason: "410 Gone", reached: true}, "/401": {verdict: refused, reason: "401 Unauthorized", reached: true}, "/403": {verdict: refused, reason: "403 Forbidden", reached: true}, "/429": {verdict: refused, reason: "429 Too Many Requests", reached: true},
		"/999": {verdict: refused, reason: "999", reached: true}, "/500": {verdict: failing, reason: "500 Internal Server Error", reached: true}, "/loop": {verdict: failing, reason: "it leads from one address to another without end", reached: true},
	} {
		if got := a.ask(t.Context(), server.URL+path); got != want {
			t.Errorf("%s: %+v, want %+v", path, got, want)
		}
	}
	if !slices.Contains(methods, http.MethodGet) || !slices.Contains(methods, http.MethodHead) {
		t.Errorf("asked with %q", methods)
	}
	secure := httptest.NewTLSServer(http.NotFoundHandler())
	secure.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)
	defer secure.Close()
	if got := a.ask(t.Context(), secure.URL); got.verdict != failing || got.reason != "its certificate is not valid" {
		t.Errorf("certificate: %+v", got)
	}
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	if got := a.ask(t.Context(), gone.URL); got.verdict != failing || got.reached {
		t.Errorf("nobody there: %+v", got)
	}
}

func TestLearnsOverDays(t *testing.T) {
	first := time.Date(2026, 5, 1, 9, 0, 0, 0, time.Local)
	down, notFound, no, ok := answer{verdict: failing, reason: "x", reached: false}, answer{verdict: missing, reason: "404", reached: true}, answer{verdict: refused, reason: "403", reached: true}, answer{verdict: fine, reason: "", reached: true}
	for name, tt := range map[string]struct {
		answers []answer
		dead    []bool
	}{
		"not found at once":            {[]answer{notFound, ok}, []bool{true, false}},
		"down for one day":             {[]answer{down, ok, down}, []bool{false, false, false}},
		"down for two":                 {[]answer{down, down, ok}, []bool{false, true, false}},
		"refuses programs":             {[]answer{no, no, no}, []bool{false, false, false}},
		"not found, then refuses":      {[]answer{notFound, no}, []bool{true, true}},
		"down, then refuses, and down": {[]answer{down, no, down}, []bool{false, false, false}},
	} {
		l := &link{}
		for i, got := range tt.answers {
			l.learn(got, first.AddDate(0, 0, i))
			if l.dead() != tt.dead[i] {
				t.Errorf("%s: on day %d dead is %v", name, i+1, l.dead())
			}
		}
	}
	l := &link{}
	l.learn(down, first)
	l.learn(down, first.Add(5*time.Hour))
	if l.dead() {
		t.Error("twice on one day counts as dead")
	}
}

func newTestChecker(t *testing.T, files map[string]string) (c *Checker, dir string) {
	t.Helper()
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	dir = t.TempDir()
	for name, text := range files {
		name = filepath.Join(dir, name)
		err := os.MkdirAll(filepath.Dir(name), 0o755)
		if err == nil {
			err = os.WriteFile(name, []byte(text), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	c = NewChecker(Args{Dir: dt.DirPath(dir), Work: dt.DirPath(filepath.Join(t.TempDir(), "work")), Logger: slog.New(slog.DiscardHandler), Local: true})
	c.pause = time.Millisecond
	t.Cleanup(c.Close)
	return c, dir
}

func (c *Checker) run(t *testing.T) (s Status) {
	t.Helper()
	c.Start()
	// A second one changes nothing.
	c.Start()
	c.Wait()
	s, err := c.Status()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func describe(s Status) (lines []string) {
	for _, d := range s.Dead {
		line := d.URL[strings.LastIndex(d.URL, "/"):] + " " + d.Reason
		for _, p := range d.Pages {
			line += " " + p.Path + "=" + p.URL
		}
		lines = append(lines, line)
	}
	return lines
}

func TestChecksASite(t *testing.T) {
	var mu sync.Mutex
	var now, most int
	asked := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		now++
		most = max(most, now)
		asked[r.URL.Path]++
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		mu.Lock()
		now--
		mu.Unlock()
		switch r.URL.Path {
		case "/gone", "/image.png":
			w.WriteHeader(http.StatusNotFound)
		case "/down":
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer server.Close()
	at := server.URL
	c, dir := newTestChecker(t, map[string]string{
		"hugo.yaml":        "baseURL: https://x.test/sub/\nmarkup: {goldmark: {renderer: {unsafe: true}}}\n",
		"layouts/all.html": `<link rel="preconnect" href="` + at + `/hint">{{ .Content }}`,
		"content/a.md":     "[one](" + at + "/gone#part) [two](" + at + "/fine) [own](https://x.test/sub/b/) [mail](mailto:a@b.test) `" + at + "/code`\n\n    " + at + "/pre\n",
		"content/b.md":     "[one](" + at + "/gone) [down](" + at + "/down) ![i](" + at + "/image.png) [secret](" + strings.Replace(at, "http://", "http://me:pass@", 1) + "/secret)\n",
	})
	s, err := c.Status()
	if err != nil || s.State != Never || !c.Due() {
		t.Errorf("at first: %+v, %v", s, err)
	}
	day := time.Now()
	c.now = func() time.Time { return day }
	s = c.run(t)
	want := []string{"/gone 404 Not Found content/a.md=/sub/a/ content/b.md=/sub/b/", "/image.png 404 Not Found content/b.md=/sub/b/"}
	if got := describe(s); s.State != Done || s.Err != nil || !slices.Equal(got, want) || s.Links != 4 || s.Checked != 4 || !s.Finished.Equal(day) {
		t.Errorf("%+v, %q", s, got)
	}
	if most > 1 {
		t.Errorf("%d requests at once to one host", most)
	}
	for _, path := range []string{"/hint", "/secret", "/code", "/pre"} {
		if asked[path] > 0 {
			t.Errorf("%s was asked", path)
		}
	}
	// Soon after, nothing is asked again.
	before := asked["/fine"] + asked["/gone"]
	c.run(t)
	if asked["/fine"]+asked["/gone"] != before || c.Due() {
		t.Error("a link was asked twice in a day")
	}
	// The next day. One of the links is not in the site any more.
	day = day.AddDate(0, 0, 1)
	err = os.WriteFile(filepath.Join(dir, "content/a.md"), []byte("Nothing.\n"), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"/down 502 Bad Gateway content/b.md=/sub/b/", "/gone 404 Not Found content/b.md=/sub/b/", "/image.png 404 Not Found content/b.md=/sub/b/"}
	if got := describe(c.run(t)); !slices.Equal(got, want) {
		t.Errorf("the next day: %q", got)
	}
	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 3 {
		t.Errorf("in the site: %v, %v", left, err)
	}
	// Another program knows the same.
	again := NewChecker(c.args)
	s, err = again.Status()
	if err != nil || s.State != Done || !slices.Equal(describe(s), want) {
		t.Errorf("another one: %+v, %v", s, err)
	}
}

func TestOffline(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	address := server.URL
	server.Close()
	c, dir := newTestChecker(t, map[string]string{"hugo.yaml": "baseURL: " + address + "/\n", "layouts/all.html": "{{ .Content }}",
		"content/a.md": "[a](" + strings.Replace(address, "127.0.0.1", "localhost", 1) + "/a)\n"})
	s := c.run(t)
	if s.State != Failed || !errors.Is(s.Err, ErrOffline) || len(s.Dead) > 0 || !s.Finished.IsZero() {
		t.Errorf("%+v", s)
	}
	// The site itself answers, so it is the other one that is down.
	own := httptest.NewServer(http.NotFoundHandler())
	defer own.Close()
	err := os.WriteFile(filepath.Join(dir, "hugo.yaml"), []byte("baseURL: "+own.URL+"/\n"), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	s = c.run(t)
	if s.State != Done || s.Err != nil || s.Links != 1 {
		t.Errorf("%+v", s)
	}
	err = os.WriteFile(filepath.Join(dir, "hugo.yaml"), []byte("title: [\n"), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if s = c.run(t); s.State != Failed || !errors.Is(s.Err, ErrBuilding) {
		t.Errorf("a site that cannot be built: %+v", s)
	}
}

// TestCutOff: what was found before the end is kept.
func TestCutOff(t *testing.T) {
	stop := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/b" {
			once.Do(func() { close(stop) })
			<-r.Context().Done()
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	c, _ := newTestChecker(t, map[string]string{"hugo.yaml": "baseURL: https://x.test/\n", "layouts/all.html": "{{ .Content }}",
		"content/a.md": "[a](" + server.URL + "/a) [b](" + server.URL + "/b) [c](" + server.URL + "/c)\n"})
	c.Start()
	<-stop
	c.Close()
	s, err := c.Status()
	if err != nil || !slices.Equal(describe(s), []string{"/a 404 Not Found content/a.md=/a/"}) || s.Checked != 1 || !s.Finished.IsZero() {
		t.Errorf("%+v, %v", s, err)
	}
}
