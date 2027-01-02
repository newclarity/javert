package publish

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/gofrs/flock"

	"github.com/newclarity/javert/sitecheck"
)

// State is how far along a publication is.
type State string

const (
	Running State = "running"
	Done    State = "done"
	Failure State = "failed"
)

// Target says which site was published.
type Target string

const (
	Live    Target = "live"
	Staging Target = "staging"
)

// kept is how many publications of a site are remembered.
const kept = 20

const (
	lockFile  = "publish.lock"
	lockWait  = time.Second
	lockRetry = 50 * time.Millisecond
)

// Publication is one time that a site was, or is being, published.
type Publication struct {
	ID string
	// Target is the site that it is for, and URL the staging site, or "".
	Target Target
	URL    string
	// First is true if nothing was in the staging repository before.
	First bool
	State State
	Step  Step
	// Reason is why it failed, for a program, or "". Message says how it went.
	Reason  Reason
	Message string
	// Output is what the commands printed.
	Output string
	// Branch is the one that the site is deployed from, and Commit what was to
	// go there. They are "" if there is none.
	Branch, Commit string
	// Pushed is whether that branch has the commit, or nil if that is unknown.
	Pushed *bool
	// Live is whether Javert has seen the published pages online.
	Live      bool
	LiveCheck LiveCheck
	LeftOut   []LeftOut
	// Problems are those that the user need not agree to: advice, and what was
	// wrong before. New ones come first. ProblemCount is how many there are.
	Problems     []sitecheck.Problem
	ProblemCount int
	// Newer is set if the remote has commits that have to be pulled first.
	Newer    *Newer
	Started  time.Time
	Finished time.Time
}

// maxProblems is how many problems a publication lists.
const maxProblems = 100

func (p *Publication) report(problems []sitecheck.Problem) {
	p.Problems, p.ProblemCount = problems[:min(maxProblems, len(problems))], len(problems)
}

// Desk publishes one site, once at a time.
type Desk struct {
	site Site
	log  *slog.Logger
	// waits are the times between looks at the live site.
	waits []time.Duration
	// search makes search indexes.
	search pagefind
	// names looks up hosts.
	names resolver
	life  context.Context
	end   context.CancelFunc
	tasks sync.WaitGroup
	// looking is for the looks at the live site.
	looking sync.WaitGroup

	mu sync.Mutex
	// list has the last publications, the newest last.
	list []*filed
}

type filed struct {
	Publication
	output *output
}

// NewDesk returns a Desk for a site.
func NewDesk(site Site, log *slog.Logger) *Desk {
	life, end := context.WithCancel(context.Background())
	return &Desk{site: site, log: log, waits: liveWaits, search: usualPagefind, names: net.DefaultResolver, life: life, end: end}
}

// Start builds the site and compares it with what is online, which takes as
// long as it takes. If the user has to agree to something, the error is a
// *Question. Otherwise the publication goes on by itself; ask Find about it. If
// ctx ends before that, nothing was committed or published.
//
// A publication that cannot go on, such as when the build fails, is no error.
// If the site is being published already, the error is ErrAlready, with the
// id of that publication if it is this Desk's.
func (d *Desk) Start(ctx context.Context, agreed Confirmation) (p Publication, err error) {
	var e *filed
	var j *job
	var lock *flock.Flock

	e, j, lock, err = d.begin(Live)
	if err != nil {
		goto end
	}
	{
		both, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(d.life, cancel)
		err = j.prepare(both)
		stop()
		cancel()
	}
	if err == nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if ctx.Err() != nil {
		// Whoever asked has gone, and did not hear about it.
		err = errors.Join(err, d.release(j, lock))
		d.forget(e)
		goto end
	}
	if err != nil {
		d.warn(d.release(j, lock))
		d.finish(e, j, "", err)
		p, err = d.of(e), nil
		goto end
	}
	if !j.question.answered(agreed) {
		err = errors.Join(&j.question, d.release(j, lock))
		d.forget(e)
		goto end
	}
	if j.question.PublicSource != nil {
		err = d.site.AgreeSource(j.question.PublicSource.Repository)
		if err != nil {
			err = errors.Join(err, d.release(j, lock))
			d.forget(e)
			goto end
		}
	}
	d.set(e, func(p *Publication) { p.Branch, p.LeftOut = j.deploy, j.leftOut; p.report(j.problems) })
	p = d.of(e)
	d.tasks.Go(func() {
		message, err := j.finish(d.life, func(step Step) { d.set(e, func(p *Publication) { p.Step = step }) })
		d.warn(d.release(j, lock))
		d.finish(e, j, message, err)
		if err == nil && d.looks(j) {
			// The site can be published again meanwhile.
			d.looking.Go(func() { d.watch(e, j, liveNews) })
		}
	})
end:
	return p, err
}

// looks reports whether the live site can tell how a publication went.
func (d *Desk) looks(j *job) bool {
	return j.browser() != nil && len(j.expected) > 0 && j.pushed != nil && *j.pushed
}

