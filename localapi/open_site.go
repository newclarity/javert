package localapi

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/deadlinks"
	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/preview"
	"github.com/newclarity/javert/publish"
	"github.com/newclarity/javert/sitefiles/localdir"
	"github.com/newclarity/javert/sitehistory/localgit"
	"github.com/newclarity/javert/sitelist"
	"github.com/newclarity/javert/sitequery"
	"github.com/newclarity/javert/siteurls"
	"github.com/newclarity/javert/siteurls/localhugo"
	"github.com/newclarity/javert/thumbnail"
)

// State is how far along a site is.
type State string

const (
	// Loading means that nothing can be asked about the site yet.
	Loading State = "loading"
	// Ready means that the site can be used, though the last load may have
	// failed.
	Ready State = "ready"
	// Asleep means that the site is archived and nobody opened it since the
	// service started, so it was not loaded.
	Asleep State = "asleep"
	// Failed means that there is no database to use.
	Failed State = "failed"
)

// urlTries is how often Hugo is asked again because the site changed while
// it was busy.
const urlTries = 5

// openSite is a site in the list, with its database.
type openSite struct {
	listed sitelist.Site
	// entry is how the list has the site now: it can be archived meanwhile.
	entry atomic.Pointer[sitelist.Site]
	// waking loads the site, once.
	waking   sync.Once
	database func() (dt.Filepath, error)
	scrub    scrubber
	// previews shows pages with edits that are not saved.
	previews *preview.Site
	// trial shows what an edit breaks, before it is made.
	trial publish.Trial
	// publisher puts the site online.
	publisher *publish.Desk
	// backups keeps the files that are not published yet, and backupClock says when
	// that is due.
	backups     *publish.Backups
	backupClock backupClock
	// outside checks the links to other sites.
	outside *deadlinks.Checker
	// thumbnail makes the picture of the home page.
	thumbnail *thumbnail.Maker
	log       *slog.Logger
	// hugo limits how many run at once. It is shared by all sites.
	hugo chan struct{}

	gitCache localgit.Cache
	modules  localhugo.ModuleCache

	// asked is when a client last asked for the site, in Unix nanoseconds.
	asked atomic.Int64
	// changes counts what this service did to the site's database. It starts
	// at the time, so that it goes on from where the last service was.
	changes atomic.Int64
	// outsideWork is for noticing changes of the files.
	outsideWork follower

	// life ends when the site is closed.
	life context.Context
	end  context.CancelFunc
	// loading is held during a load, so that there is one at a time.
	loading sync.Mutex
	// asking is held while Hugo is asked for the site's URLs.
	asking sync.Mutex
	// inUse is held for reading by whoever uses the engine.
	inUse sync.RWMutex
	tasks sync.WaitGroup

	// mu guards the rest.
	mu     sync.Mutex
	closed bool
	state  State
	engine *engine.Site
	store  *localdir.Store
	// failure is why the last load failed, or nil.
	failure error
}

// wake loads the site in the background, unless that was done. An archived site
// sleeps until someone opens it.
func (s *openSite) wake(tasks *sync.WaitGroup) {
	s.waking.Do(func() {
		s.mu.Lock()
		s.state = Loading
		s.mu.Unlock()
		s.tasks.Go(s.checkDaily)
		tasks.Go(func() {
			// The site keeps the error, and has logged it.
			if s.load() == nil {
				s.log.Info("site loaded", "site", s.listed.Name)
			}
		})
	})
}

// load reads the site's files, first opening the site if need be. Edits in
// the database that were not saved stay, and then the files are not read.
func (s *openSite) load() (err error) {
	var stamp siteurls.Stamp

	s.loading.Lock()
	defer s.loading.Unlock()
	s.mu.Lock()
	closed, site := s.closed, s.engine
	s.mu.Unlock()
	if !closed {
		stamp = s.beginLoad()
	}
	switch {
	case closed:
		err = NewErr(ErrSiteClosed)
		goto end
	case site == nil:
		err = s.open()
	default:
		err = site.Load(s.life, engine.Refuse)
	}
	if err == nil {
		s.outsideWork.loaded = stamp
	}
	s.mu.Lock()
	s.failure = err
	s.state = Ready
	if s.engine == nil {
		s.state = Failed
	}
	site = s.engine
	s.mu.Unlock()
	s.changes.Add(1)
	if site != nil {
		s.tasks.Go(func() { s.learnURLs(site, false) })
	}
	if err != nil {
		s.log.Warn("site not loaded", "site", s.listed.Name, "error", err)
	}
end:
	return err
}

