package localapi

import (
	"context"
	"errors"

	"github.com/newclarity/javert/engine"
	"github.com/newclarity/javert/publish"
)

// newerReply is what the remote has that this computer does not.
type newerReply struct {
	State  publish.Ahead `json:"state"`
	Branch *string       `json:"branch"`
	Remote *string       `json:"remote"`
	// To is the last commit, to send back with a pull.
	To              *string      `json:"to"`
	Commits         []commitItem `json:"commits"`
	CommitsTotal    int          `json:"commits_total"`
	Files           []string     `json:"files"`
	FilesTotal      int          `json:"files_total"`
	InTheWay        []string     `json:"in_the_way"`
	SettingsChanged []string     `json:"settings_changed"`
	Message         string       `json:"message"`
}

// some returns the list, which is [] in JSON and not null if it is empty.
func some(list []string) []string {
	return append([]string{}, list...)
}

func newNewerReply(site *openSite, n publish.Newer) (r newerReply) {
	r = newerReply{State: n.State, Branch: known(n.Branch), Remote: known(n.Remote), To: known(n.To), Commits: []commitItem{}, CommitsTotal: n.CommitsTotal,
		Files: some(n.Files), FilesTotal: n.FilesTotal, InTheWay: some(n.InTheWay), SettingsChanged: some(n.SettingsChanged), Message: site.scrub.clean(n.Message)}
	for _, c := range n.Commits {
		r.Commits = append(r.Commits, newCommitItem(c))
	}
	return r
}

// checkRemote looks whether the remote has newer commits.
func (s *Service) checkRemote(c *call) (result any, err error) {
	var n publish.Newer

	site, err := s.site(c)
	if err != nil {
		goto end
	}
	n, err = site.publisher.CheckRemote(c.Context())
	if err != nil {
		err = alreadyPublishing(err)
		goto end
	}
	result = newNewerReply(site, n)
end:
	return result, err
}

type pullRequest struct {
	To string `json:"to"`
}

type pullReply struct {
	Branch     string   `json:"branch"`
	Commit     string   `json:"commit"`
	Files      []string `json:"files"`
	FilesTotal int      `json:"files_total"`
}

// pullCodes are the codes for why nothing was pulled. Any other reason is
// CodeNotPulled.
var pullCodes = map[publish.Reason]string{
	publish.RemoteChanged:  CodeRemoteChanged,
	publish.LocalChanges:   CodeLocalChanges,
	publish.Diverged:       CodeDiverged,
	publish.RepositoryBusy: CodeRepositoryBusy,
}

// pull gets the commits that the user agreed to.
func (s *Service) pull(c *call) (result any, err error) {
	var in pullRequest
	var n publish.Newer
	var refused *publish.Refused

	site, err := s.site(c)
	if err != nil {
		goto end
	}
	err = c.decode(&in)
	if err != nil {
		goto end
	}
	if in.To == "" {
		err = newProblem(CodeBadRequest, "Say which commit the user agreed to.", nil).with("key", "to")
		goto end
	}
	err = patient(c)
	if err != nil {
		goto end
	}
	n, err = site.publisher.Pull(c.Context(), in.To, func(do func() error) error {
		return site.alone(c.Context(), func() error { return site.whenSaved(c.Context(), do) })
	})
	if errors.As(err, &refused) {
		code, known := pullCodes[refused.Reason]
		if !known {
			code = CodeNotPulled
		}
		p := newProblem(code, site.scrub.clean(refused.Message)+".", err)
		if code == CodeLocalChanges {
			p.with("in_the_way", some(n.InTheWay))
		}
		err = p
	}
	if err != nil {
		err = site.asProblem(alreadyPublishing(err))
		goto end
	}
	if n.State != publish.UpToDate {
		// What was pulled is there, whether or not it can be loaded; the site says
		// so itself.
		loadErr := site.load()
		if loadErr != nil {
			s.log.Warn("the site could not be loaded after a pull", "site", site.listed.Name, "error", loadErr)
		}
	}
	result = pullReply{Branch: n.Branch, Commit: n.To, Files: some(n.Files), FilesTotal: n.FilesTotal}
end:
	return result, err
}

// whenSaved calls do unless the database has edits that are not in the files. A
// site that cannot be loaded for another reason may be mended by do.
func (s *openSite) whenSaved(ctx context.Context, do func() error) (err error) {
	err = s.use(func(site *engine.Site) error { return site.Load(ctx, engine.Refuse) })
	if errors.Is(err, engine.ErrUnsavedEdits) {
		goto end
	}
	err = ctx.Err()
	if err == nil {
		err = do()
	}
end:
	return err
}
