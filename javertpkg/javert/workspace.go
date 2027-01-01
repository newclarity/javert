package javert

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/localapi"
	"github.com/newclarity/javert/pageedit"
	"github.com/newclarity/javert/publish"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitefiles/localdir"
	"github.com/newclarity/javert/sitehistory/localgit"
	"github.com/newclarity/javert/sitelist"
	"github.com/newclarity/javert/sitequery"
	"github.com/newclarity/javert/siteurls/localhugo"
)

// workspace is a site opened for one command.
type workspace struct {
	pageedit.Editor
	listed sitelist.Site
	git    localgit.Source
	store  *localdir.Store
	// database is the file that the site is loaded in.
	database dt.Filepath
	// old reports whether there was a database already.
	old bool
}

// openSite opens the site with a name, or the only one, as its files are now.
// The service can have it open too.
func openSite(args Args, name string) (w *workspace, err error) {
	w, err = openUnloaded(args, name)
	if err != nil {
		goto end
	}
	if w.old {
		err = w.Site.Load(args.Context, engine.Refuse)
	}
	if err != nil {
		err = CombineErrs([]error{err, w.close()})
		w = nil
	}
end:
	return w, err
}

// openUnloaded opens a site with its database as it is. There may be edits in
// it that are not saved.
func openUnloaded(args Args, name string) (w *workspace, err error) {
	var database dt.Filepath
	var info fs.FileInfo
	var folderList *sitelist.List

	w = &workspace{}
	folder, err := args.Options.Folder()
	if err != nil {
		goto end
	}
	folderList = sitelist.NewList(folder)
	w.listed, err = pickSite(folderList, name)
	if err != nil {
		goto end
	}
	w.store, err = localdir.Open(w.listed.Folder)
	if err != nil {
		goto end
	}
	database, err = folderList.Database(w.listed)
	if err != nil {
		goto end
	}
	w.database = database
	info, err = database.Stat()
	if err != nil {
		goto end
	}
	w.git = localgit.Source{Dir: w.listed.Folder}
	w.Store = w.store
	w.By.Source = engine.Source{Kind: engine.SourceCommandLine}
	w.By.Author, err = w.git.Author(args.Context)
	if err != nil {
		goto end
	}
	w.Site, err = engine.Open(args.Context, engine.Options{Store: w.store, Database: database, History: w.git,
		URLs:  localhugo.Source{Dir: w.listed.Folder},
		Trial: publish.Trial{Hugo: localhugo.Source{Dir: w.listed.Folder}, Work: localapi.TrialFolder(folder.Dir(), w.listed.Name)}})
	w.old = err == nil && info.Size() > 0
end:
	if err != nil {
		err = CombineErrs([]error{err, w.close()})
		w = nil
	}
	return w, err
}

func pickSite(list *sitelist.List, name string) (site sitelist.Site, err error) {
	var sites []sitelist.Site

	sites, err = list.Sites()
	if err != nil {
		goto end
	}
	if name == "" && len(sites) == 1 {
		site = sites[0]
		goto end
	}
	if name == "" {
		err = NewErr(ErrWhichSite)
		goto end
	}
	for _, site = range sites {
		if site.Name == name {
			goto end
		}
	}
	err = NewErr(sitelist.ErrNoSite, "name", name)
end:
	return site, err
}

func (w *workspace) close() error {
	var errs []error

	if w.Site != nil {
		errs = append(errs, w.Site.Close())
	}
	if w.store != nil {
		errs = append(errs, w.store.Close())
	}
	return CombineErrs(errs)
}

// find returns the page that a user means with an id or a path.
func (w *workspace) find(ctx context.Context, which string) (page sitequery.PageDetail, err error) {
	var id int64

	id, err = strconv.ParseInt(which, 10, 64)
	isFile := err != nil
	if isFile {
		// Without a match the id stays 0, which no page has.
		id = 0
		err = w.Site.DB().QueryRowContext(ctx, `SELECT coalesce(max(id), 0) FROM pages WHERE path = ?`, w.fromRoot(which)).Scan(&id)
	}
	if err != nil {
		goto end
	}
	page, err = w.Page(ctx, id)
	switch {
	case !errors.Is(err, sitequery.ErrNotFound):
	case isFile:
		err = NewErr(ErrNoPage, "file", which, "looked_in", w.listed.Folder)
	default:
		err = NewErr(ErrNoPage, "id", which)
	}
end:
	return page, err
}

