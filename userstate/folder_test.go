package userstate

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/mikeschinkel/go-dt"
)

type counter struct{ N int }

func newFolder(t *testing.T) (f *Folder) {
	t.Helper()
	f, err := Open(dt.DirPath(filepath.Join(t.TempDir(), "a", "state")))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func wantMode(t *testing.T, path string, want fs.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != want {
		t.Errorf("%s has mode %v, want %v", path, info.Mode().Perm(), want)
	}
}

func TestFilesArePrivate(t *testing.T) {
	f := newFolder(t)
	var c counter
	err := f.Update("c.json", &c, func() error { c.N = 1; return nil })
	if err != nil {
		t.Fatal(err)
	}
	database, err := f.Private("databases", "x.db")
	if err != nil {
		t.Fatal(err)
	}
	release, held, err := f.Hold("held.lock")
	if err != nil || !held {
		t.Fatal(held, err)
	}
	defer func() { _ = release() }()
	dir := string(f.Dir())
	wantMode(t, dir, 0o700)
	wantMode(t, filepath.Join(dir, "databases"), 0o700)
	for _, file := range []string{filepath.Join(dir, "c.json"), string(database), filepath.Join(dir, "held.lock"), filepath.Join(dir, "state.lock")} {
		wantMode(t, file, 0o600)
	}
}

func TestOpenRefusesAFolderThatOthersCanOpen(t *testing.T) {
	dir := t.TempDir()
	err := os.Chmod(dir, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Open(dt.DirPath(dir))
	if !errors.Is(err, ErrNotPrivate) {
		t.Errorf("got %v", err)
	}
	wantMode(t, dir, 0o755)
}

func TestFailedChangeWritesNothing(t *testing.T) {
	f := newFolder(t)
	c := counter{}
	err := f.Update("c.json", &c, func() error { c.N = 1; return nil })
	if err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	err = f.Update("c.json", &c, func() error { c.N = 2; return boom })
	if !errors.Is(err, boom) {
		t.Errorf("got %v", err)
	}
	c = counter{}
	err = f.Read("c.json", &c)
	if err != nil || c.N != 1 {
		t.Errorf("read %+v, %v", c, err)
	}
	left, err := filepath.Glob(filepath.Join(string(f.Dir()), "*.tmp"))
	if err != nil || len(left) > 0 {
		t.Errorf("left %q, %v", left, err)
	}
}

func TestBrokenFileIsKept(t *testing.T) {
	f := newFolder(t)
	file := filepath.Join(string(f.Dir()), "c.json")
	err := os.WriteFile(file, []byte(`{"N": 1`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	var c counter
	err = f.Update("c.json", &c, func() error { c.N = 2; return nil })
	if !errors.Is(err, ErrReading) {
		t.Errorf("got %v", err)
	}
	data, err := os.ReadFile(file)
	if err != nil || !strings.HasPrefix(string(data), `{"N": 1`) {
		t.Errorf("the file is now %q, %v", data, err)
	}
}

func TestUpdatesDoNotLoseEachOther(t *testing.T) {
	const writers, times = 5, 10
	f := newFolder(t)
	var group sync.WaitGroup
	for range writers {
		group.Go(func() {
			// Each acts as a program of its own.
			own, err := Open(f.Dir())
			if err != nil {
				t.Error(err)
				return
			}
			for range times {
				var c counter
				err = own.Update("c.json", &c, func() error { c.N++; return nil })
				if err != nil {
					t.Error(err)
				}
			}
		})
	}
	group.Wait()
	var c counter
	err := f.Read("c.json", &c)
	if err != nil || c.N != writers*times {
		t.Errorf("counted %d, %v", c.N, err)
	}
}

func TestHoldIsForOne(t *testing.T) {
	f := newFolder(t)
	release, held, err := f.Hold("held.lock")
	if err != nil || !held {
		t.Fatal(held, err)
	}
	_, again, err := f.Hold("held.lock")
	if err != nil || again {
		t.Errorf("held twice: %v, %v", again, err)
	}
	err = release()
	if err != nil {
		t.Fatal(err)
	}
	release, held, err = f.Hold("held.lock")
	if err != nil || !held {
		t.Fatal(held, err)
	}
	err = release()
	if err != nil {
		t.Error(err)
	}
}
