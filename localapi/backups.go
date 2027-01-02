package localapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/pageedit"
	"github.com/newclarity/javert/publish"
	"github.com/newclarity/javert/sitefiles"
	"github.com/newclarity/javert/sitequery"
)

// backupReply is how the backups of a site are.
type backupReply struct {
	// State is on, off, ask or unavailable.
	State      string              `json:"state"`
	Repository *string             `json:"repository"`
	Visibility *publish.Visibility `json:"visibility"`
	Running    bool                `json:"running"`
	// Waiting is whether there is a snapshot that is not pushed.
	Waiting     bool           `json:"waiting"`
	LastSuccess *time.Time     `json:"last_success"`
	LastAttempt *backupAttempt `json:"last_attempt"`
	NextAttempt *time.Time     `json:"next_attempt"`
	LeftOut     []leftOutItem  `json:"left_out"`
	// Dismissed is whether the user does not want to be reminded to agree.
	Dismissed bool `json:"dismissed"`
}

type backupAttempt struct {
	Time    time.Time     `json:"time"`
	State   publish.State `json:"state"`
	Message string        `json:"message"`
}

const (
	backupOn          = "on"
	backupOff         = "off"
	backupAsks        = "ask"
	backupUnavailable = "unavailable"
)

func (s *Service) describeBackup(c *call, site *openSite) (r backupReply, err error) {
	var state publish.BackupState

	state, err = site.backups.State(c.Context())
	if err != nil {
		goto end
	}
	r = backupReply{State: backupOn, Repository: known(state.Repository), Visibility: known(state.Visibility), Running: state.Running, Waiting: state.Waiting,
		LastSuccess: known(state.LastSuccess), NextAttempt: known(site.nextBackup().UTC().Truncate(time.Second)), LeftOut: []leftOutItem{}, Dismissed: state.IsDismissed}
	switch {
	case state.Unavailable != "":
		r.State = backupUnavailable
	case state.Off:
		r.State = backupOff
	case state.Asks:
		r.State = backupAsks
	}
	if site.nextBackup().IsZero() {
		r.NextAttempt = nil
	}
	if state.LastAttempt != nil {
		r.LastAttempt = &backupAttempt{Time: state.LastAttempt.Time, State: publish.Done, Message: site.scrub.clean(state.LastAttempt.Message)}
		if state.LastAttempt.Failed != "" {
			r.LastAttempt.State = publish.Failure
		}
	}
	if state.Unavailable != "" {
		// Whatever went wrong before does not matter now.
		r.LastAttempt = &backupAttempt{Time: time.Now().UTC().Truncate(time.Second), State: publish.Failure, Message: site.scrub.clean(state.Unavailable)}
	}
	for _, l := range state.LeftOut {
		r.LeftOut = append(r.LeftOut, leftOutItem(l))
	}
	c.reply.Header().Set(etagHeader, etagOf(backupVersion(state)))
end:
	return r, err
}

// backupVersion is that of what PUT can change, and of what the user decides it by.
func backupVersion(s publish.BackupState) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%v %v %v %s %s", s.Off, s.Asks, s.IsDismissed, s.Repository, s.Visibility))
	return hex.EncodeToString(sum[:8])
}

func (s *Service) showBackup(c *call) (result any, err error) {
	site, err := s.site(c)
	if err == nil {
		result, err = s.describeBackup(c, site)
	}
	return result, err
}

type backupSettings struct {
	Enabled     *bool `json:"enabled"`
	AllowPublic *bool `json:"allow_public"`
	Dismissed   *bool `json:"dismissed"`
}

// setBackup turns backups on or off, and takes the user's yes for a repository that
// others can read.
func (s *Service) setBackup(c *call) (result any, err error) {
	var in backupSettings
	var reply backupReply
	var version *sitefiles.Version
	var state publish.BackupState

	site, err := s.site(c)
	if err != nil {
		goto end
	}
	version, err = c.version(false)
	if err != nil {
		goto end
	}
	err = c.decode(&in)
	if err != nil {
		goto end
	}
	state, err = site.backups.State(c.Context())
	if err != nil {
		goto end
	}
	if backupVersion(state) != string(*version) {
		err = newProblem(CodeFileChanged, "", nil).with("current_etag", etagOf(backupVersion(state)))
		goto end
	}
	if in.AllowPublic != nil {
		if state.Repository == "" {
			err = newProblem(CodeBackupUnavailable, site.scrub.clean(state.Unavailable), nil)
			goto end
		}
		err = s.shelf.sources.AllowBackup(state.Repository, *in.AllowPublic)
		if err != nil {
			goto end
		}
	}
	if in.Enabled != nil {
		err = site.backups.Turn(c.Context(), *in.Enabled)
		if err != nil {
			goto end
		}
	}
	if in.Dismissed != nil {
		err = site.backups.Dismiss(c.Context(), *in.Dismissed)
		if err != nil {
			goto end
		}
	}
	err = patient(c)
	if err != nil {
		goto end
	}
	// Whether the user has to be asked follows from both.
	err = site.backups.LookAgain(c.Context())
	if err != nil {
		goto end
	}
	reply, err = s.describeBackup(c, site)
	if err != nil {
		goto end
	}
	if reply.State == backupOn && (isYes(in.Enabled) || isYes(in.AllowPublic)) {
		// What waited for this need not wait for the next edit.
		reply.Running = true
		site.startBackup()
	}
	result = reply
end:
	return result, err
}

