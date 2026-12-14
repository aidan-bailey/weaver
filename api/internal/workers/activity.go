package workers

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ActivityRecorder is what the dispatcher and the scheduler record runs through.
type ActivityRecorder interface {
	Record(ctx context.Context, e model.ServerLogEntry)
}

// payloadRefs reads the project and work item IDs from the top level of an
// event payload. It keeps nothing else: a payload carries user content, and
// the activity log must not. A payload that is not a JSON object, or an ID
// that is not a UUID, gives nil.
func payloadRefs(payload []byte) (projectID, workItemID *uuid.UUID) {
	var refs struct {
		ProjectID  json.RawMessage `json:"project_id"`
		WorkItemID json.RawMessage `json:"work_item_id"`
	}
	if err := json.Unmarshal(payload, &refs); err != nil {
		return nil, nil
	}
	return parseRef(refs.ProjectID), parseRef(refs.WorkItemID)
}

// parseRef returns the UUID a JSON string holds, or nil.
func parseRef(raw json.RawMessage) *uuid.UUID {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return nil
	}
	id, err := uuid.Parse(s)
	if err != nil || id == uuid.Nil {
		return nil
	}
	return &id
}

// taskEntry builds the entry for one run of a task: what ran, how it ended and
// how long it took. The error's message is never stored, only its stable key.
func taskEntry(name, trigger string, elapsed int64, err error) model.ServerLogEntry {
	e := model.ServerLogEntry{
		Kind:       model.ServerLogKindTask,
		Name:       name,
		Trigger:    trigger,
		ActorType:  model.ServerLogActorSystem,
		DurationMS: elapsed,
		Outcome:    model.ServerLogOutcomeOK,
	}
	if err != nil {
		e.Outcome = model.ServerLogOutcomeError
		e.ErrorKey, _ = model.ErrorKey(err)
	}
	return e
}
