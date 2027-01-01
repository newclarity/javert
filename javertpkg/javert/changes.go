package javert

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/frontmatter"
	"github.com/newclarity/javert/sitequery"
)

// ChangeFlags are the flags of every command that changes many files at once.
type ChangeFlags struct {
	Site, Reason string
	// NoRedirects leaves out the redirects from addresses that go away.
	NoRedirects bool
	// Yes makes the change without asking.
	Yes bool
	// PlanOnly shows the change and keeps it for `javert change save`.
	PlanOnly bool
	// override lets the change break URLs, once the user has shown who they are.
	override *engine.Override
	// asker asked something already, and may have read ahead.
	asker *asker
}

// RenameTerm gives a term another name.
func RenameTerm(args Args, which, language, name string, flags ChangeFlags) error {
	return change(args, flags, func(w *workspace) (e engine.Edit, err error) {
		id, err := w.term(args.Context, which, language)
		return engine.RenameTerm{Term: id, Name: name}, err
	})
}

// MergeTerms puts one term in the place of others.
func MergeTerms(args Args, which []string, language, into string, flags ChangeFlags) error {
	return change(args, flags, func(w *workspace) (e engine.Edit, err error) {
		var ids []int64
		var heir int64

		ids, err = w.terms(args.Context, which, language)
		if err != nil {
			goto end
		}
		heir, err = w.term(args.Context, into, language)
		e = engine.MergeTerms{Terms: ids, Into: heir}
	end:
		return e, err
	})
}

// SplitTerm puts several terms in the place of one.
func SplitTerm(args Args, which, language string, into []string, redirectTo string, flags ChangeFlags) error {
	return change(args, flags, func(w *workspace) (e engine.Edit, err error) {
		id, err := w.term(args.Context, which, language)
		return engine.SplitTerm{Term: id, Into: into, RedirectTo: redirectTo}, err
	})
}

// RemoveTerm takes a term off all pages.
func RemoveTerm(args Args, which, language, redirectTo string, flags ChangeFlags) error {
	return change(args, flags, func(w *workspace) (e engine.Edit, err error) {
		var id, heir int64

		id, err = w.term(args.Context, which, language)
		if err != nil || redirectTo == "" {
			goto end
		}
		heir, err = w.term(args.Context, redirectTo, language)
	end:
		return engine.RemoveTerm{Term: id, RedirectTo: heir}, err
	})
}

// MoveTerms moves terms, or all of them, to another taxonomy.
func MoveTerms(args Args, from, to, language string, which []string, flags ChangeFlags) error {
	return change(args, flags, func(w *workspace) (e engine.Edit, err error) {
		var ids []int64
		var names []string

		for _, name := range which {
			names = append(names, from+"/"+name)
		}
		if len(names) > 0 {
			ids, err = w.terms(args.Context, names, language)
			if err != nil {
				goto end
			}
		}
		language, err = w.language(args.Context, language)
		e = engine.MoveTerms{Language: language, From: from, To: to, Terms: ids}
	end:
		return e, err
	})
}

// PagesEdit says how to change several pages.
type PagesEdit struct {
	// Pages lists ids and paths. Without it, the filter says which pages.
	Pages                             []string
	Section, Type, Language, Term     string
	Set, Unset, AddTerms, RemoveTerms []string
	Archive, Unarchive                bool
}

// EditPages changes the front matter of several pages.
func EditPages(args Args, edit PagesEdit, flags ChangeFlags) error {
	return change(args, flags, func(w *workspace) (e engine.Edit, err error) {
		out := engine.EditPages{Unset: edit.Unset, Set: map[string]frontmatter.Value{}, AddTerms: map[string][]string{}}
		out.Pages, err = w.pages(args.Context, edit)
		if err != nil {
			goto end
		}
		for _, text := range edit.Set {
			key, value, ok := strings.Cut(text, "=")
			if !ok {
				err = NewErr(ErrBadFlag, "flag", "--set", "reason", "it must be key=value")
				goto end
			}
			out.Set[key] = valueOf(value)
		}
		for _, text := range edit.AddTerms {
			taxonomy, name, ok := strings.Cut(text, "=")
			if !ok {
				err = NewErr(ErrBadFlag, "flag", "--add-term", "reason", "it must be taxonomy=name")
				goto end
			}
			out.AddTerms[taxonomy] = append(out.AddTerms[taxonomy], name)
		}
		out.RemoveTerms, err = w.terms(args.Context, edit.RemoveTerms, edit.Language)
		if err != nil {
			goto end
		}
		if edit.Archive && edit.Unarchive {
			err = NewErr(ErrBadFlag, "flag", "--archive", "reason", "it does not go with --unarchive")
			goto end
		}
		if edit.Archive || edit.Unarchive {
			out.Archived = &edit.Archive
		}
		e = out
	end:
		return e, err
	})
}

