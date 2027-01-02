package localapi

import (
	"errors"
	"net/http"
)

// problemBase starts the type of every problem. Its end is the code.
const problemBase = "https://javert.app/problems/"

// Codes of problems. A client can rely on them; the texts can change.
const (
	CodeBadRequest            = "bad_request"
	CodeUnknownParameter      = "unknown_parameter"
	CodeUnauthorized          = "unauthorized"
	CodeOriginRefused         = "origin_refused"
	CodePairingRefused        = "pairing_refused"
	CodeNotFound              = "not_found"
	CodeMethodNotAllowed      = "method_not_allowed"
	CodeUnsavedEdits          = "unsaved_edits"
	CodeTooLarge              = "too_large"
	CodeVersionMissing        = "version_missing"
	CodePageChanged           = "page_changed"
	CodeFileChanged           = "file_changed"
	CodeConflict              = "conflict"
	CodeAlreadyExists         = "already_exists"
	CodeWasPublished          = "was_published"
	CodePublicationUnknown    = "publication_unknown"
	CodeURLWouldChange        = "url_would_change"
	CodeURLTaken              = "url_taken"
	CodeNotDeletable          = "not_deletable"
	CodeNoFolder              = "no_folder"
	CodePlanStale             = "plan_stale"
	CodeAlreadyUndone         = "already_undone"
	CodeErased                = "erased"
	CodeNothingToChange       = "nothing_to_change"
	CodeNoRedirect            = "no_redirect"
	CodeNoTaxonomy            = "taxonomy_not_configured"
	CodeURLsUnknown           = "urls_unknown"
	CodeNeedsConfirmation     = "needs_confirmation"
	CodeAlreadyPublishing     = "already_publishing"
	CodeStagingURLLive        = "staging_url_is_live"
	CodeStagingRepositoryUsed = "staging_repository_in_use"
	CodeNotConfirmed          = "not_confirmed"
	CodeCannotConfirm         = "cannot_confirm"
	CodeRemoteChanged         = "remote_changed"
	CodeLocalChanges          = "local_changes"
	CodeDiverged              = "diverged"
	CodeRepositoryBusy        = "repository_busy"
	CodeNotPulled             = "not_pulled"
	CodeBackupUnavailable     = "backup_unavailable"
	CodeWrongHost             = "wrong_host"
	CodeSiteUnreadable        = "site_unreadable"
	CodeInternal              = "internal"
	CodeSiteNotReady          = "site_not_ready"
)

// Problem is an error reply, as in RFC 9457, with two members of our own.
type Problem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail,omitempty"`
	// Code is stable, and short.
	Code string `json:"code"`
	// Details holds what a program may want to know, by name.
	Details map[string]any `json:"details,omitempty"`

	// cause is for the log only.
	cause error
}

// problemKind is what all problems with one code have in common.
type problemKind struct {
	status int
	title  string
}

