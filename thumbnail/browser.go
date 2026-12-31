package thumbnail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mikeschinkel/go-dt"
)

const (
	// pictureSize is that of a small laptop's window, so that a site shows as
	// it does there.
	pictureSize = "1280,800"
	// shotWait is how long the browser may take.
	shotWait = 30 * time.Second
	// settleTime is how many milliseconds the page thinks that it had for
	// what moves in. It does not take that long.
	settleTime = "5000"

	profilePrefix = "javert-browser-"
	recordPattern = "browser-*.json"
	pictureName   = "picture.png"
)

// browserPlaces are where Chromium browsers are, by their full path or by name.
var browserPlaces = []string{
	"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
	"/Applications/Chromium.app/Contents/MacOS/Chromium",
	"/Applications/Brave Browser.app/Contents/MacOS/Brave Browser",
	"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
	"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "brave-browser", "microsoft-edge",
	`C:\Program Files\Google\Chrome\Application\chrome.exe`,
	`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
}

// FindBrowser returns a Chromium browser that is installed, or "".
func FindBrowser() (browser string) {
	home, _ := os.UserHomeDir()
	for _, place := range browserPlaces {
		found, err := exec.LookPath(place)
		if err != nil && home != "" && strings.HasPrefix(place, "/Applications/") {
			found, err = exec.LookPath(filepath.Join(home, place))
		}
		if err == nil {
			browser = found
			break
		}
	}
	return browser
}

// closed lets a browser reach one address only. The browser sends all its
// requests here, also those for other sites and its own, and they end here.
// So a picture never counts as a visit, and nobody learns of it.
type closed struct {
	// host is the one that is served, as in localhost:1234.
	host string
	site http.Handler
}

func (c closed) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead || r.Host != c.host {
		http.Error(w, "Nothing outside the site is loaded for a picture.", http.StatusForbidden)
		return
	}
	c.site.ServeHTTP(w, r)
}

// record says that a browser was started, for the case that Javert is killed
// and cannot end it.
type record struct {
	PID int `json:"pid"`
	// Profile is the browser's temporary folder. Its name is random, and it is
	// in the browser's arguments, so that nothing else is taken for it.
	Profile string `json:"profile"`
}

func profileFlag(dir string) string { return "--user-data-dir=" + dir }

// shoot has a browser make a picture of a page. proxy is what all its requests
// go to. The profile is new, so nothing of the user's is in the picture.
func shoot(ctx context.Context, browser string, work dt.DirPath, proxy, page string) (picture []byte, err error) {
	var dir, file, note string
	var data []byte
	var cmd *exec.Cmd
	var out bytes.Buffer
	var ended error

	ctx, cancel := context.WithTimeout(ctx, shotWait)
	defer cancel()
	dir, err = os.MkdirTemp("", profilePrefix)
	if err != nil {
		goto end
	}
	file = filepath.Join(dir, pictureName)
	cmd = exec.CommandContext(ctx, browser, "--headless=new", profileFlag(dir), "--screenshot="+file,
		"--window-size="+pictureSize, "--hide-scrollbars", "--force-prefers-reduced-motion", "--virtual-time-budget="+settleTime,
		"--proxy-server="+proxy, "--proxy-bypass-list=<-loopback>",
		"--no-first-run", "--no-default-browser-check", "--disable-extensions", "--disable-sync", "--disable-background-networking",
		"--disable-component-update", "--disable-default-apps", "--mute-audio", "--use-mock-keychain", "--password-store=basic", page)
	alone(cmd)
	cmd.Cancel = func() error { return endGroup(cmd.Process.Pid) }
	cmd.Stdout, cmd.Stderr = &out, &out
	// What the browser started can hold its output open.
	cmd.WaitDelay = time.Second
	err = cmd.Start()
	if err != nil {
		goto end
	}
	note = filepath.Join(string(work), strings.Replace(recordPattern, "*", strconv.Itoa(cmd.Process.Pid), 1))
	data, err = json.Marshal(record{PID: cmd.Process.Pid, Profile: dir})
	if err == nil {
		err = os.WriteFile(note, data, 0o600)
	}
	if err != nil {
		// Without the note it could be left behind.
		cancel()
	}
	// It is no loss if it runs as fast as others.
	_ = slowDown(cmd.Process.Pid)
	ended = cmd.Wait()
	err = errors.Join(err, ctx.Err(), endGroup(cmd.Process.Pid), os.Remove(note))
	if err != nil {
		goto end
	}
	picture, err = os.ReadFile(file)
	if err != nil {
		goto end
	}
	// A browser can fail while it ends, when the picture is there already. So
	// the picture says whether it went well, and not how the browser ended.
	_, err = png.Decode(bytes.NewReader(picture))
	if err != nil {
		err = NewErr(ErrNotPicture, err)
	}
end:
	if err != nil {
		err = NewErr(ErrBrowser, "output", strings.TrimSpace(tail(out.String())), errors.Join(err, ended))
	}
	if dir != "" {
		err = errors.Join(err, removeProfile(dir))
	}
	return picture, err
}

// maxOutput is how much of what a browser prints is kept for the log.
const maxOutput = 500

func tail(text string) string { return text[max(0, len(text)-maxOutput):] }

// removeProfile removes a profile, in which a browser that was just ended can
// still be writing.
func removeProfile(dir string) (err error) {
	for range 10 {
		err = os.RemoveAll(dir)
		if err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

// Leftovers are browsers that an earlier Javert started and may not have ended.
type Leftovers struct {
	files []string
}

// FindLeftovers looks for them in Work folders that are in dir. Call it before
// a picture is made, by a program that knows that no other Javert runs.
func FindLeftovers(dir dt.DirPath) (l Leftovers, err error) {
	l.files, err = filepath.Glob(filepath.Join(string(dir), "*", recordPattern))
	return l, err
}

// End ends those that still run, and removes their profiles.
func (l Leftovers) End(ctx context.Context) (ended int, err error) {
	var errs []error

	for _, file := range l.files {
		did, err := endLeftover(ctx, file)
		errs = append(errs, err)
		if did {
			ended++
		}
	}
	return ended, errors.Join(errs...)
}

func endLeftover(ctx context.Context, file string) (ended bool, err error) {
	var r record
	var data []byte

	data, err = os.ReadFile(file)
	if err != nil {
		goto end
	}
	err = json.Unmarshal(data, &r)
	if err != nil || !filepath.IsAbs(r.Profile) || filepath.Clean(r.Profile) != r.Profile || !strings.HasPrefix(filepath.Base(r.Profile), profilePrefix) {
		// It says nothing that could be acted on.
		err = os.Remove(file)
		goto end
	}
	if r.runs(ctx) {
		err = endGroup(r.PID)
		ended = err == nil
	}
	err = errors.Join(err, removeProfile(r.Profile), os.Remove(file))
end:
	return ended, err
}

// runs reports whether the process is still that browser, and not another
// program that got its number since.
func (r record) runs(ctx context.Context) bool {
	out, err := exec.CommandContext(ctx, "ps", "-ww", "-o", "command=", "-p", strconv.Itoa(r.PID)).Output()
	return err == nil && strings.Contains(string(out), profileFlag(r.Profile))
}