// valueOf reads a front matter value that was typed: JSON, or else plain text.
func valueOf(text string) (v frontmatter.Value) {
	v = frontmatter.Value(text)
	if !json.Valid([]byte(text)) {
		v = frontmatter.StringValue(text)
	}
	return v
}

// SaveDatabaseEdits saves what was changed in the site's database with SQL.
func SaveDatabaseEdits(args Args, flags ChangeFlags) error {
	return change(args, flags, func(*workspace) (engine.Edit, error) { return engine.DatabaseEdits{}, nil })
}

// RedirectsFile has Hugo write the site's redirects to a file for the host, or no
// longer do so.
func RedirectsFile(args Args, remove bool, flags ChangeFlags) error {
	return change(args, flags, func(*workspace) (engine.Edit, error) { return engine.RedirectsFile{Remove: remove}, nil })
}

// UndoChange takes back a change of the history.
func UndoChange(args Args, id string, redirect, noRedirect bool, flags ChangeFlags) (err error) {
	var old = oldURLs{redirect: redirect, noRedirect: noRedirect, yes: flags.Yes}

	err = old.check()
	if err == nil {
		err = undo(args, id, old, flags)
	}
	return err
}

func undo(args Args, id string, old oldURLs, flags ChangeFlags) error {
	return changeURLs(args, flags, old, func(*workspace) (e engine.Edit, err error) {
		var change int64

		change, err = strconv.ParseInt(id, 10, 64)
		if err != nil {
			err = NewErr(engine.ErrNoChange, "change", id)
		}
		return engine.UndoChange{Change: change, KeepURLs: old.redirect}, err
	})
}

// SavePlan carries out a plan that an earlier command, or a browser, made.
func SavePlan(args Args, id string, flags ChangeFlags) error {
	return withUnloadedSite(args, flags.Site, func(w *workspace) (err error) {
		var plan engine.StoredPlan
		var made engine.Change
		var c engine.Saved

		plan, err = w.Site.PlanByID(args.Context, id)
		if err != nil && !errors.Is(err, engine.ErrNoPlan) {
			goto end
		}
		if err == nil && plan.Change == 0 {
			err = finish(args, w, plan, flags)
			goto end
		}
		// The history may still have it, and then nothing is done again.
		c, err = w.Site.CarryOut(args.Context, id, engine.CarryOutRequest{By: w.By})
		if err != nil {
			goto end
		}
		made, err = w.Site.ChangeByID(args.Context, c.ID)
		if err != nil {
			goto end
		}
		args.Writer.Printf("That was done already, on %s, as change %d.\n", made.Time.Local().Format(time.DateTime), made.ID)
	end:
		return err
	})
}

// ListChanges prints the history, newest first.
func ListChanges(args Args, site string, limit, offset int) error {
	return withUnloadedSite(args, site, func(w *workspace) (err error) {
		var changes []engine.Change
		var total int
		var rows [][]any

		if limit < 1 || offset < 0 {
			err = NewErr(ErrBadFlag, "flag", "--limit and --offset", "reason", "they cannot be less than 1 and 0")
			goto end
		}
		changes, total, err = w.Site.HistoryPart(args.Context, limit, offset)
		if err != nil {
			goto end
		}
		if total == 0 {
			args.Writer.Printf("Javert has not changed this site yet.\n")
			goto end
		}
		for _, c := range changes {
			state := ""
			switch {
			case c.Erased:
				state = "erased"
			case c.Undone:
				state = "undone"
			}
			rows = append(rows, []any{c.ID, c.Time.Local().Format(time.DateTime), c.By.Author, len(c.Files), state, c.Message})
		}
		err = printTable(args.Writer, []any{"ID", "TIME", "AUTHOR", "FILES", "STATE", "CHANGE"}, rows)
		if err == nil && total > len(changes) {
			args.Writer.Printf("\n%d of %d changes. --limit and --offset show others.\n", len(changes), total)
		}
	end:
		return err
	})
}

