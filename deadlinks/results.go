package deadlinks

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const resultsFile = "links.json"

// link is what is known about one link to another site.
type link struct {
	// Pages have the link, by the paths of their URLs.
	Pages []Page `json:"pages"`
	// Checked is when it was last tried.
	Checked time.Time `json:"checked"`
	// Reason is why the last try failed, or "", and Missing whether the other
	// site said that nothing is there.
	Reason  string `json:"reason,omitempty"`
	Missing bool   `json:"missing,omitempty"`
	// Since is the first of the tries that failed one after another.
	Since *time.Time `json:"since,omitempty"`
}

// Page is one that has a link.
type Page struct {
	// Path is the content file, or "" if the page has none.
	Path string `json:"path"`
	URL  string `json:"url"`
}

// dead reports whether a link is to be shown. A site can be out for a while, so
// a failure counts only if it was there on another day too.
func (l *link) dead() bool {
	return l.Since != nil && (l.Missing || day(*l.Since) != day(l.Checked))
}

func day(at time.Time) string { return at.Local().Format(time.DateOnly) }

// learn takes in the answer of a try.
func (l *link) learn(got answer, now time.Time) {
	l.Checked = now
	switch got.verdict {
	case missing, failing:
		l.Reason, l.Missing = got.reason, got.verdict == missing
		if l.Since == nil {
			l.Since = &now
		}
	case fine:
		l.Reason, l.Missing, l.Since = "", false, nil
	case refused:
		// It says nothing, so what was known stays known, unless that was only
		// a failure too.
		if !l.Missing {
			l.Reason, l.Since = "", nil
		}
	}
}

// results is what is kept from one check to the next.
type results struct {
	// Finished is when the last check ended.
	Finished time.Time        `json:"finished"`
	Links    map[string]*link `json:"links"`
}

func readResults(dir string) (r results, err error) {
	var data []byte

	data, err = os.ReadFile(filepath.Join(dir, resultsFile))
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
		goto end
	}
	if err == nil {
		err = json.Unmarshal(data, &r)
	}
end:
	if r.Links == nil {
		r.Links = map[string]*link{}
	}
	if err != nil {
		err = NewErr(ErrResults, err)
	}
	return r, err
}

// write replaces the file whole, so that a reader never sees a part of it.
func (r results) write(dir string) (err error) {
	var data []byte
	var temp string

	data, err = json.Marshal(r)
	if err != nil {
		goto end
	}
	temp = filepath.Join(dir, resultsFile+".tmp")
	err = os.WriteFile(temp, data, 0o600)
	if err == nil {
		err = os.Rename(temp, filepath.Join(dir, resultsFile))
	}
end:
	if err != nil {
		err = NewErr(ErrResults, err)
	}
	return err
}

// DeadLink is a link to another site with nothing at its end.
type DeadLink struct {
	URL, Reason string
	// Since is when it was first seen not to work.
	Since time.Time
	Pages []Page
}

func (r results) dead() (list []DeadLink) {
	for url, l := range r.Links {
		if l.dead() {
			list = append(list, DeadLink{URL: url, Reason: l.Reason, Since: *l.Since, Pages: l.Pages})
		}
	}
	slices.SortFunc(list, func(a, b DeadLink) int { return strings.Compare(a.URL, b.URL) })
	return list
}
