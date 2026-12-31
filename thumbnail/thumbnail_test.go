package thumbnail

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"
)

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		name = filepath.Join(dir, name)
		err := os.MkdirAll(filepath.Dir(name), 0o700)
		if err == nil {
			err = os.WriteFile(name, []byte(text), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func newMaker(t *testing.T, dir, work string, browser func() string) *Maker {
	t.Helper()
	m := NewMaker(Args{Dir: dt.DirPath(dir), Work: dt.DirPath(work), Browser: browser, Slot: make(chan struct{}, 1), Logger: slog.New(slog.NewTextHandler(t.Output(), nil))})
	t.Cleanup(m.Close)
	return m
}

// wait asks until the maker is done with what the site is now.
func wait(t *testing.T, m *Maker) (status Status) {
	t.Helper()
	m.mu.Lock()
	m.checked = time.Time{}
	m.mu.Unlock()
	m.Want()
	for end := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		m.mu.Lock()
		busy := m.checking
		status = Status{State: m.state, Version: m.note.Version}
		m.mu.Unlock()
		if !busy {
			return status
		}
		if time.Now().After(end) {
			t.Fatal("no picture in time")
		}
	}
}

func needHugo(t *testing.T) {
	t.Helper()
	_, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("Hugo is not installed")
	}
}

// fakeBrowser is a script that does what is asked of a browser: it puts a
// picture where --screenshot says.
func fakeBrowser(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("there is no shell")
	}
	name := filepath.Join(t.TempDir(), "browser")
	err := os.WriteFile(name, []byte("#!/bin/sh\nfor a; do case $a in --screenshot=*) out=${a#*=};; --user-data-dir=*) dir=${a#*=};; esac; done\n"+script), 0o700)
	if err != nil {
		t.Fatal(err)
	}
	return name
}

