package localapi

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"sync"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/sitefiles/localdir"
	"github.com/newclarity/javert/sitelist"
	"github.com/newclarity/javert/sitequery"
	"github.com/newclarity/javert/siteurls/localhugo"
)

// State is how far along a site is.
type State string

const (
	// Loading means that nothing can be asked about the site yet.
	Loading State = "loading"
	// Ready means that the site can be used, though the last load may have
	// failed.
	Ready State = "ready"
	// Failed means that there is no database to use.
	Failed State = "failed"
)

// urlTries is how often Hugo is asked again because the site changed while
// it was busy.
const urlTries = 5

// openSite is a site in the list, with its database.
type openSite struct {
	listed   sitelist.Site
	database func() (dt.Filepath, error)
	scrub    scrubber
	log      *slog.Logger
	// hugo limits how many run at once. It is shared by all sites.
	hugo chan struct{}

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

// load reads the site's files, first opening the site if need be. Edits in
// the database that were not saved stay, and then the files are not read.
func (s *openSite) load() (err error) {
	s.loading.Lock()
	defer s.loading.Unlock()
	s.mu.Lock()
	closed, site := s.closed, s.engine
	s.mu.Unlock()
	switch {
	case closed:
		err = NewErr(ErrSiteClosed)
		goto end
	case site == nil:
		err = s.open()
	default:
		err = site.Load(s.life, engine.Refuse)
	}
	s.mu.Lock()
	s.failure = err
	s.state = Ready
	if s.engine == nil {
		s.state = Failed
	}
	site = s.engine
	s.mu.Unlock()
	if site != nil {
		s.tasks.Go(func() { s.learnURLs(site) })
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
	site, err = engine.Open(s.life, engine.Options{Store: store, Database: database, URLs: localhugo.Source{Dir: s.listed.Folder}})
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
func (s *openSite) learnURLs(site *engine.Site) {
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
	for range urlTries {
		known, err = urlsKnown(s.life, site)
		if err != nil || known {
			break
		}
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

// read calls do with the site's database as it is now. It never waits for a
// load, except that a site is not ready before its first one.
func (s *openSite) read(ctx context.Context, do func(q sitequery.Querier) error) (err error) {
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
		err = newProblem(CodeSiteNotReady, "The site's details say why.", nil).with("state", state)
		goto end
	}
	err = sitequery.Snapshot(ctx, site.DB(), do)
end:
	return err
}

// close waits until nobody uses the site, and closes it.
func (s *openSite) close() (err error) {
	s.end()
	s.loading.Lock()
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.loading.Unlock()
	s.tasks.Wait()
	s.inUse.Lock()
	defer s.inUse.Unlock()
	if s.engine != nil {
		err = CombineErrs([]error{s.engine.Close(), s.store.Close()})
	}
	return err
}
