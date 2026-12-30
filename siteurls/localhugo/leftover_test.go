package localhugo

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/mikeschinkel/go-dt"
)

func TestLeftovers(t *testing.T) {
	needHugo(t)
	previews := t.TempDir()
	p := newPreview(t, newSite(t, map[string]string{"hugo.yaml": "", "layouts/all.html": previewLayout, "content/a.md": "x\n"}))
	p.Work = dt.DirPath(filepath.Join(previews, "site"))
	left := func() Leftovers {
		t.Helper()
		l, err := FindLeftovers(dt.DirPath(previews))
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	s, _, err := p.Serve(t.Context(), []Draft{draftOf("content/a.md", "A", 1)})
	if err != nil {
		t.Fatal(err)
	}
	stop(t, s)
	if len(left().files) > 0 {
		t.Error("a server that was stopped is still in a record")
	}

	// Nobody stops this one.
	s, _, err = p.Serve(t.Context(), []Draft{draftOf("content/a.md", "A", 1)})
	if err != nil {
		t.Fatal(err)
	}
	// This is something else, with the number that another server had.
	other := exec.Command("sleep", "30")
	err = other.Start()
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() {
		_ = other.Wait()
		close(ended)
	}()
	gone, err := os.MkdirTemp("", tempPrefix)
	if err != nil {
		t.Fatal(err)
	}
	keep := t.TempDir()
	for name, r := range map[string]record{"server-1.json": {PID: other.Process.Pid, Dir: gone}, "server-2.json": {PID: other.Process.Pid, Dir: keep}} {
		data, err := json.Marshal(r)
		if err == nil {
			err = os.WriteFile(filepath.Join(string(p.Work), name), data, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	stopped, err := left().Stop(t.Context())
	if err != nil || stopped != 1 {
		t.Errorf("stopped %d, %v", stopped, err)
	}
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Error("the server still runs")
	}
	select {
	case <-ended:
		t.Error("a program that is not Hugo was stopped")
	default:
	}
	for dir, want := range map[string]bool{s.dir: false, gone: false, keep: true} {
		_, err = os.Stat(dir)
		if (err == nil) != want {
			t.Errorf("%s: %v", dir, err)
		}
	}
	if len(left().files) > 0 {
		t.Errorf("records are left: %v", left().files)
	}
	err = other.Process.Kill()
	if err != nil {
		t.Error(err)
	}
}
