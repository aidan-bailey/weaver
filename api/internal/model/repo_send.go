package model

import (
	"time"

	"github.com/google/uuid"
)

// The states of a send (repository_sends.state).
const (
	RepoSendPending = "pending"
	RepoSendSending = "sending"
	RepoSendSent    = "sent"
	RepoSendFailed  = "failed"

	// RepoSendMaxAttempts is how many times a worker may claim a send; a send
	// whose lease expires after that many claims is failed, not claimed again.
	RepoSendMaxAttempts = 3
)

// How a branch stands against its upstream.
const (
	SendRelationNew      = "new"
	SendRelationAhead    = "ahead"
	SendRelationSame     = "same"
	SendRelationBehind   = "behind"
	SendRelationDiverged = "diverged"
)

// The send error keys. Each is stable, and has errors.<key> in every locale file.
const (
	SendErrRequiresSignIn      = "send_requires_sign_in"
	SendErrProviderUnsupported = "send_provider_unsupported"
	SendErrNotSynced           = "send_not_synced"
	SendErrNoCredential        = "send_no_credential"
	SendErrInProgress          = "send_in_progress"
	SendErrBranchMoved         = "send_branch_moved"
	SendErrUpstreamMoved       = "send_upstream_moved"
	SendErrDiverged            = "send_diverged"
	SendErrNothingToSend       = "send_nothing_to_send"
	SendErrBranchNotFound      = "send_branch_not_found"
	SendErrNoWriteAccess       = "send_no_write_access"
	SendErrBranchProtected     = "send_branch_protected"
	SendErrRefused             = "send_refused"
	SendErrTimeout             = "send_timeout"
	SendErrFailed              = "send_failed"
)

// RepoSend is one request to send a branch to its upstream, and its outcome.
type RepoSend struct {
	ID               uuid.UUID
	RepositoryID     uuid.UUID
	Branch           string
	Commit           string
	ExpectedUpstream *string
	State            string
	ErrorKey         *string
	Detail           string
	RequestedBy      *uuid.UUID
	RequestedByName  string // the requester's display name; "" once the user is gone. Set by Latest only.
	RequestedAt      time.Time
	StartedAt        *time.Time
	FinishedAt       *time.Time
	Attempts         int
	PullRequestID    *uuid.UUID // the pull request the send was requested for; nil on a press of the Send button
}
