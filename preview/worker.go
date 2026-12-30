package preview

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/newclarity/javert/siteurls/localhugo"
)

// work builds whatever is waiting, one thing after another, until the site is
// closed.
func (s *Site) work() {
	timer := time.NewTicker(min(s.idle, time.Minute))
	defer timer.Stop()
	for {
		var built, done <-chan struct{}
		// Only this goroutine changes the builder.
		if s.builder != nil {
			built, done = s.builder.Built(), s.builder.Done()
		}
		select {
		case <-s.wake:
			s.step()
		case <-built:
			s.retry()
		case <-done:
			s.fallBack()
		case <-timer.C:
			s.rest()
		case <-s.life.Done():
			s.replace(nil, false)
			return
		}
	}
}

// step brings the previews up to date. What arrives meanwhile has woken the
// worker again.
func (s *Site) step() {
	var good, waiting []localhugo.Draft
	var missing bool

	s.mu.Lock()
	removed := s.removed
	s.removed = nil
	restart := s.builder == nil && (s.tried.IsZero() || time.Since(s.tried) >= retryAfter)
	for _, p := range s.open() {
		p.again = p.again || restart
		switch {
		case p.waiting():
			waiting = append(waiting, p.text)
			missing = missing || s.builder == nil || !s.builder.Holds(p.file)
		case p.good.Revision != 0:
			good = append(good, p.good)
			missing = missing || restart
		}
		removed = slices.DeleteFunc(removed, func(file string) bool { return file == p.file })
	}
	open := len(s.posts)
	s.mu.Unlock()
	switch {
	case open == 0:
		s.tried = time.Time{}
		s.replace(nil, false)
		goto end
	case s.builder != nil:
		for _, file := range removed {
			s.warn("a draft was not removed", s.builder.Remove(file))
		}
	}
	switch {
	case missing:
		s.start(good, waiting)
	case len(waiting) > 0:
		s.refresh(waiting)
	}
	if s.builder != nil && (missing || len(waiting) > 0) {
		s.builds = s.builder.Builds()
	}
end:
}

func (s *Site) warn(message string, err error) {
	if err != nil && s.life.Err() == nil {
		s.log.Warn(message, "site", s.hugo.Dir, "error", err)
	}
}

// replace puts another builder in place of the one there is, and ends that.
func (s *Site) replace(b builder, asleep bool) {
	s.mu.Lock()
	old, loading := s.builder, s.loading
	s.builder, s.asleep, s.loading = b, asleep, &sync.WaitGroup{}
	if b != nil {
		// Whoever waited for it has yet to use it, however long it took.
		s.used = time.Now()
	}
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
	if old != nil {
		loaded := make(chan struct{})
		go func() {
			loading.Wait()
			close(loaded)
		}()
		select {
		case <-loaded:
		case <-time.After(loadWait):
		}
		s.warn("Hugo was not stopped", old.Stop())
	}
}

// start starts a server that has the drafts that are waiting too. The old one
// goes on until the new one is ready. Drafts that Hugo cannot build are left
// out, so that they do not keep the others from being shown.
func (s *Site) start(good, waiting []localhugo.Draft) {
	var err error
	var shown map[string]localhugo.Shown
	var server *localhugo.Server

	all := slices.Concat(good, waiting)
	server, shown, err = s.hugo.Serve(s.life, all)
	if err == nil {
		s.tried = time.Time{}
		s.replace(server, false)
		s.succeed(all, shown)
		goto end
	}
	if s.life.Err() != nil {
		goto end
	}
	if s.builder == nil {
		// The rest is over, but there is nothing to show for it.
		s.replace(nil, false)
	}
	switch {
	case len(waiting) == 0:
		// Something else in the site is wrong.
		s.tried = time.Now()
		s.fail(good, err)
	case len(waiting) == 1:
		s.tried = time.Now()
		s.fail(waiting, err)
		if s.builder == nil && len(good) > 0 {
			s.start(good, nil)
		}
	default:
		for _, d := range waiting {
			s.start(good, []localhugo.Draft{d})
			if s.shows(d) {
				good = append(good, d)
			}
		}
	}
end:
}