var problemKinds = map[string]problemKind{
	CodeBadRequest:            {http.StatusBadRequest, "The request is not valid"},
	CodeUnknownParameter:      {http.StatusBadRequest, "The request has a parameter that does not exist here"},
	CodeUnauthorized:          {http.StatusUnauthorized, "The request needs the token of a pairing"},
	CodeOriginRefused:         {http.StatusForbidden, "The request may not come from there"},
	CodePairingRefused:        {http.StatusForbidden, "The code cannot be used"},
	CodeNotFound:              {http.StatusNotFound, "There is no such thing"},
	CodeMethodNotAllowed:      {http.StatusMethodNotAllowed, "That cannot be done with this URL"},
	CodeUnsavedEdits:          {http.StatusConflict, "The site has edits that are not saved"},
	CodeVersionMissing:        {http.StatusPreconditionRequired, "The request does not say which version it is about"},
	CodePageChanged:           {http.StatusPreconditionFailed, "The page changed meanwhile"},
	CodeFileChanged:           {http.StatusPreconditionFailed, "The file changed meanwhile"},
	CodeConflict:              {http.StatusConflict, "The change does not fit what is in the site's files"},
	CodeAlreadyExists:         {http.StatusConflict, "There is one of that name already"},
	CodeWasPublished:          {http.StatusConflict, "The page was published too long ago to take it down"},
	CodePublicationUnknown:    {http.StatusConflict, "It is not certain whether the page was published"},
	CodeURLWouldChange:        {http.StatusConflict, "The URL of a published page would change"},
	CodeURLTaken:              {http.StatusConflict, "Another page has that URL"},
	CodeNotDeletable:          {http.StatusConflict, "This kind of page cannot be deleted"},
	CodeNoFolder:              {http.StatusConflict, "The page has no folder for files"},
	CodePlanStale:             {http.StatusConflict, "The site changed since the plan was made"},
	CodeAlreadyUndone:         {http.StatusConflict, "The change was already undone"},
	CodeErased:                {http.StatusConflict, "Some of the change was erased for good, so it cannot be undone"},
	CodeNothingToChange:       {http.StatusConflict, "That would change nothing"},
	CodeNoRedirect:            {http.StatusConflict, "No redirect can be made from an address that goes away"},
	CodeNoTaxonomy:            {http.StatusBadRequest, "The site's Hugo config has no such taxonomy"},
	CodeURLsUnknown:           {http.StatusServiceUnavailable, "Hugo could not be asked for the site's addresses"},
	CodeNeedsConfirmation:     {http.StatusConflict, "The user has to agree to something first"},
	CodeAlreadyPublishing:     {http.StatusConflict, "The site is being published already"},
	CodeStagingURLLive:        {http.StatusConflict, "The address for staging is that of the live site"},
	CodeStagingRepositoryUsed: {http.StatusConflict, "The repository for staging is used for something else"},
	CodeNotConfirmed:          {http.StatusForbidden, "The user did not confirm this on the computer"},
	CodeCannotConfirm:         {http.StatusForbidden, "The user cannot be asked on this computer's screen"},
	CodeRemoteChanged:         {http.StatusConflict, "The remote is not as it was"},
	CodeLocalChanges:          {http.StatusConflict, "Changed files on this computer are in the way"},
	CodeDiverged:              {http.StatusConflict, "The remote and this computer both have commits of their own"},
	CodeRepositoryBusy:        {http.StatusConflict, "The site's repository is in the middle of something"},
	CodeNotPulled:             {http.StatusConflict, "The commits could not be pulled"},
	CodeBackupUnavailable:     {http.StatusConflict, "There can be no backup now"},
	CodeTooLarge:              {http.StatusRequestEntityTooLarge, "The request is too large"},
	CodeWrongHost:             {http.StatusMisdirectedRequest, "The request is for another host"},
	CodeSiteUnreadable:        {http.StatusUnprocessableEntity, "The site cannot be read"},
	CodeInternal:              {http.StatusInternalServerError, "Something went wrong in Javert"},
	CodeSiteNotReady:          {http.StatusServiceUnavailable, "The site is not loaded"},
}

// newProblem returns the problem with this code. The cause only goes in the
// log; the caller sees detail, so it must hold no secrets and no paths.
func newProblem(code, detail string, cause error) *Problem {
	kind := problemKinds[code]
	return &Problem{Type: problemBase + code, Title: kind.title, Status: kind.status, Detail: detail, Code: code, cause: cause}
}

// with adds something to the details.
func (p *Problem) with(name string, value any) *Problem {
	if p.Details == nil {
		p.Details = map[string]any{}
	}
	p.Details[name] = value
	return p
}

// Error implements error.
func (p *Problem) Error() (text string) {
	text = p.Code
	if p.Detail != "" {
		text += ": " + p.Detail
	}
	if p.cause != nil {
		text += ": " + p.cause.Error()
	}
	return text
}

// Unwrap returns the cause.
func (p *Problem) Unwrap() error {
	return p.cause
}

// because adds something that went wrong to the cause.
func (p *Problem) because(err error) *Problem {
	p.cause = errors.Join(p.cause, err)
	return p
}
