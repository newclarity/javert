package publish

import (
	"cmp"
	"net"
	"net/netip"

	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/engine"
)

// stagingFixture is a site with an empty staging repository.
type stagingFixture struct {
	*fixture
	stagingHost string
	folder      string
	staging     engine.StagingSettings
	liveURLs    []string
}

const document = `<!doctype html><html><head><title>{{ .Title }}</title></head><body class="x"><header>Top</header>{{ .Title }}|{{ .Content }}</body></html>`

func newStaging(t *testing.T, prefix string, more map[string]string) (f *stagingFixture) {
	t.Helper()
	files := map[string]string{prefix + "layouts/all.html": document, prefix + "static/CNAME": "x.test\n"}
	for name, text := range more {
		files[name] = text
	}
	f = &stagingFixture{fixture: newFixture(t, prefix, files)}
	f.stagingHost = filepath.Join(t.TempDir(), "staging.git")
	f.folder = filepath.Join(t.TempDir(), "staging")
	f.Git("init", "-q", "--bare", "-b", "main", f.stagingHost)
	f.staging = engine.StagingSettings{URL: "https://staging.x.test", Repository: f.stagingHost}
	f.site.Settings = f.allSettings
	f.log = slog.New(slog.NewTextHandler(t.Output(), nil))
	f.search = pagefind{}
	f.site.Staging = func() (dt.DirPath, error) { return dt.DirPath(f.folder), nil }
	return f
}

// stage publishes to staging, and checks that nothing else changed.
func (f *stagingFixture) stage(picks ...string) (p Publication) {
	f.t.Helper()
	state := func() string {
		index, err := os.ReadFile(filepath.Join(f.Dir, ".git", "index"))
		if err != nil {
			f.t.Fatal(err)
		}
		return fmt.Sprint(f.Git("--no-optional-locks", "status", "--porcelain"), f.Git("for-each-ref"), f.Git("ls-remote", f.host), len(index), f.Git("config", "--list", "--local"))
	}
	before := state()
	p, err := f.StartStaging(picks)
	if err != nil {
		f.t.Fatal(err)
	}
	if p.State != Running || p.Target != Staging {
		f.t.Errorf("at the start: %+v", p)
	}
	f.Wait()
	p, _ = f.Find(p.ID)
	if state() != before {
		f.t.Error("the site's repository or the live one changed")
	}
	left, err := filepath.Glob(filepath.Join(f.folder, "*"))
	if err != nil || len(left) > 1 {
		f.t.Errorf("left behind: %v, %v", left, err)
	}
	return p
}

func (f *stagingFixture) stages(picks ...string) (p Publication) {
	f.t.Helper()
	p = f.stage(picks...)
	if p.State != Done || p.Pushed == nil || !*p.Pushed || p.URL != "https://staging.x.test/" {
		f.t.Fatalf("%+v", p)
	}
	return p
}

func (f *stagingFixture) refuses(reason Reason, message string) {
	f.t.Helper()
	before := f.Git("ls-remote", f.stagingHost)
	p := f.stage()
	if p.State != Failure || p.Reason != reason || !strings.Contains(p.Message, message) {
		f.t.Errorf("%s %s %s; want %s, %q", p.State, p.Reason, p.Message, reason, message)
	}
	if f.Git("ls-remote", f.stagingHost) != before {
		f.t.Error("something was pushed")
	}
}

func (f *stagingFixture) onStaging(args ...string) string {
	f.t.Helper()
	return f.Git(append([]string{"--git-dir=" + f.stagingHost}, args...)...)
}

// pushed returns a file of the staging site.
func (f *stagingFixture) pushed(file string) string {
	f.t.Helper()
	return f.onStaging("show", "main:"+file)
}

