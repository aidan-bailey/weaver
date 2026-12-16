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
