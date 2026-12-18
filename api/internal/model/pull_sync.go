package model

import (
	"time"

	"github.com/google/uuid"
)

// The stored status of a repository's pull request sync (github_pull_syncs.status);
// a row not yet synced is "pending", and a sync in flight is told by its lease.
const (
	PullSyncOK    = "ok"
	PullSyncError = "error"
)

// The range PULL_SYNC_INTERVAL may be set in; 0 turns the sync off.
const (
	MinPullSyncInterval = 15 * time.Second
	MaxPullSyncInterval = 24 * time.Hour
)

// PullSyncClosedWindow is how long a repository stays due after a pull
// request with a GitHub number closed, so a reopen on GitHub is seen; once all
// its pull requests have been closed longer, the repository is no longer polled.
const PullSyncClosedWindow = 30 * 24 * time.Hour

// PullSyncClaim is a repository leased for one pull request sync, with the
// ETag of its last pull request list.
type PullSyncClaim struct {
	Repo  SourceRepo
	Token uuid.UUID
	ETag  string
}

// PullSyncResult is the outcome of one sync. Status is PullSyncOK or
// PullSyncError; ErrorKey is set only for an error. ETag is the list's ETag,
// stored either way ("" clears it).
type PullSyncResult struct {
	Status   string
	ErrorKey *string
	ETag     string
}
