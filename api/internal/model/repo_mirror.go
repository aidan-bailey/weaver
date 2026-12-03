package model

import (
	"time"

	"github.com/google/uuid"
)

// Mirror statuses reported to clients. Only pending, ok and error are stored
// (repository_mirrors.status); none and syncing are derived.
const (
	MirrorStatusNone    = "none" // no project links the repository, so it is not mirrored
	MirrorStatusPending = "pending"
	MirrorStatusSyncing = "syncing"
	MirrorStatusOK      = "ok"
	MirrorStatusError   = "error"
)

// Mirror sync error keys, beside the SourceRepoErr* keys mirrors reuse. They
// are stored in repository_mirrors.error_key and translated as errors.<key>,
// so never rename one.
const (
	SourceRepoErrMirrorTimeout     = "mirror_timeout"
	SourceRepoErrMirrorHostBlocked = "mirror_host_blocked"
)

// MirrorInfo is what a successful mirror sync reads from the mirror.
type MirrorInfo struct {
	DefaultBranch string
	HeadSHA       string
	BranchCount   int
	SizeBytes     int64
}

// SourceRepoMirror is a repository's mirror status as clients see it.
type SourceRepoMirror struct {
	Status        string // one of MirrorStatus*
	ErrorKey      *string
	DefaultBranch *string
	HeadSHA       *string
	BranchCount   *int
	SizeBytes     *int64
	LastSyncedAt  *time.Time // last success
	LastAttemptAt *time.Time // last try, successful or not
}

// MirrorSyncResult is the outcome of one mirror sync.
type MirrorSyncResult struct {
	Status   string      // MirrorStatusOK or MirrorStatusError
	ErrorKey *string     // set when Status is MirrorStatusError
	Info     *MirrorInfo // set when Status is MirrorStatusOK
}

// MirrorClaim is a repository whose mirror a worker has leased; Token must
// accompany the result so a write from a lost lease is a no-op.
type MirrorClaim struct {
	Repo  SourceRepo
	Token uuid.UUID
}

// MirrorState is the stored state DeriveMirrorStatus reads.
type MirrorState struct {
	Wanted          bool // not deleted and linked to at least one project
	HasRow          bool
	LeaseActive     bool
	RowStatus       string
	SyncRequestedAt *time.Time
	LastAttemptAt   *time.Time
}

// DeriveMirrorStatus returns the client-facing status: none when the
// repository is not wanted, syncing while a lease is held, pending when no
// attempt has happened since the last request (or ever), else the stored status.
func DeriveMirrorStatus(s MirrorState) string {
	switch {
	case !s.Wanted:
		return MirrorStatusNone
	case !s.HasRow:
		return MirrorStatusPending
	case s.LeaseActive:
		return MirrorStatusSyncing
	case s.LastAttemptAt == nil:
		return MirrorStatusPending
	case s.SyncRequestedAt != nil && s.SyncRequestedAt.After(*s.LastAttemptAt):
		return MirrorStatusPending
	case s.RowStatus == "":
		return MirrorStatusPending
	default:
		return s.RowStatus
	}
}
