package service

import (
	"context"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ActivityRecorder records one server log entry. Record never blocks
// (*serverlog.Pipeline). A service's Log field is optional: nil records
// nothing.
type ActivityRecorder interface {
	Record(ctx context.Context, e model.ServerLogEntry)
}

// recordActivity records e when rec is not nil. A site that builds an entry
// holds only identifiers, names from fixed sets, outcomes and error keys: never
// prompt text, a rendered template, tool input or an error's message.
func recordActivity(ctx context.Context, rec ActivityRecorder, e model.ServerLogEntry) {
	if rec == nil {
		return
	}
	rec.Record(ctx, e)
}

// actionEntry starts an entry of kind action, outcome ok, by the system actor.
func actionEntry(name, trigger string) model.ServerLogEntry {
	return model.ServerLogEntry{
		Kind:      model.ServerLogKindAction,
		Name:      name,
		Trigger:   trigger,
		Outcome:   model.ServerLogOutcomeOK,
		ActorType: model.ServerLogActorSystem,
	}
}

// withOutcome sets Outcome and ErrorKey from err: ok for nil, else error with
// model.ErrorKey(err)'s key when it has one. The error's message never enters
// the entry.
func withOutcome(e model.ServerLogEntry, err error) model.ServerLogEntry {
	if err == nil {
		e.Outcome, e.ErrorKey = model.ServerLogOutcomeOK, ""
		return e
	}
	e.Outcome = model.ServerLogOutcomeError
	e.ErrorKey, _ = model.ErrorKey(err)
	return e
}

// actorFromInfo sets ActorType, UserID, UserEmail, KeyType, KeyID and KeyName
// from info; a nil info is the system actor. It maps the same way as the API
// request entries (middleware.requestEntry): a person's JWT is a user, a
// user key an api_key and a system key a system_key.
func actorFromInfo(e model.ServerLogEntry, info *model.AuthInfo) model.ServerLogEntry {
	if info == nil {
		e.ActorType = model.ServerLogActorSystem
		return e
	}
	switch info.KeyType {
	case model.KeyTypeSystem:
		e.ActorType = model.ServerLogActorSystemKey
	case model.KeyTypeUser:
		e.ActorType = model.ServerLogActorAPIKey
	default:
		e.ActorType = model.ServerLogActorUser
	}
	if info.UserID != uuid.Nil {
		id := info.UserID
		e.UserID = &id
	}
	e.UserEmail = info.Email
	e.KeyType = info.KeyType
	if info.KeyID != uuid.Nil {
		id := info.KeyID
		e.KeyID = &id
	}
	e.KeyName = info.KeyName
	return e
}
