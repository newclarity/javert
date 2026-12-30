package localapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	apiv1 "github.com/newclarity/javert/api/v1"
	"github.com/newclarity/javert/pairing"
	"github.com/newclarity/javert/sitelist"
	"github.com/newclarity/javert/userstate"
)

const (
	extension = "chrome-extension://abcdefghijklmnopabcdefghijklmnop"
	stranger  = "https://stranger.test"
	challenge = "abcdefghijklmnopqrstuvwxyz"
)

var iceSite = map[string]string{
	"hugo.yaml":        "baseURL: https://ice.test/\ntitle: Ice\ntaxonomies: {flavour: flavours}\n",
	"content/cream.md": "---\ntitle: Cream\nflavours: [Mint]\n---\nText.\n",
	"content/old.md":   "---\ntitle: Old\nflavours: [Mint, Lime]\narchived: true\n---\n",
}

// logBuffer collects the log of a service.
type logBuffer struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

// testService is a running service with a state folder of its own.
type testService struct {
	*Service
	t      *testing.T
	folder *userstate.Folder
	list   *sitelist.List
	logged *logBuffer
	// secrets must never be in the log.
	secrets []string
	// answered has the requests that got a good reply, as "GET /sites".
	answered map[string]bool
	stop     func()
}

func newTestFolder(t *testing.T) *userstate.Folder {
	t.Helper()
	folder, err := userstate.Open(dt.DirPath(filepath.Join(t.TempDir(), "state")))
	if err != nil {
		t.Fatal(err)
	}
	return folder
}

// freePorts returns ports that nothing used a moment ago.
func freePorts(t *testing.T, n int) (ports []int) {
	t.Helper()
	for range n {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = l.Close() }()
		ports = append(ports, l.Addr().(*net.TCPAddr).Port)
	}
	return ports
}

func startService(t *testing.T, folder *userstate.Folder) *testService {
	t.Helper()
	return startWith(t, Args{Folder: folder})
}

// startWith is startService with more to say. The logger and the ports are
// filled in.
func startWith(t *testing.T, args Args) *testService {
	t.Helper()
	folder := args.Folder
	s := &testService{t: t, folder: folder, list: sitelist.NewList(folder), logged: &logBuffer{}, answered: map[string]bool{}}
	var err error
	args.Logger, args.Ports = slog.New(slog.NewTextHandler(s.logged, nil)), freePorts(t, 3)
	s.Service, err = Start(args)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	s.stop = sync.OnceFunc(func() {
		cancel()
		err := <-done
		if err != nil {
			t.Errorf("stopping: %v", err)
		}
		for _, secret := range s.secrets {
			if strings.Contains(s.logged.String(), secret) {
				t.Errorf("the log has a secret: %s", s.logged)
			}
		}
	})
	t.Cleanup(s.stop)
	return s
}

// addSite makes a site and puts it in the list, as `javert site add` does.
func (s *testService) addSite(name string, files map[string]string) (dir string) {
	s.t.Helper()
	dir = filepath.Join(s.t.TempDir(), name)
	for file, text := range files {
		file = filepath.Join(dir, file)
		err := os.MkdirAll(filepath.Dir(file), 0o755)
		if err == nil {
			err = os.WriteFile(file, []byte(text), 0o644)
		}
		if err != nil {
			s.t.Fatal(err)
		}
	}
	_, err := s.list.Add(s.t.Context(), dt.DirPath(dir), name)
	if err != nil {
		s.t.Fatal(err)
	}
	return dir
}

// reply is what the service answered.
type reply struct {
	*http.Response
	text string
	// json is the body, if it is an object.
	json map[string]any
}

func (r reply) code() string {
	code, _ := r.json["code"].(string)
	return code
}

func (r reply) items() []any {
	items, _ := r.json["items"].([]any)
	return items
}

