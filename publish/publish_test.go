package publish

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/internal/testgit"
	"github.com/newclarity/javert/sitecheck"
	"github.com/newclarity/javert/sitefiles"
)

// TestMain keeps the user's own Git settings out of the tests.
func TestMain(m *testing.M) {
	for name, value := range map[string]string{"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1"} {
		err := os.Setenv(name, value)
		if err != nil {
			panic(err)
		}
	}
	os.Exit(m.Run())
}

const deployFromMain = `name: Site
on:
  push: {branches: [main]}
jobs:
  build: {steps: [{run: hugo}]}
  online: {steps: [{uses: actions/deploy-pages@v4}]}
`

// fixture is a site in a repository, with a bare one in place of the host.
type fixture struct {
	*Desk
	testgit.Repo
	t    *testing.T
	host string
	// changed is what Javert changed, by path from the site's root.
	changed  map[sitefiles.Path]sitefiles.Content
	settings engine.PublishSettings
	history  engine.Publications
	// prefix is the site's folder in the repository.
	prefix string
}

func newFixture(t *testing.T, prefix string, more map[string]string) (f *fixture) {
	t.Helper()
	t.Parallel()
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
	f = &fixture{t: t, host: filepath.Join(t.TempDir(), "host.git"), changed: map[sitefiles.Path]sitefiles.Content{}, prefix: prefix}
	f.Repo = testgit.New(t, t.TempDir())
	files := map[string]string{
		prefix + "hugo.yaml":         "baseURL: https://x.test/sub/\n",
		prefix + "layouts/all.html":  "{{ .Title }}|{{ .Content }}",
		prefix + "content/a.md":      "---\ntitle: A\n---\n",
		prefix + "content/b.md":      "---\ntitle: B\n---\n",
		prefix + "content/c d.md":    "---\ntitle: C\n---\n",
		prefix + ".gitignore":        "/public/\n/.javert/\nignored*\n",
		"notes.txt":                  "Notes.\n",
		".github/workflows/site.yml": deployFromMain,
	}
	for name, text := range more {
		files[name] = text
	}
	for name, text := range files {
		if text != "" {
			f.Write(name, text)
		}
	}
	f.Commit(time.Hour)
	f.Git("init", "-q", "--bare", "-b", "main", f.host)
	f.Git("remote", "add", "origin", f.host)
	f.Git("push", "-q", "-u", "origin", "main")
	f.Desk = NewDesk(Site{
		Dir: dt.DirPath(filepath.Join(f.Dir, prefix)), Work: dt.DirPath(filepath.Join(t.TempDir(), "work")),
		Settings:  func(context.Context) (engine.Settings, error) { return engine.Settings{Publish: f.settings}, nil },
		Changed:   func(context.Context) (map[sitefiles.Path]sitefiles.Content, error) { return f.changed, nil },
		Published: func(context.Context) (engine.Publications, error) { return f.history, nil },
		Alone:     func(_ context.Context, do func() error) error { return do() },
	}, slog.New(slog.DiscardHandler))
	t.Cleanup(f.Desk.Close)
	return f
}

// save changes a file as Javert does. "" deletes it.
func (f *fixture) save(name, text string) {
	f.t.Helper()
	if text == "" {
		err := os.Remove(filepath.Join(f.Dir, f.prefix, name))
		if err != nil {
			f.t.Fatal(err)
		}
		f.changed[sitefiles.Path(name)] = sitefiles.Content{}
		return
	}
	f.Write(f.prefix+name, text)
	f.changed[sitefiles.Path(name)] = sitefiles.FileContent([]byte(text))
}

// publish publishes, and waits for the end.
func (f *fixture) publish(agreed Confirmation) (p Publication, err error) {
	f.t.Helper()
	p, err = f.Start(f.t.Context(), agreed)
	if err != nil {
		return p, err
	}
	f.Wait()
	found, ok := f.Find(p.ID)
	if !ok {
		f.t.Fatal("the publication is not there")
	}
	if found.State == Running || found.Finished.IsZero() || found.Live {
		f.t.Errorf("at the end: %+v", found)
	}
	left, err := filepath.Glob(filepath.Join(f.Dir, f.prefix, "public"))
	if err != nil || len(left) > 0 {
		f.t.Errorf("left in the site: %v, %v", left, err)
	}
	return found, nil
}

func (f *fixture) succeeds(agreed Confirmation) (p Publication) {
	f.t.Helper()
	p, err := f.publish(agreed)
	if err != nil || p.State != Done || p.Reason != "" {
		f.t.Fatalf("%+v, %v", p, err)
	}
	return p
}

// fails checks that nothing reached the host.
func (f *fixture) fails(reason Reason, message string) (p Publication) {
	f.t.Helper()
	before := f.online("main")
	p, err := f.publish(Confirmation{})
	if err != nil || p.State != Failure || p.Reason != reason || !strings.Contains(p.Message, message) {
		f.t.Fatalf("%+v, %v; want %s, %q", p, err, reason, message)
	}
	if f.online("main") != before {
		f.t.Error("something was published")
	}
	return p
}

// asks checks that the user has to agree, and that nothing happened yet.
func (f *fixture) asks(agreed Confirmation) (q *Question) {
	f.t.Helper()
	online, head, status := f.online("main"), f.Git("rev-parse", "HEAD"), f.Git("status", "--porcelain")
	p, err := f.publish(agreed)
	if !errors.As(err, &q) {
		f.t.Fatalf("no question: %+v, %v", p, err)
	}
	if f.online("main") != online || f.Git("rev-parse", "HEAD") != head || f.Git("status", "--porcelain") != status {
		f.t.Error("something happened before the user agreed")
	}
	return q
}

