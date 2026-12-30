// Package preview shows posts as they will be with edits that are not saved.
// Hugo makes the pages, in a server that keeps running for as long as posts of
// the site are open. Nobody waits for Hugo: a new text is taken at once, and
// built when the one before it is done.
package preview

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/newclarity/javert/siteurls/localhugo"
)

const (
	// loopback is what a preview listens on. Its URLs say localhost instead,
	// since a browser keeps the cookies of 127.0.0.1 for every port, and the
	// service's own pages are there.
	loopback  = "127.0.0.1"
	localhost = "localhost"

	defaultIdle = 15 * time.Minute
	// retryAfter is how long a preview that could not start is left alone,
	// before a question about it makes Hugo try again.
	retryAfter = 5 * time.Second
	// wakeWait is how long a page is waited for after a rest.
	wakeWait = 30 * time.Second

	headerWait = 10 * time.Second
	// loadWait is how long an old server is kept for pages that are loading.
	loadWait = 3 * time.Second
)

// Status is how far along the preview of a post is.
type Status struct {
	// Revision is the last text received. A later text has a higher one.
	Revision int64
	// Shown is the revision that the preview at URL shows, or 0 for none yet.
	Shown int64
	// URL is "" if there is no preview yet, or the page has no URL.
	URL string
	// Failure is why FailedRevision cannot be shown, or nil. Shown and URL are
	// still those of the last good preview.
	Failure        error
	FailedRevision int64
}

// UpToDate reports whether the preview shows the last text.
func (s Status) UpToDate() bool {
	return s.Shown == s.Revision
}

// post is an open post.
type post struct {
	file string
	// text is the last one received, and good the last that Hugo could build.
	text, good localhugo.Draft
	// url is the path of the page that shows good.
	url    string
	failed int64
	reason error
	// again means that what failed is worth another try.
	again bool
}

func (p *post) waiting() bool {
	return p.text.Revision != p.good.Revision && (p.text.Revision != p.failed || p.again)
}

// builder is a localhugo.Server or a localhugo.Once.
type builder interface {
	http.Handler
	Refresh(ctx context.Context, drafts []localhugo.Draft) (map[string]localhugo.Shown, error)
	Holds(file string) bool
	Remove(file string) error
	Builds() int
	Built() <-chan struct{}
	Done() <-chan struct{}
	Stop() error
}

// Args is what the previews of a site need.
type Args struct {
	// Hugo says where the site is, and Work is a private folder for it. Host
	// is filled in.
	Hugo   localhugo.Preview
	Logger *slog.Logger
	// Idle is how long Hugo keeps running without a request, by default 15
	// minutes. The texts stay, and Hugo starts again when it is needed.
	Idle time.Duration
}

// Site holds the open posts of one site.
type Site struct {
	hugo localhugo.Preview
	log  *slog.Logger
	idle time.Duration

	life context.Context
	end  context.CancelFunc
	// wake tells the worker that there may be something to do.
	wake  chan struct{}
	tasks sync.WaitGroup

	// mu guards the rest.
	mu       sync.Mutex
	closed   bool
	listener net.Listener
	server   *http.Server
	posts    map[int64]*post
	last     int64
	used     time.Time
	asleep   bool
	// builder is what shows the pages now. Only the worker changes it.
	builder builder
	// loading counts the pages that builder is giving to browsers.
	loading *sync.WaitGroup
	// changed is closed, and replaced, whenever builder changes.
	changed chan struct{}

	// These belong to the worker. builds is how often the builder had built when
	// the worker last had it build something, and tried is when a start last
	// failed.
	builds int
	tried  time.Time
	// removed are files whose drafts have to go.
	removed []string
}

// NewSite returns a site without open posts. Nothing runs until there is one.
func NewSite(args Args) *Site {
	life, end := context.WithCancel(context.Background())
	return &Site{hugo: args.Hugo, log: args.Logger, idle: cmp.Or(args.Idle, defaultIdle), life: life, end: end,
		wake: make(chan struct{}, 1), posts: map[int64]*post{}, changed: make(chan struct{})}
}

// Put takes a text for a post, in place of the one before. file is the content
// file, from the site's root. The site itself does not change.
func (s *Site) Put(id int64, file string, text []byte) (status Status, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		err = NewErr(ErrClosed)
		goto end
	}
	err = s.listen()
	if err != nil {
		goto end
	}
	{
		p := s.posts[id]
		if p != nil && p.file != file {
			s.removed = append(s.removed, p.file)
			p = nil
		}
		if p == nil {
			p = &post{file: file}
			s.posts[id] = p
		}
		s.last++
		p.text = localhugo.Draft{File: file, Text: text, Revision: s.last}
		status = s.statusOf(p)
	}
	s.touch()
end:
	return status, err
}

