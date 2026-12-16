package model

import (
	"time"

	"github.com/google/uuid"
)

// CI states derived from a run's, job's or step's GitHub status and
// conclusion. They are never stored.
const (
	CIStateRunning   = "running"
	CIStateSucceeded = "succeeded"
	CIStateFailed    = "failed"
	CIStateCancelled = "cancelled"
	CIStateOther     = "other"
)

// CI job log states, stored as github_ci_jobs.log_state.
const (
	CILogNone            = "none"
	CILogPending         = "pending"
	CILogStored          = "stored"
	CILogGone            = "gone"
	CILogTooLarge        = "too_large"
	CILogNeedsCredential = "needs_credential"
)

// CI sync statuses reported to clients. Only pending, ok and error are
// stored; syncing is derived while a worker holds the lease.
const (
	CISyncPending = "pending"
	CISyncSyncing = "syncing" // derived, never stored
	CISyncOK      = "ok"
	CISyncError   = "error"
)

// CIState maps a GitHub status and conclusion to one of the CIState values:
// anything not completed is running, a completed run is succeeded, failed or
// cancelled by its conclusion, and every other conclusion (or none) is other.
// It serves runs, jobs and steps alike.
func CIState(status string, conclusion *string) string {
	if status != "completed" {
		return CIStateRunning
	}
	if conclusion == nil {
		return CIStateOther
	}
	switch *conclusion {
	case "success":
		return CIStateSucceeded
	case "failure", "timed_out", "startup_failure":
		return CIStateFailed
	case "cancelled":
		return CIStateCancelled
	default:
		return CIStateOther
	}
}

// CILogWanted reports whether a job with this conclusion gets its log
// excerpt fetched: a failure or a timeout.
func CILogWanted(conclusion *string) bool {
	return conclusion != nil && (*conclusion == "failure" || *conclusion == "timed_out")
}

// GitHubCIRun is the copy of one GitHub Actions run. A client returns it with
// ID, RepositoryID, JobsReadAt, JobsWanted and JobsFinal unset.
type GitHubCIRun struct {
	ID             uuid.UUID
	RepositoryID   uuid.UUID
	RunID          int64
	WorkflowID     int64
	Name           string
	Title          string
	Path           string
	RunNumber      int
	RunAttempt     int
	Event          string
	Status         string
	Conclusion     *string
	HeadBranch     *string
	HeadSHA        string
	FromFork       bool // head_repository is another repository than repository: never in the gate
	ActorLogin     *string
	ActorAvatarURL *string
	HTMLURL        string

	GitHubCreatedAt time.Time
	GitHubUpdatedAt time.Time
	RunStartedAt    *time.Time

	JobsReadAt *time.Time
	JobsWanted bool
	JobsFinal  bool

	FailedJobs []string // filled by the read repository only
}

// GitHubCIStep is one step of a job, stored inside the job's JSONB steps.
type GitHubCIStep struct {
	Number      int        `json:"number"`
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	Conclusion  *string    `json:"conclusion"`
	StartedAt   *time.Time `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at"`
}

// GitHubCIJob is the copy of one job of a run's latest attempt. A client
// returns it with ID and the Log* fields unset.
type GitHubCIJob struct {
	ID          uuid.UUID
	JobID       int64
	RunAttempt  int
	Name        string
	Status      string
	Conclusion  *string
	StartedAt   *time.Time
	CompletedAt *time.Time
	HTMLURL     string
	Steps       []GitHubCIStep

	LogState     string
	LogExcerpt   *string
	LogTruncated bool
	LogAttempts  int
}

// CISyncProgress is what one sync of a repository carries from one attempt to
// the next, stored on its github_ci_syncs row.
type CISyncProgress struct {
	RunsETag          string
	ListFloorAt       *time.Time // creation time of the oldest run the list page covers; nil when it covers every run
	ActiveWorkflowIDs []int64    // nil: the workflows were never read
	WorkflowsReadAt   *time.Time // when the workflows were last read; nil: never
	SeededBranch      *string    // the default branch the seed last read
	CaughtUp          bool
	Active            bool // has an unfinished run
	Anonymous         bool // the sync had no credential
}

// CISyncClaim is a repository leased for one CI sync, with the progress its
// sync row held when it was claimed.
type CISyncClaim struct {
	Repo     SourceRepo
	Token    uuid.UUID
	Progress CISyncProgress
}

// CISyncResult is the outcome of one sync. Status is CISyncOK or CISyncError;
// ErrorKey is set only for an error. Progress is stored either way.
type CISyncResult struct {
	Status   string
	ErrorKey *string
	Progress CISyncProgress
	Changed  bool // the sync wrote a run, job or log change
}

// CISyncState is the client-facing sync state of one repository. Status is
// derived as DeriveIssueSyncStatus derives it.
type CISyncState struct {
	Status                      string
	ErrorKey                    *string
	LastSyncedAt, ChangedAt     *time.Time
	CaughtUp, Anonymous, Active bool
}

// CIJobsTarget is a run whose jobs are to be read: its saved jobs ETag (empty
// when none) and whether the run has finished.
type CIJobsTarget struct {
	RunID    int64
	ETag     string
	Finished bool
}

// CILogTarget is a job whose failed-step log is to be fetched, with its
// stored steps and the downloads already tried.
type CILogTarget struct {
	JobID    int64
	Steps    []GitHubCIStep
	Attempts int
}

// CIBacklog is the work a repository still owes: finished runs whose jobs are
// not read whole, failed jobs whose log is pending, and a recent unfinished run.
type CIBacklog struct {
	JobsOwed, LogsPending, Active bool
}

// Page sizes of the CI run list, and the most GitHub run IDs one list filter
// takes. The caller validates a Limit; the repository holds it to these.
const (
	DefaultCIRunPageLimit = 50
	MaxCIRunPageLimit     = 100
	MaxCIRunIDFilter      = 20
)

// CIRepo is a GitHub repository in a CI scope with its namespace, as the
// run list and the gate show it.
type CIRepo struct {
	Repo                         SourceRepo
	NamespaceSlug, NamespaceName string
}

// GitHubCIRunFilter narrows the CI run list. A zero field filters nothing.
// State is one of the CIState values. Cursor is the one the previous page
// returned; a Limit of 0 or less is DefaultCIRunPageLimit.
type GitHubCIRunFilter struct {
	RepositoryID *uuid.UUID
	Branch       string
	State        string
	RunIDs       []int64
	Cursor       string
	Limit        int
}
