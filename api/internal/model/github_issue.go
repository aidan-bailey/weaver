package model

import (
	"time"

	"github.com/google/uuid"
)

// Issue sync statuses reported to clients. Only pending, ok and error are
// stored; syncing is derived while a worker holds the lease.
const (
	IssueSyncPending = "pending"
	IssueSyncSyncing = "syncing" // derived, never stored
	IssueSyncOK      = "ok"
	IssueSyncError   = "error"
)

// Issue and CI sync error keys. They are stored as error keys and translated
// as errors.<key>, so never rename one. SourceRepoErrActionsForbidden is CI
// sync's: the credential may not read GitHub Actions.
const (
	SourceRepoErrIssuesForbidden  = "repo_issues_forbidden"
	SourceRepoErrIssuesDisabled   = "repo_issues_disabled"
	SourceRepoErrActionsForbidden = "repo_actions_forbidden"
)

// GitHub issue states. GitHubIssueStateAll is a filter value only.
const (
	GitHubIssueStateOpen   = "open"
	GitHubIssueStateClosed = "closed"
	GitHubIssueStateAll    = "all" // a filter value only
)

// How far a project's linked items are with an issue. Cancelled and deleted
// items don't count: with none that does it is "none", with any in category
// todo (or in a status its workflow lacks) "todo", else with any in_progress
// "in_progress", else "done". repository.issueWorkJoin is the only copy of
// that rule.
const (
	GitHubIssueWorkNone       = "none"
	GitHubIssueWorkTodo       = "todo"
	GitHubIssueWorkInProgress = "in_progress"
	GitHubIssueWorkDone       = "done"
)

// ValidGitHubIssueWork reports whether v is one of the GitHubIssueWork values.
func ValidGitHubIssueWork(v string) bool {
	switch v {
	case GitHubIssueWorkNone, GitHubIssueWorkTodo, GitHubIssueWorkInProgress, GitHubIssueWorkDone:
		return true
	}
	return false
}

// Page sizes for the issue list.
const (
	DefaultGitHubIssuePageLimit = 50
	MaxGitHubIssuePageLimit     = 100
)

// GitHubLabel is a label on a copied issue.
type GitHubLabel struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

// GitHubIssueUser is a GitHub account as an issue names it: an issue author,
// comment author or assignee. It is distinct from GitHubUser, the OAuth
// profile type.
type GitHubIssueUser struct {
	Login     string `json:"login"`
	AvatarURL string `json:"avatar_url"`
}

// GitHubIssueItem is a work item linked to an issue.
type GitHubIssueItem struct {
	ItemNumber int
	DisplayID  string
	Title      string
	Status     string
	Category   string // "" when the workflow lacks the status
}

// GitHubIssueScope is what an issue query looks in: a project's repositories,
// and the project whose linked items say how far the work on each issue is.
type GitHubIssueScope struct {
	ProjectID uuid.UUID
	RepoIDs   []uuid.UUID
}

// GitHubIssueWorkCounts is the issue totals for a filter by their Work value.
type GitHubIssueWorkCounts struct{ None, Todo, InProgress, Done int }

// GitHubIssue is one copied issue. The client fills everything but ID and
// SourceRepositoryID; Work and Items are one project's, filled by
// GitHubIssueService.
type GitHubIssue struct {
	ID                 uuid.UUID
	SourceRepositoryID uuid.UUID
	GitHubID           int64
	Number             int
	Title, Body        string
	State              string
	StateReason        *string
	Author             GitHubIssueUser
	Labels             []GitHubLabel
	Assignees          []GitHubIssueUser
	MilestoneTitle     *string
	CommentCount       int
	HTMLURL            string
	GitHubCreatedAt    time.Time
	GitHubUpdatedAt    time.Time
	ClosedAt           *time.Time
	Work               string            // one of GitHubIssueWork*
	Items              []GitHubIssueItem // by item number
}

// GitHubIssueComment is one copied comment. IssueNumber comes from GitHub's
// issue_url; IssueID is set when the comment is read from the database.
type GitHubIssueComment struct {
	ID              uuid.UUID
	IssueID         uuid.UUID
	IssueNumber     int
	GitHubID        int64
	Author          GitHubIssueUser
	Body, HTMLURL   string
	GitHubCreatedAt time.Time
	GitHubUpdatedAt time.Time
}