// send sends a request, and checks what holds for every reply.
func (s *testService) send(method, path, body string, headers ...string) (r reply) {
	s.t.Helper()
	request, err := http.NewRequestWithContext(s.t.Context(), method, s.Origin()+path, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	for i := 0; i < len(headers); i += 2 {
		if headers[i] == "Host" {
			request.Host = headers[i+1]
			continue
		}
		request.Header.Add(headers[i], headers[i+1])
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	r.Response, err = client.Do(request)
	if err != nil {
		s.t.Fatal(err)
	}
	data, err := io.ReadAll(r.Body)
	err = errors.Join(err, r.Body.Close())
	if err != nil {
		s.t.Fatal(err)
	}
	r.text = string(data)
	what := method + " " + path + ": " + r.Status
	for name := range r.Header {
		if strings.HasPrefix(name, "Access-Control-") || name == "Set-Cookie" {
			s.t.Errorf("%s has the header %s", what, name)
		}
	}
	if r.Header.Get("Cache-Control") != "no-store" || r.Header.Get("X-Content-Type-Options") != "nosniff" {
		s.t.Errorf("%s has the headers %v", what, r.Header)
	}
	if len(data) > 0 && strings.HasSuffix(r.Header.Get("Content-Type"), "json") {
		err = json.Unmarshal(data, &r.json)
		if err != nil {
			s.t.Errorf("%s: %v in %s", what, err, data)
		}
	}
	if r.StatusCode >= 400 && method != http.MethodHead {
		if r.Header.Get("Content-Type") != "application/problem+json" || r.json["status"] != float64(r.StatusCode) ||
			r.json["type"] != "https://javert.app/problems/"+r.code() || r.json["title"] == "" || r.code() == "" {
			s.t.Errorf("%s is not a full problem: %s", what, data)
		}
	}
	d := openDocument(s.t)
	for _, wrong := range d.checkReply(r, body) {
		s.t.Errorf("%s is not as in api/v1/openapi.yaml: %s", what, wrong)
	}
	if o, ok := d.find(method, r.Request.URL.EscapedPath()); ok && r.StatusCode < 300 {
		s.answered[o.name()] = true
	}
	return r
}

func (s *testService) want(r reply, status int, code string) {
	s.t.Helper()
	if r.StatusCode != status || r.code() != code {
		s.t.Errorf("%s %s: got %d %s, want %d %q", r.Request.Method, r.Request.URL, r.StatusCode, r.text, status, code)
	}
}

func (s *testService) newCode() string {
	s.t.Helper()
	code, err := pairing.NewDesk(s.folder, "").NewCode(s.Place)
	if err != nil {
		s.t.Fatal(err)
	}
	s.secrets = append(s.secrets, code.Text)
	return code.Text
}

// paired is a client that holds a token.
type paired struct {
	*testService
	id, token, secret, origin string
}

func (s *testService) pair(code, origin string) *paired {
	s.t.Helper()
	r := s.send("POST", "/api/v1/pairings", `{"code":"`+code+`","name":"Test"}`, "Origin", origin)
	if r.StatusCode != http.StatusCreated {
		s.t.Fatalf("pairing: %s", r.text)
	}
	p := &paired{testService: s, origin: origin}
	p.id, _ = r.json["id"].(string)
	p.token, _ = r.json["token"].(string)
	p.secret, _ = r.json["secret"].(string)
	s.secrets = append(s.secrets, p.token, p.secret)
	return p
}

// do sends a request as a browser does for the client.
func (p *paired) do(method, path string) reply {
	p.t.Helper()
	return p.send(method, "/api/v1"+path, "", "Authorization", "Bearer "+p.token, "Origin", p.origin)
}

// waitFor asks about a site until done says so.
func (p *paired) waitFor(site string, done func(r reply) bool) (r reply) {
	p.t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		r = p.do("GET", "/sites/"+site)
		if done(r) {
			return r
		}
	}
	p.t.Fatalf("waited too long; the last reply was %s\n%s", r.text, p.logged)
	return r
}

func ready(r reply) bool { return r.json["state"] == "ready" }

// newClient starts a service with one site, and pairs with it.
func newClient(t *testing.T) *paired {
	t.Helper()
	s := startService(t, newTestFolder(t))
	s.addSite("ice", iceSite)
	p := s.pair(s.newCode(), extension)
	p.waitFor("ice", ready)
	return p
}

func TestOnlyOneServiceRuns(t *testing.T) {
	folder := newTestFolder(t)
	_, running, err := Running(folder)
	if err != nil || running {
		t.Fatalf("running before the start: %v, %v", running, err)
	}
	s := startService(t, folder)
	_, err = Start(Args{Folder: folder, Logger: slog.New(slog.DiscardHandler), Ports: freePorts(t, 1)})
	if !errors.Is(err, ErrRunning) || !strings.Contains(err.Error(), s.Origin()) {
		t.Errorf("a second one: %v", err)
	}
	info, running, err := Running(folder)
	if err != nil || !running || info.Port != s.Port {
		t.Errorf("got %+v, %v, %v", info, running, err)
	}
	s.stop()
	_, running, err = Running(folder)
	if err != nil || running {
		t.Errorf("running after the end: %v, %v", running, err)
	}
	startService(t, folder)
}

func TestNextPortIfTaken(t *testing.T) {
	taken, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	port := taken.Addr().(*net.TCPAddr).Port
	folder := newTestFolder(t)
	_, err = Start(Args{Folder: folder, Logger: slog.New(slog.DiscardHandler), Ports: []int{port}})
	if !errors.Is(err, ErrNoPort) {
		t.Errorf("every port taken: %v", err)
	}
	next := freePorts(t, 1)[0]
	s, err := Start(Args{Folder: folder, Logger: slog.New(slog.DiscardHandler), Ports: []int{port, next}})
	if err != nil {
		t.Fatal(err)
	}
	if s.Port != next || s.Place != 2 || !strings.HasPrefix(s.listener.Addr().String(), "127.0.0.1:") {
		t.Errorf("listens on %v, place %d", s.listener.Addr(), s.Place)
	}
	err = s.stop()
	if err != nil {
		t.Error(err)
	}
	if ports := Ports(); len(ports) != 10 || ports[0] != 47811 || ports[9] != 47820 {
		t.Errorf("ports %v", ports)
	}
}

func TestHost(t *testing.T) {
	p := newClient(t)
	port := strconv.Itoa(p.Port)
	for _, host := range []string{"localhost:" + port, "127.0.0.1", "127.0.0.1:1", "stranger.test:" + port, "127.0.0.1.:" + port, "[::1]:" + port} {
		p.want(p.send("GET", "/api/v1/sites", "", "Host", host, "Authorization", "Bearer "+p.token), 421, CodeWrongHost)
		p.want(p.send("POST", "/api/v1/pairings", "{}", "Host", host, "Origin", extension), 421, CodeWrongHost)
	}
}

func TestToken(t *testing.T) {
	p := newClient(t)
	bearer := "Bearer " + p.token
	p.want(p.send("GET", "/api/v1/sites", "", "Authorization", bearer), 200, "")
	for _, headers := range [][]string{
		nil,
		{"Cookie", "token=" + p.token + "; Authorization=" + bearer},
		{"Authorization", p.token},
		{"Authorization", "bearer " + p.token},
		{"Authorization", "Basic " + p.token},
		{"Authorization", "Bearer "},
		{"Authorization", bearer + "x"},
		{"Authorization", bearer, "Authorization", bearer},
		{"X-Authorization", bearer},
	} {
		r := p.send("GET", "/api/v1/sites", "", headers...)
		p.want(r, 401, CodeUnauthorized)
		if r.Header.Get("WWW-Authenticate") != "Bearer" || r.json["detail"] != nil {
			t.Errorf("headers %q: %v %s", headers, r.Header, r.text)
		}
	}
	for _, name := range []string{"token", "access_token", "Authorization"} {
		p.want(p.send("GET", "/api/v1/sites?"+name+"="+p.token, ""), 401, CodeUnauthorized)
		// Even beside a good header.
		p.want(p.send("GET", "/api/v1/sites?"+name+"="+p.token, "", "Authorization", bearer), 400, CodeUnknownParameter)
	}
}

// TestEveryRequestIsGuarded takes the routes from the service, so that a new
// one cannot be forgotten.
func TestEveryRequestIsGuarded(t *testing.T) {
	p := newClient(t)
	public := map[string]bool{"GET /openapi.yaml": true, "GET /identity": true, "POST /pairings": true}
	for _, route := range p.routeList() {
		name := route.method + " " + route.path
		if route.public != public[name] {
			t.Errorf("%s: public is %v", name, route.public)
		}
		path := "/api/v1" + strings.NewReplacer("{site}", "ice", "{id}", "1").Replace(route.path)
		bearer := "Bearer " + p.token
		if !route.public {
			p.want(p.send(route.method, path, "", "Origin", extension), 401, CodeUnauthorized)
			p.want(p.send(route.method, path, "", "Origin", stranger, "Authorization", bearer), 403, CodeOriginRefused)
			p.want(p.send(route.method, path, "", "Origin", "null", "Authorization", bearer), 403, CodeOriginRefused)
			p.want(p.send(route.method, path, "", "Origin", extension, "Origin", stranger, "Authorization", bearer), 403, CodeOriginRefused)
			// The service's own origin was not paired with this token.
			p.want(p.send(route.method, path, "", "Origin", p.Origin(), "Authorization", bearer), 403, CodeOriginRefused)
		}
		if !route.public && route.method != "GET" {
			p.want(p.send(route.method, path, "", "Authorization", bearer), 403, CodeOriginRefused)
		}
		// A preflight gets no permission.
		p.want(p.send("OPTIONS", path, "", "Origin", extension, "Access-Control-Request-Method", route.method,
			"Access-Control-Request-Headers", "authorization"), 405, CodeMethodNotAllowed)
	}
	if !ready(p.do("GET", "/sites/ice")) || len(p.do("GET", "/pairings").items()) != 1 {
		t.Error("a refused request changed something")
	}
}

func TestWrongURLsAndMethods(t *testing.T) {
	p := newClient(t)
	for _, path := range []string{"/index.html", "/nothing.js", "/api/v1", "/api/v1/", "/api/v1/nothing", "/api/v2/sites", "/sites"} {
		p.want(p.send("GET", path, "", "Authorization", "Bearer "+p.token), 404, CodeNotFound)
	}
	for _, path := range []string{"/api/v1//sites", "/api/v1/sites/../sites", "/api/v1/sites/"} {
		p.want(p.send("GET", path, "", "Authorization", "Bearer "+p.token), 404, CodeNotFound)
	}
	for _, method := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		r := p.do(method, "/sites/ice/terms")
		p.want(r, 405, CodeMethodNotAllowed)
		if r.Header.Get("Allow") != "GET" {
			t.Errorf("Allow is %q", r.Header.Get("Allow"))
		}
	}
	for _, path := range []string{"/sites/none", "/sites/none/pages", "/sites/..%2Fice", "/sites/ice/pages/999999", "/sites/ice/pages/x",
		"/sites/ice/pages/99999999999999999999", "/sites/ice/terms/999999", "/pairings/none"} {
		method := "GET"
		if strings.HasPrefix(path, "/pairings") {
			method = "DELETE"
		}
		p.want(p.do(method, path), 404, CodeNotFound)
	}
}

