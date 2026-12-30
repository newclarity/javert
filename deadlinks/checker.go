// Package deadlinks finds links to other sites that lead nowhere. It asks each
// other site a little and seldom: a link at most once a day, one request at a
// time to each host, and nothing about the user or the page.
//
// It never asks anything in the network that this computer is in. A link in a
// page could otherwise make it do that.
package deadlinks

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofrs/flock"
	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/sitecheck"
	"github.com/newclarity/javert/siteurls/localhugo"
)

const (
	// workers is how many hosts are asked at once.
	workers = 4
	// pause is between two requests to one host.
	pause = time.Second
	// again is how long an answer counts. It is less than a day, so that a daily
	// check does not skip every other day.
	again = 20 * time.Hour

	lockFile = "links.lock"
	stopWait = 5 * time.Second
)

// State is how far along the check of a site's links is.
type State string

const (
	// Never means that the links were not checked yet.
	Never   State = "never"
	Running State = "running"
	Done    State = "done"
	// Failed means that the last check could not be done. What was known before
	// is still known.
	Failed State = "failed"
)

// Status says how far along the check is, and what was found.
type Status struct {
	State State
	// Finished is when the last check ended, or zero.
	Finished time.Time
	// Err is why the last check failed, or nil.
	Err  error
	Dead []DeadLink
	// Links is how many links to other sites there are, and Checked how many of
	// them are done, for the check that is going on or else the last one.
	Links, Checked int
}

// Args is what a Checker needs.
type Args struct {
	// Dir is the root of the Hugo site, and Work a private folder for the
	// results. Nothing is written to the site.
	Dir, Work dt.DirPath
	// Hugo is the program to run, by default the hugo in the PATH.
	Hugo   dt.Filepath
	Logger *slog.Logger
	// Local lets a test ask this computer. It does nothing outside of tests.
	Local bool
}

// Checker checks the links of one site.
type Checker struct {
	args  Args
	asker *asker
	pause time.Duration
	now   func() time.Time
	life  context.Context
	end   context.CancelFunc
	tasks sync.WaitGroup

	mu      sync.Mutex
	running bool
	failure error
	// links and checked are for Status while a check is going on.
	links, checked int
}

// NewChecker returns a Checker. It does nothing until Start.
func NewChecker(args Args) *Checker {
	life, end := context.WithCancel(context.Background())
	return &Checker{args: args, asker: newAsker(args.Local), pause: pause, now: time.Now, life: life, end: end}
}

// Status returns what is known.
func (c *Checker) Status() (s Status, err error) {
	var r results

	c.mu.Lock()
	defer c.mu.Unlock()
	r, err = readResults(string(c.args.Work))
	if err != nil {
		goto end
	}
	s = Status{State: Done, Finished: r.Finished, Err: c.failure, Dead: r.dead(), Links: len(r.Links)}
	for _, l := range r.Links {
		if !l.Checked.IsZero() {
			s.Checked++
		}
	}
	switch {
	case c.running:
		s.State, s.Links, s.Checked = Running, c.links, c.checked
	case c.failure != nil:
		s.State = Failed
	case r.Finished.IsZero():
		s.State = Never
	}
end:
	return s, err
}

// Start begins a check in the background, unless there is one already.
func (c *Checker) Start() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running || c.life.Err() != nil {
		return
	}
	c.running, c.links, c.checked = true, 0, 0
	c.tasks.Go(func() {
		err := c.check(c.life)
		c.mu.Lock()
		c.running, c.failure = false, err
		c.mu.Unlock()
		if err != nil && c.life.Err() == nil {
			c.args.Logger.Warn("links to other sites were not checked", "site", c.args.Dir, "error", err)
		}
	})
}

// Due reports whether a daily check should begin.
func (c *Checker) Due() bool {
	s, err := c.Status()
	return err == nil && s.State != Running && c.now().Sub(s.Finished) >= again
}

// Wait waits until no check is going on.
func (c *Checker) Wait() { c.tasks.Wait() }

// Close stops a check. What it found so far is kept.
func (c *Checker) Close() {
	c.end()
	c.tasks.Wait()
}

