package javertpkg

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"

	"github.com/newclarity/javert/javertpkg/javert"
)

// output is what a command writes, which a test can read meanwhile.
type output struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.text.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.text.String()
}

// newHome keeps the tests away from the user's own Javert.
func newHome(t *testing.T) (home, state string) {
	t.Helper()
	home = t.TempDir()
	state = filepath.Join(home, "state")
	t.Setenv("HOME", home)
	t.Setenv(javert.StateDirEnv, state)
	return home, state
}

func javertRun(words ...string) (code int, text string) {
	var out output
	code = Run(context.Background(), words, dt.NewStdIO(&out, &out))
	return code, out.String()
}

func want(t *testing.T, ok bool, text string, words ...string) {
	t.Helper()
	code, got := javertRun(words...)
	if (code == 0) != ok || !strings.Contains(got, text) {
		t.Errorf("javert %s: exit %d, %q; want %q", strings.Join(words, " "), code, got, text)
	}
}

func newSite(t *testing.T) (dir string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "ice")
	err := os.Mkdir(dir, 0o755)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "hugo.toml"), []byte("baseURL = 'https://ice.test/'\n"), 0o644)
	}
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestSiteCommands(t *testing.T) {
	newHome(t)
	dir := newSite(t)
	want(t, true, "no sites yet", "site", "list")
	want(t, true, "Added ice.test, in ", "site", "add", dir)
	want(t, true, "ice.test", "site", "list")
	want(t, false, "in the list already", "site", "add", dir)
	want(t, false, "", "site", "add", filepath.Join(dir, "missing"))
	want(t, false, "", "site", "remove", "other")
	want(t, true, "forgot ice.test", "site", "remove", "ice.test")
	want(t, true, "Added frozen", "site", "add", dir, "--name", "frozen")
	want(t, true, "no sites yet", "site", "list", "--state-dir", filepath.Join(t.TempDir(), "other"))
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Errorf("the site's folder has %v, %v", entries, err)
	}
}

func TestWhereTheStateIs(t *testing.T) {
	home, state := newHome(t)
	want(t, true, "", "site", "list")
	_, err := os.Stat(state)
	if err != nil {
		t.Error(err)
	}
	t.Setenv(javert.StateDirEnv, "")
	want(t, true, "", "site", "list")
	info, err := os.Stat(filepath.Join(home, ".config", "javert"))
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("%v, %v", info, err)
	}
}

func TestServeAndPair(t *testing.T) {
	_, state := newHome(t)
	want(t, false, "not running", "pair")
	want(t, true, "Nothing is paired", "pair", "list")
	want(t, false, "no such pairing", "pair", "remove", "x")
	ctx, cancel := context.WithCancel(t.Context())
	var out output
	done := make(chan int, 1)
	go func() { done <- Run(ctx, []string{"serve"}, dt.NewStdIO(&out, &out)) }()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end) && !strings.Contains(out.String(), "is running at"); {
		time.Sleep(10 * time.Millisecond)
	}
	want(t, false, "already running", "serve")
	code, text := javertRun("pair")
	if code != 0 || !regexp.MustCompile(`Your code is  \d+-\w{3}-\w{3}-\w{3}\n`).MatchString(text) {
		t.Errorf("exit %d, %q", code, text)
	}
	cancel()
	select {
	case code = <-done:
		if code != 0 {
			t.Errorf("serve: exit %d, %s", code, out.String())
		}
	case <-time.After(15 * time.Second):
		t.Error("the service does not stop")
	}
	want(t, false, "not running", "pair")
	left, err := filepath.Glob(filepath.Join(state, "service.json"))
	if err != nil || len(left) != 0 {
		t.Errorf("left %q, %v", left, err)
	}
}

func TestHelpNamesEveryCommand(t *testing.T) {
	newHome(t)
	want(t, true, "serve", "help")
	want(t, true, "remove", "help", "site")
	want(t, false, "", "nonsense")
}

// TestServeRefusesAnUnclearLiveCheck checks that nothing starts, and that the
// message says what to write.
func TestServeRefusesAnUnclearLiveCheck(t *testing.T) {
	newHome(t)
	t.Setenv(javert.LiveCheckEnv, "nope")
	want(t, false, javert.LiveCheckEnv+" must be on or off", "serve")
	want(t, false, "nope", "serve")
}
