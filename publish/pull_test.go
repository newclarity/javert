package publish

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/newclarity/javert/internal/testgit"
)

// elsewhere is another computer with the same repository.
type elsewhere struct {
	testgit.Repo
}

func (f *fixture) elsewhere() (e elsewhere) {
	f.t.Helper()
	e.Repo = testgit.Clone(f.t, f.host)
	e.Git("remote", "add", "origin", f.host)
	return e
}

func (e elsewhere) push(branch string) (commit string) {
	e.Commit(time.Minute)
	e.Git("push", "-q", "origin", "HEAD:"+branch)
	return e.Git("rev-parse", "HEAD")
}

func (f *fixture) look() (n Newer) {
	f.t.Helper()
	state := func() string {
		return f.Git("rev-parse", "HEAD") + f.Git("for-each-ref", "refs/heads") + f.Git("--no-optional-locks", "status", "--porcelain")
	}
	before := state()
	n, err := f.CheckRemote(f.t.Context())
	if err != nil || state() != before {
		f.t.Fatalf("%+v, %v", n, err)
	}
	return n
}

func (f *fixture) pull(to string) error {
	_, err := f.Pull(f.t.Context(), to, func(do func() error) error { return do() })
	return err
}

// wantRefused checks that a pull fails and that nothing changed.
func (f *fixture) wantRefused(to string, reason Reason) {
	f.t.Helper()
	var refused *Refused

	before := f.Git("rev-parse", "HEAD") + f.Git("status", "--porcelain", "--ignored") + f.Git("stash", "list")
	err := f.pull(to)
	if !errors.As(err, &refused) || refused.Reason != reason {
		f.t.Errorf("%v, want %s", err, reason)
	}
	if f.Git("rev-parse", "HEAD")+f.Git("status", "--porcelain", "--ignored")+f.Git("stash", "list") != before {
		f.t.Error("something changed")
	}
}

func TestPull(t *testing.T) {
	for _, prefix := range []string{"", "site/"} {
		t.Run("in "+prefix, func(t *testing.T) {
			f := newFixture(t, prefix, map[string]string{prefix + ".javert/config.yaml": "publish_grace: 2h\nignore: [x]\n"})
			if n := f.look(); n.State != UpToDate || n.Branch != "main" || n.Remote != "origin" || len(n.Commits)+len(n.Files) > 0 {
				t.Errorf("%+v", n)
			}
			other := f.elsewhere()
			other.Write(prefix+"content/a.md", "---\ntitle: Theirs\n---\n")
			other.Write(prefix+"content/new/index.md", "---\ntitle: New\n---\n")
			other.Write("notes.txt", "Other notes.\n")
			other.Write(prefix+".javert/config.yaml", "publish: {check: 'true'}\nignore: [x]\n")
			other.Git("rm", "-q", prefix+"content/b.md")
			to := other.push("main")
			// Changed, but not in the way.
			f.save("content/c d.md", "---\ntitle: Mine\n---\n")
			n := f.look()
			up := strings.Repeat("../", strings.Count(prefix, "/"))
			if want := []string{"content/a.md", "content/b.md", "content/new/index.md", ".javert/config.yaml", up + "notes.txt"}; n.State != BehindRemote || n.To != to ||
				n.CommitsTotal != 1 || n.Commits[0].ID != to || n.FilesTotal != 5 || !sameSet(n.Files, want) {
				t.Errorf("%+v", n)
			}
			if fmt.Sprint(n.SettingsChanged) != "[publish publish_grace]" || !strings.Contains(n.Message, "commands that run on this computer") {
				t.Errorf("settings %q: %s", n.SettingsChanged, n.Message)
			}
			// Publish says the same.
			p := f.fails(Behind, "Pull them")
			if p.Newer == nil || p.Newer.To != to || p.Newer.State != BehindRemote {
				t.Errorf("in the publication: %+v", p.Newer)
			}
			f.wantRefused("0123", RemoteChanged)
			err := f.pull(to)
			if err != nil || f.Git("rev-parse", "HEAD") != to || f.Git("status", "--porcelain") != `M "`+prefix+`content/c d.md"` {
				t.Errorf("%v, at %s, %s", err, f.Git("rev-parse", "HEAD"), f.Git("status", "--porcelain"))
			}
			if n = f.look(); n.State != UpToDate || f.pull(to) != nil {
				t.Errorf("after: %+v", n)
			}
		})
	}
}