func TestStaging(t *testing.T) {
	for _, prefix := range []string{"", "site/"} {
		t.Run("in "+prefix, func(t *testing.T) {
			f := newStaging(t, prefix, map[string]string{
				prefix + "content/draft.md":  "---\ntitle: Draft\ndraft: true\n---\n",
				prefix + "content/other.md":  "---\ntitle: Other\ndraft: true\n---\n",
				prefix + "content/later.md":  "---\ntitle: Later\ndate: 2099-01-01\n---\n",
				prefix + "content/both.md":   "---\ntitle: Both\ndate: 2099-01-01\ndraft: true\n---\n",
				prefix + "static/crlf.txt":   "a\r\nb\r\n",
				prefix + "static/.gitignore": "*.css\n",
			})
			f.save("content/a.md", "---\ntitle: Saved\n---\n")
			f.Write(prefix+"content/b.md", "---\ntitle: Elsewhere\n---\n")
			p := f.stages()
			if !strings.Contains(p.Message, "for the first time") || p.Branch != "main" || p.Step != StepPush {
				t.Errorf("%+v", p)
			}
			files := f.onStaging("ls-tree", "-r", "--name-only", "main")
			for _, name := range []string{"CNAME", ".nojekyll", "robots.txt", "crlf.txt", stagingStyle, stagingMark, "c-d/index.html"} {
				if !strings.Contains("\n"+files+"\n", "\n"+name+"\n") {
					t.Errorf("no %s in %s", name, files)
				}
			}
			for _, name := range []string{"sitemap.xml", "draft/", "other/", "later/", "both/"} {
				if strings.Contains(files, name) {
					t.Errorf("%s is there", name)
				}
			}
			if got := f.pushed("CNAME"); got != "staging.x.test" {
				t.Errorf("CNAME is %q", got)
			}
			if got := f.onStaging("cat-file", "-s", "main:crlf.txt"); got != "6" {
				t.Errorf("a file changed: %s bytes", got)
			}
			page := f.pushed("a/index.html")
			for _, text := range []string{"Saved|", `<head><meta name="robots" content="noindex">`, `<body class="x"><div id="javert-staging"`, "Staging site for x.test. This is for review before publishing and may change. Made with <a href=\"https://javert.app\">Javert</a>."} {
				if !strings.Contains(page, text) {
					t.Errorf("no %q in %s", text, page)
				}
			}
			if got := f.pushed("b/index.html"); !strings.Contains(got, ">B|") {
				t.Errorf("a change that Publish leaves out is there: %s", got)
			}
			if got := f.onStaging("log", "--format=%an %ae %cn %ce", "main"); got != "Javert javert@javert.invalid Javert javert@javert.invalid" {
				t.Errorf("the commit is by %s", got)
			}

			if p = f.stages(); !strings.Contains(p.Message, "nothing new") || f.onStaging("rev-list", "--count", "main") != "1" {
				t.Errorf("the same again: %s", p.Message)
			}
			// A page that was never committed, with a file of its own.
			f.Write(prefix+"content/fresh/index.md", "---\ntitle: Fresh\ndraft: true\n---\n")
			f.Write(prefix+"content/fresh/note.txt", "note")
			p = f.stages("content/draft.md", "content/later.md", "content/both.md", "content/fresh/index.md", "content/none.md", "../x.md")
			for file, text := range map[string]string{"draft/index.html": "Draft|", "later/index.html": "Later|", "both/index.html": "Both|", "fresh/index.html": "Fresh|", "fresh/note.txt": "note"} {
				if got := f.pushed(file); !strings.Contains(got, text) {
					t.Errorf("%s is %q", file, got)
				}
			}
			if strings.Contains(f.onStaging("ls-tree", "-r", "--name-only", "main"), "other/") {
				t.Error("a draft that was not picked is there")
			}
			if len(p.LeftOut) != 2 || p.LeftOut[0].Path != "content/none.md" || p.LeftOut[1].Path != "../x.md" {
				t.Errorf("left out: %+v", p.LeftOut)
			}
			f.stages()
			if strings.Contains(f.onStaging("ls-tree", "-r", "--name-only", "main"), "draft/") || f.onStaging("rev-list", "--count", "main") != "3" {
				t.Error("the draft stayed")
			}
		})
	}
}

