package javert

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/localapi"
	"github.com/newclarity/javert/publish"
	"github.com/newclarity/javert/sitefiles"
)

// maxShownBackups is how many snapshots a list has.
const maxShownBackups = 30

// sourceBrowser finds out who can read a repository, unless the user does not want
// Javert to look at anything online.
func sourceBrowser() (browser *http.Client, err error) {
	looks, err := liveCheck()
	if looks {
		browser = publish.SourceBrowser()
	}
	return browser, err
}

// backups returns the site's backups, and what the user agreed to.
func (w *workspace) backups(args Args) (b *publish.Backups, sources localapi.SourceState, err error) {
	var web *http.Client

	folder, err := args.Options.Folder()
	if err != nil {
		goto end
	}
	web, err = sourceBrowser()
	if err != nil {
		goto end
	}
	sources = localapi.NewSourceState(folder)
	b = publish.NewBackups(publish.BackupSite{
		Dir:     w.listed.Folder,
		Work:    localapi.BackupFolder(folder.Dir(), w.listed.Folder),
		Folders: w.Site.MaterialFolders,
		Changed: w.Site.ChangedFiles,
		Alone:   func(_ context.Context, do func() error) error { return do() },
		Agreed:  sources.MayBackUp,
		Web:     web,
	}, slog.New(slog.DiscardHandler))
end:
	return b, sources, err
}

func backupsOf(args Args, name string, do func(w *workspace, b *publish.Backups, sources localapi.SourceState) error) (err error) {
	var b *publish.Backups
	var sources localapi.SourceState

	// A site that cannot be loaded may be what has to be restored.
	w, err := openUnloaded(args, name)
	if err != nil {
		goto end
	}
	b, sources, err = w.backups(args)
	if err == nil {
		err = do(w, b, sources)
	}
	err = CombineErrs([]error{err, w.close()})
end:
	return err
}

// BackUpNow backs up the files that are not published yet.
func BackUpNow(args Args, name string) error {
	return backupsOf(args, name, func(_ *workspace, b *publish.Backups, sources localapi.SourceState) error {
		return makeBackup(args, b, sources)
	})
}

// makeBackup makes a backup, and asks first if others can read the repository.
func makeBackup(args Args, b *publish.Backups, sources localapi.SourceState) (err error) {
	var state publish.BackupState
	var refused *publish.Refused

	_, err = b.Prepare(args.Context)
	if errors.As(err, &refused) && refused.Reason == publish.NeedsConsent {
		state, err = b.State(args.Context)
		if err != nil {
			goto end
		}
		args.Writer.Printf("%s\n%s.\n", state.Repository, refused.Message)
		err = newAsker(args).agree("\nBack up there all the same?", "yes", "run it in a terminal")
		if err == nil {
			err = sources.AllowBackup(state.Repository, true)
		}
	}
	if err == nil {
		err = b.Run(args.Context)
	}
	if errors.As(err, &refused) {
		err = NewErr(ErrNotBackedUp, "reason", refused.Message)
	}
	if err != nil {
		goto end
	}
	state, err = b.State(args.Context)
	if err == nil {
		args.Writer.Printf("%s\n", state.LastAttempt.Message)
		showLeftOut(args, state.LeftOut)
	}
end:
	return err
}

func showLeftOut(args Args, list []publish.LeftOut) {
	for _, l := range list {
		args.Writer.Printf("Left out: %s, because %s.\n", l.Path, l.Reason)
	}
}

// TurnBackups turns automatic backups on or off.
func TurnBackups(args Args, name string, on bool) error {
	return backupsOf(args, name, func(w *workspace, b *publish.Backups, sources localapi.SourceState) (err error) {
		err = b.Turn(args.Context, on)
		if err != nil {
			goto end
		}
		if on {
			// As in the GUI, what waited for this is backed up now.
			args.Writer.Printf("`javert serve` backs up %s a few minutes after each edit.\n", w.listed.Name)
			err = makeBackup(args, b, sources)
			goto end
		}
		args.Writer.Printf("%s is not backed up automatically any more. `javert backup now` still works, and the backups stay.\n", w.listed.Name)
	end:
		return err
	})
}

// ListBackups shows how the backups are, and the last ones.
func ListBackups(args Args, name string, others bool) error {
	return backupsOf(args, name, func(_ *workspace, b *publish.Backups, _ localapi.SourceState) (err error) {
		var state publish.BackupState
		var list []publish.Snapshot
		var total int

		if others {
			err = b.Fetch(args.Context)
			if err != nil {
				goto end
			}
		}
		state, err = b.State(args.Context)
		if err != nil {
			goto end
		}
		args.Writer.Printf("%s\n", stateText(state))
		if state.LastAttempt != nil && state.LastAttempt.Failed != "" {
			args.Writer.Printf("The last try failed, on %s: %s\n", state.LastAttempt.Time.Local().Format(time.DateTime), state.LastAttempt.Message)
		}
		showLeftOut(args, state.LeftOut)
		list, total, err = b.List(args.Context, maxShownBackups, 0)
		if err != nil || total == 0 {
			goto end
		}
		args.Writer.Printf("\n")
		for _, s := range list {
			where := ""
			if !s.Here {
				where = ", from another computer"
			}
			if !s.Pushed {
				where += ", only on this computer so far"
			}
			args.Writer.Printf("%.10s  %s  %d %s%s\n", s.ID, s.Time.Local().Format(time.DateTime), s.FilesTotal, plural(s.FilesTotal, "file", "files"), where)
		}
		if total > len(list) {
			args.Writer.Printf("and %d older ones\n", total-len(list))
		}
		args.Writer.Printf("\n`javert backup show ID` compares one with the site, and `javert backup restore ID --file FILE` brings files back.\n")
	end:
		return err
	})
}

