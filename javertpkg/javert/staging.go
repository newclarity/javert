package javert

import (
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/internal/owner"
	"github.com/newclarity/javert/localapi"
	"github.com/newclarity/javert/publish"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitequery"
)

// stagingHelp has the steps in the only order that works: GitHub Pages can be
// turned on only for a branch that exists.
const stagingHelp = `
To set up a staging site with GitHub Pages:
  1. Make a new repository without any files, not even a README.
  2. javert staging set --url https://staging.example.com --repository git@github.com:name/repository.git
  3. javert staging publish
  4. On GitHub, in the repository's settings under Pages, deploy from the branch
     that Javert pushed to, and enter the staging site's name as the custom domain.
  5. Where the domain is managed, add a CNAME record for the staging site's name
     that leads to name.github.io.
  6. javert staging show

Search engines are asked not to list the staging site, but that is no lock: anyone
who has the address can read it, and the repository too if it is public.
`

// stagingOf opens a site for a command about staging, as its files are now.
func stagingOf(args Args, name string, do func(w *workspace, desk *publish.Desk, state localapi.StagingState) error) (err error) {
	var desk *publish.Desk
	var state localapi.StagingState

	w, err := openSite(args, name)
	if err != nil {
		goto end
	}
	desk, state, err = w.desk(args)
	if err == nil {
		err = do(w, desk, state)
		desk.Close()
	}
	err = CombineErrs([]error{err, w.close()})
end:
	return err
}

// ShowStaging says how far the setup of the staging site is, and what stays out of
// it.
func ShowStaging(args Args, name string) error {
	return stagingOf(args, name, func(w *workspace, desk *publish.Desk, _ localapi.StagingState) (err error) {
		var settings engine.StagingSettings
		var steps []publish.SetupStep
		var pages []sitequery.Unpublished
		var marks = map[publish.Result]string{publish.OK: "ok", publish.Failing: "not yet", publish.Unknown: "unknown"}

		settings, _, err = w.Site.Staging(args.Context)
		if err != nil {
			goto end
		}
		if len(publish.MissingStaging(settings)) > 0 {
			args.Writer.Printf("%s has no staging site.\n%s", w.listed.Name, stagingHelp)
			goto end
		}
		args.Writer.Printf("Address:     %s\nRepository:  %s\n\n", settings.URL, settings.Repository)
		steps, err = desk.CheckStaging(args.Context)
		if err != nil {
			goto end
		}
		for _, step := range steps {
			args.Writer.Printf("%-10s  %-7s  %s\n", step.Step, marks[step.Result], step.Message)
		}
		if slices.ContainsFunc(steps, func(s publish.SetupStep) bool { return s.Result == publish.Failing }) {
			args.Writer.Printf("%s", stagingHelp)
		}
		pages, err = w.unpublished(args)
		if err != nil || len(pages) == 0 {
			goto end
		}
		args.Writer.Printf("\nThese stay out, unless `javert staging publish --include FILE` names them:\n")
		for _, p := range pages {
			args.Writer.Printf("  %-6s  %s\n", p.Reason, p.Path)
		}
	end:
		return err
	})
}

func (w *workspace) unpublished(args Args) (pages []sitequery.Unpublished, err error) {
	err = sitequery.Snapshot(args.Context, w.Site.DB(), func(q sitequery.Querier) (err error) {
		pages, err = sitequery.UnpublishedPages(args.Context, q, time.Now())
		return err
	})
	return pages, err
}

// SetStaging saves where the staging site goes.
func SetStaging(args Args, name, url, repository string) error {
	return stagingOf(args, name, func(w *workspace, desk *publish.Desk, state localapi.StagingState) (err error) {
		var now, want engine.StagingSettings
		var version sitefiles.Version
		var change int64

		now, version, err = w.Site.Staging(args.Context)
		if err != nil {
			goto end
		}
		want = now
		if url != "" {
			want.URL = url
		}
		if repository != "" {
			want.Repository = repository
		}
		want, err = desk.CheckStagingSettings(args.Context, want)
		if err != nil {
			err = NewErr(ErrNotSetUp, "reason", reasonOf(err))
			goto end
		}
		err = confirmStaging(args, w, state, want.Repository)
		if err != nil {
			goto end
		}
		change, err = w.Site.SetStaging(args.Context, w.By, want, version)
		if err != nil {
			goto end
		}
		if change == 0 {
			args.Writer.Printf("The staging site is set up like that already.\n")
			goto end
		}
		args.Writer.Printf("Saved in %s (change %d). `javert staging publish` puts the site there.\n", engine.SettingsFile, change)
	end:
		return err
	})
}

// reasonOf returns what a publication that was refused says to the user.
func reasonOf(err error) (text string) {
	var refused *publish.Refused

	text = err.Error()
	if errors.As(err, &refused) {
		text = refused.Message
	}
	return text
}

// confirmStaging makes sure that it is this computer's user who wants a copy of the
// site in the repository, whoever wrote that in the settings.
func confirmStaging(args Args, w *workspace, state localapi.StagingState, repository string) (err error) {
	var confirmed bool

	confirmed, err = state.Confirmed(w.listed, repository)
	if err != nil || confirmed {
		goto end
	}
	args.Writer.Printf("The finished pages will go to %s.\n%s\n", repository, ownerText)
	err = owner.Confirm(args.Context, localapi.StagingQuestion(w.listed.Name, repository))
	if err == nil {
		err = state.Confirm(w.listed, repository)
	}
end:
	return err
}

// PublishStaging puts the site on its staging site. include are the files of
// drafts, and of pages with a future date, that are to be there too.
func PublishStaging(args Args, name string, include []string) error {
	return stagingOf(args, name, func(w *workspace, desk *publish.Desk, state localapi.StagingState) (err error) {
		var settings engine.StagingSettings
		var pages []sitequery.Unpublished
		var p publish.Publication

		pages, err = w.unpublished(args)
		if err != nil {
			goto end
		}
		for _, file := range include {
			if !slices.ContainsFunc(pages, func(p sitequery.Unpublished) bool { return p.Path == file }) {
				err = NewErr(ErrNotUnpublished, "file", file)
				goto end
			}
		}
		settings, _, err = w.Site.Staging(args.Context)
		if err != nil {
			goto end
		}
		if publish.CheckStagingRepository(settings.Repository) == nil {
			err = confirmStaging(args, w, state, settings.Repository)
			if err != nil {
				goto end
			}
		}
		args.Writer.Printf("Building %s...\n", w.listed.Name)
		p, err = desk.StartStaging(include)
		if err == nil {
			err = report(args, follow(args.Context, desk, p))
		}
	end:
		return err
	})
}

// StagingFolder shows where staging sites are built, or moves that.
func StagingFolder(args Args, dir string, usual bool) (err error) {
	var state localapi.StagingState
	var root dt.DirPath

	folder, err := args.Options.Folder()
	if err != nil {
		goto end
	}
	state = localapi.NewStagingState(folder)
	dir = strings.TrimSpace(dir)
	if dir != "" {
		root, err = dt.DirPath(dir).Abs()
		if err != nil {
			goto end
		}
	}
	if dir != "" || usual {
		err = state.SetRoot(root)
	}
	if err != nil {
		goto end
	}
	root, err = state.Root()
	if err != nil {
		goto end
	}
	args.Writer.Printf("Staging sites are built in %s\n", root)
end:
	return err
}
