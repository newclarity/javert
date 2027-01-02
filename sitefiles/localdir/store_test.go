package localdir

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/sitefiles"
)

const (
	crashDir  = "LOCALDIR_CRASH_DIR"
	crashStep = "LOCALDIR_CRASH_STEP"
)

var errForced = errors.New("forced failure")

// TestMain lets the test program run again as a save that dies partway.
func TestMain(m *testing.M) {
	if os.Getenv(crashDir) == "" {
		os.Exit(m.Run())
	}
	s, err := Open(dt.DirPath(os.Getenv(crashDir)))
	if err != nil {
		panic(err)
	}
	s.step = func(name string) error {
		if name == os.Getenv(crashStep) {
			os.Exit(3)
		}
		return nil
	}
	err = s.Apply(context.Background(), testBatch())
	if err != nil {
		panic(err)
	}
	os.Exit(0)
}

var before = map[string]string{
	"content/a.md":                 "a1",
	"content/b/index.md":           "b1",
	"content/c/x/index.md":         "c1",
	"content/c/x/deep/picture.png": "c2",
	"static/other.txt":             "untouched",
}

var after = map[string]string{
	"content/a.md":           "a2",
	"content/b/index.md":     "b2",
	"content/new/y/index.md": "new",
	"static/other.txt":       "untouched",
}

// testBatch edits two files, deletes one and creates one.
func testBatch() sitefiles.Batch {
	text := func(s string) sitefiles.Content { return sitefiles.FileContent([]byte(s)) }
	return sitefiles.Batch{ID: "batch-1", Author: "Ann", Edits: []sitefiles.Edit{
		{Path: "content/a.md", Before: text("a1"), After: text("a2")},
		{Path: "content/c/x/index.md", Before: text("c1")},
		{Path: "content/c/x/deep/picture.png", Before: text("c2")},
		{Path: "content/new/y/index.md", After: text("new")},
		{Path: "content/b/index.md", Before: text("b1"), After: text("b2")},
	}}
}

func newSite(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range before {
		writeFile(t, dir, name, text)
	}
	return openSite(t, dir), dir
}

func openSite(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dt.DirPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		err := s.Close()
		if err != nil {
			t.Error(err)
		}
	})
	return s
}

func writeFile(t *testing.T, dir, name, text string) {
	t.Helper()
	name = filepath.Join(dir, name)
	err := os.MkdirAll(filepath.Dir(name), 0o755)
	if err != nil {
		t.Fatal(err)
	}
	err = os.WriteFile(name, []byte(text), 0o640)
	if err != nil {
		t.Fatal(err)
	}
}

// tree returns every file and folder outside the state folder, and not the
// folder that it is in.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(name string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, name)
		if err != nil {
			return err
		}
		if e.IsDir() {
			if rel == StateDir {
				return fs.SkipDir
			}
			if rel != filepath.Dir(StateDir) {
				files[filepath.ToSlash(rel)+"/"] = ""
			}
			return nil
		}
		data, err := os.ReadFile(name)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func onlyFiles(all map[string]string) map[string]string {
	files := maps.Clone(all)
	maps.DeleteFunc(files, func(name, _ string) bool { return strings.HasSuffix(name, "/") })
	return files
}

// steps lists every point at which a save can be made to fail.
func steps(t *testing.T) (names []string) {
	t.Helper()
	s, _ := newSite(t)
	s.step = func(name string) error {
		names = append(names, name)
		return nil
	}
	err := s.Apply(t.Context(), testBatch())
	if err != nil {
		t.Fatal(err)
	}
	if len(names) < len(testBatch().Edits)+3 {
		t.Fatalf("only %q", names)
	}
	return names
}

