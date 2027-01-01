// Package thumbnail makes a picture of a site's home page. Hugo builds the page
// from the site's folder, and a browser that is installed shows it, without a
// window and without reaching anything but that page. The live site is never
// asked. Pictures are kept in Javert's own folder.
package thumbnail

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/siteurls/localhugo"
)

const (
	loopback  = "127.0.0.1"
	localhost = "localhost"

	// checkEvery is how long the answer to whether the site changed is good.
	checkEvery = 3 * time.Second
	// retryAfter is how long a site is left alone that no picture could be made
	// of, unless it changes.
	retryAfter = 10 * time.Minute
	makeWait   = 2 * time.Minute
	headerWait = 10 * time.Second

	noteName = "thumbnail.json"
	// format goes up when pictures are made in another way, so that they are
	// all made again.
	format = 1
)

// State is how far along a picture is.
type State string

const (
	// Making means that it is not known yet whether the picture is right, or
	// that a new one is being made.
	Making State = "making"
	// Ready means that the picture shows the home page as it is.
	Ready State = "ready"
	// Unavailable means that no picture could be made. There can be an older one.
	Unavailable State = "unavailable"
)

// Status is what is known about a picture right now.
type Status struct {
	State State
	// Version tells one picture from another. It is "" if there is none.
	Version string
}

// Args is what the pictures of a site need.
type Args struct {
	// Dir is the site's folder, and Work a private one for its picture.
	Dir, Work dt.DirPath
	// Browser finds the browser, or returns "" if there is none.
	Browser func() string
	// Slot limits how many sites are busy at once. They can share it.
	Slot   chan struct{}
	Logger *slog.Logger
}

// note is what is kept with a picture.
type note struct {
	Format int `json:"format"`
	// Files stands for all files of the site as they were.
	Files   string `json:"files"`
	Version string `json:"version"`
}

// Maker keeps the picture of one site.
type Maker struct {
	Args
	life  context.Context
	end   context.CancelFunc
	tasks sync.WaitGroup

	// mu guards the rest.
	mu       sync.Mutex
	closed   bool
	read     bool
	checking bool
	checked  time.Time
	state    State
	note     note
	// failed is what the site was like when no picture could be made.
	failed   string
	failedAt time.Time
}

// NewMaker returns a maker, which does nothing until a picture is wanted.
func NewMaker(args Args) *Maker {
	life, end := context.WithCancel(context.Background())
	return &Maker{Args: args, life: life, end: end, state: Making}
}

// Want returns what there is, and has the picture made or renewed if need be.
// It does not wait for that.
func (m *Maker) Want() (status Status) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.read {
		m.read = true
		m.readNote()
	}
	if !m.closed && !m.checking && time.Since(m.checked) >= checkEvery {
		m.checking = true
		m.tasks.Go(m.check)
	}
	return Status{State: m.state, Version: m.note.Version}
}

// Last returns what there is, and has nothing made.
func (m *Maker) Last() (status Status) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.read {
		m.read = true
		m.readNote()
	}
	status = Status{State: Unavailable, Version: m.note.Version}
	if status.Version != "" {
		status.State = Ready
	}
	return status
}

// Picture returns the picture and its version, or fs.ErrNotExist.
func (m *Maker) Picture() (picture []byte, version string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.read {
		m.read = true
		m.readNote()
	}
	version = m.note.Version
	if version == "" {
		err = fs.ErrNotExist
		goto end
	}
	picture, err = os.ReadFile(m.file(pictureName))
end:
	return picture, version, err
}

// Close ends what goes on, and waits for that.
func (m *Maker) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.end()
	m.tasks.Wait()
}

func (m *Maker) file(name string) string { return filepath.Join(string(m.Work), name) }

// readNote reads what an earlier run left. Without that, a picture is made.
func (m *Maker) readNote() {
	var found note

	data, err := os.ReadFile(m.file(noteName))
	if err == nil {
		err = json.Unmarshal(data, &found)
	}
	if err == nil {
		_, err = os.Stat(m.file(pictureName))
	}
	if err == nil {
		m.note = found
	}
}