// GitHubIssueDrift is an issue whose stored thread differs in size from
// GitHub's comment count, with that count.
type GitHubIssueDrift struct {
	Number       int
	CommentCount int
}

// IssueSyncProgress is where a repository's issue sync resumes.
type IssueSyncProgress struct {
	IssuesCursor, CommentsCursor *time.Time
	IssuesETag, CommentsETag     string
	CaughtUp                     bool
	Anonymous                    bool
}

// IssueSyncClaim is a repository whose issue sync a worker has leased; Token
// must accompany the result so a write from a lost lease is a no-op.
type IssueSyncClaim struct {
	Repo     SourceRepo
	Token    uuid.UUID
	Progress IssueSyncProgress
}

// IssueSyncResult is the outcome of one issue sync.
type IssueSyncResult struct {
	Status   string  // IssueSyncOK or IssueSyncError
	ErrorKey *string // set when Status is IssueSyncError
}

// IssueSyncState is a repository's issue sync as clients see it.
type IssueSyncState struct {
	Status       string // one of IssueSync*
	ErrorKey     *string
	LastSyncedAt *time.Time
	CaughtUp     bool
}

// IssueSyncRow is the stored state DeriveIssueSyncStatus reads.
type IssueSyncRow struct {
	HasRow, LeaseActive bool
	RowStatus           string
	SyncRequestedAt     *time.Time
	LastAttemptAt       *time.Time
}

// DeriveIssueSyncStatus returns the client-facing status: pending when there
// is no row, syncing while a lease is held, pending when no attempt has
// happened since the last request (or ever), else the stored status.
func DeriveIssueSyncStatus(r IssueSyncRow) string {
	switch {
	case !r.HasRow:
		return IssueSyncPending
	case r.LeaseActive:
		return IssueSyncSyncing
	case r.LastAttemptAt == nil:
		return IssueSyncPending
	case r.SyncRequestedAt != nil && r.SyncRequestedAt.After(*r.LastAttemptAt):
		return IssueSyncPending
	case r.RowStatus == "":
		return IssueSyncPending
	default:
		return r.RowStatus
	}
}

// GitHubIssueFilter narrows the issue list.
type GitHubIssueFilter struct {
	State        string // "" means open
	Work         string // one of GitHubIssueWork*; "" is any
	RepositoryID *uuid.UUID
	Label        string
	Assignee     string
	Query        string
	Cursor       *uuid.UUID
	Limit        int // 0 means DefaultGitHubIssuePageLimit
}

// GitHubIssueCounts is the open and closed totals for a filter.
type GitHubIssueCounts struct{ Open, Closed int }

// MaxGitHubIssueFilterOptions caps each list of filter options.
const MaxGitHubIssueFilterOptions = 200

// GitHubIssueFilterOptions is the labels and assignees a project's issues carry.
type GitHubIssueFilterOptions struct {
	Labels    []GitHubLabel
	Assignees []GitHubIssueUser
}

// Work item events for links to GitHub issues. Their metadata names the
// repository and the issue number, never the issue's text.
const (
	WorkItemEventGitHubIssueLinked   = "github_issue_linked"
	WorkItemEventGitHubIssueUnlinked = "github_issue_unlinked"
)

// MaxGitHubIssuesOnCreate caps the issues a new work item can be linked to,
// counted after duplicates collapse.
const MaxGitHubIssuesOnCreate = 20

// GitHubIssueRef addresses a copied issue by its repository and number.
type GitHubIssueRef struct {
	RepositoryID uuid.UUID
	Number       int
}

// WorkItemGitHubIssue is a work item's link to a copied issue.
type WorkItemGitHubIssue struct {
	Issue        GitHubIssue // no Body; only ID, SourceRepositoryID and Number when !Assigned
	RepoName     string
	RepoFullName *string
	Assigned     bool       // the repository is assigned to the item's project, in its namespace
	LinkedBy     *uuid.UUID // nil once that user is deleted
	LinkedAt     time.Time
}
