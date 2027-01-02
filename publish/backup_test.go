package publish

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/hugoconf"
	"github.com/newclarity/javert/internal/testsites"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitefiles/localdir"
)

// backupFixture is a site with backups.
type backupFixture struct {
	*fixture
	*Backups
	agreed bool
}

func newBackup(t *testing.T, prefix string) (f *backupFixture) {
	t.Helper()
	f = &backupFixture{fixture: newFixture(t, prefix, map[string]string{prefix + "static/pic.png": "\x89PNG\r\n\x1a\n\x00", prefix + "data/x.json": "{}", ".gitattributes": "*.md text eol=crlf\n"})}
	f.Backups = f.another()
	return f
}

// another is the same site in another Javert, such as on another computer.
func (f *backupFixture) another() *Backups {
	return NewBackups(BackupSite{
		Dir: f.fixture.site.Dir, Work: dt.DirPath(filepath.Join(f.t.TempDir(), "backup")),
		Folders: func(context.Context) ([]sitefiles.Path, error) {
			return []sitefiles.Path{"content", "static", "data"}, nil
		},
		Changed: f.fixture.site.Changed, Alone: f.fixture.site.Alone,
		Agreed: func(string) (bool, error) { return f.agreed, nil },
	}, slog.New(slog.NewTextHandler(f.t.Output(), nil)))
}

// backUp runs a backup, and checks that the site's own repository stays as it is.
func (f *backupFixture) backUp(b *Backups) (s BackupState) {
	f.t.Helper()
	state := func() string {
		objects := ""
		err := filepath.WalkDir(filepath.Join(f.Dir, ".git"), func(name string, e os.DirEntry, err error) error {
			if err == nil && !e.IsDir() {
				info, infoErr := e.Info()
				objects += fmt.Sprintln(name, info.Size(), info.ModTime().UnixNano())
				err = infoErr
			}
			return err
		})
		if err != nil {
			f.t.Fatal(err)
		}
		return objects
	}
	before, branches := state(), f.Git("ls-remote", "--heads", "--tags", f.host)
	err := b.Run(f.t.Context())
	s, stateErr := b.State(f.t.Context())
	if stateErr != nil || s.LastAttempt == nil || (err == nil) != (s.LastAttempt.Failed == "") {
		f.t.Fatalf("%+v, %v, %v", s, err, stateErr)
	}
	if state() != before {
		f.t.Error("something changed in the site's .git")
	}
	if f.Git("ls-remote", "--heads", "--tags", f.host) != branches {
		f.t.Error("a branch or a tag on the remote changed")
	}
	return s
}

func (f *backupFixture) refs() []string {
	f.t.Helper()
	return strings.Fields(f.Git("--git-dir="+f.host, "for-each-ref", "--format=%(refname)", "refs/javert"))
}

func (f *backupFixture) snapshots(b *Backups) []Snapshot {
	f.t.Helper()
	list, total, err := b.List(f.t.Context(), 100, 0)
	if err != nil || total != len(list) {
		f.t.Fatalf("%d of %d, %v", len(list), total, err)
	}
	return list
}

func (f *backupFixture) onHost(args ...string) string {
	f.t.Helper()
	return f.Git(append([]string{"--git-dir=" + f.host}, args...)...)
}