func isYes(answer *bool) bool { return answer != nil && *answer }

// backUpNow makes a backup at once.
func (s *Service) backUpNow(c *call) (result any, err error) {
	var waiting bool
	var refused *publish.Refused
	var reply backupReply
	var state publish.BackupState

	site, err := s.site(c)
	if err != nil {
		goto end
	}
	err = patient(c)
	if err != nil {
		goto end
	}
	err = site.use(func(*engine.Site) error { return nil })
	if err != nil {
		goto end
	}
	c.code = http.StatusAccepted
	waiting, err = site.backups.Prepare(c.Context())
	switch {
	case errors.Is(err, publish.ErrAlready):
		err = nil
	case errors.As(err, &refused) && refused.Reason == publish.NeedsConsent:
		state, _ = site.backups.State(c.Context())
		err = newProblem(CodeNeedsConfirmation, site.scrub.clean(refused.Message)+".", err).with("repository", known(state.Repository)).with("visibility", known(state.Visibility))
	case errors.As(err, &refused):
		err = newProblem(CodeBackupUnavailable, site.scrub.clean(refused.Message)+".", err)
	case err == nil && !waiting:
		c.code = http.StatusOK
	case err == nil:
		site.startBackup()
	}
	if err != nil {
		goto end
	}
	reply, err = s.describeBackup(c, site)
	reply.Running = c.code == http.StatusAccepted
	result = reply
end:
	return result, err
}

type snapshotItem struct {
	ID           string    `json:"id"`
	Time         time.Time `json:"time"`
	Computer     string    `json:"computer"`
	ThisComputer bool      `json:"this_computer"`
	FilesTotal   int       `json:"files_total"`
	Pushed       bool      `json:"pushed"`
}

func newSnapshotItem(s publish.Snapshot) snapshotItem {
	return snapshotItem{ID: s.ID, Time: s.Time, Computer: s.Computer, ThisComputer: s.Here, FilesTotal: s.FilesTotal, Pushed: s.Pushed}
}

type snapshotList struct {
	Total  int            `json:"total"`
	Limit  int            `json:"limit"`
	Offset int            `json:"offset"`
	Items  []snapshotItem `json:"items"`
}

func (s *Service) listBackups(c *call) (result any, err error) {
	site, err := s.site(c)
	if err == nil {
		result, err = s.snapshots(c, site)
	}
	return result, err
}

func (s *Service) snapshots(c *call, site *openSite) (list snapshotList, err error) {
	var all []publish.Snapshot
	var window sitequery.Window

	p := parameters{query: c.URL.Query()}
	window = p.window("")
	if p.err != nil {
		err = p.err
		goto end
	}
	list = snapshotList{Items: []snapshotItem{}, Limit: window.Limit, Offset: window.Offset}
	all, list.Total, err = site.backups.List(c.Context(), window.Limit, window.Offset)
	for _, snapshot := range all {
		list.Items = append(list.Items, newSnapshotItem(snapshot))
	}
end:
	return list, err
}

// checkBackups gets the snapshots of the user's other computers.
func (s *Service) checkBackups(c *call) (result any, err error) {
	site, err := s.site(c)
	if err != nil {
		goto end
	}
	err = patient(c)
	if err != nil {
		goto end
	}
	err = site.backups.Fetch(c.Context())
	if err != nil {
		err = backupProblem(site, err)
		goto end
	}
	result, err = s.snapshots(c, site)
end:
	return result, err
}

// backupProblem turns the errors of the backups into problems.
func backupProblem(site *openSite, err error) error {
	var refused *publish.Refused

	switch {
	case err == nil:
	case errors.Is(err, publish.ErrNoSnapshot):
		err = newProblem(CodeNotFound, "There is no such backup, or it does not have that file.", err)
	case errors.Is(err, publish.ErrAlready):
		err = newProblem(CodeBackupUnavailable, "A backup is being made. Try again in a moment.", err)
	case errors.Is(err, sitefiles.ErrFileChanged):
		p := newProblem(CodeFileChanged, "", err)
		name, ok := publish.ErrValue[string](err, "path")
		if ok {
			p.with("path", name)
		}
		err = p
	case errors.As(err, &refused):
		err = newProblem(CodeBackupUnavailable, site.scrub.clean(refused.Message)+".", err)
	}
	return err
}

type snapshotFileItem struct {
	Path    sitefiles.Path `json:"path"`
	Action  publish.Action `json:"action"`
	Version *string        `json:"version"`
	// PageID and Title are of the page that the file is now, or null.
	PageID *int64  `json:"page_id"`
	Title  *string `json:"title"`
}