func (f *fixture) online(branch string) string {
	f.t.Helper()
	return f.Git("ls-remote", f.host, "refs/heads/"+branch)
}

func (f *fixture) wantOnline(file, text string) {
	f.t.Helper()
	got := f.Git("--git-dir="+f.host, "show", "main:"+path.Join(f.prefix, file))
	if got != strings.TrimSpace(text) {
		f.t.Errorf("%s is online as %q, want %q", file, got, text)
	}
}

func paths(q *Question) (lines []string) {
	for _, p := range q.Pages {
		lines = append(lines, strings.TrimSpace(fmt.Sprintf("%s %s %s %s %v", p.Path, p.URL, p.Title, p.Reason, p.Certain)))
	}
	return lines
}

func TestPushesOnlyWhatJavertChanged(t *testing.T) {
	for _, prefix := range []string{"", "site/"} {
		t.Run("in "+prefix, func(t *testing.T) {
			f := newFixture(t, prefix, nil)
			f.save("content/a.md", "---\ntitle: A2\n---\n")
			f.save("content/c d.md", "---\ntitle: C2\n---\n")
			f.save("content/new [1].md", "---\ntitle: New\n---\n")
			// What the user has going on stays as it is.
			f.Write(prefix+"content/b.md", "---\ntitle: By hand\n---\n")
			f.Write("notes.txt", "Staged.\n")
			f.Git("add", "notes.txt")
			f.Write("notes.txt", "Staged, and more.\n")
			f.Write("untracked.txt", "x")
			before := f.Git("status", "--porcelain", "-uall")
			p := f.succeeds(Confirmation{})
			if p.Branch != "main" || p.Pushed == nil || !*p.Pushed || p.Commit != f.Git("rev-parse", "HEAD") || !strings.HasPrefix(f.online("main"), p.Commit) ||
				!strings.Contains(p.Message, "The host is now building the site") || len(p.LeftOut) > 0 {
				t.Errorf("%+v", p)
			}
			f.wantOnline("content/a.md", "---\ntitle: A2\n---\n")
			f.wantOnline("content/new [1].md", "---\ntitle: New\n---\n")
			f.wantOnline("content/b.md", "---\ntitle: B\n---\n")
			if got := f.Git("show", "--name-only", "--format=%an", "HEAD"); strings.Count(got, "\n") != 4 || !strings.HasPrefix(got, "Ann Author") {
				t.Errorf("committed: %s", got)
			}
			var want []string
			for line := range strings.Lines(before) {
				if !strings.Contains(line, "a.md") && !strings.Contains(line, "c d.md") && !strings.Contains(line, "new [1]") {
					want = append(want, strings.TrimRight(line, "\n"))
				}
			}
			if got := f.Git("status", "--porcelain", "-uall"); got != strings.TrimSpace(strings.Join(want, "\n")) {
				t.Errorf("the user's changes are now\n%s\nwant\n%s", got, strings.Join(want, "\n"))
			}
			if got := f.Git("show", ":notes.txt"); got != "Staged." {
				t.Errorf("what was staged is now %q", got)
			}
			// Again, with nothing new.
			p = f.succeeds(Confirmation{})
			// The GUI relies on the step; see the API document.
			if !strings.Contains(p.Message, "nothing to publish") || p.Step != StepBuild {
				t.Errorf("%+v", p)
			}
		})
	}
}

func TestLeavesOutWhatIsNotOnlyJaverts(t *testing.T) {
	f := newFixture(t, "", nil)
	f.save("content/a.md", "---\ntitle: A2\n---\n")
	f.save("content/b.md", "---\ntitle: B2\n---\n")
	f.Write("content/b.md", "---\ntitle: B2, and by hand\n---\n")
	f.save("content/ignored.md", "---\ntitle: I\n---\n")
	f.save("content/c d.md", "---\ntitle: C2\n---\n")
	f.Write("content/c d.md", "---\ntitle: Staged\n---\n")
	f.Git("add", "content/c d.md")
	f.Write("content/c d.md", "---\ntitle: C2\n---\n")
	p := f.succeeds(Confirmation{})
	got := []string{}
	for _, l := range p.LeftOut {
		got = append(got, l.Path+": "+l.Reason)
	}
	want := []string{"content/b.md: it was changed outside Javert since, and that is not committed", "content/c d.md: another version of it is staged for a commit",
		"content/ignored.md: a .gitignore file leaves it out of the repository"}
	if !slices.Equal(got, want) || !strings.Contains(p.Message, "3 files that Javert changed were left out") {
		t.Errorf("%q, %s", got, p.Message)
	}
	f.wantOnline("content/a.md", "---\ntitle: A2\n---\n")
	f.wantOnline("content/b.md", "---\ntitle: B\n---\n")
}

func TestWorkBranch(t *testing.T) {
	f := newFixture(t, "", nil)
	f.Git("checkout", "-q", "-b", "dev")
	f.save("content/a.md", "---\ntitle: A2\n---\n")
	p := f.succeeds(Confirmation{})
	if p.Branch != "main" || !strings.HasPrefix(f.online("main"), p.Commit) || f.online("dev") != "" {
		t.Errorf("%+v, dev is %q", p, f.online("dev"))
	}
	if f.Git("rev-parse", "main") != p.Commit || f.Git("branch", "--show-current") != "dev" {
		t.Error("main on this computer did not follow")
	}
	// main has a commit of its own on this computer, which is not Javert's
	// affair.
	f.Git("checkout", "-q", "main")
	f.Git("commit", "-q", "--allow-empty", "-m", "Mine")
	own := f.Git("rev-parse", "main")
	f.Git("checkout", "-q", "dev")
	f.save("content/a.md", "---\ntitle: A3\n---\n")
	p = f.succeeds(Confirmation{})
	if f.Git("rev-parse", "main") != own || !strings.HasPrefix(f.online("main"), p.Commit) {
		t.Error("the user's own commit on main is gone")
	}
}