// fromRoot returns the path from the site's folder of a file that is given like
// that, or as an absolute path. One that is elsewhere stays as it is.
func (w *workspace) fromRoot(file string) (name string) {
	var rel string
	var err error

	name = filepath.ToSlash(filepath.Clean(file))
	if !filepath.IsAbs(file) {
		goto end
	}
	for _, root := range []string{string(w.listed.Folder), realPath(string(w.listed.Folder))} {
		for _, whole := range []string{file, realPath(file)} {
			rel, err = filepath.Rel(root, whole)
			if err == nil && filepath.IsLocal(rel) {
				name = filepath.ToSlash(rel)
				goto end
			}
		}
	}
end:
	return name
}

// realPath follows the links in a path, if it is there.
func realPath(name string) string {
	followed, err := filepath.EvalSymlinks(name)
	if err != nil {
		followed = name
	}
	return followed
}

// withSite runs do on a site.
func withSite(args Args, site string, do func(w *workspace) error) (err error) {
	var w *workspace

	w, err = openSite(args, site)
	if err != nil {
		goto end
	}
	err = do(w)
	err = CombineErrs([]error{err, w.close()})
end:
	return err
}

// withUnloadedSite runs do on a site whose database may have edits that are not
// saved. If it has none, it is brought up to date with the files first.
func withUnloadedSite(args Args, site string, do func(w *workspace) error) (err error) {
	var w *workspace

	w, err = openUnloaded(args, site)
	if err != nil {
		goto end
	}
	if w.old {
		err = w.Site.Load(args.Context, engine.Refuse)
	}
	if err == nil || errors.Is(err, engine.ErrUnsavedEdits) {
		err = do(w)
	}
	err = CombineErrs([]error{err, w.close()})
end:
	return err
}

// withPage runs do on a page of a site.
func withPage(args Args, site, which string, do func(w *workspace, page sitequery.PageDetail) error) error {
	return withSite(args, site, func(w *workspace) (err error) {
		var page sitequery.PageDetail
		page, err = w.find(args.Context, which)
		if err == nil {
			err = do(w, page)
		}
		return err
	})
}

func versionOf(page sitequery.PageDetail) sitefiles.Version {
	return sitefiles.Version(page.Version)
}

// asker asks the user questions.
type asker struct {
	args  Args
	input *bufio.Reader
}

func newAsker(args Args) *asker {
	return &asker{args: args, input: bufio.NewReader(args.Input)}
}

// ask returns one line. If there is nobody to answer, the error names the flag
// that would have.
func (a *asker) ask(question, flag string) (answer string, err error) {
	var lines = make(chan line, 1)
	var got line

	a.args.Writer.Printf("%s ", question)
	go func() {
		text, err := a.input.ReadString('\n')
		lines <- line{text, err}
	}()
	select {
	case got = <-lines:
	case <-a.args.Context.Done():
		// Some commands catch Ctrl-C, so the reading goes on.
		a.args.Writer.Printf("\n")
		err = NewErr(ErrCancelled, a.args.Context.Err())
		goto end
	}
	answer, err = strings.TrimSpace(got.text), got.err
	if errors.Is(err, io.EOF) {
		err = nil
		if answer == "" {
			a.args.Writer.Printf("\n")
			err = NewErr(ErrNoAnswer, "instead", flag)
		}
	}
end:
	return answer, err
}

// line is what was read, and how that ended.
type line struct {
	text string
	err  error
}

// choose asks until the answer is one of a few words.
func (a *asker) choose(question, flag string, words ...string) (answer string, err error) {
	for {
		answer, err = a.ask(question, flag)
		answer = strings.ToLower(answer)
		if err != nil || slices.Contains(words, answer) {
			break
		}
		a.args.Writer.Printf("%q is not one of the answers.\n", answer)
	}
	return answer, err
}

// agree asks a question that only one word says yes to.
func (a *asker) agree(question, word, flag string) (err error) {
	var answer string

	answer, err = a.ask(question+" Type "+word+" to go on (Ctrl-C to cancel):", flag)
	if err == nil && !strings.EqualFold(answer, word) {
		err = NewErr(ErrCancelled, "answer", answer, "needed", word)
	}
	return err
}
