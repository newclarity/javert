package javert

import (
	"io"
	"os"
	"path/filepath"

	"github.com/newclarity/javert/pageedit"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitequery"
)

// ListPageFiles prints the files that belong to a page.
func ListPageFiles(args Args, site, which string) error {
	return withPage(args, site, which, func(w *workspace, page sitequery.PageDetail) (err error) {
		var files []pageedit.File
		var rows [][]any

		files, err = w.Files(args.Context, page.ID)
		if err != nil {
			goto end
		}
		if len(files) == 0 {
			args.Writer.Printf("%s has no other files.\n", page.Path)
			goto end
		}
		for _, f := range files {
			rows = append(rows, []any{f.Size, f.Name})
		}
		err = printTable(args.Writer, []any{"BYTES", "NAME"}, rows)
	end:
		return err
	})
}

// GetPageFile writes one of a page's files to another file, or to the standard
// output if to is "-". It replaces nothing.
func GetPageFile(args Args, site, which, name, to string) error {
	return withPage(args, site, which, func(w *workspace, page sitequery.PageDetail) (err error) {
		var data []byte
		var out *os.File

		_, data, err = w.ReadFile(args.Context, page.ID, name)
		if err != nil {
			goto end
		}
		if to == "-" {
			_, err = args.Writer.Writer().Write(data)
			goto end
		}
		if to == "" {
			to = filepath.Base(name)
		}
		out, err = os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			goto end
		}
		_, err = out.Write(data)
		err = CombineErrs([]error{err, out.Close()})
		if err == nil {
			args.Writer.Printf("Wrote %s\n", to)
		}
	end:
		return err
	})
}

// PutPageFile puts a file from this computer in a page's folder. It replaces
// one that is there only if the user says so.
func PutPageFile(args Args, site, which, from, name string, replace bool) error {
	return withPage(args, site, which, func(w *workspace, page sitequery.PageDetail) (err error) {
		var in *os.File
		var data []byte
		var change int64
		var created bool
		var word = "Replaced"
		var version = new(sitefiles.NoFile)

		if name == "" {
			name = filepath.Base(from)
		}
		in, err = os.Open(from)
		if err != nil {
			goto end
		}
		// One byte more than may be there shows that it is too large.
		data, err = io.ReadAll(io.LimitReader(in, pageedit.MaxFile+1))
		err = CombineErrs([]error{err, in.Close()})
		if err != nil {
			goto end
		}
		if replace {
			version = nil
		}
		change, created, err = w.PutFile(args.Context, page.ID, name, data, version)
		if err != nil && !replace && sitefiles.Path(name).Valid() && w.has(args, page, name) {
			err = NewErr(ErrFileThere, "name", name)
		}
		if err != nil {
			goto end
		}
		if created {
			word = "Added"
		}
		args.Writer.Printf("%s %s of %s (change %d)\n", word, name, page.Path, change)
	end:
		return err
	})
}

func (w *workspace) has(args Args, page sitequery.PageDetail, name string) bool {
	_, _, err := w.ReadFile(args.Context, page.ID, name)
	return err == nil
}

// DeletePageFile deletes one of a page's files.
func DeletePageFile(args Args, site, which, name string) error {
	return withPage(args, site, which, func(w *workspace, page sitequery.PageDetail) (err error) {
		var change int64

		change, err = w.RemoveFile(args.Context, page.ID, name, nil)
		if err == nil {
			args.Writer.Printf("Deleted %s of %s (change %d)\n", name, page.Path, change)
		}
		return err
	})
}
