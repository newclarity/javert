// Package test runs the programs as a user does: javert, and a client that
// acts as the browser extension.
package test

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/internal/testsites"
	"github.com/newclarity/javert/sitefiles/localdir"
	"github.com/newclarity/javert/siteurls/localhugo"
)

const patience = 90 * time.Second

// programs are the two that are tested, with a state folder for javert.
type programs struct {
	dir, state string
}

func build(t *testing.T) (p programs) {
	t.Helper()
	p.dir = t.TempDir()
	p.state = filepath.Join(p.dir, "state")
	cmd := exec.Command("go", "build", "-o", p.dir+string(filepath.Separator), "./cmd/javert", "./examples/pairclient")
	cmd.Dir = testsites.Repo(t)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return p
}

func (p programs) command(name string, args ...string) (cmd *exec.Cmd) {
	cmd = exec.Command(filepath.Join(p.dir, name), args...)
	cmd.Env = append(os.Environ(), "JAVERT_STATE_DIR="+p.state)
	return cmd
}

func (p programs) run(name string, args ...string) (text string, err error) {
	out, err := p.command(name, args...).CombinedOutput()
	return string(out), err
}

func (p programs) mustRun(t *testing.T, name string, args ...string) (text string) {
	t.Helper()
	text, err := p.run(name, args...)
	if err != nil {
		t.Fatalf("%s %q: %v: %s", name, args, err, text)
	}
	return text
}

var codePattern = regexp.MustCompile(`Your code is  (\S+)`)

// client pairs anew, as the client forgets its token, and returns what it
// prints after the first line.
func (p programs) client(t *testing.T, args ...string) (lines []string) {
	t.Helper()
	code := codePattern.FindStringSubmatch(p.mustRun(t, "javert", "pair"))
	if code == nil {
		t.Fatal("javert pair shows no code")
	}
	out := p.mustRun(t, "pairclient", append([]string{"--code", code[1]}, args...)...)
	lines = strings.Split(strings.TrimSpace(out), "\n")
	if !strings.Contains(lines[0], "proved who it is") {
		t.Errorf("the client says %q", lines[0])
	}
	return lines[1:]
}

// lockedBuffer is written by a program while the test may read it.
type lockedBuffer struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.text.String()
}

// serve starts the service, and stops it with Ctrl+C at the end.
func (p programs) serve(t *testing.T) (log *lockedBuffer) {
	t.Helper()
	log = &lockedBuffer{}
	cmd := p.command("javert", "serve")
	cmd.Stdout, cmd.Stderr = log, log
	err := cmd.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		err := errors.Join(cmd.Process.Signal(os.Interrupt), cmd.Wait())
		if err != nil {
			t.Errorf("javert serve: %v", err)
		}
		if t.Failed() {
			t.Logf("the service's log:\n%s", log)
		}
	})
	wait(t, "the service to start", func() bool { return strings.Contains(log.String(), "is running at") })
	return log
}

func wait(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(patience); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if done() {
			return
		}
	}
	t.Fatalf("waited too long for %s", what)
}

// tree returns every file and folder in dir, whoever made it.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		var data []byte
		if e.Type().IsRegular() {
			data, err = os.ReadFile(name)
			files[name] = info.ModTime().String() + "\n"
		}
		files[name] += info.Mode().String() + "\n" + string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func sameTree(t *testing.T, before, after map[string]string) {
	t.Helper()
	for name, text := range after {
		old, existed := before[name]
		if !existed {
			t.Errorf("%s is new", name)
		} else if old != text {
			t.Errorf("%s changed", name)
		}
	}
	for name := range before {
		_, exists := after[name]
		if !exists {
			t.Errorf("%s is gone", name)
		}
	}
}

