package localapi

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/deadlinks"
	"github.com/newclarity/javert/preview"
	"github.com/newclarity/javert/publish"
	"github.com/newclarity/javert/sitelist"
	"github.com/newclarity/javert/siteurls/localhugo"
	"github.com/newclarity/javert/thumbnail"
)

// previewsDir is where, in the state folder, Hugo keeps what it can use again
// for the previews of a site.
const previewsDir = dt.PathSegment("previews")

// publishDir is the same for publishing.
const publishDir = dt.PathSegment("publish")

// PublishFolder returns the folder that publishing a site needs in the state
// folder. The command line uses it too, so that the two do not publish a site
// at the same time.
func PublishFolder(state dt.DirPath, site string) dt.DirPath {
	return dt.DirPathJoin(dt.DirPathJoin(state, publishDir), dt.PathSegment(site))
}

// linksDir is the same for the links to other sites.
const linksDir = dt.PathSegment("links")

// LinksFolder returns the folder with what is known about a site's links to
// other sites. The command line uses it too.
func LinksFolder(state dt.DirPath, site string) dt.DirPath {
	return dt.DirPathJoin(dt.DirPathJoin(state, linksDir), dt.PathSegment(site))
}

// trialsDir is the same for building a site with edits that were not made yet.
const trialsDir = dt.PathSegment("trials")

// TrialFolder returns the folder that such builds of a site need. The command
// line uses it too, so that images are made only once.
func TrialFolder(state dt.DirPath, site string) dt.DirPath {
	return dt.DirPathJoin(dt.DirPathJoin(state, trialsDir), dt.PathSegment(site))
}

// thumbnailsDir is the same for the pictures of home pages.
const thumbnailsDir = dt.PathSegment("thumbnails")

// liveWait is how long a page of a live site is waited for.
const liveWait = 20 * time.Second

// maxHugos is how many sites may have Hugo working at once.
const maxHugos = 2

// shelf keeps every site in the list open.
type shelf struct {
	list  *sitelist.List
	state dt.DirPath
	log   *slog.Logger
	hugo  chan struct{}
	// picture is for the one site that a picture is made of.
	picture chan struct{}
	// pictureBrowser returns the browser that makes the pictures, or "".
	pictureBrowser func() string
	// tasks are the loads and closings that go on in the background.
	tasks sync.WaitGroup

	mu     sync.Mutex
	closed bool
	open   map[string]*openSite
	// order has the names of the sites in the user's order.
	order []string
	// browser looks at the live sites, and stagingBrowser at the staging sites. If
	// they are nil, nobody looks.
	browser, stagingBrowser *http.Client
	staging                 StagingState
	sources                 SourceState
	// web finds out who can read a repository.
	web *http.Client
}

func newShelf(list *sitelist.List, state dt.DirPath, log *slog.Logger) *shelf {
	return &shelf{list: list, state: state, log: log, hugo: make(chan struct{}, maxHugos), picture: make(chan struct{}, 1), pictureBrowser: thumbnail.FindBrowser, open: map[string]*openSite{}}
}

// cleanUp stops the Hugo servers and the browsers of a service that was killed.
// No other service runs, or this one would not have started.
func (s *shelf) cleanUp() {
	browsers, err := thumbnail.FindLeftovers(dt.DirPathJoin(s.state, thumbnailsDir))
	if err != nil {
		s.log.Warn("browsers of an earlier run were not looked for", "error", err)
	}
	s.tasks.Go(func() {
		ended, err := browsers.End(context.Background())
		if err != nil {
			s.log.Warn("a browser of an earlier run was not ended", "error", err)
		}
		if ended > 0 {
			s.log.Info("ended browsers of an earlier run", "browsers", ended)
		}
	})
	left, err := localhugo.FindLeftovers(dt.DirPathJoin(s.state, previewsDir))
	if err != nil {
		s.log.Warn("Hugo servers of an earlier run were not looked for", "error", err)
		return
	}
	s.tasks.Go(func() {
		stopped, err := left.Stop(context.Background())
		if err != nil {
			s.log.Warn("a Hugo server of an earlier run was not stopped", "error", err)
		}
		if stopped > 0 {
			s.log.Info("stopped Hugo servers of an earlier run", "servers", stopped)
		}
	})
}