func TestPairing(t *testing.T) {
	s := startService(t, newTestFolder(t))
	post := func(body string, headers ...string) reply {
		return s.send("POST", "/api/v1/pairings", body, headers...)
	}
	code := s.newCode()
	good := `{"code":"` + code + `","name":"Test"}`
	for _, headers := range [][]string{nil, {"Origin", stranger}, {"Origin", "null"}, {"Origin", extension, "Origin", extension}} {
		s.want(post(good, headers...), 403, CodeOriginRefused)
	}
	for _, body := range []string{"", "[]", "{", good + good, `{"code":"` + code + `","name":"Test","extra":1}`, `{"code":5}`, `{"code":"` + code + `","name":""}`} {
		s.want(post(body, "Origin", extension), 400, CodeBadRequest)
	}
	s.want(post(`{"code":"`+strings.Repeat("x", maxBody)+`"}`, "Origin", extension), 413, CodeTooLarge)
	lost := s.pair(code, extension)
	p := s.pair(code, extension)
	s.want(lost.do("GET", "/sites"), 401, CodeUnauthorized)
	s.want(p.do("GET", "/sites"), 200, "")
	used := post(good, "Origin", extension)
	s.want(used, 403, CodePairingRefused)
	// Every reason looks the same from outside.
	open := s.newCode()
	for range 5 {
		wrong := post(`{"code":"1-AAA-AAA-AAA","name":"Test"}`, "Origin", extension)
		if wrong.text != used.text {
			t.Errorf("a wrong code gives %s, and a used one %s", wrong.text, used.text)
		}
	}
	void := post(`{"code":"`+open+`","name":"Test"}`, "Origin", extension)
	if void.text != used.text {
		t.Errorf("after five wrong codes, a good one gives %s", void.text)
	}
	if !strings.Contains(s.logged.String(), "too many wrong codes") {
		t.Error("the log does not say why")
	}
}