// Status returns how far along a post's preview is. ok is false if the post is
// not open.
func (s *Site) Status(id int64) (status Status, ok bool) {
	var p *post

	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok = s.posts[id]
	if ok {
		status = s.statusOf(p)
		s.touch()
	}
	return status, ok
}

// Drop forgets a post's text, and reports whether there was one.
func (s *Site) Drop(id int64) (ok bool) {
	var p *post

	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok = s.posts[id]
	if ok {
		delete(s.posts, id)
		s.removed = append(s.removed, p.file)
		s.touch()
	}
	return ok
}

// Close ends the previews.
func (s *Site) Close() (err error) {
	var server *http.Server

	s.mu.Lock()
	s.closed = true
	server = s.server
	s.mu.Unlock()
	s.end()
	if server != nil {
		err = server.Close()
	}
	s.tasks.Wait()
	return err
}

func (s *Site) statusOf(p *post) (status Status) {
	status = Status{Revision: p.text.Revision, Failure: p.reason, FailedRevision: p.failed}
	if s.builder == nil && !s.asleep {
		// There is nothing at the URL. During a rest there is: asking for it
		// ends the rest.
		return status
	}
	status.Shown = p.good.Revision
	if p.url != "" {
		status.URL = s.hugo.Host + p.url
	}
	return status
}

// touch notes that somebody uses the previews, and wakes the worker.
func (s *Site) touch() {
	s.used = time.Now()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// listen gives the previews an address, the first time. It stays the same
// until Close, whichever Hugo is behind it.
func (s *Site) listen() (err error) {
	if s.listener != nil {
		goto end
	}
	s.listener, err = net.Listen("tcp4", net.JoinHostPort(loopback, "0"))
	if err != nil {
		err = NewErr(ErrListening, err)
		goto end
	}
	s.hugo.Host = "http://" + net.JoinHostPort(localhost, strconv.Itoa(s.listener.Addr().(*net.TCPAddr).Port))
	s.server = &http.Server{Handler: s, ReadHeaderTimeout: headerWait, ErrorLog: slog.NewLogLogger(s.log.Handler(), slog.LevelWarn)}
	s.tasks.Go(func() {
		err := s.server.Serve(s.listener)
		if !errors.Is(err, http.ErrServerClosed) {
			s.log.Error("the previews have no address any more", "error", err)
		}
	})
	s.tasks.Go(s.work)
end:
	return err
}

// ServeHTTP shows the previews to a browser. The host is checked, so that a
// web page whose name leads to this computer cannot read what is not saved.
func (s *Site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var b builder
	var loaded func()
	var page *scrolling

	if "http://"+r.Host != s.hugo.Host {
		http.Error(w, "This address is for previews on this computer only.", http.StatusMisdirectedRequest)
		goto end
	}
	if r.URL.Path == scrollPath {
		serveScroll(w)
		goto end
	}
	b, loaded = s.awake(r.Context())
	defer loaded()
	if b == nil {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "There is no preview yet.", http.StatusServiceUnavailable)
		goto end
	}
	if !wantsPage(r) {
		b.ServeHTTP(private{w}, r)
		goto end
	}
	page = &scrolling{ResponseWriter: private{w}, host: s.hugo.Host}
	// Neither a part of a page nor a compressed one can be added to.
	r.Header.Del("Range")
	r.Header.Del("Accept-Encoding")
	b.ServeHTTP(page, r)
	page.finish()
end:
}

// private keeps out the headers with which Hugo lets other web pages read what
// it serves.
type private struct {
	http.ResponseWriter
}

func (p private) WriteHeader(code int) {
	for name := range p.Header() {
		if strings.HasPrefix(name, "Access-Control-") {
			p.Header().Del(name)
		}
	}
	p.ResponseWriter.WriteHeader(code)
}

// Unwrap is for http.ResponseController.
func (p private) Unwrap() http.ResponseWriter { return p.ResponseWriter }

// awake returns what shows the pages, which goes on until loaded is called.
// After a rest it waits for that.
func (s *Site) awake(ctx context.Context) (b builder, loaded func()) {
	loaded = func() {}
	ctx, cancel := context.WithTimeout(ctx, wakeWait)
	defer cancel()
	for {
		s.mu.Lock()
		b = s.builder
		asleep, changed := s.asleep, s.changed
		if b != nil {
			s.loading.Add(1)
			loaded = s.loading.Done
		}
		s.touch()
		s.mu.Unlock()
		if b != nil || !asleep {
			break
		}
		select {
		case <-changed:
			continue
		case <-ctx.Done():
		case <-s.life.Done():
		}
		break
	}
	return b, loaded
}

// open returns the posts, in order of their files.
func (s *Site) open() (posts []*post) {
	for _, p := range s.posts {
		posts = append(posts, p)
	}
	slices.SortFunc(posts, func(a, b *post) int { return strings.Compare(a.file, b.file) })
	return posts
}
