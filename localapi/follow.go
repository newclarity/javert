package localapi

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/siteurls"
)

const (
	// openFor is how long a site counts as open after a client asked for it.
	openFor = time.Minute
	// followEvery is how often the files of an open site are looked at.
	followEvery = 5 * time.Second
	// stillAfter is how long they must stay as they are once they changed. An
	// editor or Git can write many, one after the other.
	stillAfter = 900 * time.Millisecond
)

// follower is what a site knows about its files. Whoever holds the site's
// loading can use it.
type follower struct {
	// loaded is how the files were when the database last had them.
	loaded siteurls.Stamp
	// handled is how they were when something was last done about them, which can
	// have been to leave the database as it is. It is nil before the first load.
	handled siteurls.Stamp
	// changed is how they were at the last look, if that was different.
	changed siteurls.Stamp
	// last is when they were looked at, and every how often that is done.
	last  time.Time
	every time.Duration
}

// follow looks for changes of the site's files that Javert did not make, if it
// is time for that and someone has the site open. It waits for nothing.
func (s *openSite) follow() {
	var wait time.Duration

	if time.Since(time.Unix(0, s.asked.Load())) > openFor || !s.loading.TryLock() {
		goto end
	}
	defer s.loading.Unlock()
	wait = s.outsideWork.every
	if s.outsideWork.changed != nil {
		wait = stillAfter
	}
	if s.outsideWork.handled == nil || time.Since(s.outsideWork.last) < wait || s.isClosed() {
		goto end
	}
	s.outsideWork.last = time.Now()
	s.tasks.Go(s.look)
end:
}

func (s *openSite) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// stamp returns how the files are that the database and the URLs depend on.
func (s *openSite) stamp() (stamp siteurls.Stamp, err error) {
	stamp, err = s.source().Stamp(s.life)
	if err == nil {
		name := filepath.Join(string(s.listed.Folder), string(engine.SettingsFile))
		info, statErr := os.Stat(name)
		if statErr == nil {
			stamp[name] = fmt.Sprint(info.Size(), info.ModTime().UnixNano())
		}
	}
	return stamp, err
}

// beginLoad notes how the files are, for a load that begins.
func (s *openSite) beginLoad() (stamp siteurls.Stamp) {
	stamp, err := s.stamp()
	if err != nil {
		// Then the next look finds too many changes, which does no harm.
		s.log.Debug("the site's files were not looked at", "site", s.listed.Name, "error", err)
		stamp = siteurls.Stamp{}
	}
	s.outsideWork.handled, s.outsideWork.changed, s.outsideWork.last = stamp, nil, time.Now()
	return stamp
}

// look compares the files with how they were. Once they have been still for a
// moment, the site is loaded again, or Hugo asked for the URLs, if need be.
func (s *openSite) look() {
	var changed []string
	var settled bool

	now, err := s.stamp()
	if err != nil {
		goto end
	}
	changed, settled = s.settledChanges(now)
	switch {
	case settled:
		err = s.takeUp(now, changed)
	case s.editsAreGone():
		s.loadChanged()
	}
end:
	if err != nil && s.life.Err() == nil {
		s.log.Warn("changes of the site's files were not taken up", "site", s.listed.Name, "error", err)
	}
}

// settledChanges returns the files that changed since the last load. They are
// settled if something has to be done about them, and they are as they were at
// the last look.
func (s *openSite) settledChanges(now siteurls.Stamp) (changed []string, settled bool) {
	s.loading.Lock()
	defer s.loading.Unlock()
	f := &s.outsideWork
	switch {
	case maps.Equal(now, f.handled):
		f.changed = nil
	case f.changed == nil || !maps.Equal(now, f.changed):
		f.changed = now
	default:
		changed, settled = f.loaded.Changed(now), true
		f.handled, f.changed = now, nil
	}
	return changed, settled
}

// editsAreGone reports whether a load was refused because of edits that are no
// longer in the database, as after a command saved or dropped them.
func (s *openSite) editsAreGone() (gone bool) {
	var plan *engine.Plan
	var err error

	s.mu.Lock()
	site, failure := s.engine, s.failure
	s.mu.Unlock()
	if site == nil || !errors.Is(failure, engine.ErrUnsavedEdits) {
		goto end
	}
	plan, err = site.Plan(s.life)
	gone = err == nil && plan.Empty()
end:
	return gone
}

// takeUp brings the database up to date with the files, which are as in now.
// Unsaved edits in it stay, and then the files are not read. If a page cannot
// be read now, the database stays as it is until that is mended.
func (s *openSite) takeUp(now siteurls.Stamp, changed []string) (err error) {
	var drift engine.Drift

	s.mu.Lock()
	site, failure := s.engine, s.failure
	s.mu.Unlock()
	if site == nil {
		s.loadChanged()
		goto end
	}
	drift, err = site.DriftOf(s.life, s.fromRoot(changed))
	if errors.Is(err, engine.ErrPageUnreadable) {
		s.mu.Lock()
		s.failure = err
		s.mu.Unlock()
		s.changes.Add(1)
	}
	if err != nil {
		goto end
	}
	if failure != nil {
		// Only a load can tell whether it is settled.
		drift = engine.Drifted
	}
	if drift == engine.Drifted {
		s.loadChanged()
		goto end
	}
	s.loading.Lock()
	s.outsideWork.loaded = now
	s.loading.Unlock()
	if drift == engine.URLDrift {
		s.learnURLs(site, true)
	}
end:
	return err
}

// loadChanged is load. The site keeps the error, and has logged it.
func (s *openSite) loadChanged() {
	if s.load() == nil {
		s.log.Info("files changed, and the site was loaded again", "site", s.listed.Name)
	}
}

// fromRoot returns files as paths from the site's folder, with slashes. Those
// outside it keep their full names.
func (s *openSite) fromRoot(files []string) (paths []string) {
	var folder = string(s.listed.Folder)
	var roots = []string{folder}

	real, err := filepath.EvalSymlinks(folder)
	if err == nil {
		roots = append(roots, real)
	}
	for _, name := range files {
		for _, root := range roots {
			rel, inside := strings.CutPrefix(name, root+string(filepath.Separator))
			if inside {
				name = rel
				break
			}
		}
		paths = append(paths, filepath.ToSlash(name))
	}
	return paths
}

// versionReply says whether a client has to ask for the site again.
type versionReply struct {
	Version string `json:"version"`
}

// showVersion counts as having the site open. Nothing else comes of it: a site
// that is asleep stays so.
func (s *Service) showVersion(c *call) (result any, err error) {
	var site *openSite
	var revision, reason string

	site, err = s.shelf.look(c.PathValue("site"))
	if err != nil {
		goto end
	}
	site.asked.Store(time.Now().UnixNano())
	{
		state, failure := site.status()
		sum := sha256.New()
		if state == Ready {
			// A command can have changed the database too.
			err = site.use(func(site *engine.Site) error {
				return site.DB().QueryRowContext(c.Context(), `SELECT revision, urls_error FROM site`).Scan(&revision, &reason)
			})
		}
		if err != nil {
			goto end
		}
		_, err = fmt.Fprintf(sum, "%q %q %q %q %d", state, fmt.Sprint(failure), revision, reason, site.changes.Load())
		result = versionReply{hex.EncodeToString(sum.Sum(nil)[:12])}
	}
end:
	return result, err
}
