package publish

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mikeschinkel/go-dt"
)

// standIn serves a program in place of Pagefind. It writes down the pages that it
// gets to see.
func standIn(t *testing.T, script string) (p pagefind, asked *atomic.Int32) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the program is a shell script")
	}
	var archive bytes.Buffer
	zipped := gzip.NewWriter(&archive)
	files := tar.NewWriter(zipped)
	for name, text := range map[string]string{"LICENSE": "x", pagefindProgram: "#!/bin/sh\n" + script} {
		err := files.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Size: int64(len(text)), Mode: 0o755})
		if err == nil {
			_, err = files.Write([]byte(text))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if files.Close() != nil || zipped.Close() != nil {
		t.Fatal("no archive")
	}
	asked = &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if r.URL.Path != "/v"+pagefindVersion+"/"+pagefindProgram+"-v"+pagefindVersion+"-"+kindOfComputer()+".tar.gz" || r.Header.Get("User-Agent") != "Javert" {
			t.Errorf("asked for %s as %s", r.URL, r.Header.Get("User-Agent"))
		}
		_, _ = w.Write(archive.Bytes())
	}))
	t.Cleanup(server.Close)
	sum := sha256.Sum256(archive.Bytes())
	return pagefind{releases: server.URL, browser: server.Client(), sums: map[string]string{kindOfComputer(): hex.EncodeToString(sum[:])}}, asked
}

const indexScript = `test "$1" = --site || exit 3
test -f hugo.yaml || exit 4
mkdir "$2/pagefind" && cat "$2/a/index.html" > "$2/pagefind/pagefind.js"
`

var withSearch = map[string]string{"layouts/all.html": strings.Replace(document, "<header>", `<script type="module">import("/pagefind/pagefind.js")</script><header>`, 1)}

func TestStagingSearch(t *testing.T) {
	f := newStaging(t, "", withSearch)
	p, asked := standIn(t, indexScript)
	f.search, f.site.Tools = p, dt.DirPath(t.TempDir())
	if got := f.stages(); got.ProblemCount > 0 && strings.Contains(got.Problems[0].Message, pagefindFolder) {
		t.Errorf("%+v", got.Problems)
	}
	index := f.pushed("pagefind/pagefind.js")
	if !strings.Contains(index, ">A|") || strings.Contains(index, "javert-staging") {
		t.Errorf("the index is made from %s", index)
	}
	f.stages()
	if asked.Load() != 1 {
		t.Errorf("fetched %d times", asked.Load())
	}
}

func TestStagingSearchFails(t *testing.T) {
	for name, test := range map[string]struct {
		script  string
		change  func(p *pagefind)
		message string
	}{
		"the program":   {"echo broken; exit 1", nil, "could not make the site's search index"},
		"the file":      {indexScript, func(p *pagefind) { p.sums = map[string]string{kindOfComputer(): "00"} }, "is not the one that Javert knows"},
		"the address":   {indexScript, func(p *pagefind) { p.releases = "http://127.0.0.1:1" }, "Check the connection"},
		"this computer": {indexScript, func(p *pagefind) { p.sums = nil }, "this kind of computer"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newStaging(t, "", withSearch)
			p, _ := standIn(t, test.script)
			if test.change != nil {
				test.change(&p)
			}
			tools := t.TempDir()
			f.search, f.site.Tools = p, dt.DirPath(tools)
			f.refuses(SearchFailed, test.message)
			left, err := filepath.Glob(filepath.Join(tools, "*", "*"))
			if err != nil || (len(left) > 0) != (name == "the program") {
				t.Errorf("kept %v, %v", left, err)
			}
		})
	}
}

func TestUsesPagefind(t *testing.T) {
	for text, want := range map[string]bool{
		`<article data-pagefind-body>`:                                     true,
		`<article class="a b" data-pagefind-filter="x:y">`:                 true,
		`<link href="/pagefind/pagefind-ui.css" rel="stylesheet">`:         true,
		`<script src=/sub/pagefind/pagefind-component-ui.js></script>`:     true,
		`<p>Add &lt;main data-pagefind-body&gt; and /pagefind/pagefind.js`: false,
		`<a href="https://pagefind.app/docs/">Pagefind</a>`:                false,
	} {
		dir := t.TempDir()
		err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(text), 0o600)
		if err != nil {
			t.Fatal(err)
		}
		got, err := usesPagefind(dir)
		if err != nil || got != want {
			t.Errorf("%s: %v, %v", text, got, err)
		}
	}
	for kind, sum := range pagefindSums {
		if len(sum) != 64 {
			t.Errorf("%s has no sum", kind)
		}
	}
	if pagefindSums[kindOfComputer()] == "" {
		t.Errorf("none for %s", kindOfComputer())
	}
}
