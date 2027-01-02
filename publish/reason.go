package publish

// Reason says, for a program, why a publication failed.
type Reason string

const (
	BuildFailed         Reason = "build_failed"
	NoRepository        Reason = "no_repository"
	NoRemote            Reason = "no_remote"
	NoBranch            Reason = "no_branch"
	RepositoryBusy      Reason = "repository_busy"
	DeployBranchUnknown Reason = "deploy_branch_unknown"
	Behind              Reason = "behind"
	NoIdentity          Reason = "no_identity"
	SignInFailed        Reason = "sign_in_failed"
	Unreachable         Reason = "unreachable"
	BeforeFailed        Reason = "before_failed"
	CommitFailed        Reason = "commit_failed"
	CheckFailed         Reason = "check_failed"
	PushFailed          Reason = "push_failed"
	DeployFailed        Reason = "deploy_failed"
	ChangedMeanwhile    Reason = "changed_meanwhile"
	Stopped             Reason = "stopped"
	// StagingNotSetUp means that the settings do not say where staging goes, or
	// not in a way that can be used.
	StagingNotSetUp Reason = "staging_not_set_up"
	// StagingRefused means that staging would overwrite something else.
	StagingRefused Reason = "staging_refused"
	// NotConfirmed means that the user did not confirm the staging repository on
	// this computer.
	NotConfirmed Reason = "not_confirmed"
	// Diverged means that both the remote and this computer have commits that the
	// other lacks.
	Diverged Reason = "diverged"
	// LocalChanges means that changed files here are in the way of a pull.
	LocalChanges Reason = "local_changes"
	// RemoteChanged means that the remote has other commits than the user saw.
	RemoteChanged Reason = "remote_changed"
	// PullFailed means that Git would not do it.
	PullFailed Reason = "pull_failed"
	// NeedsConsent means that the user has to agree that a repository gets this,
	// since anybody can read it, or nobody can tell.
	NeedsConsent Reason = "needs_consent"
	// SearchFailed means that the search index could not be made.
	SearchFailed Reason = "search_failed"
	// Failed is for what has no reason of its own.
	Failed Reason = "failed"
)

// Refused is a publication that cannot go on.
type Refused struct {
	Reason Reason
	// Message says what is wrong, and what the user can do, in plain words.
	Message string
	Cause   error
}

// Error implements error.
func (r *Refused) Error() (text string) {
	text = r.Message
	if r.Cause != nil {
		text += ": " + r.Cause.Error()
	}
	return text
}

// Unwrap returns the cause.
func (r *Refused) Unwrap() error { return r.Cause }

func refuse(reason Reason, message string, cause error) error {
	return &Refused{Reason: reason, Message: message, Cause: cause}
}