// check makes a picture, unless the one there is was made of the same files.
func (m *Maker) check() {
	var made note
	var again bool

	files, err := filesOf(m.life, string(m.Dir))
	m.mu.Lock()
	known := m.note.Files == files && m.note.Format == format && m.note.Version != ""
	again = err == nil && !known && (m.failed != files || time.Since(m.failedAt) >= retryAfter)
	if again {
		m.state = Making
	}
	m.mu.Unlock()
	if again {
		made, err = m.renew(files)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checking, m.checked = false, time.Now()
	switch {
	case known:
		m.state = Ready
	case again && err == nil:
		m.state, m.note, m.failed = Ready, made, ""
	default:
		m.state = Unavailable
	}
	if again && err != nil && m.life.Err() == nil {
		m.failed, m.failedAt = files, time.Now()
		m.Logger.Warn("no picture of the home page", "site", m.Dir, "error", err)
	}
}

// renew makes a picture once it is this site's turn.
func (m *Maker) renew(files string) (made note, err error) {
	var picture, data []byte
	var sum [sha256.Size]byte

	select {
	case m.Slot <- struct{}{}:
		defer func() { <-m.Slot }()
	case <-m.life.Done():
		err = m.life.Err()
		goto end
	}
	picture, err = m.picture()
	if err != nil {
		goto end
	}
	sum = sha256.Sum256(picture)
	made = note{Format: format, Files: files, Version: hex.EncodeToString(sum[:8])}
	data, err = json.Marshal(made)
	if err != nil {
		goto end
	}
	// Nobody may get one picture with the version of another.
	m.mu.Lock()
	defer m.mu.Unlock()
	err = errors.Join(replace(m.file(pictureName), picture), replace(m.file(noteName), data))
end:
	return made, err
}

// replace puts a file in place whole.
func replace(name string, data []byte) (err error) {
	err = os.WriteFile(name+".new", data, 0o600)
	if err == nil {
		err = os.Rename(name+".new", name)
	}
	return err
}

func (m *Maker) picture() (picture []byte, err error) {
	var listener net.Listener
	var server *http.Server
	var home *localhugo.Home
	var host, name string
	var ok bool

	ctx, cancel := context.WithTimeout(m.life, makeWait)
	defer cancel()
	browser := m.Browser()
	if browser == "" {
		err = NewErr(ErrNoBrowser)
		goto end
	}
	err = os.MkdirAll(string(m.Work), 0o700)
	if err != nil {
		goto end
	}
	listener, err = net.Listen("tcp4", net.JoinHostPort(loopback, "0"))
	if err != nil {
		goto end
	}
	defer func() { err = errors.Join(err, ignoreClosed(listener.Close())) }()
	host = net.JoinHostPort(localhost, strconv.Itoa(listener.Addr().(*net.TCPAddr).Port))
	home, err = localhugo.Preview{Source: localhugo.Source{Dir: m.Dir}, Work: m.Work, Host: "http://" + host}.Home(ctx)
	if err != nil {
		goto end
	}
	defer func() { err = errors.Join(err, home.Stop()) }()
	name, ok = home.Path()
	if !ok {
		err = NewErr(ErrNoHome)
		goto end
	}
	server = &http.Server{Handler: closed{host: host, site: home}, ReadHeaderTimeout: headerWait, ErrorLog: slog.NewLogLogger(m.Logger.Handler(), slog.LevelDebug)}
	// It ends when the listener is closed.
	go func() { _ = server.Serve(listener) }()
	defer func() { err = errors.Join(err, server.Close()) }()
	picture, err = shoot(ctx, browser, m.Work, "http://"+listener.Addr().String(), "http://"+host+name)
end:
	return picture, err
}

func ignoreClosed(err error) error {
	if errors.Is(err, net.ErrClosed) {
		err = nil
	}
	return err
}

// notSources are folders in a site that Hugo or others make.
var notSources = []string{"public", "resources", "node_modules"}

// filesOf returns a text that changes whenever a file of the site does: a page,
// a template, the config, or an image. It does not read the files.
func filesOf(ctx context.Context, dir string) (files string, err error) {
	sum := sha256.New()
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		goto end
	}
	err = filepath.WalkDir(dir, func(name string, e fs.DirEntry, err error) error {
		var info fs.FileInfo
		var rel string

		if err != nil || name == dir {
			goto end
		}
		err = ctx.Err()
		if err != nil {
			goto end
		}
		rel, err = filepath.Rel(dir, name)
		if err != nil {
			goto end
		}
		if strings.HasPrefix(e.Name(), ".") || e.IsDir() && slices.Contains(notSources, rel) {
			if e.IsDir() {
				err = fs.SkipDir
			}
			goto end
		}
		if e.IsDir() {
			goto end
		}
		info, err = e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			// It went away just now.
			err = nil
			goto end
		}
		if err == nil {
			_, err = sum.Write([]byte(rel + "\x00" + strconv.FormatInt(info.Size(), 10) + "\x00" + strconv.FormatInt(info.ModTime().UnixNano(), 10) + "\n"))
		}
	end:
		return err
	})
end:
	return hex.EncodeToString(sum.Sum(nil)), err
}