func TestStagingWithoutRepository(t *testing.T) {
	for name, prepare := range map[string]func(f *stagingFixture){
		"no remote":     func(f *stagingFixture) { f.Git("remote", "remove", "origin") },
		"no branch":     func(f *stagingFixture) { f.Git("checkout", "-q", "--detach") },
		"no repository": nil,
	} {
		t.Run(name, func(t *testing.T) {
			f := newStaging(t, "", nil)
			if prepare != nil {
				prepare(f)
				f.stages()
				return
			}
			f.Write("public/old.html", "old")
			err := os.Rename(filepath.Join(f.Dir, ".git"), filepath.Join(t.TempDir(), "git"))
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.StartStaging(nil)
			if err != nil {
				t.Fatal(err)
			}
			f.Wait()
			if p := f.list[0]; p.State != Done {
				t.Fatalf("%+v", p.Publication)
			}
		})
	}
}

func TestStagingRefuses(t *testing.T) {
	foreign := func(files map[string]string) func(f *stagingFixture) {
		return func(f *stagingFixture) {
			other := filepath.Join(f.t.TempDir(), "other")
			f.Git("clone", "-q", f.stagingHost, other)
			for name, text := range files {
				err := os.WriteFile(filepath.Join(other, name), []byte(text), 0o600)
				if err != nil {
					f.t.Fatal(err)
				}
			}
			f.Git("-C", other, "add", "-A")
			f.Git("-C", other, "-c", "user.name=Bob", "-c", "user.email=bob@example.test", "commit", "-q", "-m", "By hand")
			f.Git("-C", other, "push", "-q", "origin", "HEAD:main")
		}
	}
	for name, test := range map[string]struct {
		prepare func(f *stagingFixture)
		reason  Reason
		message string
	}{
		"no settings":     {func(f *stagingFixture) { f.staging = engine.StagingSettings{} }, StagingNotSetUp, "no url and no repository"},
		"a folder":        {func(f *stagingFixture) { f.staging.URL = "https://x.test/staging/" }, StagingNotSetUp, "may not have a folder"},
		"a command":       {func(f *stagingFixture) { f.staging.Repository = "ext::sh -c true" }, StagingNotSetUp, "run a command"},
		"a bad branch":    {func(f *stagingFixture) { f.staging.Branch = "-x" }, StagingNotSetUp, "branch"},
		"the live host":   {func(f *stagingFixture) { f.staging.URL = "https://www.x.test" }, StagingRefused, "where the live site is"},
		"a live URL":      {func(f *stagingFixture) { f.liveURLs = []string{"https://staging.x.test/"} }, StagingRefused, "where the live site is"},
		"the live remote": {func(f *stagingFixture) { f.staging.Repository = "file://" + f.host }, StagingRefused, "the site's own"},
		"the site itself": {func(f *stagingFixture) { f.staging.Repository = f.Dir }, StagingRefused, "the site's own"},
		"a folder inside": {func(f *stagingFixture) { f.folder = filepath.Join(f.Dir, "ignored-x") }, StagingRefused, "outside it"},
		"a README":        {foreign(map[string]string{"README.md": "Hi"}), StagingRefused, "README.md"},
		"the live CNAME":  {foreign(map[string]string{"CNAME": "x.test\n"}), StagingRefused, "is for x.test"},
		"another branch":  {func(f *stagingFixture) { foreign(map[string]string{"a": "b"})(f); f.staging.Branch = "pages-x" }, StagingRefused, "no branch pages-x"},
		"changed by hand": {func(f *stagingFixture) { f.stages(); foreign(map[string]string{"index.html": "x"})(f) }, StagingRefused, "index.html"},
		"no such address": {func(f *stagingFixture) { f.staging.Repository = "/nowhere/at/all.git" }, Unreachable, "could not be reached"},
		"Hugo cannot":     {func(f *stagingFixture) { f.save("layouts/all.html", "{{ .Nothing }}") }, BuildFailed, "could not build"},
		"another site's": {func(f *stagingFixture) {
			f.stages()
			f.save("hugo.yaml", "baseURL: https://y.test/\n")
		}, StagingRefused, "another site, x.test/sub"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newStaging(t, "", nil)
			test.prepare(f)
			f.refuses(test.reason, test.message)
		})
	}
	t.Run("but not the host's own change", func(t *testing.T) {
		f := newStaging(t, "", nil)
		f.stages()
		foreign(map[string]string{"CNAME": "staging.x.test"})(f)
		f.save("content/a.md", "---\ntitle: A2\n---\n")
		f.stages()
		if got := f.onStaging("rev-list", "--count", "main"); got != "3" {
			t.Errorf("%s commits", got)
		}
	})
}