func TestIdentity(t *testing.T) {
	p := newClient(t)
	path := "/api/v1/identity?pairing=" + p.id + "&challenge=" + challenge
	r := p.send("GET", path, "")
	proof, _ := r.json["proof"].(string)
	if r.StatusCode != 200 || !pairing.CheckProof(p.secret, p.Port, challenge, proof) || len(r.json) != 1 {
		t.Errorf("got %s", r.text)
	}
	if pairing.CheckProof(p.secret, p.Port+1, challenge, proof) || pairing.CheckProof(p.secret, p.Port, challenge+"x", proof) {
		t.Error("the proof is good elsewhere too")
	}
	p.want(p.send("GET", path, "", "Origin", extension), 200, "")
	p.want(p.send("GET", path, "", "Origin", stranger), 403, CodeOriginRefused)
	p.want(p.send("GET", "/api/v1/identity?pairing=none&challenge="+challenge, ""), 404, CodeNotFound)
	p.want(p.send("GET", "/api/v1/identity?pairing="+p.id, ""), 400, CodeBadRequest)
	p.want(p.send("GET", "/api/v1/identity?pairing="+p.id+"&challenge=short", ""), 400, CodeBadRequest)
	p.want(p.send("GET", path+"&port=1", ""), 400, CodeUnknownParameter)
}

