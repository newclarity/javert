package javert

import (
	"errors"
	"time"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/publish"
)

// Pull gets the newer commits that the site's remote has, if the user wants them.
func Pull(args Args, name string) (err error) {
	var desk *publish.Desk
	var n publish.Newer

	// A site that cannot be loaded may be mended by what is pulled.
	w, err := openUnloaded(args, name)
	if err != nil {
		goto end
	}
	desk, _, err = w.desk(args)
	if err == nil {
		n, err = desk.CheckRemote(args.Context)
	}
	switch {
	case err != nil:
	case n.State == publish.UpToDate:
		args.Writer.Printf("%s\n", n.Message)
	case n.State == publish.BehindRemote:
		err = w.pullNewer(args, desk, n)
	default:
		err = NewErr(ErrNotPulled, "reason", n.Message)
	}
	if desk != nil {
		desk.Close()
	}
	err = CombineErrs([]error{err, w.close()})
end:
	return err
}

// pullNewer shows the commits, and pulls them if the user agrees.
func (w *workspace) pullNewer(args Args, desk *publish.Desk, n publish.Newer) (err error) {
	var refused *publish.Refused

	args.Writer.Printf("\n%s\n", n.Message)
	for _, c := range n.Commits {
		args.Writer.Printf("  %.10s %s, %s: %s\n", c.ID, c.Date.Format(time.DateOnly), c.Author, c.Subject)
	}
	if more := n.CommitsTotal - len(n.Commits); more > 0 {
		args.Writer.Printf("  and %d more\n", more)
	}
	args.Writer.Printf("They change %d %s:\n", n.FilesTotal, plural(n.FilesTotal, "file", "files"))
	for _, file := range n.Files {
		args.Writer.Printf("  %s\n", file)
	}
	if more := n.FilesTotal - len(n.Files); more > 0 {
		args.Writer.Printf("  and %d more\n", more)
	}
	err = newAsker(args).agree("\nPull them?", "yes", "run it in a terminal")
	if err != nil {
		goto end
	}
	_, err = desk.Pull(args.Context, n.To, func(do func() error) (err error) {
		if w.old {
			err = w.Site.Load(args.Context, engine.Refuse)
		}
		if !errors.Is(err, engine.ErrUnsavedEdits) {
			err = do()
		}
		return err
	})
	if errors.As(err, &refused) {
		err = NewErr(ErrNotPulled, "reason", refused.Message)
	}
	if err != nil {
		goto end
	}
	args.Writer.Printf("Pulled: %s is at %.10s.\n", n.Branch, n.To)
end:
	return err
}