// TestWorkBranchGoesAlong: the branch that is checked out is moved forward on
// the host too, if it is there.
func TestWorkBranchGoesAlong(t *testing.T) {
	const refused = "#!/bin/sh\n[ \"$1\" != refs/heads/dev ] || { echo 'not this one' >&2; exit 1; }\n"
	f := newFixture(t, "", nil)
	hook := filepath.Join(f.host, "hooks", "update")
	// Its upstream is main, as Git sets it for a branch made from origin/main.
	f.Git("checkout", "-q", "-b", "dev", "--track", "origin/main")
	n := 0
	publish := func(want string) (p Publication) {
		t.Helper()
		n++
		f.save("content/a.md", fmt.Sprintf("---\ntitle: A%d\n---\n", n))
		p = f.succeeds(Confirmation{})
		if !*p.Pushed || p.Branch != "main" || p.Step != StepPush || !strings.HasPrefix(f.online("main"), p.Commit) || !strings.Contains(p.Message, want) {
			t.Errorf("want %q: %+v", want, p)
		}
		return p
	}
	publish("dev is not on origin")
	if f.online("dev") != "" {
		t.Error("the branch was made on the host")
	}
	f.Git("push", "-q", "origin", "dev")
	p := publish("dev is up to date there too")
	if !strings.HasPrefix(f.online("dev"), p.Commit) {
		t.Errorf("dev is %q", f.online("dev"))
	}
	err := os.WriteFile(hook, []byte(refused), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	p = publish("dev could not be updated there. The output says why")
	if strings.HasPrefix(f.online("dev"), p.Commit) || !strings.Contains(p.Output, "not this one") {
		t.Errorf("dev is %q, %s", f.online("dev"), p.Output)
	}
	// The next time makes up for it, also if there is nothing else to do.
	err = os.Remove(hook)
	if err != nil {
		t.Fatal(err)
	}
	p = f.succeeds(Confirmation{})
	if p.Step != StepBuild || !strings.Contains(p.Message, "nothing to publish") || !strings.HasPrefix(f.online("dev"), p.Commit) {
		t.Errorf("%+v, dev is %q", p, f.online("dev"))
	}
	// Somebody pushes to dev after Javert has looked.
	other := testgit.Clone(t, f.host)
	other.Commit(0)
	other.Git("commit", "-q", "--allow-empty", "-m", "Theirs")
	theirs := other.Git("rev-parse", "HEAD")
	other.Git("push", "-q", f.host, "HEAD:refs/heads/theirs")
	err = os.WriteFile(filepath.Join(f.host, "hooks", "post-receive"), []byte("#!/bin/sh\ngit update-ref refs/heads/dev "+theirs+"\n"), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	publish("dev could not be updated there, because it has got new commits meanwhile")
	if !strings.HasPrefix(f.online("dev"), theirs) {
		t.Errorf("their commit is gone: %q", f.online("dev"))
	}
	// The site's own command does as it likes with the branches.
	err = os.Remove(filepath.Join(f.host, "hooks", "post-receive"))
	if err != nil {
		t.Fatal(err)
	}
	f.Git("--git-dir="+f.host, "update-ref", "refs/heads/dev", "main")
	before := f.online("dev")
	f.settings.Deploy = "git push -q origin HEAD:main"
	f.save("content/a.md", "---\ntitle: Own\n---\n")
	p = f.succeeds(Confirmation{})
	if f.online("dev") != before || strings.Contains(p.Message, "Your branch") {
		t.Errorf("%+v, dev is %q", p, f.online("dev"))
	}
}

// TestSaysWhichBranches: the user may not expect the branch that Javert found.
func TestSaysWhichBranches(t *testing.T) {
	const why = "because a workflow in .github/workflows deploys from it; publish.branch"
	for name, tt := range map[string]struct {
		usual, work, set, says string
		why                    bool
	}{
		"one branch":               {usual: "main", work: "main", says: "Pushed to main on origin."},
		"another one checked out":  {usual: "main", work: "dev", says: "Published from dev to main on origin."},
		"another default":          {usual: "dev", work: "dev", says: "Published from dev to main on origin.", why: true},
		"another default, and set": {usual: "dev", work: "dev", set: "main", says: "Published from dev to main on origin."},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "", nil)
			f.settings.Branch = tt.set
			if tt.work != "main" {
				f.Git("checkout", "-q", "-b", tt.work)
				f.Git("push", "-q", "origin", tt.work)
			}
			f.Git("--git-dir="+f.host, "symbolic-ref", "HEAD", "refs/heads/"+tt.usual)
			f.Git("commit", "-q", "--allow-empty", "-m", "Mine")
			q := f.asks(Confirmation{})
			from, to := "", ""
			if tt.work != "main" {
				from, to = tt.work, "main"
			}
			if q.From != from || q.To != to {
				t.Errorf("asked about %q to %q", q.From, q.To)
			}
			p := f.succeeds(Confirmation{Commits: []string{q.Commits[0].ID}})
			if !strings.HasPrefix(p.Message, tt.says) || strings.Contains(p.Message, why) != tt.why {
				t.Error(p.Message)
			}
		})
	}
}

