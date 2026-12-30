package localhugo

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	loopback = "127.0.0.1"

	pollEvery    = 20 * time.Millisecond
	startWait    = time.Minute
	refreshWait  = 20 * time.Second
	stopWait     = 3 * time.Second
	fetchWait    = 10 * time.Second
	restoreWait  = 3 * time.Second
	maxLogLength = 16 << 10
)

// Server is a preview that keeps a Hugo server running, which builds again
// when a draft or another file of the site changes.
type Server struct {
	*layout
	address string
	list    string
	client  *http.Client
	proxy   *httputil.ReverseProxy
	command *exec.Cmd
	log     *buildLog
	done    chan struct{}
}

// Serve lays drafts over the site, and starts a server that shows them.
func (p Preview) Serve(ctx context.Context, drafts []Draft) (s *Server, shown map[string]Shown, err error) {
	var l *layout

	p.Environment = previewEnvironment
	l, err = p.arrange(ctx, drafts)
	if err != nil {
		goto end
	}
	s = &Server{layout: l, client: &http.Client{Timeout: fetchWait}, log: newBuildLog(), done: make(chan struct{})}
	err = s.start()
	if err == nil {
		shown, err = s.waitForStart(ctx, drafts)
	}
	if err != nil {
		err = errors.Join(err, s.Stop())
		s = nil
	}
end:
	return s, shown, err
}

func (s *Server) start() (err error) {
	var port int
	var out io.ReadCloser

	port, err = freePort()
	if err != nil {
		goto end
	}
	s.address = net.JoinHostPort(loopback, strconv.Itoa(port))
	s.proxy = httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: s.address})
	s.proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
		http.Error(w, "The preview is not there right now.", http.StatusBadGateway)
	}
	s.command = exec.Command(cmp.Or(string(s.preview.Hugo), "hugo"), append([]string{"server"}, append(s.args(),
		"--renderToMemory", "--noHTTPCache", "--disableLiveReload", "--disableBrowserError", "--disableFastRender",
		"--bind", loopback, "--port", strconv.Itoa(port), "--appendPort=false", "--environment", previewEnvironment)...)...)
	s.command.Dir = string(s.preview.Dir)
	out, err = s.command.StdoutPipe()
	if err != nil {
		goto end
	}
	s.command.Stderr = s.command.Stdout
	err = s.command.Start()
	if err != nil {
		s.command = nil
		err = NewErr(ErrRunning, err)
		goto end
	}
	go func() {
		s.log.read(out)
		// How it ended is in the log.
		_ = s.command.Wait()
		close(s.done)
	}()
	err = s.writeRecord()
end:
	return err
}

// freePort returns a port that nothing used a moment ago.
func freePort() (port int, err error) {
	var l net.Listener

	l, err = net.Listen("tcp4", net.JoinHostPort(loopback, "0"))
	if err != nil {
		goto end
	}
	port = l.Addr().(*net.TCPAddr).Port
	err = l.Close()
end:
	return port, err
}

func (s *Server) waitForStart(ctx context.Context, drafts []Draft) (shown map[string]Shown, err error) {
	ctx, cancel := context.WithTimeout(ctx, startWait)
	defer cancel()
	for {
		for _, list := range []string{previewName + ".json", s.language + "/" + previewName + ".json"} {
			s.list = "http://" + s.address + s.base + list
			shown, err = s.fetch(ctx)
			if err == nil && hasAll(shown, drafts) || errors.Is(err, ErrHostPerLanguage) {
				goto end
			}
		}
		select {
		case <-time.After(pollEvery):
		case <-s.done:
			err = NewErr(ErrRunning, "message", s.explain(s.log.all()))
			if strings.Contains(s.log.all(), "multihost") {
				err = NewErr(ErrHostPerLanguage)
			}
			goto end
		case <-ctx.Done():
			err = NewErr(ErrNotShown, "message", s.explain(s.log.all()), ctx.Err())
			goto end
		}
	}
end:
	return shown, err
}

// fetch asks the server what it shows.
func (s *Server) fetch(ctx context.Context) (shown map[string]Shown, err error) {
	var request *http.Request
	var response *http.Response
	var data []byte

	request, err = http.NewRequestWithContext(ctx, http.MethodGet, s.list, nil)
	if err != nil {
		goto end
	}
	response, err = s.client.Do(request)
	if err != nil {
		goto end
	}
	data, err = io.ReadAll(response.Body)
	err = errors.Join(err, response.Body.Close())
	if err == nil && response.StatusCode != http.StatusOK {
		err = NewErr(ErrNoList, "http_status", response.StatusCode)
	}
	if err == nil {
		shown, err = s.readShown(data)
	}
end:
	return shown, err
}