// browser returns what looks at the site that the job is for, or nil.
func (j *job) browser() *http.Client {
	if j.stage != nil {
		return j.site.StagingBrowser
	}
	return j.site.Browser
}

// begin makes sure that nobody else publishes the site.
func (d *Desk) begin(target Target) (e *filed, j *job, lock *flock.Flock, err error) {
	j = &job{site: d.site, log: &output{}}
	e = &filed{Publication: Publication{Target: target, State: Running, Step: StepBuild, LiveCheck: LiveNone, Started: time.Now().UTC().Truncate(time.Second)}, output: j.log}
	d.mu.Lock()
	defer d.mu.Unlock()
	i := slices.IndexFunc(d.list, func(e *filed) bool { return e.State == Running })
	if i >= 0 {
		err = NewErr(ErrAlready, "id", d.list[i].ID)
		goto end
	}
	lock, err = d.lock()
	if err != nil {
		goto end
	}
	j.id = newID()
	e.ID = j.id
	d.list = append(d.list, e)
	d.list = d.list[max(0, len(d.list)-kept):]
end:
	return e, j, lock, err
}

// lock keeps others from publishing the site, such as the command line. A look
// at the staging repository has it for a moment too, which is waited for.
func (d *Desk) lock() (lock *flock.Flock, err error) {
	var free bool

	ctx, cancel := context.WithTimeout(d.life, lockWait)
	defer cancel()
	err = os.MkdirAll(string(d.site.Work), 0o700)
	if err != nil {
		goto end
	}
	lock = flock.New(filepath.Join(string(d.site.Work), lockFile), flock.SetPermissions(0o600))
	free, err = lock.TryLockContext(ctx, lockRetry)
	if !free && ctx.Err() != nil {
		// It is not this Desk's, or it would be in the list.
		err = NewErr(ErrAlready)
	}
	if err != nil {
		err = errors.Join(err, lock.Close())
	}
end:
	return lock, err
}

// release removes what a publication needed for itself. That comes before
// finish or forget: whoever sees that it has ended can begin the next one, and
// until then an ErrAlready has its id.
func (d *Desk) release(j *job, lock *flock.Flock) (err error) {
	if j.temp != "" {
		err = os.RemoveAll(j.temp)
	}
	return errors.Join(err, lock.Close())
}

func (d *Desk) warn(err error) {
	if err != nil {
		d.log.Warn("a publication was not cleaned up", "site", d.site.Dir, "error", err)
	}
}

func (d *Desk) forget(e *filed) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.list = slices.DeleteFunc(d.list, func(other *filed) bool { return other == e })
}

func (d *Desk) set(e *filed, change func(p *Publication)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	change(&e.Publication)
}

// finish records how a publication ended.
func (d *Desk) finish(e *filed, j *job, message string, err error) {
	var refused *Refused

	d.set(e, func(p *Publication) {
		p.State, p.Message, p.Finished = Done, message, time.Now().UTC().Truncate(time.Second)
		p.Branch, p.Commit, p.Pushed, p.LeftOut = j.deploy, j.commit, j.pushed, j.leftOut
		p.report(j.problems)
		p.Newer = j.newer
		if j.stage != nil {
			p.URL, p.First = j.stage.address, j.stage.isFirst
		}
		if err == nil && d.looks(j) {
			p.LiveCheck = LiveWaiting
		}
		switch {
		case err == nil:
		case d.life.Err() != nil:
			p.State, p.Reason, p.Message = Failure, Stopped, "Javert was stopped before the site was published."
		case errors.As(err, &refused):
			p.State, p.Reason, p.Message = Failure, refused.Reason, refused.Message+"."
		default:
			p.State, p.Reason, p.Message = Failure, Failed, "Something went wrong in Javert, and the site was not published. Javert's log says what."
		}
	})
	if err != nil {
		d.log.Warn("site not published", "site", d.site.Dir, "error", err)
	}
}

// of returns a publication as it is now.
func (d *Desk) of(e *filed) (p Publication) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p = e.Publication
	p.LeftOut = slices.Clone(p.LeftOut)
	p.Output = e.output.String()
	return p
}

// Find returns a publication. Only the last few are kept, and none longer than
// this program runs.
func (d *Desk) Find(id string) (p Publication, ok bool) {
	d.mu.Lock()
	i := slices.IndexFunc(d.list, func(e *filed) bool { return e.ID == id })
	var e *filed
	if i >= 0 {
		e = d.list[i]
	}
	d.mu.Unlock()
	if e != nil {
		p, ok = d.of(e), true
	}
	return p, ok
}

// Wait waits until nothing is being published.
func (d *Desk) Wait() { d.tasks.Wait() }

// Close stops what is going on. What was committed stays committed.
func (d *Desk) Close() {
	d.end()
	d.tasks.Wait()
	d.looking.Wait()
}