func TestStopsWhenTheRemoteIsAhead(t *testing.T) {
	f := newFixture(t, "", nil)
	other := testgit.Clone(t, f.host)
	other.Write("content/z.md", "x\n")
	other.Commit(0)
	other.Git("push", "-q", f.host, "HEAD:main")
	f.save("content/a.md", "---\ntitle: A2\n---\n")
	head := f.Git("rev-parse", "HEAD")
	f.fails(Behind, "has 1 commit that this computer does not have in main. Run `javert pull`")
	if f.Git("rev-parse", "HEAD") != head {
		t.Error("something was committed")
	}
	// From another branch.
	f.Git("checkout", "-q", "-b", "dev")
	f.fails(Behind, "Merge that branch into dev")
}

func TestAsksAboutCommitsByOthers(t *testing.T) {
	f := newFixture(t, "", nil)
	f.Write("notes.txt", "More.\n")
	f.Commit(time.Minute)
	first := f.Git("rev-parse", "HEAD")
	f.save("content/a.md", "---\ntitle: A2\n---\n")
	q := f.asks(Confirmation{})
	if len(q.Commits) != 1 || q.Commits[0].ID != first || q.Commits[0].Author != "Ann Author" || q.Commits[0].Subject != "Commit" ||
		time.Since(q.Commits[0].Date) > time.Hour || len(q.Pages) > 0 {
		t.Errorf("%+v", q)
	}
	// One more came in between.
	f.Git("commit", "-q", "--allow-empty", "-m", "Second", "--only")
	q = f.asks(Confirmation{Commits: []string{first}})
	if len(q.Commits) != 2 {
		t.Errorf("%+v", q)
	}
	f.succeeds(Confirmation{Commits: []string{q.Commits[1].ID, q.Commits[0].ID}})
}

// TestFirstPush: a repository that was just made on a host has no branches.
func TestFirstPush(t *testing.T) {
	for name, tt := range map[string]struct {
		workflow, set, want string
	}{
		"the branch checked out":      {want: "dev"},
		"the branch of the workflow":  {workflow: deployFromMain, want: "main"},
		"the branch from the setting": {workflow: deployFromMain, set: "live", want: "live"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "", map[string]string{".github/workflows/site.yml": tt.workflow})
			f.settings.Branch = tt.set
			f.Git("checkout", "-q", "-b", "dev")
			f.Git("--git-dir="+f.host, "update-ref", "-d", "refs/heads/main")
			head := f.Git("rev-parse", "HEAD")
			f.save("content/a.md", "---\ntitle: A2\n---\n")
			// All of it goes online, so the user has to agree to all of it.
			q := f.asks(Confirmation{})
			if len(q.Commits) != 1 || q.Commits[0].ID != head || len(q.Pages) > 0 || len(q.Problems) > 0 {
				t.Errorf("%+v", q)
			}
			p := f.succeeds(Confirmation{Commits: []string{head}})
			if p.Branch != tt.want || p.Pushed == nil || !*p.Pushed || f.Git("--git-dir="+f.host, "for-each-ref", "--format=%(refname) %(objectname)") != "refs/heads/"+tt.want+" "+p.Commit {
				t.Errorf("%+v", p)
			}
		})
	}
}

func TestAsksAboutPagesThatWouldDisappear(t *testing.T) {
	f := newFixture(t, "", map[string]string{
		"content/d.md": "---\ntitle: D\n---\n", "content/e.md": "---\ntitle: E\n---\n", "content/f.md": "---\ntitle: F\n---\n",
		"content/g.md": "---\ntitle: G\n---\n", "content/hidden.md": "---\ntitle: H\ndraft: true\n---\n", "content/tags/x/_index.md": "---\ntitle: X\n---\n",
		"content/t.md": "---\ntags: [x]\n---\n", "content/arch.md": "---\ntitle: Arch\n---\n"})
	f.save("content/a.md", "")
	f.save("content/b.md", "---\ntitle: B\ndraft: \"true\"\n---\n")
	f.save("content/c d.md", "---\ntitle: C\ndate: 2999-01-01\n---\n")
	// Moved, with a redirect and without.
	f.save("content/d.md", "---\ntitle: D\nurl: /new-d/\naliases: [/d/]\n---\n")
	f.save("content/e.md", "---\ntitle: E\nurl: /new-e/\n---\n")
	f.save("content/f.md", "")
	f.save("content/moved/f.md", "---\ntitle: F\naliases: [/f/]\n---\n")
	f.save("content/hidden.md", "")
	// Hugo makes the page of a term without a file too.
	f.save("content/tags/x/_index.md", "")
	f.save("content/arch.md", "---\ntitle: Arch\narchived: true\n---\n")
	q := f.asks(Confirmation{})
	want := []string{"content/a.md /sub/a/ A deleted true", "content/b.md /sub/b/ B draft true", "content/c d.md /sub/c-d/ C future true", "content/e.md /sub/e/ E moved true"}
	if got := paths(q); !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	agreed := Confirmation{Removed: []string{"content/a.md", "content/b.md", "content/c d.md", "content/e.md"}}
	// The list changes before the user agrees.
	f.save("content/g.md", "")
	q = f.asks(agreed)
	if len(q.Pages) != 5 {
		t.Errorf("%q", paths(q))
	}
	agreed.Removed = append(agreed.Removed, "content/g.md")
	f.succeeds(agreed)
	// They are gone now, so nobody is asked again.
	f.save("content/t.md", "---\ntags: [x, y]\n---\n")
	f.succeeds(Confirmation{})
}