// Refresh puts these drafts in place, and waits until the server shows them.
// If Hugo cannot build them, the error is ErrRunning with what Hugo said, and
// the server goes on showing what it did. ErrStopped means that there is no
// server any more.
func (s *Server) Refresh(ctx context.Context, drafts []Draft) (shown map[string]Shown, err error) {
	ctx, cancel := context.WithTimeout(ctx, refreshWait)
	defer cancel()
	before, _ := s.log.last()
	for _, d := range drafts {
		err = s.write(d)
		if err != nil {
			goto end
		}
	}
	for {
		shown, err = s.fetch(ctx)
		builds, message := s.log.last()
		if err == nil && hasAll(shown, drafts) && builds > before {
			break
		}
		if builds > before && message != "" {
			err = NewErr(ErrRunning, "message", s.explain(message))
			break
		}
		select {
		case <-time.After(pollEvery):
			continue
		case <-s.done:
			err = NewErr(ErrStopped, "message", s.explain(s.log.all()))
		case <-ctx.Done():
			err = NewErr(ErrNotShown, ctx.Err())
		}
		break
	}
end:
	return shown, err
}

// Restore puts back drafts that the server could build, after one that it
// could not, and waits until the server has built the site again. It reports
// whether that went well.
func (s *Server) Restore(drafts []Draft) (sound bool, err error) {
	before, _ := s.log.last()
	for _, d := range drafts {
		err = s.write(d)
		if err != nil {
			goto end
		}
	}
	for end := time.Now().Add(restoreWait); time.Now().Before(end); time.Sleep(pollEvery) {
		builds, message := s.log.last()
		if builds > before {
			sound = message == ""
			break
		}
	}
end:
	return sound, err
}

// Holds reports whether a file was among the drafts at the start. Only such a
// file can be refreshed.
func (s *Server) Holds(file string) bool { return s.holds(file) }

// Remove drops a draft, so that the site's own file shows again.
func (s *Server) Remove(file string) error { return s.remove(file) }

// PID returns the id of the server's process.
func (s *Server) PID() int { return s.command.Process.Pid }

// Builds returns how often the server has built the site again.
func (s *Server) Builds() (builds int) {
	builds, _ = s.log.last()
	return builds
}

// Built gives a signal after the server has built the site without an error.
func (s *Server) Built() <-chan struct{} { return s.log.built }

// Done is closed when the server has ended.
func (s *Server) Done() <-chan struct{} { return s.done }

// ServeHTTP gives what the server shows.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.proxy.ServeHTTP(w, r)
}

// Stop ends the server and removes the drafts.
func (s *Server) Stop() (err error) {
	if s.command == nil {
		goto end
	}
	err = s.command.Process.Signal(os.Interrupt)
	if err == nil {
		select {
		case <-s.done:
		case <-time.After(stopWait):
			err = s.command.Process.Kill()
		}
	}
	if errors.Is(err, os.ErrProcessDone) {
		err = nil
	}
	<-s.done
	s.client.CloseIdleConnections()
	err = errors.Join(err, os.Remove(s.recordFile()))
end:
	return errors.Join(err, os.RemoveAll(s.dir))
}

// buildLog follows what a Hugo server prints.
type buildLog struct {
	built chan struct{}

	mu sync.Mutex
	// recent is the end of everything.
	recent string
	// builds counts the ones that are over, and failure is what went wrong in
	// the last, or "".
	builds  int
	failure string
	// current is what went wrong so far in the one going on.
	current []string
}

func newBuildLog() *buildLog {
	return &buildLog{built: make(chan struct{}, 1)}
}

func (l *buildLog) read(from io.Reader) {
	lines := bufio.NewReader(from)
	for {
		line, err := lines.ReadString('\n')
		l.add(strings.TrimRight(line, "\r\n"))
		if err != nil {
			break
		}
	}
}

// add takes a line. A build that fails says so on lines from one that starts
// with ERROR, and every build ends with how long it took.
func (l *buildLog) add(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recent += line + "\n"
	l.recent = l.recent[max(0, len(l.recent)-maxLogLength):]
	switch {
	case strings.HasPrefix(line, "Change detected"), strings.HasPrefix(line, "Change of"):
		l.current = nil
	case strings.HasPrefix(line, "Total in "):
		l.failure = strings.Join(l.current, "\n")
		l.current = nil
		l.builds++
		if l.failure == "" {
			select {
			case l.built <- struct{}{}:
			default:
			}
		}
	case strings.HasPrefix(line, "Web Server is available"), strings.TrimSpace(line) == "":
	case strings.HasPrefix(line, "ERROR"), len(l.current) > 0:
		l.current = append(l.current, line)
	}
}

func (l *buildLog) last() (builds int, failure string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.builds, l.failure
}

// all returns the errors that were printed, or else the end of everything.
func (l *buildLog) all() (message string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	message = strings.Join(l.current, "\n")
	if message == "" {
		message = strings.TrimSpace(l.recent)
	}
	return message
}
