// Command pairclient shows how a program such as a browser extension uses
// Javert's service. It pairs, checks that it talks to Javert, and lists the
// pages and terms of a site.
//
//	javert pair
//	go run ./examples/pairclient --code 1-K7Q-F9M-2PX --site example.com
//
// Without --site it lists the sites. It needs nothing from the rest of this
// repository, as an extension could not use that either; docs/api.md and
// api/v1/openapi.yaml are all one needs to write such a program. It forgets the
// token when it ends, so each run needs a new code, and leaves a pairing to
// remove with `javert pair remove`.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
)

// shown is how many of each list to print, unless all are asked for.
const shown = 10

func main() {
	code := flag.String("code", "", "the code that `javert pair` shows")
	site := flag.String("site", "", "name of the site to list")
	extension := flag.String("extension", "chrome-extension://abcdefghijklmnopabcdefghijklmnop", "origin of the extension to act as")
	whole := flag.Bool("all", false, "print the whole lists, not only the first ten of each")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := run(ctx, os.Stdout, *code, *site, *extension, *whole)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, out io.Writer, code, site, origin string, whole bool) error {
	c, err := newClient(code, origin)
	if err != nil {
		return err
	}
	err = c.connect(ctx, code, "Sample client")
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Paired with Javert on port %d, which proved who it is.\n", c.port)
	if site == "" {
		return listSites(ctx, out, c)
	}
	return listSite(ctx, out, c, site, whole)
}

func listSites(ctx context.Context, out io.Writer, c *client) error {
	sites, err := c.sites(ctx)
	if err != nil {
		return err
	}
	for _, s := range sites {
		fmt.Fprintf(out, "%s (%s)\n", s.Name, s.State)
	}
	return nil
}

func listSite(ctx context.Context, out io.Writer, c *client, site string, whole bool) error {
	pages, err := c.pages(ctx, site)
	if err != nil {
		return err
	}
	archived := 0
	for _, p := range pages {
		if p.Archived {
			archived++
		}
	}
	fmt.Fprintf(out, "Pages: %d, of which %d are archived\n", len(pages), archived)
	for _, p := range first(pages, whole) {
		fmt.Fprintf(out, "  %s (%s)\n", p.Title, p.Path)
	}
	terms, err := c.terms(ctx, site)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Terms: %d\n", len(terms))
	for _, t := range first(terms, whole) {
		fmt.Fprintf(out, "  %s: %s (%d current, %d archived) %s\n", t.Taxonomy, t.Name, t.Current, t.Archived, t.URL)
	}
	return nil
}

// first returns what to print of a list.
func first[T any](list []T, whole bool) []T {
	if !whole {
		list = list[:min(shown, len(list))]
	}
	return list
}