// refresh has the builder show the drafts that are waiting. If Hugo cannot
// build them, each is tried alone, and one that fails makes way for its last
// good text, since otherwise nothing else could be built either.
func (s *Site) refresh(waiting []localhugo.Draft) {
	var err error
	var shown map[string]localhugo.Shown

	shown, err = s.builder.Refresh(s.life, waiting)
	switch {
	case err == nil:
		s.succeed(waiting, shown)
	case s.life.Err() != nil:
	case errors.Is(err, localhugo.ErrStopped):
		s.fallBack()
	case len(waiting) == 1:
		s.fail(waiting, err)
		if s.restore(waiting) && !strings.Contains(err.Error(), waiting[0].File) {
			// Something else was wrong, and was put right just now.
			s.once(waiting)
		}
	default:
		s.restore(waiting)
		for _, d := range waiting {
			s.refresh([]localhugo.Draft{d})
		}
	}
}

// once tries a draft another time, and leaves it at that.
func (s *Site) once(d []localhugo.Draft) {
	shown, err := s.builder.Refresh(s.life, d)
	if err != nil {
		s.fail(d, err)
		s.restore(d)
		return
	}
	s.succeed(d, shown)
}

// restore puts the last good texts back in a server, and reports whether the
// server can build the site with them.
func (s *Site) restore(drafts []localhugo.Draft) (sound bool) {
	var good []localhugo.Draft
	var err error

	server, isServer := s.builder.(*localhugo.Server)
	if !isServer {
		goto end
	}
	s.mu.Lock()
	for _, p := range s.posts {
		if p.good.Revision != 0 && slices.ContainsFunc(drafts, func(d localhugo.Draft) bool { return d.File == p.file }) {
			good = append(good, p.good)
		}
	}
	s.mu.Unlock()
	sound, err = server.Restore(good)
	s.warn("the last good draft was not put back", err)
end:
	return sound
}

// retry tries again what failed, after the server has built the site because
// something other than a draft changed. That may have been what was wrong.
func (s *Site) retry() {
	if s.builder.Builds() == s.builds {
		return
	}
	s.mu.Lock()
	for _, p := range s.posts {
		p.again = true
	}
	s.mu.Unlock()
	s.step()
}

// fallBack takes over from a server that has ended by itself: Hugo runs once
// for each refresh from now on. Opening another post starts a server again.
func (s *Site) fallBack() {
	var good []localhugo.Draft
	var once *localhugo.Once
	var shown map[string]localhugo.Shown
	var err error

	s.log.Warn("Hugo's server has ended; it runs once for each refresh now", "site", s.hugo.Dir)
	s.mu.Lock()
	for _, p := range s.open() {
		switch {
		case p.good.Revision != 0:
			good = append(good, p.good)
		default:
			good = append(good, p.text)
		}
	}
	s.mu.Unlock()
	if len(good) == 0 {
		s.replace(nil, false)
		goto end
	}
	once, shown, err = s.hugo.Once(s.life, good)
	if err != nil {
		s.warn("no preview without the server either", err)
		s.tried = time.Now()
		s.replace(nil, false)
		s.fail(good, err)
		goto end
	}
	s.replace(once, false)
	s.succeed(good, shown)
	// Some may have been waiting for the server.
	s.step()
end:
}

// rest stops Hugo if nobody has asked for anything for a while.
func (s *Site) rest() {
	s.mu.Lock()
	idle := s.builder != nil && time.Since(s.used) >= s.idle
	s.mu.Unlock()
	if idle {
		s.tried = time.Time{}
		s.replace(nil, true)
	}
}

// each calls do for the posts that the drafts belong to.
func (s *Site) each(drafts []localhugo.Draft, do func(p *post, d localhugo.Draft)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range drafts {
		for _, p := range s.posts {
			if p.file == d.File {
				do(p, d)
			}
		}
	}
}

func (s *Site) succeed(drafts []localhugo.Draft, shown map[string]localhugo.Shown) {
	s.each(drafts, func(p *post, d localhugo.Draft) {
		if p.failed <= d.Revision {
			p.failed, p.reason, p.again = 0, nil, false
		}
		p.good, p.url = d, shown[d.File].URL
	})
}

func (s *Site) fail(drafts []localhugo.Draft, err error) {
	s.each(drafts, func(p *post, d localhugo.Draft) {
		p.failed, p.reason, p.again = d.Revision, err, false
	})
}

func (s *Site) shows(d localhugo.Draft) (yes bool) {
	s.each([]localhugo.Draft{d}, func(p *post, d localhugo.Draft) { yes = p.good.Revision == d.Revision })
	return yes
}
