package localapi

import (
	"errors"
	"time"

	"github.com/newclarity/javert/publish"
)

// The times of automatic backups: how long after the last edit, how long after the
// first one at most, and how long to wait after each failure.
var (
	backupAfter   = 3 * time.Minute
	backupAtLast  = 10 * time.Minute
	backupRetries = []time.Duration{5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour}
)

// backupClock decides when a backup is due. Only the service's ticker uses it, and
// next for a reply.
type backupClock struct {
	// seen is the count of changes that was seen last, first and last are when
	// the edits since the last backup were made.
	seen        int64
	first, last time.Time
	// next is when to try again after a failure.
	next time.Time
}

// edited notes changes, and reports whether a backup is due.
func (c *backupClock) due(changes int64, now time.Time) (due bool) {
	if changes != c.seen {
		c.seen, c.last = changes, now
		if c.first.IsZero() {
			c.first = now
		}
	}
	switch {
	case !c.first.IsZero() && (now.Sub(c.last) >= backupAfter || now.Sub(c.first) >= backupAtLast):
		due = true
	case !c.next.IsZero() && !now.Before(c.next):
		due = true
	}
	if due {
		c.first, c.next = time.Time{}, time.Time{}
	}
	return due
}

// failed plans the next try. Not every failure goes away by itself.
func (c *backupClock) failed(reason publish.Reason, failures int, now time.Time) {
	switch reason {
	case publish.NeedsConsent, publish.NoRepository, publish.NoRemote:
		return
	}
	c.next = now.Add(backupRetries[min(max(failures, 1), len(backupRetries))-1])
}

// backUpIfDue makes a backup in the background if it is time.
func (s *openSite) backUpIfDue(now time.Time) {
	if s.entry.Load().Archived {
		return
	}
	s.mu.Lock()
	ready := s.engine != nil && !s.closed && s.state != Loading
	due := ready && s.backupClock.due(s.changes.Load(), now)
	s.mu.Unlock()
	if !due {
		return
	}
	s.tasks.Go(func() {
		state, err := s.backups.State(s.life)
		if err == nil && state.Off {
			return
		}
		s.startBackup()
	})
}

// startBackup makes a backup in the background, unless one is being made.
func (s *openSite) startBackup() {
	run, err := s.backups.Begin()
	if err == nil {
		s.tasks.Go(func() { s.planNext(run(s.life)) })
	}
}

// planNext plans another try if a backup failed.
func (s *openSite) planNext(err error) {
	if s.life.Err() != nil {
		return
	}
	state, stateErr := s.backups.State(s.life)
	if stateErr != nil {
		s.log.Warn("the state of the backups was not read", "site", s.listed.Name, "error", stateErr)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case errors.Is(err, publish.ErrAlready):
		// A command makes one.
		s.backupClock.next = time.Now().Add(backupAfter)
	case err == nil:
		s.backupClock.next = time.Time{}
	case state.LastAttempt != nil:
		s.backupClock.failed(state.LastAttempt.Failed, state.Failures, time.Now())
	}
}

func (s *openSite) nextBackup() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.backupClock.next
}