// wanted is what the client should print for a site, sorted, worked out with
// the engine alone and SQL that is not the service's.
func wanted(t *testing.T, dir string) (pages, terms []string) {
	t.Helper()
	store, err := localdir.Open(dt.DirPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	site, err := engine.Open(t.Context(), engine.Options{Store: store, Database: dt.Filepath(filepath.Join(t.TempDir(), "own.db")),
		URLs: localhugo.Source{Dir: dt.DirPath(dir)}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		err := errors.Join(site.Close(), store.Close())
		if err != nil {
			t.Error(err)
		}
	}()
	err = site.LoadURLs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	lines := func(query string) (lines []string) {
		rows, err := site.DB().QueryContext(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var line string
			err = rows.Scan(&line)
			if err != nil {
				t.Fatal(err)
			}
			lines = append(lines, line)
		}
		err = errors.Join(rows.Err(), rows.Close())
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(lines)
		return lines
	}
	pages = lines(`SELECT path FROM pages WHERE kind = 'page'`)
	terms = lines(`SELECT t.taxonomy || ': ' || v.name || ' (' ||
		(SELECT count(*) FROM page_terms x JOIN pages p ON p.id = x.page_id WHERE x.term_id = t.id AND NOT p.archived) || ' current, ' ||
		(SELECT count(*) FROM page_terms x JOIN pages p ON p.id = x.page_id WHERE x.term_id = t.id AND p.archived) || ' archived) ' ||
		coalesce(t.url, '') FROM terms t JOIN v_terms v ON v.id = t.id`)
	return pages, terms
}

// hugosPages returns the regular pages that `hugo list all` has.
func hugosPages(t *testing.T, dir string) (pages []string) {
	t.Helper()
	cmd := exec.Command("hugo", "list", "all")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(out)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	file, kind := slices.Index(rows[0], "path"), slices.Index(rows[0], "kind")
	for _, row := range rows[1:] {
		// Pages that a content adapter makes have no file.
		if row[kind] == "page" && filepath.Ext(row[file]) != "" && !strings.HasSuffix(row[file], ".gotmpl") {
			pages = append(pages, row[file])
		}
	}
	slices.Sort(pages)
	return pages
}

var pageLine = regexp.MustCompile(`^  .* \(([^()]+)\)$`)

// parse reads what the client printed about a site.
func parse(t *testing.T, lines []string) (pages, terms []string) {
	t.Helper()
	inTerms := false
	for _, line := range lines {
		found := pageLine.FindStringSubmatch(line)
		switch {
		case strings.HasPrefix(line, "Terms: "):
			inTerms = true
		case strings.HasPrefix(line, "Pages: "):
		case inTerms:
			terms = append(terms, strings.TrimPrefix(line, "  "))
		case found != nil:
			pages = append(pages, found[1])
		default:
			t.Errorf("the client printed %q", line)
		}
	}
	slices.Sort(pages)
	slices.Sort(terms)
	return pages, terms
}

func sameLines(t *testing.T, what string, got, want []string) {
	t.Helper()
	if slices.Equal(got, want) {
		return
	}
	for _, line := range got {
		if !slices.Contains(want, line) {
			t.Errorf("%s: %q should not be there", what, line)
		}
	}
	for _, line := range want {
		if !slices.Contains(got, line) {
			t.Errorf("%s: %q is missing", what, line)
		}
	}
	t.Errorf("%s: got %d, want %d", what, len(got), len(want))
}

// TestSitesEndToEnd runs one service for copies of every real site there is.
func TestSitesEndToEnd(t *testing.T) {
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	p := build(t)
	type copied struct {
		name, dir, other string
		before           map[string]string
	}
	var sites []copied
	for i, site := range testsites.All(t) {
		if site.Dir == "" && os.Getenv("JAVERT_NEED_TEST_SITES") == "" {
			t.Logf("%s is missing", site.Name)
			continue
		}
		c := copied{name: fmt.Sprintf("site-%d", i+1), dir: site.Copy(t), other: site.Copy(t)}
		c.before = tree(t, c.dir)
		p.mustRun(t, "javert", "site", "add", c.dir, "--name", c.name)
		sites = append(sites, c)
		t.Logf("%s is %s", c.name, site.Name)
	}
	if len(sites) == 0 {
		t.Skip("no site has been fetched")
	}
	started := time.Now()
	p.serve(t)
	text, err := p.run("javert", "serve")
	if err == nil || !strings.Contains(text, "already running; meta: at=http://127.0.0.1:") {
		t.Errorf("a second service: %v, %s", err, text)
	}
	wait(t, "the sites to load", func() bool {
		lines := p.client(t)
		return len(lines) == len(sites) && !slices.ContainsFunc(lines, func(line string) bool { return !strings.HasSuffix(line, "(ready)") })
	})
	t.Logf("%d sites were ready after %v", len(sites), time.Since(started).Round(time.Millisecond))
	t.Run("sites", func(t *testing.T) {
		for _, site := range sites {
			t.Run(site.name, func(t *testing.T) {
				t.Parallel()
				pages, terms := wanted(t, site.other)
				var gotPages, gotTerms []string
				// The URLs come a little later, from Hugo.
				for end := time.Now().Add(patience); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
					gotPages, gotTerms = parse(t, p.client(t, "--site", site.name, "--all"))
					if slices.Equal(gotTerms, terms) {
						break
					}
				}
				t.Logf("%d pages and %d terms, with URLs %v after the start", len(gotPages), len(gotTerms), time.Since(started).Round(time.Millisecond))
				sameLines(t, "pages, compared with the engine", gotPages, pages)
				sameLines(t, "terms, compared with the engine", gotTerms, terms)
				sameLines(t, "pages, compared with Hugo", gotPages, hugosPages(t, site.other))
				start := time.Now()
				p.client(t, "--site", site.name, "--all")
				t.Logf("pairing and reading all of it takes %v", time.Since(start).Round(time.Millisecond))
			})
		}
	})
	for _, site := range sites {
		p.mustRun(t, "javert", "site", "remove", site.name)
	}
	wait(t, "the sites to be forgotten", func() bool { return len(p.client(t)) == 0 })
	for _, site := range sites {
		sameTree(t, site.before, tree(t, site.dir))
	}
}