func sameSet(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

func TestPullOverwritesNothing(t *testing.T) {
	for name, test := range map[string]struct {
		here  func(f *fixture)
		there func(e elsewhere)
		file  string
	}{
		"changed":         {func(f *fixture) { f.Write("content/a.md", "mine") }, func(e elsewhere) { e.Write("content/a.md", "theirs") }, "content/a.md"},
		"staged":          {func(f *fixture) { f.Write("content/a.md", "mine"); f.Git("add", "-A") }, func(e elsewhere) { e.Write("content/a.md", "theirs") }, "content/a.md"},
		"changed, gone":   {func(f *fixture) { f.Write("content/a.md", "mine") }, func(e elsewhere) { e.Git("rm", "-q", "content/a.md") }, "content/a.md"},
		"deleted":         {func(f *fixture) { f.Git("rm", "-q", "--cached", "content/a.md") }, func(e elsewhere) { e.Write("content/a.md", "theirs") }, "content/a.md"},
		"new":             {func(f *fixture) { f.Write("content/n.md", "mine") }, func(e elsewhere) { e.Write("content/n.md", "theirs") }, "content/n.md"},
		"ignored":         {func(f *fixture) { f.Write("ignored.md", "mine") }, func(e elsewhere) { e.Write("ignored.md", "theirs"); e.Git("add", "-f", "ignored.md") }, "ignored.md"},
		"ignored folder":  {func(f *fixture) { f.Write("ignored/x.md", "mine") }, func(e elsewhere) { e.Write("ignored", "theirs"); e.Git("add", "-f", "ignored") }, "ignored/x.md"},
		"file for folder": {func(f *fixture) { f.Write("ignored", "mine") }, func(e elsewhere) { e.Write("ignored/x.md", "theirs"); e.Git("add", "-f", "ignored/x.md") }, "ignored"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "", nil)
			// Such a user would get the changes put aside without being asked.
			f.Git("config", "merge.autoStash", "true")
			f.Git("config", "rebase.autoStash", "true")
			e := f.elsewhere()
			test.there(e)
			to := e.push("main")
			test.here(f)
			n := f.look()
			if n.State != Blocked || fmt.Sprint(n.InTheWay) != "["+test.file+"]" || !strings.Contains(n.Message, "Commit them or move them away") {
				t.Errorf("%+v", n)
			}
			f.wantRefused(to, LocalChanges)
			data, err := os.ReadFile(filepath.Join(f.Dir, test.file))
			if err != nil || string(data) != "mine" && name != "deleted" {
				t.Errorf("%q, %v", data, err)
			}
			// It is looked at again right before the files change.
			err = (&repo{git: "git", root: f.Dir, dir: filepath.Join(f.Dir, ".git")}).forward(t.Context(), &Newer{State: BehindRemote, Branch: "main", Remote: "origin", To: to})
			if err == nil {
				t.Error("pulled all the same")
			}
		})
	}
}

func TestPullStops(t *testing.T) {
	t.Run("diverged", func(t *testing.T) {
		f := newFixture(t, "", nil)
		e := f.elsewhere()
		e.Write("theirs.md", "x")
		to := e.push("main")
		f.Write("mine.md", "x")
		f.Commit(time.Minute)
		if n := f.look(); n.State != DivergedFromRemote || n.CommitsTotal != 1 || !strings.Contains(n.Message, "merged") {
			t.Errorf("%+v", n)
		}
		f.wantRefused(to, Diverged)
	})
	t.Run("ahead", func(t *testing.T) {
		f := newFixture(t, "", nil)
		f.Write("mine.md", "x")
		f.Commit(time.Minute)
		if n := f.look(); n.State != UpToDate {
			t.Errorf("%+v", n)
		}
	})
	t.Run("new capitals", func(t *testing.T) {
		f := newFixture(t, "", nil)
		e := f.elsewhere()
		e.Git("mv", "content/a.md", "content/A.md")
		to := e.push("main")
		if n := f.look(); n.State != BehindRemote {
			t.Errorf("%+v", n)
		}
		if err := f.pull(to); err != nil || f.Git("status", "--porcelain") != "" {
			t.Errorf("%v, %s", err, f.Git("status", "--porcelain"))
		}
	})
	for name, prepare := range map[string]func(f *fixture){
		"no remote":   func(f *fixture) { f.Git("remote", "remove", "origin") },
		"no branch":   func(f *fixture) { f.Git("checkout", "-q", "--detach") },
		"only here":   func(f *fixture) { f.Git("checkout", "-q", "-b", "draft-x") },
		"unreachable": func(f *fixture) { f.Git("remote", "set-url", "origin", "/nowhere/at/all.git") },
		"no password": func(f *fixture) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
				w.WriteHeader(http.StatusUnauthorized)
			}))
			f.t.Cleanup(server.Close)
			program := filepath.Join(f.t.TempDir(), "ask")
			err := os.WriteFile(program, []byte("#!/bin/sh\ntouch '"+filepath.Join(f.Dir, "asked")+"'\necho x\n"), 0o700)
			if err != nil {
				f.t.Fatal(err)
			}
			f.Git("config", "core.askPass", program)
			f.Git("remote", "set-url", "origin", server.URL+"/x.git")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "", nil)
			prepare(f)
			if n := f.look(); n.State != AheadUnknown || n.Message == "" {
				t.Errorf("%+v", n)
			}
			if _, err := os.Stat(filepath.Join(f.Dir, "asked")); err == nil {
				t.Error("a program asked for a password")
			}
		})
	}
}
