// Package localapi is the service that the browser extension talks to. It
// answers requests on this computer only, from programs that were paired with
// it. api/v1/openapi.yaml describes the requests, and docs/api.md how to pair.
package localapi

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/deadlinks"
	"github.com/newclarity/javert/internal/owner"
	"github.com/newclarity/javert/pairing"
	"github.com/newclarity/javert/publish"
	"github.com/newclarity/javert/sitelist"
	"github.com/newclarity/javert/userstate"
)

const (
	// host is the only address the service listens on.
	host = "127.0.0.1"

	infoFile = dt.Filename("service.json")
	// heldFile is locked for as long as a service runs. The system unlocks it
	// even if the service crashes.
	heldFile = dt.Filename("service.lock")

	firstPort = 47811
	lastPort  = 47820

	syncEvery    = time.Second
	stopWait     = 5 * time.Second
	holdTries    = 10
	holdInterval = 20 * time.Millisecond

	maxHeader = 16 << 10
)

// Ports returns the ports the service may listen on, in order. A pairing code
// starts with the place in it, counting from 1.
func Ports() (ports []int) {
	for port := firstPort; port <= lastPort; port++ {
		ports = append(ports, port)
	}
	return ports
}

// Info says where a service is running.
type Info struct {
	Port int `json:"port"`
	// Place is the port's in the list, counting from 1.
	Place   int       `json:"place"`
	PID     int       `json:"pid"`
	Started time.Time `json:"started"`
}

// Origin returns the start of the service's URLs.
func (i Info) Origin() string {
	return "http://" + net.JoinHostPort(host, strconv.Itoa(i.Port))
}

// Running returns where the service of this state folder is, if it runs.
func Running(folder *userstate.Folder) (info Info, running bool, err error) {
	var release func() error
	var free bool

	release, free, err = folder.Hold(heldFile)
	if err != nil {
		goto end
	}
	if free {
		err = release()
		goto end
	}
	running = true
	err = folder.Read(infoFile, &info)
end:
	return info, running, err
}

// Args is what a service needs.
type Args struct {
	Folder *userstate.Folder
	Logger *slog.Logger
	// Ports are those to try, in order. Nil means Ports().
	Ports []int
	// NoLiveCheck keeps the service from looking at the live sites.
	NoLiveCheck bool
	// Browser makes the pictures of home pages. "" means one that is found, and
	// NoBrowser none.
	Browser string
}

// NoBrowser is the Browser of a service that makes no pictures.
const NoBrowser = "off"

// Service answers requests until it is stopped.
type Service struct {
	Info
	folder   *userstate.Folder
	log      *slog.Logger
	desk     *pairing.Desk
	shelf    *shelf
	listener net.Listener
	release  func() error
	routes   *http.ServeMux
	// confirm asks who is at the keyboard, and asking is held meanwhile.
	confirm owner.Check
	asking  sync.Mutex
}

// Start starts listening, and loading the sites. Call Run next. If another
// service uses the same folder the error is ErrRunning.
func Start(args Args) (s *Service, err error) {
	if args.Ports == nil {
		args.Ports = Ports()
	}
	s = &Service{folder: args.Folder, log: args.Logger, confirm: owner.ConfirmOnScreen}
	err = s.hold()
	if err != nil {
		goto end
	}
	err = s.listen(args.Ports)
	if err == nil {
		s.PID, s.Started = os.Getpid(), time.Now().UTC().Truncate(time.Second)
		s.desk = pairing.NewDesk(s.folder, s.Origin())
		s.shelf = newShelf(sitelist.NewList(s.folder), s.folder.Dir(), s.log)
		s.shelf.staging, s.shelf.sources = NewStagingState(s.folder), NewSourceState(s.folder)
		if !args.NoLiveCheck {
			s.shelf.browser = &http.Client{Timeout: liveWait}
			s.shelf.web = publish.SourceBrowser()
			// Others can choose its address.
			s.shelf.stagingBrowser = deadlinks.PublicBrowser(liveWait)
		}
		switch args.Browser {
		case "":
		case NoBrowser:
			s.shelf.pictureBrowser = func() string { return "" }
		default:
			s.shelf.pictureBrowser = func() string { return args.Browser }
		}
		s.routes, err = s.newRoutes()
	}
	if err == nil {
		err = s.publish()
	}
	if err == nil {
		s.shelf.cleanUp()
		err = s.shelf.sync()
	}
	if err != nil {
		err = CombineErrs([]error{err, s.stop()})
	}
end:
	if err != nil {
		err = NewErr(ErrStarting, err)
		s = nil
	}
	return s, err
}