func TestStagingWebsiteRepository(t *testing.T) {
	f := newStaging(t, "", map[string]string{".github/workflows/site.yml": deployFromMain + "# repository: ann/website\n"})
	f.staging.Repository = "https://github.com/ann/website"
	f.refuses(StagingRefused, "site.yml")
	if names("ann/website-staging", "ann/website") || !names("x: ann/website\n", "ann/website") {
		t.Error("names are not told apart")
	}
}

func TestStagingConfig(t *testing.T) {
	f := newStaging(t, "", map[string]string{
		"config/staging/params.yaml": "where: staging\n", "config/staging/hugo.yaml": "buildDrafts: true\nbaseURL: https://wrong.test/\n",
		"content/draft.md": "---\ntitle: Draft\ndraft: true\n---\n",
		"layouts/all.html": "{{ .Site.Params.where }} {{ .Permalink }}",
	})
	f.stages()
	if got := f.pushed("a/index.html"); !strings.Contains(got, "staging https://staging.x.test/a/") {
		t.Error(got)
	}
	if strings.Contains(f.onStaging("ls-tree", "-r", "--name-only", "main"), "draft/") {
		t.Error("a draft is there")
	}
}

func TestStagingLeavesOutWhatPublishDoes(t *testing.T) {
	f := newStaging(t, "", nil)
	f.save("content/a.md", "---\ntitle: A2\n---\n")
	f.Write("content/a.md", "---\ntitle: A3\n---\n")
	p := f.stages()
	if len(p.LeftOut) != 1 || !strings.Contains(p.Message, "was left out: content/a.md") {
		t.Errorf("%+v", p)
	}
}

func TestStagingAddresses(t *testing.T) {
	for text, want := range map[string]bool{"https://s.x.test": true, "https://S.x.test:8443/": true, "http://s.x.test": false, "https://": false, "https://s.x.test/a": false,
		"https://a:b@s.x.test": false, "https://s.x.test/?a": false, "https://s.x.test/#a": false, "s.x.test": false, "": false, "javascript:alert(1)": false} {
		_, err := StagingURL(text)
		if (err == nil) != want {
			t.Errorf("%q: %v", text, err)
		}
	}
	for text, want := range map[string]bool{"git@github.com:ann/staging.git": true, "https://github.com/ann/staging": true, "ssh://git@host.test:2222/ann/staging.git": true,
		"/srv/staging.git": true, "file:///srv/staging.git": true, "host.test:staging": true,
		"": false, "-uwhoami": false, "--upload-pack=x": false, "ext::sh -c x": false, "fd::3": false, "https://token@github.com/ann/x": false, "https://a:b@github.com/ann/x": false,
		"http://github.com/ann/x": false, "git://github.com/ann/x": false, "ssh://-oProxyCommand=x/y": false, "-oProxyCommand=x:y": false, "git@-oProxyCommand=x:y": false,
		"https://github.com/": false, "staging": false, "../staging.git": false, "a\nb:c": false, "https://": false} {
		err := CheckStagingRepository(text)
		if (err == nil) != want {
			t.Errorf("%q: %v", text, err)
		}
	}
	for _, other := range []string{"git@github.com:Ann/Site.git", "ssh://git@github.com/ann/site", "https://user@github.com/ann/site.git/", "https://github.com:443/ann/site"} {
		if !sameRepository("https://github.com/ann/site", other) {
			t.Errorf("%s is another", other)
		}
	}
	if sameRepository("https://github.com/ann/site", "https://github.com/ann/site-staging") {
		t.Error("two are one")
	}
}

func TestAllowedTransports(t *testing.T) {
	for _, test := range []struct {
		allowed string
		limited bool
		want    string
	}{{"", false, transports}, {"", true, ""}, {"file", true, "file"}, {"ext:https:git", true, "https"}} {
		if got := allowedTransports(test.allowed, test.limited); got != test.want {
			t.Errorf("%+v: %q", test, got)
		}
	}
}

