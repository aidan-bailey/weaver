package workers

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

// itemCheckMarker is the part of service.ItemCheckService the event tasks use.
// Each method is safe to repeat, so a task that returns its error is redelivered.
type itemCheckMarker interface {
	ItemChanged(ctx context.Context, itemID uuid.UUID) error
	CommentChanged(ctx context.Context, commentID uuid.UUID) error
	MarkDue(ctx context.Context, itemIDs []uuid.UUID) error
	EmbeddingsRebuilt(ctx context.Context) error
}

// markItemChecks tells the marker an indexed or deleted entity changed, when
// the entity is a work item or a comment: they are what item checks read.
func markItemChecks(ctx context.Context, marker itemCheckMarker, entityType string, entityID uuid.UUID) error {
	if marker == nil {
		return nil
	}
	switch entityType {
	case model.EntityTypeWorkItem:
		return marker.ItemChanged(ctx, entityID)
	case model.EntityTypeComment:
		return marker.CommentChanged(ctx, entityID)
	}
	return nil
}

// ItemCheckMarkTask processes item_check.mark events: the work items whose
// relations or parents changed are queued for a check.
type ItemCheckMarkTask struct {
	marker itemCheckMarker
	logger zerolog.Logger
}

// NewItemCheckMarkTask creates a new ItemCheckMarkTask.
func NewItemCheckMarkTask(marker itemCheckMarker, logger zerolog.Logger) *ItemCheckMarkTask {
	return &ItemCheckMarkTask{marker: marker, logger: logger}
}

// Name returns the task name used as the NATS subject suffix.
func (t *ItemCheckMarkTask) Name() string { return model.SubjectItemCheckMark }

// Execute queues the event's work items. A bad payload is dropped, since a
// redelivery would fail the same way; a marker error is returned, and marking
// is safe to repeat.
func (t *ItemCheckMarkTask) Execute(ctx context.Context, payload []byte) error {
	var evt model.ItemCheckMarkEvent
	if err := json.Unmarshal(payload, &evt); err != nil {
		t.logger.Error().Err(err).Msg("invalid item check mark event payload")
		return nil
	}
	return t.marker.MarkDue(ctx, evt.WorkItemIDs)
}
