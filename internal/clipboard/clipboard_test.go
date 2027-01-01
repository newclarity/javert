package clipboard

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// standIns makes programs, and lets only those be found, so that no test
// touches the real clipboard. Returns their folder.
func standIns(t *testing.T, scripts map[string]string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
	dir := t.TempDir()
	for name, script := range scripts {
		err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755)
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv("OUT", filepath.Join(dir, "out"))
	return dir
}

func TestCopiesWithTheFirstProgramThereIs(t *testing.T) {
	const keep = `echo "${0##*/} $*" > "$OUT"; /bin/cat >> "$OUT"`
	tests := []struct {
		system    string
		installed []string
		want      string
	}{
		{"darwin", []string{"pbcopy"}, "pbcopy \n"},
		{"windows", []string{"clip.exe"}, "clip.exe \n"},
		{"linux", []string{"wl-copy", "xclip", "xsel"}, "wl-copy \n"},
		{"linux", []string{"xclip", "xsel"}, "xclip -selection clipboard\n"},
		{"linux", []string{"xsel"}, "xsel --clipboard --input\n"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			scripts := map[string]string{}
			for _, name := range tt.installed {
				scripts[name] = keep
			}
			dir := standIns(t, scripts)
			err := copyWith(t.Context(), programs(tt.system), "3-K7Q-F9M-2PX", 10*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(dir, "out"))
			if err != nil || string(got) != tt.want+"3-K7Q-F9M-2PX" {
				t.Errorf("got %q, %v", got, err)
			}
		})
	}
}

func TestSaysWhenNothingWasCopied(t *testing.T) {
	tests := []struct {
		name    string
		scripts map[string]string
		want    error
	}{
		{"none installed", nil, ErrNoProgram},
		{"it fails", map[string]string{"pbcopy": "exit 1"}, ErrNotCopied},
		{"it hangs", map[string]string{"pbcopy": "exec /bin/sleep 60"}, ErrNotCopied},
		{"what it started hangs", map[string]string{"pbcopy": "/bin/sleep 5"}, ErrNotCopied},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			standIns(t, tt.scripts)
			start := time.Now()
			err := copyWith(t.Context(), programs("darwin"), "x", 300*time.Millisecond)
			if !errors.Is(err, tt.want) {
				t.Errorf("got %v", err)
			}
			if time.Since(start) > 4*time.Second {
				t.Errorf("it took %s", time.Since(start))
			}
		})
	}
}