func TestLiveVersionThatHugoCannotRead(t *testing.T) {
	f := newFixture(t, "", map[string]string{"content/bad.md": "---\ntitle: [\n---\n"})
	f.history = engine.Publications{Pages: map[sitefiles.Path]engine.Publication{"content/old.md": {State: engine.PublishUnknown}, "content/b.md": {State: engine.PublishedOnce}}}
	f.save("content/bad.md", "---\ntitle: Good\n---\n")
	q := f.asks(Confirmation{})
	if got := paths(q); !slices.Equal(got, []string{"content/old.md   deleted false"}) {
		t.Errorf("%q", got)
	}
	f.succeeds(Confirmation{Removed: []string{"content/old.md"}})
}

func TestBuildFails(t *testing.T) {
	f := newFixture(t, "", nil)
	f.save("content/a.md", "Text.\n\n{{< nothing >}}\n")
	head := f.Git("rev-parse", "HEAD")
	p := f.fails(BuildFailed, "could not build")
	if p.Step != StepBuild || !strings.Contains(p.Output, `"content/a.md:3:1"`) || !strings.Contains(p.Output, `shortcode "nothing" not found`) || strings.Contains(p.Output, "javert-publish") {
		t.Errorf("%+v", p)
	}
	if f.Git("rev-parse", "HEAD") != head {
		t.Error("something was committed")
	}
}

// TestBuildsWhatWouldBeOnline: a file that the user has not committed would
// not be there either.
func TestBuildsWhatWouldBeOnline(t *testing.T) {
	f := newFixture(t, "", nil)
	f.save("content/a.md", "Text.\n\n{{< mine >}}\n")
	f.Write("layouts/_shortcodes/mine.html", "x")
	f.fails(BuildFailed, "could not build")
}

func TestPushFailsAndIsTriedAgain(t *testing.T) {
	f := newFixture(t, "", nil)
	hook := filepath.Join(f.host, "hooks", "pre-receive")
	err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'closed for today' >&2\nexit 1\n"), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	f.save("content/a.md", "---\ntitle: A2\n---\n")
	head := f.Git("rev-parse", "HEAD")
	p := f.fails(PushFailed, "The changes are committed on this computer, in main")
	if p.Step != StepPush || !strings.Contains(p.Output, "closed for today") || p.Commit == head || p.Commit != f.Git("rev-parse", "HEAD") {
		t.Errorf("%+v", p)
	}
	err = os.Remove(hook)
	if err != nil {
		t.Fatal(err)
	}
	again := f.succeeds(Confirmation{})
	if again.Commit != p.Commit {
		t.Error("another commit was made")
	}
	f.wantOnline("content/a.md", "---\ntitle: A2\n---\n")
}

func TestWhatTheRepositoryLacks(t *testing.T) {
	for name, tt := range map[string]struct {
		change  func(f *fixture)
		reason  Reason
		message string
	}{
		"no remote": {func(f *fixture) { f.Git("remote", "remove", "origin") }, NoRemote, "publish.deploy"},
		"several remotes": {func(f *fixture) {
			f.Git("remote", "rename", "origin", "a")
			f.Git("remote", "add", "b", f.host)
			f.Git("config", "--unset", "branch.main.remote")
		}, NoRemote, "several remotes"},
		"detached":          {func(f *fixture) { f.Git("checkout", "-q", "--detach") }, NoBranch, "no branch checked out"},
		"in a merge":        {func(f *fixture) { f.Write(".git/MERGE_HEAD", f.Git("rev-parse", "HEAD")+"\n") }, RepositoryBusy, "a merge"},
		"nobody":            {func(f *fixture) { f.Git("config", "--unset", "user.email") }, NoIdentity, "user.email"},
		"two branches":      {func(f *fixture) { f.commitWorkflow(strings.Replace(deployFromMain, "[main]", "[main, live]", 1)) }, DeployBranchUnknown, "publish.branch"},
		"no such branch":    {func(f *fixture) { f.settings.Branch = "live" }, DeployBranchUnknown, "no branch live"},
		"host unreachable":  {func(f *fixture) { f.Git("remote", "set-url", "origin", filepath.Join(f.host, "gone")) }, Unreachable, "could not be reached"},
		"commit hook fails": {func(f *fixture) { f.hook("pre-commit", "echo 'not like this' >&2; exit 1") }, CommitFailed, "could not commit"},
		"commit hook edits": {func(f *fixture) { f.hook("pre-commit", "echo x >> content/a.md; git add content/a.md") }, CommitFailed, "hook"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "", nil)
			f.save("content/a.md", "---\ntitle: A2\n---\n")
			f.save("content/new.md", "---\ntitle: New\n---\n")
			tt.change(f)
			status := f.Git("status", "--porcelain")
			f.fails(tt.reason, tt.message)
			if now := f.Git("status", "--porcelain"); name != "commit hook edits" && now != status {
				t.Errorf("the repository was %q and is %q", status, now)
			}
		})
	}
	t.Run("no repository", func(t *testing.T) {
		f := newFixture(t, "", nil)
		err := os.Rename(filepath.Join(f.Dir, ".git"), filepath.Join(t.TempDir(), "git"))
		if err != nil {
			t.Fatal(err)
		}
		p, err := f.publish(Confirmation{})
		if err != nil || p.Reason != NoRepository || !strings.Contains(p.Message, "publish.deploy") {
			t.Errorf("%+v, %v", p, err)
		}
	})
}