// change works out an edit, shows it, asks, and makes it.
func change(args Args, flags ChangeFlags, edit func(w *workspace) (engine.Edit, error)) error {
	return changeURLs(args, flags, oldURLs{}, edit)
}

// changeURLs is change for an edit that is worked out again if it is an undo
// that moves a published page, with what the user wants at the old URL.
func changeURLs(args Args, flags ChangeFlags, old oldURLs, edit func(w *workspace) (engine.Edit, error)) error {
	return withUnloadedSite(args, flags.Site, func(w *workspace) (err error) {
		var e engine.Edit
		var plan engine.StoredPlan
		var moves []engine.URLChange
		var undo engine.UndoChange
		var isUndo bool

		e, err = edit(w)
		if err != nil {
			goto end
		}
		plan, err = w.Site.MakePlan(args.Context, e, engine.ProposeOptions{NoRedirects: flags.NoRedirects, By: w.By, Reason: flags.Reason})
		undo, isUndo = e.(engine.UndoChange)
		moves = movesOf(err)
		if isUndo && len(moves) > 0 {
			flags.asker = newAsker(args)
			undo.KeepURLs, err = w.askMoves(flags.asker, moves, old)
			if err == nil && !undo.KeepURLs {
				err = flags.asker.overrideFor(moves, &flags)
			}
			if err != nil {
				goto end
			}
			args.Writer.Printf("\n")
			plan, err = w.Site.MakePlan(args.Context, undo, engine.ProposeOptions{By: w.By, Reason: flags.Reason, Override: flags.override})
		}
		if errors.Is(err, engine.ErrURLsUnknown) {
			err = NewErr(ErrNoHugo, err)
		}
		if errors.Is(err, engine.ErrUnsavedEdits) {
			err = NewErr(ErrSQLEdits, err)
		}
		if err == nil {
			err = finish(args, w, plan, flags)
		}
	end:
		return err
	})
}

// finish shows a plan, and carries it out if the user agrees.
func finish(args Args, w *workspace, plan engine.StoredPlan, flags ChangeFlags) (err error) {
	var saved engine.Saved
	var moves []engine.URLChange

	if flags.asker == nil {
		flags.asker = newAsker(args)
	}
	printPlan(args, plan)
	if !flags.PlanOnly && !flags.Yes {
		err = flags.asker.agree("Make this change?", "yes", "--yes")
	}
	if flags.PlanOnly || errors.Is(err, ErrNoAnswer) {
		args.Writer.Printf("Nothing was changed. To make this change within a day, run:\n\n  javert change save %s --site %s\n", plan.ID, w.listed.Name)
		err = nil
		goto end
	}
	if err != nil {
		goto end
	}
	saved, err = w.Site.CarryOut(args.Context, plan.ID, engine.CarryOutRequest{By: w.By, Reason: flags.Reason, Override: flags.override})
	moves = movesOf(err)
	if len(moves) > 0 && flags.override == nil {
		// The plan was kept for later, without a redirect.
		err = flags.asker.overrideFor(moves, &flags)
		if err != nil {
			goto end
		}
		saved, err = w.Site.CarryOut(args.Context, plan.ID, engine.CarryOutRequest{By: w.By, Reason: flags.Reason, Override: flags.override})
	}
	if errors.Is(err, engine.ErrStale) {
		err = NewErr(ErrPlanStale, err)
	}
	if err != nil {
		goto end
	}
	args.Writer.Printf("Done, as change %d. `javert change undo %d` takes it back.\n", saved.ID, saved.ID)
end:
	return err
}