func stateText(s publish.BackupState) (text string) {
	switch {
	case s.Unavailable != "":
		text = "There are no backups: " + s.Unavailable
	case s.Asks:
		text = "Nothing is backed up to " + s.Repository + " before you agree to that: run `javert backup now`."
	case s.Off:
		text = "Automatic backups are off."
	default:
		text = "`javert serve` backs up to " + s.Repository + " a few minutes after each edit."
	}
	if !s.LastSuccess.IsZero() {
		text += "\nThe last backup that worked was on " + s.LastSuccess.Local().Format(time.DateTime) + "."
	}
	return text
}

// snapshotOf finds a snapshot by the beginning of its id, or the newest one.
func snapshotOf(args Args, b *publish.Backups, id string) (found publish.Snapshot, err error) {
	var matches []publish.Snapshot

	all, _, err := b.List(args.Context, 1<<30, 0)
	if err != nil {
		goto end
	}
	for _, s := range all {
		if strings.HasPrefix(s.ID, id) {
			matches = append(matches, s)
		}
	}
	if len(matches) == 0 || id != "" && len(matches) > 1 {
		err = NewErr(ErrNoBackup, "id", id)
		goto end
	}
	found = matches[0]
end:
	return found, err
}

// ShowBackup compares a snapshot with the site, or one file of it.
func ShowBackup(args Args, name, id, file string) error {
	return backupsOf(args, name, func(_ *workspace, b *publish.Backups, _ localapi.SourceState) (err error) {
		var s publish.Snapshot
		var files []publish.SnapshotFile
		var now, then publish.Side

		s, err = snapshotOf(args, b, id)
		if err != nil {
			goto end
		}
		if file != "" {
			now, then, err = b.File(args.Context, s.ID, file)
			if err == nil {
				showSide(args, "In the site now", now)
				showSide(args, "In the backup", then)
			}
			goto end
		}
		_, files, err = b.Find(args.Context, s.ID)
		if err != nil {
			goto end
		}
		args.Writer.Printf("Backup %.10s of %s. Restoring would\n", s.ID, s.Time.Local().Format(time.DateTime))
		for _, f := range files {
			does := map[publish.Action]string{publish.Create: "create", publish.Change: "change", publish.Delete: "delete", publish.Nothing: "not change"}[f.Action]
			args.Writer.Printf("  %-10s  %s\n", does, f.Path)
		}
	end:
		return err
	})
}

func showSide(args Args, title string, s publish.Side) {
	switch {
	case !s.Exists:
		args.Writer.Printf("--- %s: there is no such file\n", title)
	case s.Text == nil:
		args.Writer.Printf("--- %s: %d bytes, %s\n", title, s.Size, s.Type)
	default:
		args.Writer.Printf("--- %s:\n%s\n", title, strings.TrimRight(*s.Text, "\n"))
	}
}

// Restoration says what to restore.
type Restoration struct {
	Site, ID string
	Files    []string
	// Redirect has old addresses of published pages lead to the new ones.
	Redirect, Yes bool
}

// RestoreBackup brings files back as they were in a snapshot.
func RestoreBackup(args Args, r Restoration) error {
	return backupsOf(args, r.Site, func(w *workspace, b *publish.Backups, _ localapi.SourceState) (err error) {
		var s publish.Snapshot
		var files []publish.SnapshotFile
		var picks []publish.Pick
		var saved engine.Saved

		s, err = snapshotOf(args, b, r.ID)
		if err != nil {
			goto end
		}
		_, files, err = b.Find(args.Context, s.ID)
		if err != nil {
			goto end
		}
		for _, name := range r.Files {
			i := slices.IndexFunc(files, func(f publish.SnapshotFile) bool { return string(f.Path) == name })
			if i < 0 {
				err = NewErr(ErrNoBackup, "id", s.ID, "file", name)
				goto end
			}
			if files[i].Action != publish.Nothing {
				picks = append(picks, publish.Pick{Path: files[i].Path, Version: files[i].Version})
				args.Writer.Printf("This would %s %s, as it was on %s.\n", files[i].Action, name, s.Time.Local().Format(time.DateTime))
			}
		}
		if len(picks) == 0 {
			args.Writer.Printf("The site has these files just like that already.\n")
			goto end
		}
		if !r.Yes {
			err = newAsker(args).agree(fmt.Sprintf("Restore %d %s?", len(picks), plural(len(picks), "file", "files")), "yes", "--yes")
			if err != nil {
				goto end
			}
		}
		if w.old {
			err = w.Site.Load(args.Context, engine.Refuse)
			if err != nil {
				goto end
			}
		}
		_, err = b.Restore(args.Context, s.ID, picks, func(edits []sitefiles.Edit) (err error) {
			saved, err = w.Site.Restore(args.Context, w.By, edits, r.Redirect)
			return err
		})
		if err == nil {
			args.Writer.Printf("Restored (change %d). `javert change undo` takes it back.\n", saved.ID)
		}
	end:
		return err
	})
}

// eraseBackups removes a page from all backups.
func (w *workspace) eraseBackups(args Args, belongs func(sitefiles.Path) bool) (err error) {
	var found int

	b, _, err := w.backups(args)
	if err == nil {
		found, err = b.Erase(args.Context, func(file string) bool { return belongs(sitefiles.Path(file)) })
	}
	if err == nil && found > 0 {
		args.Writer.Printf("Removed the page from the backups, also in the site's repository. The Git host may keep what was deleted there for a while.\n")
	}
	return err
}
