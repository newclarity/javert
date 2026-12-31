package localapi

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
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
	// browser looks at the live sites. If it is nil, nobody looks.
	browser *http.Client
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

// sync makes the shelf hold the sites that are in the list now. New ones load
// in the background.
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
		if !slices.Contains(listed, site.listed) {
			delete(s.open, name)
			s.close(site)
		}
	}
	for _, site := range listed {
		_, isOpen := s.open[site.Name]
		if !isOpen {
			s.open[site.Name] = s.start(site)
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
		state: Loading,
	}
	site.outside = deadlinks.NewChecker(deadlinks.Args{Dir: listed.Folder, Work: LinksFolder(s.state, listed.Name), Logger: s.log, Local: askLocal})
	site.tasks.Go(site.checkDaily)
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
	}, s.log)
	s.tasks.Go(func() {
		// The site keeps the error, and has logged it.
		if site.load() == nil {
			s.log.Info("site loaded", "site", listed.Name)
		}
	})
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

// sites returns the sites, by name.
func (s *shelf) sites() (sites []*openSite) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, site := range s.open {
		sites = append(sites, site)
	}
	slices.SortFunc(sites, func(a, b *openSite) int { return strings.Compare(a.listed.Name, b.listed.Name) })
	return sites
}

func (s *shelf) find(name string) (site *openSite, err error) {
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