func TestApply(t *testing.T) {
	s, dir := newSite(t)
	err := s.Apply(t.Context(), testBatch())
	if err != nil {
		t.Fatal(err)
	}
	got := tree(t, dir)
	if !maps.Equal(onlyFiles(got), after) {
		t.Errorf("got %q, want %q", onlyFiles(got), after)
	}
	_, exists := got["content/c/"]
	if exists {
		t.Error("the folder of the deleted file is still there")
	}
	info, err := os.Stat(filepath.Join(dir, "content/a.md"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Errorf("permissions became %v", info.Mode())
	}
	// A saved batch is returned until it is confirmed.
	for range 2 {
		saved, err := s.Recover(t.Context())
		if err != nil || len(saved) != 1 || saved[0].ID != "batch-1" || saved[0].Author != "Ann" {
			t.Fatalf("Recover = %+v, %v", saved, err)
		}
	}
	err = s.Confirm(t.Context(), "batch-1")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := s.Recover(t.Context())
	if err != nil || len(saved) != 0 {
		t.Fatalf("after Confirm, Recover = %+v, %v", saved, err)
	}
}

func TestFailurePartwayChangesNothing(t *testing.T) {
	for _, step := range steps(t) {
		t.Run(step, func(t *testing.T) {
			s, dir := newSite(t)
			want := tree(t, dir)
			s.step = func(name string) error {
				if name == step {
					return errForced
				}
				return nil
			}
			err := s.Apply(t.Context(), testBatch())
			if !errors.Is(err, errForced) || !errors.Is(err, ErrSaving) {
				t.Fatalf("error = %v", err)
			}
			got := tree(t, dir)
			if !maps.Equal(got, want) {
				t.Errorf("got %q, want %q", got, want)
			}
			saved, err := s.Recover(t.Context())
			if err != nil || len(saved) != 0 {
				t.Errorf("Recover = %+v, %v", saved, err)
			}
		})
	}
}

func TestCrashPartwayIsTakenBack(t *testing.T) {
	for _, step := range steps(t) {
		t.Run(step, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for name, text := range before {
				writeFile(t, dir, name, text)
			}
			want := tree(t, dir)
			crash(t, dir, step)
			// An edit made by hand after the crash to a file the save had
			// not reached yet is kept.
			s := openSite(t, dir)
			_, err := s.root.Stat(stagedFile(3))
			if err == nil {
				writeFile(t, dir, "content/b/index.md", "by hand")
				want["content/b/index.md"] = "by hand"
			}
			saved, err := s.Recover(t.Context())
			if err != nil || len(saved) != 0 {
				t.Fatalf("Recover = %+v, %v", saved, err)
			}
			got := tree(t, dir)
			if !maps.Equal(got, want) {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

// TestCrashWhileTakingBack stops the clean-up itself partway, then runs it
// again.
func TestCrashWhileTakingBack(t *testing.T) {
	for _, stop := range []string{"restore 0", "restore 1", "restore 2", "restore 3"} {
		dir := t.TempDir()
		for name, text := range before {
			writeFile(t, dir, name, text)
		}
		want := tree(t, dir)
		crash(t, dir, "commit")
		s := openSite(t, dir)
		s.step = func(name string) error {
			if name == stop {
				return errForced
			}
			return nil
		}
		_, err := s.Recover(t.Context())
		if !errors.Is(err, ErrRollingBack) {
			t.Fatalf("%s: error = %v", stop, err)
		}
		s.step = nil
		_, err = s.Recover(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		got := tree(t, dir)
		if !maps.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", stop, got, want)
		}
	}
}

func TestCrashThenHandEditOfASavedFile(t *testing.T) {
	dir := t.TempDir()
	for name, text := range before {
		writeFile(t, dir, name, text)
	}
	want := tree(t, dir)
	crash(t, dir, "commit")
	writeFile(t, dir, "content/a.md", "by hand")
	halfDone := tree(t, dir)
	s := openSite(t, dir)
	_, err := s.Recover(t.Context())
	if !errors.Is(err, ErrFileInTheWay) {
		t.Fatalf("error = %v", err)
	}
	if !maps.Equal(tree(t, dir), halfDone) {
		t.Error("files changed though the clean-up was blocked")
	}
	copied, err := os.ReadFile(filepath.Join(dir, blockedDir, "content/a.md.before"))
	if err != nil || string(copied) != "a1" {
		t.Fatalf("copy = %q, %v", copied, err)
	}
	writeFile(t, dir, "content/a.md", "a1")
	_, err = s.Recover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(tree(t, dir), want) {
		t.Errorf("got %q", tree(t, dir))
	}
}

func crash(t *testing.T, dir, step string) {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(program)
	cmd.Env = append(os.Environ(), crashDir+"="+dir, crashStep+"="+step)
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState.ExitCode() != 3 {
		t.Fatalf("the save did not stop at %q: %v\n%s", step, err, out)
	}
}

func TestApplyRefusesAChangedFile(t *testing.T) {
	s, dir := newSite(t)
	writeFile(t, dir, "content/b/index.md", "by hand")
	want := tree(t, dir)
	err := s.Apply(t.Context(), testBatch())
	if !errors.Is(err, sitefiles.ErrFileChanged) {
		t.Fatalf("error = %v", err)
	}
	if !maps.Equal(tree(t, dir), want) {
		t.Error("files changed")
	}
}

func TestApplyKeepsAnEditMadeDuringTheSave(t *testing.T) {
	s, dir := newSite(t)
	want := tree(t, dir)
	want["content/b/index.md"] = "by hand"
	s.step = func(name string) error {
		if name == "edit 3" {
			writeFile(t, dir, "content/b/index.md", "by hand")
		}
		return nil
	}
	err := s.Apply(t.Context(), testBatch())
	if !errors.Is(err, sitefiles.ErrFileChanged) {
		t.Fatalf("error = %v", err)
	}
	if !maps.Equal(tree(t, dir), want) {
		t.Errorf("got %q", tree(t, dir))
	}
}

func TestApplyRefusesPathsOutsideAndLinks(t *testing.T) {
	s, dir := newSite(t)
	outside := filepath.Join(t.TempDir(), "secret.md")
	err := os.WriteFile(outside, []byte("s"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	err = os.Symlink(outside, filepath.Join(dir, "content/link.md"))
	if err != nil {
		t.Skip("no links here:", err)
	}
	// A folder link that stays in the site, but leads out of the page's folder.
	err = os.Symlink("../../static", filepath.Join(dir, "content/b/static"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []sitefiles.Path{"../x.md", "/etc/x", "content/link.md", "content/b", "content/b/static/x.js", "content/b/static/other.txt"} {
		err = s.Apply(t.Context(), sitefiles.Batch{ID: "x", Edits: []sitefiles.Edit{
			{Path: name, After: sitefiles.FileContent([]byte("n"))},
		}})
		if err == nil {
			t.Errorf("%s was written", name)
		}
	}
	files, err := s.List(t.Context(), "content")
	if err != nil || len(files) != 4 {
		t.Errorf("List = %q, %v", files, err)
	}
}

// TestApplyMakesAFileWithItsPermissions checks what an undo of a deletion
// relies on.
func TestApplyMakesAFileWithItsPermissions(t *testing.T) {
	s, dir := newSite(t)
	for name, want := range map[sitefiles.Path]fs.FileMode{"content/run.sh": 0o755, "content/private.txt": 0o600, "content/plain.txt": 0} {
		after := sitefiles.FileContent([]byte("x"))
		after.Mode = want
		err := s.Apply(t.Context(), sitefiles.Batch{ID: string(name), Edits: []sitefiles.Edit{{Path: name, After: after}}})
		if err != nil {
			t.Fatal(err)
		}
		if want == 0 {
			want = 0o644
		}
		mode, err := s.Mode(t.Context(), name)
		info, statErr := os.Stat(filepath.Join(dir, string(name)))
		if err != nil || statErr != nil || mode != want || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v, %v; want %v", name, mode, err, statErr, want)
		}
	}
	_, err := s.Mode(t.Context(), "content/none")
	if !errors.Is(err, sitefiles.ErrNotFound) {
		t.Errorf("no file: %v", err)
	}
}

// TestSettingsBesideTheState checks that the site's settings, which are next to
// the state folder, are files of the site like any other.
func TestSettingsBesideTheState(t *testing.T) {
	const settings = ".javert/config.yaml"
	s, dir := newSite(t)
	writeFile(t, dir, settings, "ignore: []")
	_, err := s.Recover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, err = os.Stat(filepath.Join(dir, StateDir))
	if err == nil {
		t.Error("a site that nothing was saved to was written to")
	}
	err = s.Apply(t.Context(), testBatch())
	if err != nil {
		t.Fatal(err)
	}
	files, err := s.List(t.Context(), ".")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(files, settings) {
		t.Errorf("the settings are not in %q", files)
	}
	for _, file := range files {
		if strings.HasPrefix(string(file), StateDir) {
			t.Errorf("%s is listed", file)
		}
	}
	_, err = os.Stat(filepath.Join(dir, ".javert/.gitignore"))
	if err == nil {
		t.Error("Git would ignore the settings")
	}
}

// TestEarlierIgnoreFile checks that Git sees the settings of a site whose
// .javert an earlier Javert hid, and that an ignore file of the user's stays.
func TestEarlierIgnoreFile(t *testing.T) {
	const ignore = ".javert/.gitignore"
	s, dir := newSite(t)
	for _, name := range []string{"config.yaml", "lock", "journal.json", "settle", "scratch", "saved/a.json", "staged/0", "blocked/0"} {
		writeFile(t, dir, ".javert/"+name, "x")
	}
	writeFile(t, dir, ignore, "*\n")
	_, err := s.Recover(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	if got := git("status", "--porcelain", "-uall", "--", ".javert"); got != "?? .javert/config.yaml" {
		t.Errorf("Git sees\n%s", got)
	}
	writeFile(t, dir, ignore, "mine\n")
	_, err = s.Recover(t.Context())
	data, readErr := os.ReadFile(filepath.Join(dir, ignore))
	if err != nil || readErr != nil || string(data) != "mine\n" {
		t.Errorf("%q, %v, %v", data, err, readErr)
	}
}