func TestDocument(t *testing.T) {
	s := startService(t, newTestFolder(t))
	path := "/api/v1/openapi.yaml"
	for _, headers := range [][]string{nil, {"Origin", extension}, {"Origin", s.Origin()}} {
		r := s.send("GET", path, "", headers...)
		if r.StatusCode != 200 || r.Header.Get("Content-Type") != "application/yaml" || r.text != string(apiv1.Document) {
			t.Errorf("headers %q: %d, %v, %d bytes", headers, r.StatusCode, r.Header, len(r.text))
		}
	}
	for _, headers := range [][]string{{"Origin", stranger}, {"Origin", "null"}, {"Origin", extension, "Origin", extension}} {
		s.want(s.send("GET", path, "", headers...), 403, CodeOriginRefused)
	}
	s.want(s.send("GET", path, "", "Host", "localhost:"+strconv.Itoa(s.Port)), 421, CodeWrongHost)
	s.want(s.send("GET", path+"?token=x", ""), 400, CodeUnknownParameter)
}

func TestPairings(t *testing.T) {
	p := newClient(t)
	other := p.pair(p.newCode(), "moz-extension://other")
	r := p.do("GET", "/pairings")
	if len(r.items()) != 2 {
		t.Errorf("got %s", r.text)
	}
	for _, secret := range append(p.secrets, "token", "secret", "hash") {
		if strings.Contains(r.text, secret) {
			t.Errorf("the list has %q: %s", secret, r.text)
		}
	}
	gone := p.do("DELETE", "/pairings/"+other.id)
	if gone.StatusCode != 204 || gone.text != "" {
		t.Errorf("removing: %d %s", gone.StatusCode, gone.text)
	}
	p.want(other.do("GET", "/sites"), 401, CodeUnauthorized)
	p.want(p.send("GET", "/api/v1/identity?pairing="+other.id+"&challenge="+challenge, ""), 404, CodeNotFound)
	// `javert pair remove` is noticed at once.
	_, err := pairing.NewDesk(p.folder, "").Remove(p.id)
	if err != nil {
		t.Fatal(err)
	}
	p.want(p.do("GET", "/sites"), 401, CodeUnauthorized)
}

func TestCodeForAPage(t *testing.T) {
	p := newClient(t)
	r := p.do("POST", "/pairing-codes")
	code, _ := r.json["code"].(string)
	expires, err := time.Parse(time.RFC3339, r.json["expires"].(string))
	if r.StatusCode != 201 || err != nil || time.Until(expires) > time.Minute || time.Until(expires) < 50*time.Second {
		t.Errorf("got %d %s, %v", r.StatusCode, r.text, err)
	}
	p.want(p.send("POST", "/api/v1/pairings", `{"code":"`+code+`","name":"Page"}`, "Origin", extension), 403, CodePairingRefused)
	page := p.pair(code, p.Origin())
	p.want(page.do("GET", "/sites"), 200, "")
	p.want(p.send("GET", "/api/v1/sites", "", "Authorization", "Bearer "+page.token, "Origin", extension), 403, CodeOriginRefused)
	p.want(p.do("DELETE", "/pairings/"+p.id), 204, "")
	p.want(page.do("GET", "/sites"), 401, CodeUnauthorized)
}