// hold makes this the only service of its folder. A command that looks
// whether a service runs has the lock for a moment, hence the second try.
func (s *Service) hold() (err error) {
	var held bool
	var other Info

	for range holdTries {
		s.release, held, err = s.folder.Hold(heldFile)
		if err != nil || held {
			goto end
		}
		time.Sleep(holdInterval)
	}
	err = s.folder.Read(infoFile, &other)
	if err != nil {
		goto end
	}
	if other.Port == 0 {
		err = NewErr(ErrRunning)
		goto end
	}
	err = NewErr(ErrRunning, "at", other.Origin(), "process", other.PID)
end:
	return err
}

// listen takes the first free port.
func (s *Service) listen(ports []int) (err error) {
	var errs []error

	for i, port := range ports {
		s.listener, err = net.Listen("tcp4", net.JoinHostPort(host, strconv.Itoa(port)))
		if err == nil {
			s.Port, s.Place = port, i+1
			goto end
		}
		errs = append(errs, err)
	}
	err = NewErr(ErrNoPort, CombineErrs(errs))
end:
	return err
}

// publish tells the commands where the service is.
func (s *Service) publish() error {
	var info Info
	return s.folder.Update(infoFile, &info, func() error {
		info = s.Info
		return nil
	})
}

// Run answers requests until ctx ends, and then stops the service.
func (s *Service) Run(ctx context.Context) (err error) {
	var served = make(chan error, 1)
	var ticker = time.NewTicker(syncEvery)
	var server = &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    maxHeader,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
	}

	defer ticker.Stop()
	go func() { served <- server.Serve(s.listener) }()
	s.log.Info("listening", "url", s.Origin())
	for {
		select {
		case <-ticker.C:
			s.syncSites()
			s.catchUp()
		case err = <-served:
			goto end
		case <-ctx.Done():
			err = shutDown(server)
			goto end
		}
	}
end:
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	err = CombineErrs([]error{err, s.stop()})
	if err != nil {
		err = NewErr(ErrServing, err)
	}
	return err
}

// shutDown lets requests finish, for a while.
func shutDown(server *http.Server) (err error) {
	ctx, cancel := context.WithTimeout(context.Background(), stopWait)
	defer cancel()
	err = server.Shutdown(ctx)
	if err != nil {
		err = server.Close()
	}
	return err
}

// syncSites notices sites that a command added or removed. If the list cannot
// be read, the sites stay as they are.
func (s *Service) syncSites() {
	err := s.shelf.sync()
	if err != nil {
		s.log.Error("the list of sites was not read", "error", err)
	}
}

// catchUp notices sites that a command changed, or anything else that writes to
// their files.
func (s *Service) catchUp() {
	for _, site := range s.shelf.sites() {
		site.catchUp()
		site.follow()
		site.backUpIfDue(time.Now())
	}
}

// stop lets go of everything that Start took.
func (s *Service) stop() (err error) {
	var errs []error

	if s.listener != nil {
		err = s.listener.Close()
		if !errors.Is(err, net.ErrClosed) {
			errs = append(errs, err)
		}
	}
	if s.shelf != nil {
		s.shelf.closeAll()
	}
	errs = append(errs, s.folder.Remove(infoFile), s.release())
	return CombineErrs(errs)
}
