package publish

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const lastFile = "staging.json"

// Last is the last time that a site was published to its staging site.
type Last struct {
	ID       string    `json:"id"`
	State    State     `json:"state"`
	Finished time.Time `json:"finished"`
}

func writeLast(work string, p Publication) (err error) {
	var temp *os.File
	var data []byte

	data, err = json.Marshal(Last{ID: p.ID, State: p.State, Finished: p.Finished})
	if err != nil {
		goto end
	}
	temp, err = os.CreateTemp(work, lastFile+".*")
	if err != nil {
		goto end
	}
	_, err = temp.Write(data)
	err = errors.Join(err, temp.Close())
	if err == nil {
		err = os.Rename(temp.Name(), filepath.Join(work, lastFile))
	}
	if err != nil {
		err = errors.Join(err, os.Remove(temp.Name()))
	}
end:
	return err
}

// LastStaging returns the last publication to the staging site, or nil if there
// was none. Unlike Find it knows those of an earlier run and of the command line,
// but the end of one only.
func (d *Desk) LastStaging() (last *Last, err error) {
	var data []byte

	d.mu.Lock()
	for _, e := range d.list {
		if e.Target == Staging && e.State == Running {
			last = &Last{ID: e.ID, State: e.State}
		}
	}
	d.mu.Unlock()
	if last != nil {
		goto end
	}
	data, err = os.ReadFile(filepath.Join(string(d.site.Work), lastFile))
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
		goto end
	}
	if err == nil {
		last = &Last{}
		err = json.Unmarshal(data, last)
	}
end:
	return last, err
}