func TestLists(t *testing.T) {
	p := newClient(t)
	pages := p.do("GET", "/sites/ice/pages?sort=title&archived=false&kind=page")
	if pages.json["total"] != 1.0 || len(pages.items()) != 1 {
		t.Fatalf("pages: %s", pages.text)
	}
	item := pages.items()[0].(map[string]any)
	page := p.do("GET", "/sites/ice/pages/"+strconv.Itoa(int(item["id"].(float64))))
	version, _ := page.json["version"].(string)
	if page.StatusCode != 200 || page.json["title"] != "Cream" || page.json["body"] != "Text.\n" || page.json["path"] != "content/cream.md" ||
		version == "" || page.Header.Get("ETag") != `"`+version+`"` {
		t.Errorf("page: %v %s", page.Header, page.text)
	}
	terms := p.do("GET", "/sites/ice/terms?taxonomy=flavours&sort=-current_pages")
	term := terms.items()[0].(map[string]any)
	if terms.json["total"] != 2.0 || term["name"] != "Mint" || term["current_pages"] != 1.0 || term["archived_pages"] != 1.0 {
		t.Errorf("terms: %s", terms.text)
	}
	termID := strconv.Itoa(int(term["id"].(float64)))
	if r := p.do("GET", "/sites/ice/terms/"+termID); r.json["name"] != "Mint" {
		t.Errorf("term: %s", r.text)
	}
	if r := p.do("GET", "/sites/ice/pages?term="+termID); r.json["total"] != 2.0 {
		t.Errorf("pages with the term: %s", r.text)
	}
	if r := p.do("GET", "/sites/ice/types"); r.text != `{"items":[{"type":"page","current_pages":1,"archived_pages":1}]}`+"\n" {
		t.Errorf("types: %s", r.text)
	}
	if r := p.do("GET", "/sites/ice/taxonomies"); len(r.items()) != 1 {
		t.Errorf("taxonomies: %s", r.text)
	}
	if r := p.do("GET", "/sites"); len(r.items()) != 1 || r.items()[0].(map[string]any)["base_url"] != "https://ice.test/" {
		t.Errorf("sites: %s", r.text)
	}
	if r := p.do("GET", "/sites/ice/pages?q="+"%25"); r.json["total"] != 0.0 || !strings.Contains(r.text, `"items":[]`) {
		t.Errorf("percent sign: %s", r.text)
	}
	if r := p.do("GET", "/sites/ice/pages?section=x'%20OR%201%3D1%20--"); r.json["total"] != 0.0 {
		t.Errorf("SQL: %s", r.text)
	}
}

func TestParameters(t *testing.T) {
	p := newClient(t)
	for _, query := range []string{"colour=red", "Title=x", "type%00=x", "id=1"} {
		p.want(p.do("GET", "/sites/ice/pages?"+query), 400, CodeUnknownParameter)
	}
	p.want(p.do("GET", "/sites/ice/terms?archived=true"), 400, CodeUnknownParameter)
	p.want(p.do("GET", "/sites/ice?limit=1"), 400, CodeUnknownParameter)
	p.want(p.do("POST", "/sites/ice/load?force=true"), 400, CodeUnknownParameter)
	for _, query := range []string{"limit=0", "limit=501", "limit=-1", "limit=x", "offset=-1", "limit=1&limit=2", "archived=1", "archived=yes", "draft=",
		"kind=post", "term=mint", "q=", "q=%20", "sort=body", "sort=", "sort=title;drop", "q=%zz"} {
		p.want(p.do("GET", "/sites/ice/pages?"+query), 400, CodeBadRequest)
	}
}