// sync makes the shelf hold the sites that are in the list now, in its order.
// New ones load in the background, except archived ones.
func (s *shelf) sync() (err error) {
	var listed []sitelist.Site

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		goto end
	}
	listed, err = s.list.Sites()
	if err != nil {
		goto end
	}
	for name, site := range s.open {
		if !slices.ContainsFunc(listed, site.listed.Same) {
			delete(s.open, name)
			s.close(site)
		}
	}
	s.order = nil
	for _, entry := range listed {
		site, isOpen := s.open[entry.Name]
		if !isOpen {
			site = s.start(entry)
			s.open[entry.Name] = site
		}
		site.entry.Store(&entry)
		s.order = append(s.order, entry.Name)
		if !entry.Archived {
			site.wake(&s.tasks)
		}
	}
end:
	return err
}

func (s *shelf) start(listed sitelist.Site) (site *openSite) {
	life, end := context.WithCancel(context.Background())
	site = &openSite{
		listed:   listed,
		database: func() (dt.Filepath, error) { return s.list.Database(listed) },
		scrub:    newScrubber(listed.Folder, s.state),
		trial:    publish.Trial{Hugo: localhugo.Source{Dir: listed.Folder}, Work: TrialFolder(s.state, listed.Name)},
		previews: preview.NewSite(preview.Args{
			Hugo: localhugo.Preview{
				Source: localhugo.Source{Dir: listed.Folder},
				Work:   dt.DirPathJoin(dt.DirPathJoin(s.state, previewsDir), dt.PathSegment(listed.Name)),
			},
			Logger: s.log,
		}),
		log:   s.log,
		hugo:  s.hugo,
		life:  life,
		end:   end,
		state: Asleep,
	}
	site.outsideWork.every = followEvery
	site.changes.Store(time.Now().UnixNano())
	site.outside = deadlinks.NewChecker(deadlinks.Args{Dir: listed.Folder, Work: LinksFolder(s.state, listed.Name), Logger: s.log, Local: askLocal})
	site.thumbnail = thumbnail.NewMaker(thumbnail.Args{Dir: listed.Folder, Work: dt.DirPathJoin(dt.DirPathJoin(s.state, thumbnailsDir), dt.PathSegment(listed.Name)),
		Browser: s.pictureBrowser, Slot: s.picture, Logger: s.log})
	site.publisher = publish.NewDesk(publish.Site{
		Dir:       listed.Folder,
		Work:      PublishFolder(s.state, listed.Name),
		Settings:  site.settings,
		Changed:   site.changed,
		Published: site.published,
		Alone:     site.alone,
		Browser:   s.browser,
		Staging:   func() (dt.DirPath, error) { return s.staging.Folder(listed) },
		Confirmed: func(repository string) (bool, error) { return s.staging.Confirmed(listed, repository) },
		Tools:     s.staging.Tools(),

		StagingBrowser: s.stagingBrowser,

		SourceAgreed: s.sources.MayPublish,
		AgreeSource:  s.sources.AllowPublish,
		Web:          s.web,
	}, s.log)
	site.backups = publish.NewBackups(publish.BackupSite{
		Dir:     listed.Folder,
		Work:    BackupFolder(s.state, listed.Folder),
		Folders: site.materialFolders,
		Changed: site.changed,
		Alone:   site.alone,
		Agreed:  s.sources.MayBackUp,
		Web:     s.web,
	}, s.log)
	return site
}

func (s *shelf) close(site *openSite) {
	s.tasks.Go(func() {
		err := site.close()
		if err != nil {
			s.log.Error("site not closed", "site", site.listed.Name, "error", err)
		}
	})
}

// sites returns the sites in the user's order.
func (s *shelf) sites() (sites []*openSite) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, name := range s.order {
		site, isOpen := s.open[name]
		if isOpen {
			sites = append(sites, site)
		}
	}
	return sites
}

// find returns a site to use, and wakes it if it is asleep.
func (s *shelf) find(name string) (site *openSite, err error) {
	site, err = s.look(name)
	if err == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.closed {
			site.wake(&s.tasks)
		}
	}
	return site, err
}

// look returns a site without waking it.
func (s *shelf) look(name string) (site *openSite, err error) {
	var exists bool

	s.mu.Lock()
	defer s.mu.Unlock()
	site, exists = s.open[name]
	if !exists {
		err = newProblem(CodeNotFound, "No site has that name.", nil)
	}
	return site, err
}

// closeAll closes every site, and waits for that.
func (s *shelf) closeAll() {
	s.mu.Lock()
	s.closed = true
	for name, site := range s.open {
		delete(s.open, name)
		s.close(site)
	}
	s.mu.Unlock()
	s.tasks.Wait()
}
