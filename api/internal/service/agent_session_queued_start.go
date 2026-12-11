package service

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// AgentQueuedStartRepository stores the agent session starts waiting for an
// item's closing session to close (*repository.AgentQueuedStartRepository).
// At most one row exists per work item.
type AgentQueuedStartRepository interface {
	// Upsert queues q, replacing the item's queued or failed row. It returns
	// model.ErrConflict and changes nothing when the item's row is starting.
	Upsert(ctx context.Context, q *model.AgentQueuedStart) error
	// CancelQueued deletes the item's row only when it is queued.
	CancelQueued(ctx context.Context, workItemID uuid.UUID) error
	GetForItem(ctx context.Context, workItemID uuid.UUID) (*model.AgentQueuedStart, error)
	ListDue(ctx context.Context, staleBefore time.Time, limit int) ([]model.AgentQueuedStart, error)
	Claim(ctx context.Context, id uuid.UUID, at time.Time) (bool, error)
	Fail(ctx context.Context, id uuid.UUID, key string, at time.Time) error
	Delete(ctx context.Context, id uuid.UUID) error
}

// The error keys a queued start fails with, as the Activity tab shows them.
const (
	queuedStartCloseFailed   = "queued_start_close_failed"
	queuedStartItemMoved     = "queued_start_item_moved"
	queuedStartInterrupted   = "queued_start_interrupted"
	queuedStartMoverInactive = "queued_start_mover_inactive"
)