func (c *Checker) check(ctx context.Context) (err error) {
	var free bool
	var links map[string][]Page
	var r results
	var due []string
	var asked, reached int
	var base string

	work := string(c.args.Work)
	lock := flock.New(filepath.Join(work, lockFile), flock.SetPermissions(0o600))
	err = os.MkdirAll(work, 0o700)
	if err != nil {
		goto end
	}
	// The command line can check the links too.
	free, err = lock.TryLock()
	if err == nil && !free {
		err = NewErr(ErrInProgress)
	}
	if err != nil {
		goto end
	}
	defer func() { err = errors.Join(err, lock.Close()) }()
	links, base, err = c.collect(ctx)
	if err != nil {
		goto end
	}
	r, err = readResults(work)
	if err != nil {
		// It can be found out again.
		r = results{Links: map[string]*link{}}
	}
	for at := range r.Links {
		if links[at] == nil {
			delete(r.Links, at)
		}
	}
	for at, pages := range links {
		known := r.Links[at]
		if known == nil {
			known = &link{}
			r.Links[at] = known
		}
		known.Pages = pages
		if c.now().Sub(known.Checked) >= again {
			due = append(due, at)
		}
	}
	c.progress(len(links), len(links)-len(due))
	asked, reached = c.askAll(ctx, due, r.Links)
	if asked > 0 && reached == 0 && ctx.Err() == nil && !c.asker.ask(ctx, base).reached {
		// Not even the site itself answers, so this computer has no connection.
		err = NewErr(ErrOffline)
		goto end
	}
	if ctx.Err() == nil {
		r.Finished = c.now()
	}
	if ctx.Err() == nil || reached > 0 {
		err = r.write(work)
	}
	err = errors.Join(err, ctx.Err())
end:
	return err
}

// askAll tries links, and puts the answers in known. Hosts are asked at the
// same time, but the links to one host after each other.
func (c *Checker) askAll(ctx context.Context, links []string, known map[string]*link) (asked, reached int) {
	var waiting sync.WaitGroup
	var some, answered atomic.Int64
	var mu sync.Mutex

	hosts := map[string][]string{}
	slices.Sort(links)
	for _, at := range links {
		u, err := url.Parse(at)
		if err == nil {
			hosts[strings.ToLower(u.Hostname())] = append(hosts[strings.ToLower(u.Hostname())], at)
		}
	}
	queue := make(chan []string)
	for range workers {
		waiting.Go(func() {
			for of := range queue {
				for i, at := range of {
					if i > 0 && !c.rest(ctx) {
						break
					}
					got := c.asker.ask(ctx, at)
					if ctx.Err() != nil {
						break
					}
					c.progress(0, 1)
					if !got.barred {
						some.Add(1)
					}
					if got.reached {
						answered.Add(1)
					}
					mu.Lock()
					known[at].learn(got, c.now())
					mu.Unlock()
				}
			}
		})
	}
	for _, of := range hosts {
		queue <- of
	}
	close(queue)
	waiting.Wait()
	return int(some.Load()), int(answered.Load())
}

// progress adds links to those there are, and to those that are done.
func (c *Checker) progress(links, checked int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.links += links
	c.checked += checked
}

func (c *Checker) rest(ctx context.Context) bool {
	select {
	case <-time.After(c.pause):
	case <-ctx.Done():
	}
	return ctx.Err() == nil
}

// collect builds the site as its files are now, and returns the links to other
// sites in it with the pages that have them, and the site's own base URL.
func (c *Checker) collect(ctx context.Context) (links map[string][]Page, base string, err error) {
	var temp string
	var out []byte
	var site *sitecheck.Site

	source := localhugo.Source{Dir: c.args.Dir, Hugo: c.args.Hugo}
	files := map[string]string{}
	temp, err = os.MkdirTemp("", "javert-links-")
	if err != nil {
		goto end
	}
	{
		cmd := exec.CommandContext(ctx, cmp.Or(string(c.args.Hugo), "hugo"), "--destination", temp, "--environment", "production", "--noBuildLock", "--logLevel", "error")
		cmd.Dir = string(c.args.Dir)
		cmd.Env = append(os.Environ(), "HUGO_RESOURCEDIR="+filepath.Join(string(c.args.Work), "resources"), "HUGO_BUILD_BUILDSTATS_ENABLE=false")
		cmd.WaitDelay = stopWait
		out, err = cmd.CombinedOutput()
	}
	if err != nil {
		err = NewErr(ErrBuilding, "message", strings.TrimSpace(string(out)), errors.Join(ctx.Err(), err))
		goto end
	}
	{
		pages, pagesErr := source.Pages(ctx)
		err = pagesErr
		for _, p := range pages {
			name, parseErr := url.PathUnescape(p.URL)
			if parseErr == nil && p.File != "" {
				files[name] = p.File
			}
		}
	}
	if err != nil {
		goto end
	}
	base, err = source.BaseURL(ctx)
	if err != nil {
		goto end
	}
	site, err = sitecheck.Open(sitecheck.Build{Public: temp, Base: base, Files: files})
	if err != nil {
		goto end
	}
	links = map[string][]Page{}
	for at, from := range site.External() {
		for _, page := range from {
			links[at] = append(links[at], Page{URL: page, Path: files[page]})
		}
	}
end:
	if temp != "" {
		err = errors.Join(err, os.RemoveAll(temp))
	}
	return links, base, err
}