type snapshotFiles struct {
	Total  int                `json:"total"`
	Limit  int                `json:"limit"`
	Offset int                `json:"offset"`
	Items  []snapshotFileItem `json:"items"`
}

type snapshotReply struct {
	snapshotItem
	Files snapshotFiles `json:"files"`
}

func (s *Service) showSnapshot(c *call) (result any, err error) {
	var snapshot publish.Snapshot
	var files []publish.SnapshotFile
	var window sitequery.Window
	var reply snapshotReply
	var p parameters

	site, err := s.site(c)
	if err != nil {
		goto end
	}
	p = parameters{query: c.URL.Query()}
	window = p.window("")
	if p.err != nil {
		err = p.err
		goto end
	}
	snapshot, files, err = site.backups.Find(c.Context(), c.PathValue("id"))
	if err != nil {
		err = backupProblem(site, err)
		goto end
	}
	reply = snapshotReply{snapshotItem: newSnapshotItem(snapshot), Files: snapshotFiles{Total: len(files), Limit: window.Limit, Offset: window.Offset, Items: []snapshotFileItem{}}}
	files = files[min(window.Offset, len(files)):]
	files = files[:min(window.Limit, len(files))]
	err = site.read(c.Context(), func(q sitequery.Querier) (err error) {
		for _, f := range files {
			item := snapshotFileItem{Path: f.Path, Action: f.Action, Version: known(string(f.Version))}
			name, err := sitequery.NameByPath(c.Context(), q, string(f.Path))
			switch {
			case err == nil:
				item.PageID, item.Title = &name.ID, name.Title
			case !errors.Is(err, sitequery.ErrNotFound):
				return err
			}
			reply.Files.Items = append(reply.Files.Items, item)
		}
		return nil
	})
	result = reply
end:
	return result, err
}

type sideReply struct {
	// Kind is text, image or binary.
	Kind string  `json:"kind"`
	Size int     `json:"size"`
	Type string  `json:"type"`
	Text *string `json:"text"`
}

type comparedReply struct {
	Path   string     `json:"path"`
	Now    *sideReply `json:"now"`
	Backup *sideReply `json:"backup"`
}

// imageTypes is how the media types of images begin.
const imageTypes = "image/"

func newSideReply(s publish.Side) (r *sideReply) {
	if !s.Exists {
		return nil
	}
	r = &sideReply{Kind: "binary", Size: s.Size, Type: s.Type, Text: s.Text}
	switch {
	case strings.HasPrefix(s.Type, imageTypes):
		// An SVG is text too, but nobody compares it by that.
		r.Kind, r.Text = strings.TrimSuffix(imageTypes, "/"), nil
	case s.Text != nil:
		r.Kind = "text"
	}
	return r
}

func (s *Service) compareFile(c *call) (result any, err error) {
	var now, then publish.Side

	site, err := s.site(c)
	if err != nil {
		goto end
	}
	now, then, err = site.backups.File(c.Context(), c.PathValue("id"), c.PathValue("path"))
	if err != nil {
		err = backupProblem(site, err)
		goto end
	}
	result = comparedReply{Path: c.PathValue("path"), Now: newSideReply(now), Backup: newSideReply(then)}
end:
	return result, err
}

type restoreRequest struct {
	Files []struct {
		Path    sitefiles.Path `json:"path"`
		Version *string        `json:"version"`
	} `json:"files"`
	Redirect bool `json:"redirect"`
}

type restoreReply struct {
	changeReply
	Files        []string       `json:"files"`
	Redirects    []planRedirect `json:"redirects"`
	SafetyBackup *string        `json:"safety_backup"`
}

// restore brings files back as they were in a snapshot, as one change.
func (s *Service) restore(c *call) (result any, err error) {
	var in restoreRequest
	var picks []publish.Pick
	var saved engine.Saved
	var safety string
	var reply restoreReply

	site, err := s.site(c)
	if err != nil {
		goto end
	}
	err = c.decode(&in)
	if err != nil {
		goto end
	}
	if len(in.Files) == 0 {
		err = newProblem(CodeBadRequest, "Say which files to restore.", nil).with("key", "files")
		goto end
	}
	for _, f := range in.Files {
		pick := publish.Pick{Path: f.Path}
		if f.Version != nil {
			pick.Version = sitefiles.Version(*f.Version)
		}
		picks = append(picks, pick)
	}
	err = patient(c)
	if err != nil {
		goto end
	}
	safety, err = site.backups.Restore(c.Context(), c.PathValue("id"), picks, func(edits []sitefiles.Edit) error {
		for _, e := range edits {
			reply.Files = append(reply.Files, string(e.Path))
		}
		return s.edit(c, site, func(ctx context.Context, editor pageedit.Editor) (err error) {
			saved, err = editor.Site.Restore(ctx, editor.By, edits, in.Redirect)
			return err
		})
	})
	if err != nil {
		err = backupProblem(site, err)
		goto end
	}
	reply.changeReply, reply.Redirects, reply.SafetyBackup = newChange(saved.ID), newRedirects(saved.Redirects), known(safety)
	reply.Files = some(reply.Files)
	result = reply
end:
	return result, err
}