func TestPictureOfHomePage(t *testing.T) {
	needHugo(t)
	browser := FindBrowser()
	if browser == "" {
		t.Skip("no Chromium browser is installed")
	}
	// Nothing may ask this server, which stands for the rest of the world.
	var asked atomic.Int32
	outside := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	defer outside.Close()
	dir, work := t.TempDir(), t.TempDir()
	write(t, dir, map[string]string{
		"hugo.yaml": "baseURL: https://live.test/sub/\ntitle: Made\nmodule: {mounts: [{source: content, target: content}, {source: files, target: static/files}, {source: static, target: static}]}\n",
		"layouts/home.html": `<!doctype html><link rel="stylesheet" href="{{ "files/a.css" | relURL }}"><link rel="stylesheet" href="{{ "b.css" | relURL }}"><body>` +
			`<img src="` + outside.URL + `/visit"><script src="` + outside.URL + `/count.js"></script><script>fetch("` + outside.URL + `/x").catch(() => {})</script>`,
		"files/a.css":     "body { background: rgb(10, 200, 30); margin: 0; }",
		"static/b.css":    "body { border-left: 640px solid rgb(200, 10, 30); height: 100vh; box-sizing: border-box; }",
		"content/post.md": "---\ntitle: Post\n---\n",
	})
	m := newMaker(t, dir, work, func() string { return browser })
	first := wait(t, m)
	if first.State != Ready || first.Version == "" {
		t.Fatalf("%+v", first)
	}
	picture, version, err := m.Picture()
	if err != nil || version != first.Version {
		t.Fatal(version, err)
	}
	img, err := png.Decode(bytes.NewReader(picture))
	if err != nil {
		t.Fatal(err)
	}
	size := img.Bounds()
	if size.Dx() != 1280 || size.Dy() != 800 {
		t.Errorf("size %v", size)
	}
	for x, want := range map[int]color.NRGBA{20: {200, 10, 30, 255}, 1200: {10, 200, 30, 255}} {
		got := color.NRGBAModel.Convert(img.At(x, 780)).(color.NRGBA)
		if got != want {
			t.Errorf("at %d: %v, want %v", x, got, want)
		}
	}
	if asked.Load() != 0 {
		t.Errorf("the browser reached another address %d times", asked.Load())
	}

	// A new maker finds it, and makes another only if the site changes.
	m = newMaker(t, dir, work, func() string { t.Error("a picture is made again"); return "" })
	if again := wait(t, m); again != first {
		t.Errorf("%+v, want %+v", again, first)
	}
	write(t, dir, map[string]string{"files/a.css": "body { background: blue }"})
	m = newMaker(t, dir, work, func() string { return browser })
	if changed := wait(t, m); changed.State != Ready || changed.Version == first.Version {
		t.Errorf("after a change: %+v", changed)
	}
	left, _ := filepath.Glob(filepath.Join(work, recordPattern))
	if len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestNoPicture(t *testing.T) {
	needHugo(t)
	dir := t.TempDir()
	write(t, dir, map[string]string{"hugo.yaml": "title: Made\n", "layouts/home.html": "Home"})
	for name, browser := range map[string]string{
		"no browser":  "",
		"it fails":    fakeBrowser(t, "exit 3\n"),
		"no file":     fakeBrowser(t, "exit 0\n"),
		"not a image": fakeBrowser(t, "echo text > \"$out\"\n"),
	} {
		m := newMaker(t, dir, t.TempDir(), func() string { return browser })
		if got := wait(t, m); got != (Status{State: Unavailable}) {
			t.Errorf("%s: %+v", name, got)
		}
		_, _, err := m.Picture()
		if err != fs.ErrNotExist {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The picture counts, and not how the browser ends after it.
	var blank bytes.Buffer
	err := png.Encode(&blank, image.NewGray(image.Rect(0, 0, 2, 2)))
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, map[string]string{"blank.png": blank.String()})
	late := fakeBrowser(t, "cp '"+filepath.Join(dir, "blank.png")+"' \"$out\"\nexit 2\n")
	if got := wait(t, newMaker(t, dir, t.TempDir(), func() string { return late })); got.State != Ready {
		t.Errorf("it fails after the picture: %+v", got)
	}
	// It is not tried again until something changes.
	tries := 0
	m := newMaker(t, dir, t.TempDir(), func() string { tries++; return "" })
	wait(t, m)
	wait(t, m)
	write(t, dir, map[string]string{"layouts/home.html": "{{ if }}"})
	wait(t, m)
	if tries != 2 {
		t.Errorf("tried %d times", tries)
	}
}

// gone waits until a process has ended.
func gone(pid int) bool {
	for range 100 {
		out, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
		if len(bytes.TrimSpace(out)) == 0 || strings.HasPrefix(string(out), "Z") {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return false
}

func TestBrowserThatHangsIsEnded(t *testing.T) {
	needHugo(t)
	dir, work, notes := t.TempDir(), t.TempDir(), t.TempDir()
	write(t, dir, map[string]string{"hugo.yaml": "title: Made\n", "layouts/home.html": "Home"})
	pids := filepath.Join(notes, "pids")
	browser := fakeBrowser(t, "trap '' INT TERM\n(trap '' INT TERM; while :; do sleep 1; done) &\necho $$ $! $dir > "+pids+".new; mv "+pids+".new "+pids+"\nwhile :; do sleep 1; done\n")
	m := newMaker(t, dir, work, func() string { return browser })
	m.Want()
	var pid, child int
	var profile string
	for range 300 {
		text, err := os.ReadFile(pids)
		if err == nil {
			_, err = fmt.Sscan(string(text), &pid, &child, &profile)
			if err != nil {
				t.Fatal(err)
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("the browser did not start")
	}
	start := time.Now()
	m.Close()
	if time.Since(start) > 5*time.Second || !gone(pid) || !gone(child) {
		t.Errorf("the browser still runs after %v", time.Since(start))
	}
	_, err := os.Stat(profile)
	left, _ := filepath.Glob(filepath.Join(work, recordPattern))
	if err == nil || len(left) > 0 {
		t.Errorf("left behind: %v %v", profile, left)
	}
}

func TestLeftovers(t *testing.T) {
	state := t.TempDir()
	work := filepath.Join(state, "site")
	profile, err := os.MkdirTemp("", profilePrefix)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(profile) }()
	cmd := exec.Command(fakeBrowser(t, "trap '' TERM INT\nwhile :; do sleep 1; done\n"), profileFlag(profile))
	alone(cmd)
	err = cmd.Start()
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = cmd.Wait() }()
	other := exec.Command("sleep", "60")
	err = other.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Process.Kill(); _ = other.Wait() }()
	note := func(r record) string {
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	precious := t.TempDir()
	write(t, work, map[string]string{
		"browser-1.json": note(record{PID: cmd.Process.Pid, Profile: profile}),
		// Its number went to another program since.
		"browser-2.json": note(record{PID: other.Process.Pid, Profile: filepath.Join(os.TempDir(), profilePrefix+"gone")}),
		"browser-3.json": note(record{PID: other.Process.Pid, Profile: precious}),
		"browser-4.json": "{",
	})
	left, err := FindLeftovers(dt.DirPath(state))
	if err != nil {
		t.Fatal(err)
	}
	ended, err := left.End(context.Background())
	if ended != 1 || err != nil {
		t.Errorf("ended %d, %v", ended, err)
	}
	if !gone(cmd.Process.Pid) || gone(other.Process.Pid) {
		t.Error("the wrong program was ended")
	}
	_, err = os.Stat(profile)
	if err == nil {
		t.Error("the profile is still there")
	}
	_, err = os.Stat(precious)
	if err != nil {
		t.Error("a folder that is no profile was removed")
	}
	files, _ := filepath.Glob(filepath.Join(work, "*"))
	if len(files) != 0 {
		t.Errorf("left: %v", files)
	}
}