// TestWhatTheHostSays: these are GitHub's words.
func TestWhatTheHostSays(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		f := newFixture(t, "", nil)
		f.save("content/a.md", "---\ntitle: A2\n---\n")
		script := filepath.Join(t.TempDir(), "ssh")
		err := os.WriteFile(script, []byte("#!/bin/sh\necho 'ERROR: Repository not found.' >&2; exit 1\n"), 0o755)
		if err != nil {
			t.Fatal(err)
		}
		f.Git("config", "core.sshCommand", script)
		f.Git("remote", "set-url", "origin", "git@host.invalid:me/gone.git")
		f.fails(SignInFailed, "no such repository")
	})
	t.Run("archived", func(t *testing.T) {
		f := newFixture(t, "", nil)
		f.save("content/a.md", "---\ntitle: A2\n---\n")
		hook := filepath.Join(f.host, "hooks", "pre-receive")
		err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'This repository was archived so it is read-only.' >&2; exit 1\n"), 0o755)
		if err != nil {
			t.Fatal(err)
		}
		f.fails(PushFailed, "was archived")
	})
}

// TestDomainPerLanguage: such a site is published, and the user is told that
// it was not checked.
func TestDomainPerLanguage(t *testing.T) {
	f := newFixture(t, "", map[string]string{"hugo.yaml": "languages: {en: {baseURL: 'https://a.test/'}, de: {baseURL: 'https://b.test/'}}\n"})
	f.save("content/a.md", "---\ntitle: A2\n---\n[Gone](/gone/)\n")
	p := f.succeeds(Confirmation{})
	if !strings.Contains(p.Message, "were not checked") || !strings.Contains(p.Message, "a domain for each language") {
		t.Error(p.Message)
	}
}

// startsAgain is a log handler that begins a publication as soon as another one
// is said to have failed.
type startsAgain struct {
	slog.Handler
	begin func()
}

func (h startsAgain) Enabled(context.Context, slog.Level) bool { return true }

func (h startsAgain) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "site not published" {
		h.begin()
	}
	return nil
}

// TestEndedIsEnded: once a publication is seen to have ended, the next one can
// begin.
func TestEndedIsEnded(t *testing.T) {
	again := func(f *fixture) {
		e, j, lock, err := f.begin(Live)
		if err != nil {
			id, _ := ErrValue[string](err, "id")
			t.Errorf("the next one was refused, with the id %q: %v", id, err)
			return
		}
		f.forget(e)
		f.warn(f.release(j, lock))
	}
	for name, settings := range map[string]engine.PublishSettings{
		"build fails":  {},
		"deploy fails": {Deploy: "false"},
		// Many files in the temporary folder take a while to delete.
		"done": {Deploy: `cd "$JAVERT_PUBLIC" && seq 5000 | xargs touch`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "", nil)
			f.settings = settings
			f.save("content/a.md", "---\ntitle: A2\n---\n")
			if name == "build fails" {
				f.save("content/a.md", "{{< nothing >}}")
			}
			begun := false
			f.log = slog.New(startsAgain{slog.DiscardHandler, func() { begun = true; again(f) }})
			p, err := f.Start(t.Context(), Confirmation{})
			if err != nil {
				t.Fatal(err)
			}
			for p.State == Running {
				time.Sleep(time.Millisecond)
				p, _ = f.Find(p.ID)
			}
			if name == "done" {
				again(f)
			}
			f.Wait()
			if (p.State == Done) != (name == "done") || begun == (name == "done") {
				t.Errorf("%+v", p)
			}
		})
	}
}

func (f *fixture) hook(name, script string) {
	f.t.Helper()
	err := os.WriteFile(filepath.Join(f.Dir, ".git", "hooks", name), []byte("#!/bin/sh\n"+script+"\n"), 0o755)
	if err != nil {
		f.t.Fatal(err)
	}
}

// commitWorkflow changes the workflow, here and on the host.
func (f *fixture) commitWorkflow(text string) {
	f.t.Helper()
	f.Write(".github/workflows/site.yml", text)
	f.Git("commit", "-q", "-m", "Workflow", ".github")
	f.Git("push", "-q", "origin", "main")
}

func TestOwnCommands(t *testing.T) {
	f := newFixture(t, "", nil)
	target := t.TempDir()
	f.settings = engine.PublishSettings{Check: "test -f \"$JAVERT_PUBLIC/a/index.html\" && git diff --quiet HEAD -- content && echo checked", Deploy: "cp -R \"$JAVERT_PUBLIC/.\" '" + target + "' && git push -q origin main"}
	f.save("content/a.md", "---\ntitle: A2\n---\n")
	p := f.succeeds(Confirmation{})
	text, err := os.ReadFile(filepath.Join(target, "a", "index.html"))
	if err != nil || !strings.HasPrefix(string(text), "A2|") || p.Step != StepDeploy || !*p.Pushed || !strings.Contains(p.Output, "\nchecked\n") {
		t.Errorf("%s, %v, %+v", text, err, p)
	}
	// A command that succeeds without publishing the changes.
	f.settings.Deploy = "true"
	f.save("content/a.md", "---\ntitle: A3\n---\n")
	p = f.succeeds(Confirmation{})
	if *p.Pushed || !strings.Contains(p.Message, "does not have the changes, so they may not be online") {
		t.Errorf("%+v", p)
	}
	f.settings.Check = "echo wrong; exit 3"
	f.save("content/a.md", "---\ntitle: A4\n---\n")
	p = f.fails(CheckFailed, "own check failed")
	if !strings.Contains(p.Output, "wrong\n") || p.Step != StepCheck {
		t.Errorf("%+v", p)
	}
	f.settings = engine.PublishSettings{Deploy: "exit 1"}
	f.fails(DeployFailed, "deploy command failed")
	// Javert does not commit.
	f.settings = engine.PublishSettings{Deploy: "true", Commit: new(false)}
	f.save("content/a.md", "---\ntitle: A5\n---\n")
	head := f.Git("rev-parse", "HEAD")
	p = f.succeeds(Confirmation{})
	if f.Git("rev-parse", "HEAD") != head || p.Pushed != nil || len(p.LeftOut) != 1 || !strings.Contains(p.Message, "cannot tell") {
		t.Errorf("%+v", p)
	}
}