// open opens the site's database, which the engine fills if it is new, and
// otherwise brings it up to date.
func (s *openSite) open() (err error) {
	var store *localdir.Store
	var database dt.Filepath
	var info fs.FileInfo
	var site *engine.Site

	store, err = localdir.Open(s.listed.Folder)
	if err != nil {
		goto end
	}
	database, err = s.database()
	if err != nil {
		goto end
	}
	info, err = database.Stat()
	if err != nil {
		goto end
	}
	site, err = engine.Open(s.life, engine.Options{Store: store, Database: database, URLs: s.source(),
		History: s.git(), Trial: s.trial})
	if err != nil {
		goto end
	}
	s.mu.Lock()
	s.engine, s.store = site, store
	s.mu.Unlock()
	if info.Size() > 0 {
		err = site.Load(s.life, engine.Refuse)
	}
end:
	if site == nil && store != nil {
		err = CombineErrs([]error{err, store.Close()})
	}
	if err != nil {
		err = NewErr(ErrSiteOpening, err)
	}
	return err
}

// learnURLs asks Hugo for the URLs of the site's terms, unless they are known.
// With outdated it asks even then, and they stay until the answer is there.
func (s *openSite) learnURLs(site *engine.Site, outdated bool) {
	var err error
	var known bool

	s.asking.Lock()
	defer s.asking.Unlock()
	select {
	case s.hugo <- struct{}{}:
		defer func() { <-s.hugo }()
	case <-s.life.Done():
		goto end
	}
	defer s.changes.Add(1)
	for range urlTries {
		known, err = urlsKnown(s.life, site)
		if err != nil || known && !outdated {
			break
		}
		// Should the site be loaded meanwhile, they are unknown.
		outdated = false
		err = site.LoadURLs(s.life)
		if !errors.Is(err, engine.ErrStale) {
			break
		}
	}
	if err != nil && s.life.Err() == nil {
		s.log.Warn("the URLs of terms are unknown", "site", s.listed.Name, "error", err)
	}
end:
}

// catchUp asks Hugo for the URLs if they were forgotten, as after a command
// changed the site or loaded it. It waits for nothing: if the site is busy, the
// next time is soon enough.
func (s *openSite) catchUp() {
	var site *engine.Site
	var reason string
	var err error

	if !s.loading.TryLock() {
		goto end
	}
	defer s.loading.Unlock()
	if !s.asking.TryLock() {
		goto end
	}
	s.asking.Unlock()
	s.mu.Lock()
	site = s.engine
	if s.closed {
		site = nil
	}
	s.mu.Unlock()
	if site == nil {
		goto end
	}
	err = site.DB().QueryRowContext(s.life, `SELECT urls_error FROM site`).Scan(&reason)
	if err == nil && reason == engine.URLsNotAsked {
		s.tasks.Go(func() { s.learnURLs(site, false) })
	}
end:
}

func urlsKnown(ctx context.Context, site *engine.Site) (known bool, err error) {
	err = sitequery.Snapshot(ctx, site.DB(), func(q sitequery.Querier) (err error) {
		var detail sitequery.SiteDetail
		detail, err = sitequery.Site(ctx, q)
		known = err == nil && detail.URLsError == ""
		return err
	})
	return known, err
}

// status returns what is known without the database.
func (s *openSite) status() (state State, failure error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.failure
}

// source returns what asks Hugo about the site.
func (s *openSite) source() localhugo.Source {
	return localhugo.Source{Dir: s.listed.Folder, Modules: &s.modules}
}

// git returns what knows the Git repository of the site.
func (s *openSite) git() localgit.Source {
	return localgit.Source{Dir: s.listed.Folder, Cache: &s.gitCache}
}

// read calls do with the site's database as it is now. It never waits for a
// load, except that a site is not ready before its first one.
func (s *openSite) read(ctx context.Context, do func(q sitequery.Querier) error) error {
	return s.use(func(site *engine.Site) error {
		return sitequery.Snapshot(ctx, site.DB(), do)
	})
}

// use is like read, for what needs the engine. do must change nothing.
func (s *openSite) use(do func(site *engine.Site) error) (err error) {
	var site *engine.Site
	var state State

	s.inUse.RLock()
	defer s.inUse.RUnlock()
	s.mu.Lock()
	site, state = s.engine, s.state
	if s.closed {
		site = nil
	}
	s.mu.Unlock()
	if site == nil || state == Loading {
		err = notReady(state)
		goto end
	}
	err = do(site)
end:
	return err
}