func TestDressPage(t *testing.T) {
	const b = "[B]"
	const tags = noindexTag + styleTag
	for in, want := range map[string]string{
		"<!doctype html><html lang=en><head><meta charset=utf-8><title>A</title></head><body>x</body></html>":         "<!doctype html><html lang=en><head>" + tags + "<meta charset=utf-8><title>A</title></head><body>[B]x</body></html>",
		"<!doctype html><title>A <b> &lt;p></title><style>p{}</style><script>if (a<b) '<p>'</script><p>x":             "<!doctype html>" + tags + "<title>A <b> &lt;p></title><style>p{}</style><script>if (a<b) '<p>'</script>[B]<p>x",
		"<!DOCTYPE html>\n<html>\n<!-- <body> -->\n<head>\n<noscript><link rel=x></noscript>\n</head>\n<header>x":     "<!DOCTYPE html>\n<html>\n<!-- <body> -->\n<head>" + tags + "\n<noscript><link rel=x></noscript>\n</head>\n[B]<header>x",
		`<!doctype html><html><head><title>/a/</title><meta http-equiv="refresh" content="0; url=/a/"></head></html>`: `<!doctype html><html><head>` + noindexTag + `<title>/a/</title><meta http-equiv="refresh" content="0; url=/a/"></head></html>`,
		"<li>a part of a page</li>":                noindexTag + "<li>a part of a page</li>",
		"<?xml version=\"1.0\"?><rss></rss>":       "<?xml version=\"1.0\"?><rss></rss>",
		"<html><body>x<template><body></template>": "<html>" + tags + "<body>[B]x<template><body></template>",
		"": noindexTag,
	} {
		if got := string(dressPage([]byte(in), b)); got != want {
			t.Errorf("%s\n got %s\nwant %s", in, got, want)
		}
	}
	if got := bannerFor("<x>.test"); !strings.Contains(got, "&lt;x&gt;.test") {
		t.Error(got)
	}
}

func TestStagingIsSeen(t *testing.T) {
	f := newStaging(t, "", nil)
	var host lookHost
	host.answer = func(at string) string {
		mark, _, _ := strings.Cut(strings.TrimPrefix(at, "https://staging.x.test/"+stagingMark+"?"), "&")
		return mark
	}
	f.site.StagingBrowser = host.client()
	f.waits = []time.Duration{time.Millisecond, time.Millisecond}
	p := f.stages()
	f.looking.Wait()
	p, _ = f.Find(p.ID)
	if !p.Live || p.LiveCheck != LiveSeen || !strings.HasSuffix(p.Message, "The staging site shows it now.") {
		t.Errorf("%+v", p)
	}
	host.answer = func(string) string { return "nothing yet" }
	f.save("content/a.md", "---\ntitle: A2\n---\n")
	p = f.stages()
	f.looking.Wait()
	if p, _ = f.Find(p.ID); p.State != Done || p.Live || p.LiveCheck != LiveUnconfirmed {
		t.Errorf("%+v", p)
	}
}

func (f *stagingFixture) allSettings(context.Context) (engine.Settings, error) {
	return engine.Settings{Publish: f.settings, Staging: f.staging, LiveURLs: f.liveURLs}, nil
}

// lookHost stands in for the staging site.
type lookHost struct {
	answer func(at string) string
	// code is 200 if it is 0.
	code   int
	server string
}

// RoundTrip implements http.RoundTripper.
func (h *lookHost) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: cmp.Or(h.code, http.StatusOK), Header: http.Header{"Server": {h.server}}, Body: io.NopCloser(strings.NewReader(h.answer(r.URL.String()))), Request: r}, nil
}

func (h *lookHost) client() *http.Client { return &http.Client{Transport: h} }

// fakeNames stands in for DNS.
type fakeNames struct {
	cname string
	ip    string
}

func (n fakeNames) LookupCNAME(context.Context, string) (string, error) { return n.cname, nil }

func (n fakeNames) LookupNetIP(context.Context, string, string) (found []netip.Addr, err error) {
	if n.ip == "" {
		return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
	}
	return []netip.Addr{netip.MustParseAddr(n.ip)}, nil
}