func TestBackup(t *testing.T) {
	for _, prefix := range []string{"", "site/"} {
		t.Run("in "+prefix, func(t *testing.T) {
			f := newBackup(t, prefix)
			if s := f.backUp(f.Backups); len(f.refs()) > 0 || !strings.Contains(s.LastAttempt.Message, "nothing to back up") {
				t.Errorf("%v, %+v", f.refs(), s.LastAttempt)
			}
			f.save("content/a.md", "---\ntitle: A2\n---\n")
			f.save("layouts/all.html", "{{ .Title }}")
			f.Write(prefix+"content/new ü [1].md", "line\r\nline\n")
			f.Write(prefix+"static/pic.png", "\x89PNG\r\n\x1a\n\x00\xff")
			f.Write(prefix+"content/ignored.md", "x")
			f.Write(prefix+".env", "SECRET=1")
			f.Write(prefix+".javert/config.yaml", "publish_grace: 2h\n")
			f.Write(prefix+".javert/work/journal.json", "{}")
			f.Write(prefix+".javert/other.yaml", "x")
			f.Write("notes.txt", "Changed by hand.\n")
			f.save("content/b.md", "")
			f.Write(prefix+"data/committed.json", "[1]")
			f.Git("add", prefix+"data/committed.json")
			f.Git("commit", "-q", "-m", "Not pushed")
			f.Write(prefix+"content/c d.md", "staged")
			f.Git("add", prefix+"content/c d.md")

			s := f.backUp(f.Backups)
			if s.LastAttempt.Message != "Backed up." || s.Visibility != Private || s.Asks || s.Waiting || s.LastSuccess.IsZero() || s.Repository != f.host {
				t.Errorf("%+v, %+v", s, s.LastAttempt)
			}
			refs := f.refs()
			if len(refs) != 1 || refs[0] != backupRefs+s.ID {
				t.Fatalf("the remote has %q", refs)
			}
			want := "deleted.json\nfiles/.javert/config.yaml\nfiles/content/a.md\nfiles/content/c d.md\nfiles/content/new ü [1].md\nfiles/data/committed.json\nfiles/layouts/all.html\nfiles/static/pic.png"
			if got := f.onHost("-c", "core.quotePath=false", "ls-tree", "-r", "--name-only", refs[0]); got != want {
				t.Errorf("the snapshot has\n%s", got)
			}
			if got := f.onHost("show", refs[0]+":deleted.json"); got != `["content/b.md"]` {
				t.Errorf("deleted: %s", got)
			}
			if got := f.onHost("cat-file", "-s", refs[0]+":files/content/new ü [1].md"); got != "11" {
				t.Errorf("%s bytes", got)
			}
			if got := f.onHost("log", "--format=%an %ae %s %P", refs[0]); got != "Javert javert@javert.invalid Backup" {
				t.Errorf("the commit is %q", got)
			}
			if s = f.backUp(f.Backups); !strings.Contains(s.LastAttempt.Message, "nothing new") || len(f.snapshots(f.Backups)) != 1 {
				t.Errorf("the same again: %+v", s.LastAttempt)
			}
			f.save("content/a.md", "---\ntitle: A3\n---\n")
			f.backUp(f.Backups)
			if list := f.snapshots(f.Backups); len(list) != 2 || !list[0].Pushed || !list[1].Pushed || !list[0].Here || list[0].FilesTotal != 8 {
				t.Errorf("%+v", list)
			}
		})
	}
}

// TestBackupOfHiddenSettings checks that the user hears of it if Git ignores the
// site's settings.
func TestBackupOfHiddenSettings(t *testing.T) {
	for _, prefix := range []string{"", "site/"} {
		t.Run("in "+prefix, func(t *testing.T) {
			f := newBackup(t, prefix)
			f.Write(prefix+".gitignore", "/.javert/\n")
			if s := f.backUp(f.Backups); len(s.LeftOut) > 0 {
				t.Errorf("without settings: %+v", s.LeftOut)
			}
			f.Write(prefix+".javert/config.yaml", "publish_grace: 2h\n")
			s := f.backUp(f.Backups)
			if len(s.LeftOut) != 1 || s.LeftOut[0].Path != ".javert/config.yaml" || !strings.Contains(s.LeftOut[0].Reason, "change that to /.javert/work/") || len(f.refs()) > 0 {
				t.Errorf("hidden: %+v, %q", s.LeftOut, f.refs())
			}
			f.Write(prefix+".gitignore", "/.javert/work/\n")
			if s = f.backUp(f.Backups); len(s.LeftOut) > 0 || len(f.refs()) != 1 {
				t.Errorf("no longer hidden: %+v, %q", s.LeftOut, f.refs())
			}
		})
	}
}

func TestBackupFailsAndGoesOn(t *testing.T) {
	f := newBackup(t, "")
	f.save("content/a.md", "---\ntitle: A2\n---\n")
	err := os.Rename(f.host, f.host+".away")
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < 3; i++ {
		f.fails2(i)
	}
	err = os.Rename(f.host+".away", f.host)
	if err != nil {
		t.Fatal(err)
	}
	s := f.backUp(f.Backups)
	if s.Waiting || s.Failures != 0 || s.LastSuccess.IsZero() || len(f.refs()) != 1 {
		t.Errorf("%+v", s)
	}
}