// printPlan shows what a plan does to every file.
func printPlan(args Args, plan engine.StoredPlan) {
	args.Writer.Printf("%s\n\n", plan.Summary)
	for _, f := range plan.Files {
		var what []string
		for _, k := range f.Keys {
			what = append(what, k.Key)
		}
		if f.TextChanged {
			what = append(what, "text")
		}
		line := "  " + f.Action + "  " + string(f.Path)
		if f.Action == engine.FileChanged && len(what) > 0 {
			line += "  (" + strings.Join(what, ", ") + ")"
		}
		args.Writer.Printf("%s\n", line)
	}
	args.Writer.Printf("\n%s\n", count(len(plan.Files), "file"))
	for _, r := range plan.Redirects {
		args.Writer.Printf("Redirect: %s leads to %s\n", r.From, r.To)
	}
	for _, warning := range plan.Warnings {
		where := ""
		if warning.Path != "" {
			where = string(warning.Path) + ": "
		}
		args.Writer.Printf("Note: %s%s\n", where, warning.Message)
	}
	args.Writer.Printf("\n")
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return strconv.Itoa(n) + " " + what
}

// language returns the site's own name for a language, by default the main
// one.
func (w *workspace) language(ctx context.Context, name string) (language string, err error) {
	err = w.Site.DB().QueryRowContext(ctx, `SELECT coalesce(max(name), '') FROM languages WHERE name = lower(?1) OR (?1 = '' AND is_default)`, name).Scan(&language)
	if err == nil && language == "" {
		err = NewErr(engine.ErrNoLanguage, "language", name)
	}
	return language, err
}

// term returns the id of a term that is written as taxonomy/name. The name
// can be the one that readers see, or the slug.
func (w *workspace) term(ctx context.Context, which, language string) (id int64, err error) {
	taxonomy, name, ok := strings.Cut(which, "/")
	if !ok {
		err = NewErr(ErrNoTerm, "term", which, "reason", "write it as taxonomy/name")
		goto end
	}
	language, err = w.language(ctx, language)
	if err != nil {
		goto end
	}
	err = w.Site.DB().QueryRowContext(ctx, `
		SELECT coalesce((SELECT id FROM v_terms WHERE language = ?1 AND taxonomy = ?2 COLLATE NOCASE AND slug = ?3),
			(SELECT min(id) FROM v_terms WHERE language = ?1 AND taxonomy = ?2 COLLATE NOCASE AND name = ?4 HAVING count(*) = 1), 0)`,
		language, taxonomy, engine.TermSlug(name), name).Scan(&id)
	if err == nil && id == 0 {
		err = NewErr(ErrNoTerm, "term", which, "language", language)
	}
end:
	return id, err
}

func (w *workspace) terms(ctx context.Context, which []string, language string) (ids []int64, err error) {
	var id int64

	for _, name := range which {
		id, err = w.term(ctx, name, language)
		if err != nil {
			break
		}
		ids = append(ids, id)
	}
	return ids, err
}

// maxPages is more pages than any site has.
const maxPages = 1 << 31

// pages returns the ids of the pages to edit.
func (w *workspace) pages(ctx context.Context, edit PagesEdit) (ids []int64, err error) {
	var page sitequery.PageDetail
	var term int64
	var list sitequery.PageList
	var filter = sitequery.PageFilter{Section: edit.Section, Type: edit.Type, Language: edit.Language, Kind: engine.KindPage}

	hasFilter := edit.Section+edit.Type+edit.Term != ""
	if hasFilter == (len(edit.Pages) > 0) {
		err = NewErr(ErrWhichPages)
		goto end
	}
	for _, which := range edit.Pages {
		page, err = w.find(ctx, which)
		if err != nil {
			goto end
		}
		ids = append(ids, page.ID)
	}
	if !hasFilter {
		goto end
	}
	if edit.Term != "" {
		term, err = w.term(ctx, edit.Term, edit.Language)
		if err != nil {
			goto end
		}
		filter.Term = &term
	}
	list, err = sitequery.Pages(ctx, w.Site.DB(), filter, sitequery.Window{Sort: "path", Limit: maxPages})
	for _, item := range list.Items {
		ids = append(ids, item.ID)
	}
	if err == nil && len(ids) == 0 {
		err = NewErr(ErrWhichPages, "reason", "no page is like that")
	}
end:
	return slices.Clip(ids), err
}