func TestCheckStaging(t *testing.T) {
	f := newStaging(t, "", nil)
	var host lookHost
	f.site.StagingBrowser, f.names = host.client(), fakeNames{}
	f.waits = nil
	check := func(want ...Result) (steps []SetupStep) {
		t.Helper()
		before := f.Git("--no-optional-locks", "status", "--porcelain") + f.Git("ls-remote", f.stagingHost)
		steps, err := f.CheckStaging(t.Context())
		if err != nil || len(steps) != 4 {
			t.Fatalf("%+v, %v", steps, err)
		}
		for i, step := range steps {
			if step.Result != want[i] || step.Message == "" || step.Step != []string{"repository", "pages", "dns", "url"}[i] {
				t.Errorf("%+v, want %s", step, want[i])
			}
		}
		if f.Git("--no-optional-locks", "status", "--porcelain")+f.Git("ls-remote", f.stagingHost) != before {
			t.Error("looking changed something")
		}
		return steps
	}
	host.answer = func(string) string { return "a parked domain" }
	check(OK, Unknown, Failing, Failing)
	f.stages()
	mark := f.pushed(stagingMark)
	f.names = fakeNames{cname: "ann.github.io.", ip: "185.199.108.153"}
	host.code, host.server = http.StatusNotFound, "GitHub.com"
	check(OK, Failing, OK, Failing)
	host.code = 0
	host.answer = func(string) string { return mark + "\n" }
	check(OK, OK, OK, OK)
	host.answer = func(string) string { return strings.Repeat("a", 40) }
	if steps := check(OK, OK, OK, OK); !strings.Contains(steps[3].Message, "earlier version") {
		t.Errorf("%+v", steps[3])
	}
	f.names = fakeNames{cname: "x.cdn.test.", ip: "192.0.2.1"}
	check(OK, OK, Unknown, OK)
	f.site.StagingBrowser = nil
	check(OK, Unknown, Unknown, Unknown)
	f.staging.Repository = f.host
	check(Failing, Unknown, Unknown, Unknown)
	f.staging = engine.StagingSettings{}
	check(Failing, Unknown, Unknown, Unknown)
}

func TestStagingNeedsConfirmation(t *testing.T) {
	f := newStaging(t, "", nil)
	confirmed := "/another.git"
	f.site.Confirmed = func(repository string) (bool, error) { return repository == confirmed, nil }
	f.refuses(NotConfirmed, "confirmed on this computer")
	confirmed = f.stagingHost
	f.stages()
}

func TestLastStaging(t *testing.T) {
	f := newStaging(t, "", nil)
	last, err := f.LastStaging()
	if err != nil || last != nil {
		t.Errorf("before: %+v, %v", last, err)
	}
	p := f.stages()
	// Another run of Javert.
	last, err = NewDesk(f.site, f.log).LastStaging()
	if err != nil || last == nil || last.ID != p.ID || last.State != Done || !last.Finished.Equal(p.Finished) {
		t.Errorf("after: %+v, %v", last, err)
	}
}

// TestStagingTwiceWithFuturePage publishes a page with a future date twice. Its
// date is in the feed.
func TestStagingTwiceWithFuturePage(t *testing.T) {
	f := newStaging(t, "", map[string]string{
		"content/later.md": "---\ntitle: Later\ndate: 2099-01-01\n---\n",
		"content/both.md":  "---\ntitle: Both\ndate: 2099-01-01\ndraft: true\n---\n",
		"layouts/rss.xml":  `<rss>{{ range site.RegularPages }}<item>{{ .Title }} {{ .PublishDate }} {{ .Date }}</item>{{ end }}</rss>`,
	})
	f.stages("content/later.md", "content/both.md")
	feed := f.pushed("index.xml")
	if !strings.Contains(feed, "Later ") || !strings.Contains(feed, "2099-01-01") {
		t.Errorf("the feed has %s", feed)
	}
	time.Sleep(1100 * time.Millisecond)
	p := f.stages("content/later.md", "content/both.md")
	if got := f.onStaging("rev-list", "--count", "main"); got != "1" || !strings.Contains(p.Message, "nothing new") {
		t.Errorf("%s pushes, %s", got, p.Message)
	}
}
