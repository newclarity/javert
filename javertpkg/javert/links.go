package javert

import (
	"context"
	"log/slog"
	"os/signal"
	"syscall"
	"time"

	"github.com/newclarity/javert/deadlinks"
	"github.com/newclarity/javert/localapi"
	"github.com/newclarity/javert/sitelist"
)

// showEvery is how often the user hears how far a check is.
const showEvery = 5 * time.Second

// maxShownPages is how many of the pages with a link are shown.
const maxShownPages = 5

// CheckLinks asks other sites whether the links to them still work.
func CheckLinks(args Args, name string) (err error) {
	var site sitelist.Site
	var checker *deadlinks.Checker
	var status deadlinks.Status

	ctx, cancel := signal.NotifyContext(args.Context, syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	folder, err := args.Options.Folder()
	if err != nil {
		goto end
	}
	site, err = pickSite(sitelist.NewList(folder), name)
	if err != nil {
		goto end
	}
	checker = deadlinks.NewChecker(deadlinks.Args{Dir: site.Folder, Work: localapi.LinksFolder(folder.Dir(), site.Name), Logger: slog.New(slog.DiscardHandler)})
	defer checker.Close()
	args.Writer.Printf("Checking the links of %s to other sites. Each is asked at most once a day.\n", site.Name)
	checker.Start()
	status, err = waitForLinks(ctx, args, checker)
	if err == nil {
		err = status.Err
	}
	if err != nil {
		goto end
	}
	if len(status.Dead) == 0 {
		args.Writer.Printf("No dead links among %d. One that fails for the first time is listed if it fails on another day too.\n", status.Links)
	}
	for _, dead := range status.Dead {
		args.Writer.Printf("\n%s\n  %s, since %s\n", dead.URL, dead.Reason, dead.Since.Local().Format(time.DateOnly))
		for i, page := range dead.Pages {
			if i == maxShownPages {
				args.Writer.Printf("  and in %d more pages\n", len(dead.Pages)-i)
				break
			}
			if page.Path == "" {
				args.Writer.Printf("  in %s\n", page.URL)
				continue
			}
			args.Writer.Printf("  in %s\n", page.Path)
		}
	}
end:
	return err
}

func waitForLinks(ctx context.Context, args Args, checker *deadlinks.Checker) (status deadlinks.Status, err error) {
	shown := time.Now()
	for {
		status, err = checker.Status()
		if err != nil || status.State != deadlinks.Running {
			break
		}
		if time.Since(shown) >= showEvery {
			shown = time.Now()
			args.Writer.Printf("%d of %d\n", status.Checked, status.Links)
		}
		select {
		case <-time.After(askAgain):
		case <-ctx.Done():
			// What is known so far is kept.
			checker.Close()
			err = NewErr(ErrCancelled, ctx.Err())
			return status, err
		}
	}
	return status, err
}