func TestWithoutGit(t *testing.T) {
	f := newFixture(t, "", nil)
	err := os.Rename(filepath.Join(f.Dir, ".git"), filepath.Join(t.TempDir(), "git"))
	if err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	f.settings.Deploy = "cp -R \"$JAVERT_PUBLIC/.\" '" + target + "'"
	f.history = engine.Publications{Incomplete: "no Git", Pages: map[sitefiles.Path]engine.Publication{
		"content/a.md": {State: engine.PublishUnknown}, "content/gone.md": {State: engine.PublishUnknown}, "content/b.md": {State: engine.PublishedOnce}, "content/never.md": {State: engine.NeverPublished}}}
	f.save("content/b.md", "---\ntitle: B\ndraft: true\n---\n")
	p, err := f.Start(t.Context(), Confirmation{})
	var q *Question
	if !errors.As(err, &q) || !slices.Equal(paths(q), []string{"content/b.md /sub/b/ B draft true", "content/gone.md   deleted false"}) || q.Incomplete != "no Git" {
		t.Fatalf("%+v, %v", p, err)
	}
	agreed := Confirmation{Removed: []string{"content/b.md", "content/gone.md"}}
	_, err = f.Start(t.Context(), agreed)
	if !errors.As(err, &q) {
		t.Errorf("the gap in the history was not asked about: %v", err)
	}
	agreed.Incomplete = true
	for _, c := range []Confirmation{agreed, {}} {
		p, err = f.publish(c)
		if err != nil || p.State != Done || p.Pushed != nil || !strings.Contains(p.Message, "cannot tell") {
			t.Errorf("%+v, %v", p, err)
		}
	}
	_, err = os.Stat(filepath.Join(target, "a", "index.html"))
	if err != nil {
		t.Error(err)
	}
}

func TestOneAtATimeAndStopping(t *testing.T) {
	f := newFixture(t, "", nil)
	f.settings.Check = "sleep 60 & sleep 60"
	f.save("content/a.md", "---\ntitle: A2\n---\n")
	p, err := f.Start(t.Context(), Confirmation{})
	if err != nil || p.State != Running {
		t.Fatalf("%+v, %v", p, err)
	}
	_, err = f.Start(t.Context(), Confirmation{})
	if id, _ := ErrValue[string](err, "id"); !errors.Is(err, ErrAlready) || id != p.ID {
		t.Errorf("a second one: %v", err)
	}
	// Another program, such as the command line.
	_, err = NewDesk(f.site, slog.New(slog.DiscardHandler)).Start(t.Context(), Confirmation{})
	if !errors.Is(err, ErrAlready) {
		t.Errorf("from another program: %v", err)
	}
	started := time.Now()
	f.Close()
	p, _ = f.Find(p.ID)
	if p.State != Failure || p.Reason != Stopped || time.Since(started) > 10*time.Second {
		t.Errorf("after %v: %+v", time.Since(started), p)
	}
}

// TestCutOff: whoever asked goes away while the site is built.
func TestCutOff(t *testing.T) {
	f := newFixture(t, "", nil)
	f.save("content/a.md", "---\ntitle: A2\n---\n")
	head, online := f.Git("rev-parse", "HEAD"), f.online("main")
	for _, after := range []time.Duration{0, 30 * time.Millisecond, 100 * time.Millisecond} {
		ctx, cancel := context.WithTimeout(t.Context(), after)
		_, err := f.Start(ctx, Confirmation{})
		cancel()
		if err == nil {
			t.Skip("this computer is too fast")
		}
		f.Wait()
	}
	if f.Git("rev-parse", "HEAD") != head || f.online("main") != online {
		t.Error("something was committed or published")
	}
	f.succeeds(Confirmation{})
}

func problemsOf(problems []sitecheck.Problem) (lines []string) {
	for _, p := range problems {
		lines = append(lines, strings.TrimSpace(p.Check+" "+p.Path+" "+p.URL))
	}
	return lines
}

