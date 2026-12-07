package model

import (
	"time"

	"github.com/google/uuid"
)

// The states of a transition action run (transition_action_runs.state).
// pending is the only state a run leaves; the others are final.
const (
	TransitionRunPending  = "pending"
	TransitionRunPosted   = "posted"
	TransitionRunEmpty    = "empty"
	TransitionRunFailed   = "failed"
	TransitionRunTimedOut = "timed_out"
)

// TransitionActionRun is one reply-producing transition action run whose agent
// output Weaver posts as a comment. ActionType, ActionPosition, FromStatus and
// ToStatus are snapshots, so the note still reads right after an admin edits
// or deletes the action. Outcome is the loom outcome of the run (started,
// prompted or close_requested). Times are UTC.
type TransitionActionRun struct {
	ID               uuid.UUID
	ActionID         *uuid.UUID // nil once the action is deleted
	ActionType       string
	ActionPosition   int
	WorkItemID       uuid.UUID
	LoomSessionRowID uuid.UUID
	WorkflowID       *uuid.UUID // the workflow resolved for the move; nil once deleted
	Outcome          string
	FromStatus       string
	ToStatus         string
	TriggeredBy      *uuid.UUID
	SentAt           *time.Time // nil for close_requested
	SinceBefore      *string    // prompted only
	StatusBefore     *string    // prompted only
	State            string     // one of the TransitionRun values
	ReplyTurnID      *int64     // loom's turn id once the reply is found
	CommentID        *uuid.UUID // fixed before the comment insert
	CommentBody      *string    // what is (or was) posted
	CommentPostedAt  *time.Time // set once the comment row exists
	Error            *string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// TransitionRunDecision is what a pending run settles into.
type TransitionRunDecision struct {
	State       string
	ReplyTurnID *int64
	CommentID   *uuid.UUID
	CommentBody *string
	Error       *string
}
