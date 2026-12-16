package model

import (
	"time"

	"github.com/google/uuid"
)

// The states of a repository's loom set-up (repository_loom_setups.state).
const (
	LoomSetupPending = "pending"
	LoomSetupCloning = "cloning"
	LoomSetupFailed  = "failed"
)

// LoomSetup is the state of asking loom to set up a workspace for a
// repository. A row exists exactly while a set-up is wanted.
type LoomSetup struct {
	RepoID        uuid.UUID
	State         string
	ErrorKey      *string
	Detail        *string
	Retry         bool // the next call to loom carries retry: true
	Attempts      int  // failures in a row, for the backoff
	NextAttemptAt time.Time
	AttemptedAt   *time.Time
}
