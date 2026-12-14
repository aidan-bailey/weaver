package service

import (
	"context"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// The agent session services record one server log entry for each step of a
// session's life. An entry holds identifiers, names from fixed sets, outcomes
// and error keys only: never a prompt, an answer, session output or an error's
// message or params.

// sessionEntry starts the action entry of a step on row's session, by the
// system actor with by (the person the step is on behalf of, when known) as its
// UserID. The namespace is left for the log's resolver.
func sessionEntry(name, trigger string, row *model.LoomSession, by *uuid.UUID) model.ServerLogEntry {
	e := actionEntry(name, trigger)
	e.WorkItemID, e.SessionID = uuidRef(row.WorkItemID), uuidRef(row.ID)
	if by != nil {
		e.UserID = uuidRef(*by)
	}
	return e
}

// uuidRef is a pointer to a copy of id, so an entry shares memory with no row.
func uuidRef(id uuid.UUID) *uuid.UUID { return &id }

// withErrorKey marks e an error with key, a name from a fixed set.
func withErrorKey(e model.ServerLogEntry, key string) model.ServerLogEntry {
	e.Outcome, e.ErrorKey = model.ServerLogOutcomeError, key
	return e
}

// startedBy is the person who started row's session, when recorded.
func startedBy(row *model.LoomSession) *uuid.UUID { return row.StartedBy }

// closedBy is the person who asked for row's close, else who started it.
func closedBy(row *model.LoomSession) *uuid.UUID {
	if row.CloseRequestedBy != nil {
		return row.CloseRequestedBy
	}
	return row.StartedBy
}

// record gives e to the service's log, which may be nil.
func (s *AgentSessionService) record(ctx context.Context, e model.ServerLogEntry) {
	recordActivity(ctx, s.log, e)
}

// recordRow records the step name on row, by the system on behalf of by, with
// err's outcome and key (nil: ok).
func (s *AgentSessionService) recordRow(ctx context.Context, name, trigger string, row *model.LoomSession, by *uuid.UUID, err error) {
	s.record(ctx, withOutcome(sessionEntry(name, trigger, row, by), err))
}

// startTrigger is what a start was for. A start the transition engine made on
// the request that moved the item (fromTransition) is the transition's, even
// when it pre-allocated a queued start's ID for the case it must be retried;
// any other start carrying a queued start's ID is the worker's retry of it;
// the rest are a person's request.
func startTrigger(in StartAgentInput, fromTransition bool) string {
	switch {
	case fromTransition:
		return model.ServerLogTriggerTransition
	case in.QueuedStartID != nil:
		return model.ServerLogTriggerQueuedStart
	}
	return model.ServerLogTriggerRequest
}

// userRef is a pointer to a copy of id, or nil for the nil UUID.
func userRef(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return uuidRef(id)
}
