package localhugo

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mikeschinkel/go-dt"
)

// recordPattern matches the records of running servers in a Work folder.
const recordPattern = "server-*.json"

const endWait = 3 * time.Second

// record says that a server was started, for the case that Javert is killed
// and cannot stop it.
type record struct {
	PID int `json:"pid"`
	// Dir is the temporary folder of the server. Its name is random, and it is
	// in the server's arguments, so that nothing else is taken for the server.
	Dir string `json:"dir"`
}

func (s *Server) recordFile() string {
	return filepath.Join(string(s.preview.Work), strings.Replace(recordPattern, "*", strconv.Itoa(s.PID()), 1))
}

func (s *Server) writeRecord() (err error) {
	var data []byte

	data, err = json.Marshal(record{PID: s.PID(), Dir: s.dir})
	if err != nil {
		goto end
	}
	err = os.MkdirAll(string(s.preview.Work), 0o700)
	if err != nil {
		goto end
	}
	err = os.WriteFile(s.recordFile(), data, 0o600)
end:
	return err
}

// Leftovers are servers that an earlier Javert started and may not have
// stopped.
type Leftovers struct {
	files []string
}

// FindLeftovers looks for them in Work folders that are in dir. Call it before
// a server is started, by a program that knows that no other Javert runs.
func FindLeftovers(dir dt.DirPath) (l Leftovers, err error) {
	l.files, err = filepath.Glob(filepath.Join(string(dir), "*", recordPattern))
	return l, err
}

// Stop stops those that still run, and removes their drafts.
func (l Leftovers) Stop(ctx context.Context) (stopped int, err error) {
	var errs []error

	for _, file := range l.files {
		did, err := stopLeftover(ctx, file)
		errs = append(errs, err)
		if did {
			stopped++
		}
	}
	return stopped, errors.Join(errs...)
}

func stopLeftover(ctx context.Context, file string) (stopped bool, err error) {
	var r record
	var data []byte
	var process *os.Process

	data, err = os.ReadFile(file)
	if err != nil {
		goto end
	}
	err = json.Unmarshal(data, &r)
	if err != nil || !isTemporary(r.Dir) {
		// It says nothing that could be acted on.
		err = os.Remove(file)
		goto end
	}
	if !r.runs(ctx) {
		goto clean
	}
	process, err = os.FindProcess(r.PID)
	if err != nil {
		goto end
	}
	err = process.Signal(os.Interrupt)
	for end := time.Now().Add(endWait); err == nil && r.runs(ctx); time.Sleep(pollEvery) {
		if time.Now().After(end) {
			err = process.Kill()
			break
		}
	}
	if err != nil && !errors.Is(err, os.ErrProcessDone) {
		goto end
	}
	stopped = true
clean:
	err = errors.Join(os.RemoveAll(r.Dir), os.Remove(file))
end:
	return stopped, err
}

// isTemporary reports whether a folder has the kind of name that arrange gives
// one, so that a damaged record cannot have another folder removed.
func isTemporary(dir string) bool {
	return filepath.IsAbs(dir) && filepath.Clean(dir) == dir && strings.HasPrefix(filepath.Base(dir), tempPrefix)
}

// runs reports whether the process is still that server, and not another one
// that got its number since.
func (r record) runs(ctx context.Context) bool {
	out, err := exec.CommandContext(ctx, "ps", "-ww", "-o", "command=", "-p", strconv.Itoa(r.PID)).Output()
	return err == nil && strings.Contains(string(out), " server ") && strings.Contains(string(out), filepath.Join(r.Dir, overlayName))
}