func TestAsksAboutNewProblems(t *testing.T) {
	f := newFixture(t, "", map[string]string{
		"content/old.md":       "[dead](/never/)\n",
		"layouts/home.html":    "home",
		"layouts/home.rss.xml": "<rss>{{ site.Params.extra | safeHTML }}</rss>",
		"content/later.md":     "---\ntitle: Later\ndate: 2999-01-01\n---\n",
	})
	f.save("content/a.md", "---\ntitle: A\n---\n[b](/sub/b/) [dead](/sub/nowhere/)\n")
	f.save("content/soon.md", "---\ntitle: Soon\ndate: 2999-01-01\n---\n")
	f.save("content/later.md", "---\ntitle: Later 2\ndate: 2999-01-01\n---\n")
	f.save("content/b.md", "")
	f.save("content/new.md", "---\ntitle: \"<no value>\"\n---\nText about templates.\n")
	f.save("content/x/_index.md", "---\ntitle: X\n---\n")
	q := f.asks(Confirmation{Removed: []string{"content/b.md"}})
	want := []string{"future content/soon.md /sub/soon/", "links content/a.md /sub/a/", "links content/a.md /sub/a/"}
	if got := problemsOf(q.Problems); !slices.Equal(got, want) || !slices.Equal(paths(q), []string{"content/b.md /sub/b/ B deleted true"}) {
		t.Errorf("%q, %q", got, paths(q))
	}
	ids := []string{}
	for _, p := range q.Problems {
		ids = append(ids, p.ID)
	}
	// Another one comes before the user agrees.
	f.save("content/c d.md", "---\ntitle: C\n---\n[dead](/sub/nothing/)\n")
	q = f.asks(Confirmation{Removed: []string{"content/b.md"}, Problems: ids})
	if len(q.Problems) != 4 {
		t.Errorf("%q", problemsOf(q.Problems))
	}
	ids = nil
	for _, p := range q.Problems {
		ids = append(ids, p.ID)
	}
	f.succeeds(Confirmation{Removed: []string{"content/b.md"}, Problems: ids})
	// They were there before now, and nobody is asked again.
	f.save("content/a.md", "---\ntitle: A\n---\n[dead](/sub/nowhere/)\n")
	p := f.succeeds(Confirmation{})
	serious := slices.DeleteFunc(slices.Clone(p.Problems), func(p sitecheck.Problem) bool { return p.Check != sitecheck.Links })
	if got := problemsOf(serious); p.ProblemCount != len(p.Problems) || !slices.Equal(got, []string{"links content/a.md /sub/a/", "links content/c d.md /sub/c-d/"}) {
		t.Errorf("%d, %q", p.ProblemCount, got)
	}
}

func TestAsksAboutABrokenFeed(t *testing.T) {
	f := newFixture(t, "", nil)
	f.Write("layouts/home.rss.xml", "<rss><title>a & b</title></rss>")
	f.Git("add", "layouts")
	f.Git("commit", "-q", "-m", "Feed")
	q := f.asks(Confirmation{})
	if got := problemsOf(q.Problems); !slices.Equal(got, []string{"feeds  /sub/index.xml"}) || len(q.Commits) != 1 {
		t.Errorf("%q", got)
	}
}

func TestPassesOnWarnings(t *testing.T) {
	f := newFixture(t, "", map[string]string{"layouts/all.html": "{{ if .Params.warn }}{{ warnf \"careful with %s\" .File.Path }}{{ end }}", "content/b.md": "---\nwarn: true\n---\n"})
	f.save("content/a.md", "---\nwarn: true\n---\n")
	p := f.succeeds(Confirmation{})
	got := []string{}
	for _, problem := range p.Problems {
		if problem.Check == sitecheck.Hugo {
			got = append(got, fmt.Sprintf("%v %s", problem.New, problem.Message))
		}
	}
	if !slices.Equal(got, []string{"true Hugo warns: careful with a.md", "false Hugo warns: careful with b.md"}) {
		t.Errorf("%q", got)
	}
}

func TestCommandBefore(t *testing.T) {
	f := newFixture(t, "site/", map[string]string{"ops/list.tsv": "old\n"})
	f.settings = engine.PublishSettings{Before: engine.BeforeSettings{
		Run:    "find \"$JAVERT_PUBLIC\" -name '*.html' | wc -l | tr -d ' ' > ../ops/list.tsv; echo new > ../ops/new.tsv; echo x > ../ops/other.tsv",
		Commit: []string{"../ops/list.tsv", "../ops/new.tsv"}}}
	// Nothing to publish, so it does not run.
	p := f.succeeds(Confirmation{})
	if p.Step != StepBuild || f.Git("status", "--porcelain") != "" {
		t.Errorf("%+v, %s", p, f.Git("status", "--porcelain"))
	}
	f.save("content/new.md", "---\ntitle: New\n---\n")
	p = f.succeeds(Confirmation{})
	if p.Step != StepPush || !strings.Contains(p.Output, "$ find") {
		t.Errorf("%+v", p)
	}
	f.wantOnline("../ops/new.tsv", "new")
	if got := f.Git("status", "--porcelain"); got != "?? ops/other.tsv" {
		t.Errorf("left behind: %q", got)
	}
	if got := f.Git("show", "HEAD:ops/list.tsv"); got == "old" || got == "0" {
		t.Errorf("the list has %q", got)
	}

	head := f.Git("rev-parse", "HEAD")
	f.save("content/new.md", "---\ntitle: Newer\n---\n")
	f.settings.Before.Run = "echo wrong; exit 2"
	p = f.fails(BeforeFailed, "publish.before failed")
	if !strings.Contains(p.Output, "wrong") || p.Step != StepBefore || f.Git("rev-parse", "HEAD") != head {
		t.Errorf("%+v", p)
	}
	f.settings.Before.Run = "true"
	for _, file := range []string{"static/_redirects", "hugo.yaml", "../../outside.txt", "/etc/hosts"} {
		f.settings.Before.Commit = []string{file}
		f.fails(BeforeFailed, "not in a folder that Hugo reads")
	}
	f.settings.Before.Commit = []string{"tools/list.txt"}
	f.settings.Before.Run = "mkdir -p tools && echo made > tools/list.txt"
	f.succeeds(Confirmation{})
	f.wantOnline("tools/list.txt", "made")
}