// write calls do with the site's engine, for a request that may change the
// site. Only one such request or load goes on at a time. If the site cannot be
// used yet, do is not called. The context ends when the client gives up or the
// site is closed; the engine finishes a save that has begun all the same.
//
// do reports whether the engine loaded the site again, as it does after every
// save. The URLs are unknown then, so Hugo is asked for them, in the
// background. Errors that any request that writes can get come back as
// problems. do returns those of its own as problems; the rest are internal.
func (s *openSite) write(ctx context.Context, do func(ctx context.Context, site *engine.Site) (reloaded bool, err error)) (err error) {
	var site *engine.Site
	var reloaded bool
	var state State
	var closed bool

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.life, cancel)()
	s.loading.Lock()
	defer s.loading.Unlock()
	s.mu.Lock()
	site, state, closed = s.engine, s.state, s.closed
	s.mu.Unlock()
	if closed {
		err = NewErr(ErrSiteClosed)
		goto end
	}
	if site == nil || state == Loading {
		err = notReady(state)
		goto end
	}
	reloaded, err = do(ctx, site)
	if reloaded {
		s.mu.Lock()
		// Whatever kept the site from loading before is settled.
		s.failure = nil
		s.mu.Unlock()
		s.changes.Add(1)
		s.tasks.Go(func() { s.learnURLs(site, false) })
	}
end:
	return s.asProblem(err)
}

// asProblem turns the errors that loading and writing have in common into
// problems, and leaves others as they are.
func (s *openSite) asProblem(err error) error {
	var p *Problem
	var refused *engine.RefusedError

	switch {
	case err == nil:
	case errors.As(err, &p):
		if p.Code == CodeURLsUnknown {
			p.with("hugo_error", s.hugoError(p.cause))
		}
	case errors.As(err, &refused):
		err = refusedProblem(refused)
	case errors.Is(err, engine.ErrUnsavedEdits):
		p = newProblem(CodeUnsavedEdits, "They are kept, and nothing was read or saved.", err)
		for _, kv := range engine.ErrMeta(err) {
			if kv.Key() == "files" || kv.Key() == "conflicts" {
				p.with(kv.Key(), kv.Value())
			}
		}
		err = p
	case errors.Is(err, ErrSiteClosed):
		err = newProblem(CodeNotFound, "No site has that name.", err)
	case errors.Is(err, engine.ErrSavedNotLoaded):
		// The files are changed, so this must not look like a refusal.
	case errors.Is(err, engine.ErrLoading), errors.Is(err, engine.ErrInvalidSettings):
		err = newProblem(CodeSiteUnreadable, s.scrub.clean(err.Error()), err)
	}
	return err
}

// maxHugoError is how much of what Hugo said goes in a reply, in characters.
// What went wrong first comes first.
const maxHugoError = 4000

// hugoError returns why Hugo could not say what the URLs are, or nil if it just
// has not been asked yet.
func (s *openSite) hugoError(cause error) (said *string) {
	var text string
	var cut []rune

	reason, stored := sitequery.ErrValue[string](cause, "reason")
	switch {
	case stored && errors.Is(cause, sitequery.ErrURLsUnknown):
		text = reason
	case cause != nil:
		text = localhugo.Message(cause)
	}
	if text == "" || text == engine.URLsNotAsked {
		goto end
	}
	text = s.scrub.cleanLines(strings.TrimSpace(text))
	cut = []rune(text)
	if len(cut) > maxHugoError {
		text = string(cut[:maxHugoError-1]) + "…"
	}
	said = &text
end:
	return said
}

func notReady(state State) *Problem {
	return newProblem(CodeSiteNotReady, "The site's details say why.", nil).with("state", state)
}

// close waits until nobody uses the site, and closes it.
func (s *openSite) close() (err error) {
	s.end()
	s.publisher.Close()
	s.outside.Close()
	s.thumbnail.Close()
	s.loading.Lock()
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.loading.Unlock()
	s.tasks.Wait()
	err = s.previews.Close()
	s.inUse.Lock()
	defer s.inUse.Unlock()
	if s.engine != nil {
		err = CombineErrs([]error{err, s.engine.Close(), s.store.Close()})
	}
	return err
}