func TestLoads(t *testing.T) {
	p := newClient(t)
	site, err := p.shelf.find("ice")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(string(site.listed.Folder), "content", "new.md")
	err = os.WriteFile(file, []byte("---\ntitle: New\n---\n"), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	total := func() any { return p.do("GET", "/sites/ice/pages").json["total"] }
	if total() != 2.0 {
		t.Error("a GET read the files again")
	}
	r := p.do("POST", "/sites/ice/load")
	if r.StatusCode != 200 || r.json["state"] != "ready" || total() != 3.0 {
		t.Errorf("loading: %s; pages: %v", r.text, total())
	}
	// An edit that is not in the files yet, as an interrupted save leaves it.
	_, err = site.engine.DB().ExecContext(t.Context(), `UPDATE fields SET value = '"Edited"' WHERE key = 'title' AND value = '"New"'`)
	if err != nil {
		t.Fatal(err)
	}
	r = p.do("POST", "/sites/ice/load")
	p.want(r, 409, CodeUnsavedEdits)
	if !strings.Contains(r.text, `"details":{"conflicts":0,"files":1}`) || strings.Contains(r.text, string(site.listed.Folder)) {
		t.Errorf("the problem is %s", r.text)
	}
	if got := p.do("GET", "/sites/ice/pages?q=Edited").json["total"]; got != 1.0 {
		t.Error("the edit is gone")
	}
	if got := p.do("GET", "/sites/ice"); got.json["unsaved_edits"] != true || !ready(got) {
		t.Errorf("the site is %s", got.text)
	}
	// They survive the service too.
	p.stop()
	again := startService(t, p.folder)
	p = &paired{testService: again, token: p.token, origin: p.origin}
	got := p.waitFor("ice", ready)
	if got.json["unsaved_edits"] != true || p.do("GET", "/sites/ice/pages?q=Edited").json["total"] != 1.0 {
		t.Errorf("after a restart the site is %s", got.text)
	}
}

func TestBrokenSiteStopsNoOther(t *testing.T) {
	folder := newTestFolder(t)
	s := startService(t, folder)
	dir := s.addSite("bad", iceSite)
	s.addSite("good", iceSite)
	s.stop()
	err := os.WriteFile(filepath.Join(dir, "hugo.yaml"), []byte("title: [\n"), 0o644)
	if err != nil {
		t.Fatal(err)
	}
	s.addSite("gone", iceSite)
	sites, err := s.list.Sites()
	if err != nil {
		t.Fatal(err)
	}
	err = os.Rename(string(sites[1].Folder), string(sites[1].Folder)+"-moved")
	if err != nil {
		t.Fatal(err)
	}
	s = startService(t, folder)
	p := s.pair(s.newCode(), extension)
	good := sites[2].Name
	p.waitFor(good, ready)
	for _, name := range []string{sites[0].Name, sites[1].Name} {
		r := p.waitFor(name, func(r reply) bool { return r.json["load_error"] != "" })
		if strings.Contains(r.text, t.TempDir()[:20]) || strings.Contains(r.text, string(folder.Dir())) {
			t.Errorf("a path leaked: %s", r.text)
		}
	}
	// This one never had a database.
	p.want(p.do("GET", "/sites/"+sites[1].Name+"/pages"), 503, CodeSiteNotReady)
	if got := len(p.do("GET", "/sites").items()); got != 3 {
		t.Errorf("%d sites", got)
	}
}

func TestSitesComeAndGo(t *testing.T) {
	p := newClient(t)
	p.addSite("late", iceSite)
	p.waitFor("late", ready)
	_, err := p.list.Remove("ice")
	if err != nil {
		t.Fatal(err)
	}
	p.want(p.do("GET", "/sites/ice"), 404, CodeNotFound)
	p.want(p.do("GET", "/sites/ice/pages"), 404, CodeNotFound)
	// The same name for another folder is another site.
	p.addSite("ice", map[string]string{"hugo.yaml": "title: Other\n"})
	r := p.waitFor("ice", ready)
	if r.json["title"] != "Other" {
		t.Errorf("got %s", r.text)
	}
}

func TestPathsAreScrubbed(t *testing.T) {
	s := newScrubber("/home/ann/sites/ice", "/home/ann/.config/javert")
	for message, want := range map[string]string{
		"open /home/ann/sites/ice/content/a.md: no": "open content/a.md: no",
		"in /home/ann/sites/ice":                    "in (the site)",
		"read /home/ann/.config/javert/x.db: no":    "read " + elsewhere + ": no",
		`exec "/usr/local/bin/hugo": no`:            `exec "` + elsewhere + `": no`,
		"path=/Users/ann/x, y":                      "path=" + elsewhere + ", y",
		"one\ntwo":                                  "one; two",
		"the URL https://a.test/tmp/b":              "the URL https://a.test/tmp/b",
	} {
		if got := s.clean(message); got != want {
			t.Errorf("%q became %q, want %q", message, got, want)
		}
	}
}
