package model

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

// ErrPullRequestNotOpen answers a write that needs an open pull request on
// one that was closed or merged meanwhile. It is a conflict.
var ErrPullRequestNotOpen = fmt.Errorf("the pull request is no longer open: %w", ErrConflict)

// Pull request states.
const (
	PullRequestOpen   = "open"
	PullRequestClosed = "closed"
	PullRequestMerged = "merged"
)

// Pull request event types, as stored in pull_request_events.event_type.
// Never rename one once released: the web app renders each by name.
const (
	PullRequestEventOpened        = "opened"
	PullRequestEventEdited        = "edited"
	PullRequestEventClosed        = "closed"
	PullRequestEventReopened      = "reopened"
	PullRequestEventItemLinked    = "item_linked"
	PullRequestEventItemUnlinked  = "item_unlinked"
	PullRequestEventPushed        = "pushed"
	PullRequestEventBranchDeleted = "branch_deleted"
	PullRequestEventMerged        = "merged"
	PullRequestEventGitHubOpened  = "github_opened"
)

// Work item event types a pull request writes to a linked item's Activity.
const (
	WorkItemEventPullRequestLinked   = "pull_request_linked"
	WorkItemEventPullRequestUnlinked = "pull_request_unlinked"
)

// Page sizes for the pull request list.
const (
	DefaultPullRequestPageLimit = 25
	MaxPullRequestPageLimit     = 100
)

// PullRequest is a request to land a session's branch on a base branch of a
// source repository. RepositoryName, RepositoryFullName, AuthorName,
// AuthorAvatarURL, AuthorKind, AuthorAgentIcon, CommentCount and
// RepositoryProvider are read-only joins that a write ignores. The GitHub
// fields mirror the GitHub pull request the row stands for: GitHubNumber is nil
// until it is created or adopted, and GitHubErrorKey is nil while the last step
// toward GitHub went well.
type PullRequest struct {
	ID                 uuid.UUID
	RepositoryID       uuid.UUID
	RepositoryName     string
	RepositoryFullName *string
	Number             int
	ProjectID          uuid.UUID
	SessionID          *uuid.UUID
	HeadBranch         string
	BaseBranch         string
	Title              string
	Description        string
	AuthorID           *uuid.UUID
	AuthorName         *string
	AuthorAvatarURL    *string
	AuthorKind         string
	AuthorAgentIcon    string
	State              string
	OpenedCommit       *string
	HeadCommit         *string
	MergeBase          *string
	LandedCommit       *string
	BranchDeletedAt    *time.Time
	ClosedAt           *time.Time
	ClosedBy           *uuid.UUID
	MergedAt           *time.Time
	CommentCount       int
	CreatedAt          time.Time
	UpdatedAt          time.Time

	RepositoryProvider   string
	GitHubNumber         *int
	GitHubURL            *string
	GitHubHead           *string
	GitHubMergeable      *bool
	GitHubMergeableState *string
	GitHubCheckedBase    *string
	GitHubUpdatedAt      *time.Time
	GitHubSyncedAt       *time.Time
	GitHubErrorKey       *string
	GitHubErrorDetail    string
	GitHubErrorHead      *string
	GitHubAttempts       int
	GitHubNextAttemptAt  *time.Time
}

// PullRequestGitHubUpdate is what a read of the GitHub pull request changes on
// the row. A nil Head or UpdatedAt keeps the stored value. Without
// MergeableRead the three mergeability fields keep theirs; with it they are
// written as given, a nil as NULL.
type PullRequestGitHubUpdate struct {
	Head           *string
	UpdatedAt      *time.Time
	MergeableRead  bool
	Mergeable      *bool
	MergeableState *string
	CheckedBase    *string
}

// PullRequestItem is a work item linked to a pull request. DisplayID, Title
// and Status come from the item. SessionItem marks the item the opening
// session belongs to, which cannot be unlinked.
type PullRequestItem struct {
	WorkItemID  uuid.UUID
	ItemNumber  int
	DisplayID   string
	Title       string
	Status      string
	SessionItem bool
	LinkedAt    time.Time
}

// PullRequestEvent is one entry of a pull request's timeline. ActorID is nil
// for the worker. The Actor name, avatar, kind and icon are read-only joins.
type PullRequestEvent struct {
	ID             uuid.UUID
	PullRequestID  uuid.UUID
	ActorID        *uuid.UUID
	ActorName      *string
	ActorAvatarURL *string
	ActorKind      string
	ActorAgentIcon string
	EventType      string
	Metadata       map[string]any
	CreatedAt      time.Time
}

// PullRequestFilter selects a page of a project's pull requests. State ""
// matches every state. Cursor is the last ID of the previous page.
type PullRequestFilter struct {
	ProjectID    uuid.UUID
	State        string
	RepositoryID *uuid.UUID
	WorkItemID   *uuid.UUID
	Cursor       *uuid.UUID
	Limit        int
}

// PullRequestComment is a comment on a pull request. AuthorID is nil once the
// author's account is gone. The Author name, avatar, kind and icon are
// read-only joins that a write ignores.
type PullRequestComment struct {
	ID              uuid.UUID
	PullRequestID   uuid.UUID
	AuthorID        *uuid.UUID
	AuthorName      *string
	AuthorAvatarURL *string
	AuthorKind      string
	AuthorAgentIcon string
	Body            string
	EditCount       int
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// PullRequestFollow is what the heads worker needs of an open pull request to
// follow its branch: the branches to read and the commits and branch-deleted
// mark stored so far.
type PullRequestFollow struct {
	ID              uuid.UUID
	RepositoryID    uuid.UUID
	HeadBranch      string
	BaseBranch      string
	HeadCommit      *string
	MergeBase       *string
	BranchDeletedAt *time.Time
}

// PullRequestHeadUpdate moves a pull request's head from From (nil when no
// head was stored yet) to To. A nil MergeBase keeps the stored one.
type PullRequestHeadUpdate struct {
	ID        uuid.UUID
	From      *string
	To        string
	MergeBase *string
}
