package javert

import (
	"bytes"
	"fmt"
	"text/tabwriter"

	"github.com/mikeschinkel/go-cliutil"
	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/sitelist"
)

// AddSite puts a Hugo site in the list.
func AddSite(args Args, dir, name string) (err error) {
	var site sitelist.Site

	folder, err := args.Options.Folder()
	if err != nil {
		goto end
	}
	site, err = sitelist.NewList(folder).Add(args.Context, dt.DirPath(dir), name)
	if err != nil {
		goto end
	}
	args.Writer.Printf("Added %s, in %s.\n", site.Name, site.Folder)
end:
	return err
}

// RemoveSite takes a site off the list.
func RemoveSite(args Args, name string) (err error) {
	var site sitelist.Site

	folder, err := args.Options.Folder()
	if err != nil {
		goto end
	}
	site, err = sitelist.NewList(folder).Remove(name)
	if err != nil {
		goto end
	}
	args.Writer.Printf("Javert forgot %s. Its files, in %s, are as they were.\n", site.Name, site.Folder)
end:
	return err
}

// ListSites prints the list, in the order that the user gave it in the GUI.
func ListSites(args Args) (err error) {
	var sites []sitelist.Site
	var rows [][]any

	folder, err := args.Options.Folder()
	if err != nil {
		goto end
	}
	sites, err = sitelist.NewList(folder).Sites()
	if err != nil {
		goto end
	}
	if len(sites) == 0 {
		args.Writer.Printf("There are no sites yet. Add one with `javert site add <folder>`.\n")
		goto end
	}
	for _, site := range sites {
		archived := "no"
		if site.Archived {
			archived = "yes"
		}
		rows = append(rows, []any{site.Name, archived, site.Folder})
	}
	err = printTable(args.Writer, []any{"NAME", "ARCHIVED", "FOLDER"}, rows)
end:
	return err
}

// printTable prints rows with their columns lined up.
func printTable(w cliutil.Writer, heading []any, rows [][]any) (err error) {
	var out bytes.Buffer

	table := tabwriter.NewWriter(&out, 0, 0, 3, ' ', 0)
	for _, row := range append([][]any{heading}, rows...) {
		for i, cell := range row {
			end := "\t"
			if i == len(row)-1 {
				end = "\n"
			}
			_, err = fmt.Fprint(table, cell, end)
			if err != nil {
				goto end
			}
		}
	}
	err = table.Flush()
	w.Printf("%s", out.String())
end:
	return err
}
