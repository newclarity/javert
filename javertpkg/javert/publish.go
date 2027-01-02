package javert

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/deadlinks"
	"github.com/newclarity/javert/localapi"
	"github.com/newclarity/javert/publish"
)

const (
	askAgain = 100 * time.Millisecond
	// stagingWait is how long the staging site is waited for.
	stagingWait = 20 * time.Second
)

// Publish puts a site online, and asks first about what the user may not
// expect. No flag answers for the user, since the answer is about one list.
func Publish(args Args, name string) (err error) {
	var w *workspace

	ctx, cancel := signal.NotifyContext(args.Context, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	args.Context = ctx
	// What is in the database and not in the files is not published.
	w, err = openUnloaded(args, name)
	if err != nil {
		goto end
	}
	err = CombineErrs([]error{w.publish(args), w.close()})
end:
	return err
}

func (w *workspace) publish(args Args) (err error) {
	var p publish.Publication
	var desk *publish.Desk

	desk, _, err = w.desk(args)
	if err != nil {
		goto end
	}
	defer desk.Close()
	p, err = w.publishOnce(args, desk)
	if err == nil && p.Newer != nil && p.Newer.State == publish.BehindRemote {
		args.Writer.Printf("\nThe site cannot be published before the newer commits are here.\n")
		err = w.pullNewer(args, desk, *p.Newer)
		if err == nil {
			p, err = w.publishOnce(args, desk)
		}
	}
	if err == nil {
		err = report(args, p)
	}
end:
	return err
}

// publishOnce publishes the site, asks what there is to ask, and waits for the
// end.
func (w *workspace) publishOnce(args Args, desk *publish.Desk) (p publish.Publication, err error) {
	var question *publish.Question
	var agreed publish.Confirmation

	args.Writer.Printf("Building %s...\n", w.listed.Name)
	p, err = desk.Start(args.Context, agreed)
	for errors.As(err, &question) {
		agreed = show(args, question)
		err = newAsker(args).agree("\nNothing was committed or published yet. Publish all the same?", "yes", "run it in a terminal")
		if err != nil {
			goto end
		}
		// The site is built again, in case it changed.
		p, err = desk.Start(args.Context, agreed)
	}
	if err == nil {
		p = follow(args.Context, desk, p)
	}
end:
	return p, err
}

// desk returns what publishes the site, and what is known about staging.
func (w *workspace) desk(args Args) (desk *publish.Desk, staging localapi.StagingState, err error) {
	var looks bool
	var browser, web *http.Client
	var sources localapi.SourceState

	folder, err := args.Options.Folder()
	if err != nil {
		goto end
	}
	staging, sources = localapi.NewStagingState(folder), localapi.NewSourceState(folder)
	web, err = sourceBrowser()
	if err != nil {
		goto end
	}
	looks, err = liveCheck()
	if err != nil {
		goto end
	}
	if looks {
		browser = deadlinks.PublicBrowser(stagingWait)
	}
	desk = publish.NewDesk(publish.Site{
		Dir:       w.listed.Folder,
		Work:      localapi.PublishFolder(folder.Dir(), w.listed.Name),
		Settings:  w.Site.Settings,
		Changed:   w.Site.ChangedFiles,
		Published: w.Site.AllPublished,
		// The service may save meanwhile. What is committed is compared with what
		// was built, so that is noticed.
		Alone:     func(_ context.Context, do func() error) error { return do() },
		Staging:   func() (dt.DirPath, error) { return staging.Folder(w.listed) },
		Confirmed: func(repository string) (bool, error) { return staging.Confirmed(w.listed, repository) },
		Tools:     staging.Tools(),
		// A command does not wait for the staging site after a push, but it can look
		// at the setup.
		StagingBrowser: browser,

		SourceAgreed: sources.MayPublish,
		AgreeSource:  sources.AllowPublish,
		Web:          web,
	}, slog.New(slog.DiscardHandler))
end:
	return desk, staging, err
}

// report says how a publication went.
func report(args Args, p publish.Publication) (err error) {
	args.Writer.Printf("%s\n", strings.TrimRight(p.Output, "\n"))
	for _, l := range p.LeftOut {
		args.Writer.Printf("Left out: %s, because %s.\n", l.Path, l.Reason)
	}
	if p.ProblemCount > 0 {
		args.Writer.Printf("\n%d problems that need no answer:\n", p.ProblemCount)
	}
	for _, problem := range p.Problems {
		args.Writer.Printf("  %s: %s\n", cmp.Or(problem.Path, problem.URL), problem.Message)
	}
	if p.State == publish.Failure {
		if p.Reason == publish.Behind {
			args.Writer.Printf("`javert pull` shows the newer commits, and gets them if nothing is in the way.\n")
		}
		err = NewErr(ErrNotPublished, "reason", p.Message)
		goto end
	}
	args.Writer.Printf("%s\n", p.Message)
	if p.First {
		args.Writer.Printf("`javert staging show` says how.\n")
	}
end:
	return err
}

// follow waits for the end of a publication, or stops it with ctx.
func follow(ctx context.Context, desk *publish.Desk, p publish.Publication) publish.Publication {
	for p.State == publish.Running {
		select {
		case <-ctx.Done():
			desk.Close()
		case <-time.After(askAgain):
		}
		p, _ = desk.Find(p.ID)
	}
	return p
}

// show prints what the user has to agree to, and returns what a yes means.
func show(args Args, q *publish.Question) (agreed publish.Confirmation) {
	w := args.Writer
	if q.From != "" {
		w.Printf("\nThis publishes from your branch %s to %s.\n", q.From, q.To)
	}
	if len(q.Pages) > 0 {
		w.Printf("\nThese pages may be live, and would disappear:\n")
	}
	for _, p := range q.Pages {
		unsure := ""
		if !p.Certain {
			unsure = "; it is not known whether it was ever published"
		}
		w.Printf("  %s (%s%s) %s\n", p.Path, p.Reason, unsure, p.URL)
		agreed.Removed = append(agreed.Removed, p.Path)
	}
	if q.Incomplete != "" {
		w.Printf("\nThere may be more such pages, because %s.\n", q.Incomplete)
		agreed.Incomplete = true
	}
	if len(q.Commits) > 0 {
		w.Printf("\nThese commits, which Javert did not make, would go online too:\n")
	}
	for _, c := range q.Commits {
		w.Printf("  %.10s %s, %s: %s\n", c.ID, c.Date.Format(time.DateOnly), c.Author, c.Subject)
		agreed.Commits = append(agreed.Commits, c.ID)
	}
	if q.PublicSource != nil {
		w.Printf("\n%s\n%s\n", q.PublicSource.Repository, q.PublicSource.Message)
		agreed.PublicSource = true
	}
	if len(q.Problems) > 0 {
		w.Printf("\nThe changes cause these problems:\n")
	}
	for _, p := range q.Problems {
		w.Printf("  %s: %s\n", cmp.Or(p.Path, p.URL), p.Message)
		agreed.Problems = append(agreed.Problems, p.ID)
	}
	return agreed
}