func (f *backupFixture) fails2(failures int) {
	f.t.Helper()
	err := f.Run(f.t.Context())
	s, _ := f.State(f.t.Context())
	if err == nil || !s.Waiting || s.Failures != failures || s.LastAttempt.Failed != Unreachable || !s.LastSuccess.IsZero() || len(f.snapshots(f.Backups)) != 1 {
		f.t.Errorf("%+v, %+v, %v", s, s.LastAttempt, err)
	}
}

// gitHost stands in for the web address of a repository.
type gitHost struct {
	code   int
	header http.Header
	asked  []string
}

// RoundTrip implements http.RoundTripper.
func (h *gitHost) RoundTrip(r *http.Request) (*http.Response, error) {
	h.asked = append(h.asked, r.URL.String()+" "+r.Header.Get("Authorization"))
	if h.code == 0 {
		return nil, errors.New("no connection")
	}
	return &http.Response{StatusCode: h.code, Header: h.header, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
}

func TestVisibility(t *testing.T) {
	isGit := http.Header{"Content-Type": {"application/x-git-upload-pack-advertisement"}}
	signIn := http.Header{"Www-Authenticate": {`Basic realm="GitHub"`}}
	for _, test := range []struct {
		address string
		code    int
		header  http.Header
		want    Visibility
		asked   string
	}{
		{"git@github.com:ann/site.git", 200, isGit, Public, "https://github.com/ann/site.git/info/refs?service=git-upload-pack "},
		{"ssh://git@host.test:2222/ann/site", 401, signIn, Private, "https://host.test/ann/site.git/info/refs?service=git-upload-pack "},
		{"https://ann:secret@github.com/ann/site/", 200, isGit, Public, "https://github.com/ann/site.git/info/refs?service=git-upload-pack "},
		{"https://host.test:8443/site.git", 404, nil, Hidden, "https://host.test:8443/site.git/info/refs?service=git-upload-pack "},
		{"https://github.com/ann/site", 200, http.Header{"Content-Type": {"text/html"}}, Hidden, "https://github.com/ann/site.git/info/refs?service=git-upload-pack "},
		{"https://github.com/ann/site", 0, nil, Hidden, "https://github.com/ann/site.git/info/refs?service=git-upload-pack "},
		{"/srv/site.git", 0, nil, Private, ""},
		{"file:///srv/site.git", 0, nil, Private, ""},
		{"../site.git", 0, nil, Hidden, ""},
	} {
		host := &gitHost{code: test.code, header: test.header}
		got := visibilityOf(t.Context(), &http.Client{Transport: host}, test.address)
		if got != test.want || strings.Join(host.asked, ",") != test.asked {
			t.Errorf("%s: %s, asked %q", test.address, got, host.asked)
		}
	}
}

func TestBackupAsksAboutPublicRepository(t *testing.T) {
	f := newBackup(t, "")
	host := &gitHost{code: 200, header: http.Header{"Content-Type": {"application/x-git-upload-pack-advertisement"}}}
	f.Backups.site.Web = &http.Client{Transport: host}
	// Git goes to the folder, and Javert sees the address.
	f.Git("config", "url."+f.host+".insteadOf", "https://git.test/ann/site.git")
	f.Git("config", "url.https://git.test/ann/site.git.pushInsteadOf", "x:")
	f.Git("remote", "set-url", "origin", "https://git.test/ann/site.git")
	f.save("content/a.md", "---\ntitle: A2\n---\n")
	source, err := openRepo(t.Context(), "git", f.Dir, &output{})
	if err != nil {
		t.Fatal(err)
	}
	// An address that is rewritten is the one that counts.
	if got, _ := source.run(t.Context(), nil, "remote", "get-url", "--push", "--all", "origin"); got != f.host {
		t.Errorf("the address is %s", got)
	}
	f.Git("config", "--unset", "url."+f.host+".insteadOf")
	err = f.Run(t.Context())
	s, _ := f.State(t.Context())
	if err == nil || !s.Asks || s.Visibility != Public || s.Repository != "https://git.test/ann/site.git" || s.LastAttempt.Failed != NeedsConsent || !s.Waiting || len(f.refs()) > 0 {
		t.Errorf("%+v, %v", s, err)
	}
	host.code = 401
	host.header = http.Header{"Www-Authenticate": {"Basic"}}
	err = f.Run(t.Context())
	if s, _ = f.State(t.Context()); err == nil || s.Asks || s.Visibility != Private || s.LastAttempt.Failed == NeedsConsent {
		t.Errorf("private now: %+v, %v", s, err)
	}
	host.code, f.agreed = 404, true
	_ = f.Run(t.Context())
	if s, _ = f.State(t.Context()); s.Asks || s.Visibility != Hidden {
		t.Errorf("agreed: %+v", s)
	}
}

func TestBackupOfTwoComputers(t *testing.T) {
	f := newBackup(t, "")
	f.save("content/a.md", "---\ntitle: One\n---\n")
	f.backUp(f.Backups)
	other := f.another()
	f.save("content/a.md", "---\ntitle: Two\n---\n")
	f.backUp(other)
	if len(f.refs()) != 2 || len(f.snapshots(f.Backups)) != 1 {
		t.Errorf("%q", f.refs())
	}
	err := f.Fetch(t.Context())
	list := f.snapshots(f.Backups)
	if err != nil || len(list) != 2 || list[0].Computer == list[1].Computer || list[0].Here == list[1].Here || !list[0].Pushed {
		t.Errorf("%+v, %v", list, err)
	}

	// A copy of the folder has the same name.
	twin := f.another()
	err = os.CopyFS(string(twin.site.Work), os.DirFS(string(f.Backups.site.Work)))
	if err != nil {
		t.Fatal(err)
	}
	f.save("content/a.md", "---\ntitle: Three\n---\n")
	f.backUp(f.Backups)
	f.save("content/a.md", "---\ntitle: Four\n---\n")
	s := f.backUp(twin)
	if s.LastAttempt.Failed != "" || len(f.refs()) != 3 || !slices.Contains(f.refs(), backupRefs+s.ID) {
		t.Errorf("%+v, %q", s, f.refs())
	}
}

func TestRestore(t *testing.T) {
	f := newBackup(t, "")
	f.save("content/a.md", "---\ntitle: Backed Up\n---\n")
	f.save("content/new.md", "new")
	f.save("content/b.md", "")
	f.Write("static/pic.png", "\x89PNG\r\n\x1a\n\x00\xff")
	f.backUp(f.Backups)
	id := f.snapshots(f.Backups)[0].ID
	f.save("content/a.md", "---\ntitle: Later\n---\n")
	f.save("content/new.md", "")
	f.save("content/b.md", "back")
	s, files, err := f.Backups.Find(t.Context(), id)
	got := ""
	versions := map[sitefiles.Path]sitefiles.Version{}
	for _, file := range files {
		got += fmt.Sprintln(file.Path, file.Action)
		versions[file.Path] = file.Version
	}
	if err != nil || s.ID != id || got != "content/a.md change\ncontent/b.md delete\ncontent/new.md create\nstatic/pic.png none\n" {
		t.Errorf("%+v, %v\n%s", s, err, got)
	}
	now, then, err := f.File(t.Context(), id, "content/a.md")
	if err != nil || *now.Text != "---\ntitle: Later\n---\n" || *then.Text != "---\ntitle: Backed Up\n---\n" {
		t.Errorf("%+v, %+v, %v", now, then, err)
	}
	now, then, err = f.File(t.Context(), id, "static/pic.png")
	if err != nil || now.Text != nil || then.Type != "image/png" || then.Size != 10 {
		t.Errorf("%+v, %+v, %v", now, then, err)
	}
	for _, bad := range [][2]string{{id, "content/none.md"}, {id, "../x"}, {strings.Repeat("a", 40), "content/a.md"}, {"HEAD", "content/a.md"}, {"--all", "content/a.md"}} {
		_, _, err = f.File(t.Context(), bad[0], bad[1])
		if !errors.Is(err, ErrNoSnapshot) {
			t.Errorf("%q: %v", bad, err)
		}
	}

	var edits []sitefiles.Edit
	save := func(all []sitefiles.Edit) error { edits = all; return nil }
	_, err = f.Restore(t.Context(), id, []Pick{{"content/a.md", "old"}}, save)
	if !errors.Is(err, sitefiles.ErrFileChanged) || edits != nil {
		t.Errorf("another version: %v", err)
	}
	picks := []Pick{{"content/a.md", versions["content/a.md"]}, {"content/new.md", ""}, {"content/b.md", versions["content/b.md"]}, {"static/pic.png", versions["static/pic.png"]}}
	safety, err := f.Restore(t.Context(), id, picks, save)
	if err != nil || len(edits) != 3 || string(edits[0].After.Data) != "---\ntitle: Backed Up\n---\n" || string(edits[0].Before.Data) != "---\ntitle: Later\n---\n" || edits[2].After.Exists {
		t.Errorf("%+v, %v", edits, err)
	}
	_, then, err = f.File(t.Context(), safety, "content/a.md")
	if err != nil || *then.Text != "---\ntitle: Later\n---\n" || safety == id {
		t.Errorf("before the restore: %+v, %v", then, err)
	}
}

func TestEraseFromBackups(t *testing.T) {
	f := newBackup(t, "")
	secret := "a text that has to go"
	f.save("content/a.md", "---\ntitle: One\n---\n")
	f.backUp(f.Backups)
	f.save("content/gone.md", secret)
	f.backUp(f.Backups)
	f.save("content/a.md", "---\ntitle: Two\n---\n")
	f.backUp(f.Backups)
	other := f.another()
	f.backUp(other)
	before := f.refs()
	f.Git("push", "-q", f.host, "HEAD:refs/javert/other/thing", "HEAD:refs/heads/side")
	wanted := func(file string) bool { return file == "content/gone.md" }
	f.save("content/gone.md", "")

	found, err := f.Backups.Erase(t.Context(), wanted)
	if err != nil || found != 2 {
		t.Fatalf("%d, %v", found, err)
	}
	after := f.refs()
	if len(after) != 3 || slices.Contains(after, before[0]) || slices.Contains(after, before[1]) || !slices.Contains(after, "refs/javert/other/thing") {
		t.Errorf("from %q to %q", before, after)
	}
	for _, ref := range after {
		if text := f.onHost("log", "-p", ref); strings.Contains(text, secret) || strings.Contains(text, "gone.md") {
			t.Errorf("%s still has it: %s", ref, text)
		}
	}
	list := f.snapshots(f.Backups)
	if len(list) != 3 {
		t.Errorf("%d snapshots are left: %+v", len(list), list)
	}
	if out := f.Git("--git-dir="+f.Backups.storeDir(), "cat-file", "--batch-all-objects", "--batch"); strings.Contains(out, secret) {
		t.Error("the store still has it")
	}
	// The other computer begins anew, and does not bring it back.
	f.save("content/a.md", "---\ntitle: Three\n---\n")
	s := f.backUp(other)
	if s.LastAttempt.Failed != "" || strings.Contains(f.onHost("log", "-p", backupRefs+s.ID), secret) || len(f.snapshots(other)) != 1 {
		t.Errorf("%+v", s)
	}
	if out := f.Git("--git-dir="+other.storeDir(), "cat-file", "--batch-all-objects", "--batch"); strings.Contains(out, secret) {
		t.Error("the other store still has it")
	}
	// This one goes on.
	s = f.backUp(f.Backups)
	if s.LastAttempt.Message != "Backed up." {
		t.Errorf("%+v", s.LastAttempt)
	}
	if found, err = f.Backups.Erase(t.Context(), wanted); err != nil || found != 0 {
		t.Errorf("again: %d, %v", found, err)
	}
}

func TestEraseFails(t *testing.T) {
	f := newBackup(t, "")
	f.save("content/gone.md", "x")
	f.backUp(f.Backups)
	before := f.refs()
	wanted := func(file string) bool { return file == "content/gone.md" }
	// The host takes nothing.
	hook := filepath.Join(f.host, "hooks", "pre-receive")
	err := errors.Join(os.MkdirAll(filepath.Dir(hook), 0o700), os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o700))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Backups.Erase(t.Context(), wanted)
	if !errors.Is(err, ErrStillInBackups) || !slices.Equal(f.refs(), before) || len(f.snapshots(f.Backups)) != 1 {
		t.Errorf("%v, %q", err, f.refs())
	}
	err = os.Remove(hook)
	if err != nil {
		t.Fatal(err)
	}
	source, remote, err := f.Backups.openSource(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	changed, err := f.Backups.deleteRef(t.Context(), source, remote, before[0], strings.Repeat("a", 40))
	if err != nil || !changed || !slices.Equal(f.refs(), before) {
		t.Errorf("a ref that changed: %v, %v, %q", changed, err, f.refs())
	}
	for _, ref := range []string{"refs/heads/main", "refs/javert/other/thing", backupRefs + "../heads/main", backupRefs} {
		_, err = f.Backups.deleteRef(t.Context(), source, remote, ref, f.Git("rev-parse", "HEAD"))
		if !errors.Is(err, ErrNotBackup) {
			t.Errorf("%s: %v", ref, err)
		}
	}
}

func TestBackupUnavailable(t *testing.T) {
	f := newBackup(t, "")
	f.Git("remote", "remove", "origin")
	err := f.Run(t.Context())
	s, _ := f.State(t.Context())
	if err == nil || !strings.Contains(s.Unavailable, "no remote") {
		t.Errorf("%+v, %v", s, err)
	}
	err = f.Turn(t.Context(), false)
	if s, _ = f.State(t.Context()); err != nil || !s.Off {
		t.Errorf("%+v, %v", s, err)
	}
}

// TestPublishAsksAboutPublicSource publishes to a repository that others can read.
func TestPublishAsksAboutPublicSource(t *testing.T) {
	f := newFixture(t, "", nil)
	f.site.look = func(string) Visibility { return Public }
	var agreed []string
	f.site.SourceAgreed = func(repository string) (bool, error) { return slices.Contains(agreed, repository), nil }
	f.site.AgreeSource = func(repository string) error { agreed = append(agreed, repository); return nil }
	// There is nothing to push, so nothing to ask.
	f.succeeds(Confirmation{})
	f.save("content/a.md", "---\ntitle: A2\n---\n")
	q := f.asks(Confirmation{})
	if q.PublicSource == nil || q.PublicSource.Repository != f.host || q.PublicSource.Visibility != Public || !strings.Contains(q.PublicSource.Message, "We recommend a private repository for the source") {
		t.Errorf("%+v", q.PublicSource)
	}
	if len(agreed) > 0 {
		t.Error("that was taken for a yes")
	}
	f.succeeds(Confirmation{PublicSource: true})
	f.save("content/a.md", "---\ntitle: A3\n---\n")
	f.succeeds(Confirmation{})
	if fmt.Sprint(agreed) != "["+f.host+"]" {
		t.Errorf("agreed to %q", agreed)
	}
}

// TestSitesBackup backs up a few changes in a copy of each real site.
func TestSitesBackup(t *testing.T) {
	for i, site := range testsites.All(t) {
		t.Run(fmt.Sprintf("site-%d", i+1), func(t *testing.T) {
			repo, dir, host := copyOf(t, site)
			store, err := localdir.Open(dt.DirPath(dir))
			if err != nil {
				t.Fatal(err)
			}
			config, err := hugoconf.Load(t.Context(), store, hugoconf.Production)
			if err != nil {
				t.Fatal(err)
			}
			root := string(config.Roots[0].Source)
			err = os.WriteFile(filepath.Join(dir, root, "javert-test.md"), []byte("new"), 0o600)
			if err != nil {
				t.Fatal(err)
			}
			b := NewBackups(BackupSite{Dir: dt.DirPath(dir), Work: dt.DirPath(filepath.Join(t.TempDir(), "backup")),
				Folders: func(context.Context) ([]sitefiles.Path, error) { return []sitefiles.Path{config.Roots[0].Source}, nil },
				Changed: func(context.Context) (map[sitefiles.Path]sitefiles.Content, error) { return nil, nil },
				Alone:   func(_ context.Context, do func() error) error { return do() },
				Agreed:  func(string) (bool, error) { return false, nil },
			}, slog.New(slog.NewTextHandler(t.Output(), nil)))
			started := time.Now()
			err = b.Run(t.Context())
			first := time.Since(started)
			list, total, listErr := b.List(t.Context(), 10, 0)
			if err != nil || listErr != nil || total != 1 || list[0].FilesTotal != 1 || !list[0].Pushed {
				t.Fatalf("%+v, %v, %v", list, err, listErr)
			}
			if got := repo.Git("--git-dir="+host, "ls-tree", "-r", "--name-only", backupRefs+list[0].Computer); got != snapshotFiles+root+"/javert-test.md" {
				t.Errorf("backed up %s", got)
			}
			started = time.Now()
			err = b.Run(t.Context())
			if err != nil {
				t.Error(err)
			}
			t.Logf("a backup in %v, and nothing new in %v", first.Round(time.Millisecond), time.Since(started).Round(time.Millisecond))
		})
	}
}
