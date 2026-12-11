package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// AgentQueuedStartRepository persists the agent session starts queued until
// the item's closing session has closed (agent_session_queued_starts).
type AgentQueuedStartRepository struct {
	db *sql.DB
}

// NewAgentQueuedStartRepository creates an AgentQueuedStartRepository.
func NewAgentQueuedStartRepository(db *sql.DB) *AgentQueuedStartRepository {
	return &AgentQueuedStartRepository{db: db}
}

const agentQueuedStartColumns = `id, work_item_id, after_session_id, prompt, post_output, allow_home_repo, action_id,
	action_type, action_position, action_number, workflow_id, from_status, to_status, from_name, to_name, requested_by,
	state, error, failed_at, created_at, updated_at`

type agentQueuedStartScanner interface {
	Scan(dest ...any) error
}

func scanAgentQueuedStart(s agentQueuedStartScanner, q *model.AgentQueuedStart) error {
	var actionID, workflowID uuid.NullUUID
	var qErr sql.NullString
	var failedAt sql.NullTime
	if err := s.Scan(&q.ID, &q.WorkItemID, &q.AfterSessionID, &q.Prompt, &q.PostOutput, &q.AllowHomeRepo, &actionID,
		&q.ActionType, &q.ActionPosition, &q.ActionNumber, &workflowID, &q.FromStatus, &q.ToStatus, &q.FromName, &q.ToName,
		&q.RequestedBy, &q.State, &qErr, &failedAt, &q.CreatedAt, &q.UpdatedAt); err != nil {
		return err
	}
	if actionID.Valid {
		q.ActionID = &actionID.UUID
	}
	if workflowID.Valid {
		q.WorkflowID = &workflowID.UUID
	}
	q.Error = sourceRepoNullString(qErr)
	if failedAt.Valid {
		t := failedAt.Time.UTC()
		q.FailedAt = &t
	}
	q.CreatedAt = q.CreatedAt.UTC()
	q.UpdatedAt = q.UpdatedAt.UTC()
	return nil
}

// upsertQueuedStartQuery inserts the item's row as queued, or replaces every
// column of the one it has. The WHERE leaves a row in starting alone (zero rows
// affected), so a start already under way is never replaced.
const upsertQueuedStartQuery = `INSERT INTO agent_session_queued_starts (id, work_item_id, after_session_id, prompt,
		post_output, allow_home_repo, action_id, action_type, action_position, action_number, workflow_id, from_status,
		to_status, from_name, to_name, requested_by, state, error, failed_at, created_at, updated_at)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, 'queued', NULL, NULL, $17, $17)
	ON CONFLICT (work_item_id) DO UPDATE SET
		id = EXCLUDED.id, after_session_id = EXCLUDED.after_session_id, prompt = EXCLUDED.prompt,
		post_output = EXCLUDED.post_output, allow_home_repo = EXCLUDED.allow_home_repo, action_id = EXCLUDED.action_id,
		action_type = EXCLUDED.action_type, action_position = EXCLUDED.action_position, action_number = EXCLUDED.action_number,
		workflow_id = EXCLUDED.workflow_id, from_status = EXCLUDED.from_status, to_status = EXCLUDED.to_status,
		from_name = EXCLUDED.from_name, to_name = EXCLUDED.to_name, requested_by = EXCLUDED.requested_by,
		state = 'queued', error = NULL, failed_at = NULL,
		created_at = EXCLUDED.created_at, updated_at = EXCLUDED.updated_at
	WHERE agent_session_queued_starts.state <> 'starting'
	RETURNING created_at, updated_at`

// Upsert makes q the item's queued row: it inserts it, or replaces every column
// of the item's existing row (id included, error and failed_at cleared). A row
// in starting is not replaced and Upsert returns model.ErrConflict. The caller
// sets ID (UUIDv7); State is ignored, and CreatedAt and UpdatedAt are read back.
func (r *AgentQueuedStartRepository) Upsert(ctx context.Context, q *model.AgentQueuedStart) error {
	err := r.db.QueryRowContext(ctx, upsertQueuedStartQuery,
		q.ID, q.WorkItemID, q.AfterSessionID, q.Prompt, q.PostOutput, q.AllowHomeRepo, q.ActionID, q.ActionType,
		q.ActionPosition, q.ActionNumber, q.WorkflowID, q.FromStatus, q.ToStatus, q.FromName, q.ToName,
		q.RequestedBy, time.Now().UTC(),
	).Scan(&q.CreatedAt, &q.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("queuing agent session start: %w", model.ErrConflict)
	}
	if err != nil {
		return fmt.Errorf("queuing agent session start: %w", err)
	}
	q.State = model.AgentQueuedStartQueued
	q.Error, q.FailedAt = nil, nil
	q.CreatedAt = q.CreatedAt.UTC()
	q.UpdatedAt = q.UpdatedAt.UTC()
	return nil
}

const cancelQueuedStartQuery = `DELETE FROM agent_session_queued_starts
	WHERE work_item_id = $1 AND state = 'queued'`

// CancelQueued deletes the item's row if it is queued. A starting or failed
// row stays.
func (r *AgentQueuedStartRepository) CancelQueued(ctx context.Context, workItemID uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, cancelQueuedStartQuery, workItemID); err != nil {
		return fmt.Errorf("cancelling queued agent session start: %w", err)
	}
	return nil
}

const getQueuedStartForItemQuery = `SELECT ` + agentQueuedStartColumns + `
	FROM agent_session_queued_starts WHERE work_item_id = $1`

// GetForItem returns the item's row, or model.ErrNotFound.
func (r *AgentQueuedStartRepository) GetForItem(ctx context.Context, workItemID uuid.UUID) (*model.AgentQueuedStart, error) {
	var q model.AgentQueuedStart
	err := scanAgentQueuedStart(r.db.QueryRowContext(ctx, getQueuedStartForItemQuery, workItemID), &q)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting queued agent session start: %w", err)
	}
	return &q, nil
}

// listDueQueuedStartsQuery reads the queued rows and the starting rows no one
// has touched since $1 (a worker that died mid-start), oldest first.
const listDueQueuedStartsQuery = `SELECT ` + agentQueuedStartColumns + `
	FROM agent_session_queued_starts
	WHERE state = 'queued' OR (state = 'starting' AND updated_at < $1)
	ORDER BY created_at, id
	LIMIT $2`

// ListDue returns up to limit rows the worker should look at: the queued ones
// and the starting ones last touched before staleBefore, oldest first.
func (r *AgentQueuedStartRepository) ListDue(ctx context.Context, staleBefore time.Time, limit int) ([]model.AgentQueuedStart, error) {
	rows, err := r.db.QueryContext(ctx, listDueQueuedStartsQuery, staleBefore.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("listing due queued agent session starts: %w", err)
	}
	defer rows.Close()
	var out []model.AgentQueuedStart
	for rows.Next() {
		var q model.AgentQueuedStart
		if err := scanAgentQueuedStart(rows, &q); err != nil {
			return nil, fmt.Errorf("scanning queued agent session start: %w", err)
		}
		out = append(out, q)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing due queued agent session starts: %w", err)
	}
	return out, nil
}

const claimQueuedStartQuery = `UPDATE agent_session_queued_starts
	SET state = 'starting', updated_at = $2
	WHERE id = $1 AND state = 'queued'`

// Claim moves a queued row to starting. It reports whether it did: false means
// the row is not queued (claimed, replaced or gone).
func (r *AgentQueuedStartRepository) Claim(ctx context.Context, id uuid.UUID, at time.Time) (bool, error) {
	res, err := r.db.ExecContext(ctx, claimQueuedStartQuery, id, at.UTC())
	if err != nil {
		return false, fmt.Errorf("claiming queued agent session start: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("claiming queued agent session start: %w", err)
	}
	return n > 0, nil
}

const failQueuedStartQuery = `UPDATE agent_session_queued_starts
	SET state = 'failed', error = $2, failed_at = $3, updated_at = $3
	WHERE id = $1 AND state <> 'failed'`

// Fail marks the row failed with the error key and the time. It fails a queued
// or a starting row (the worker's error path fails the row it claimed), and a
// row already failed keeps its first reason. It returns nil when no row matched.
func (r *AgentQueuedStartRepository) Fail(ctx context.Context, id uuid.UUID, key string, at time.Time) error {
	if _, err := r.db.ExecContext(ctx, failQueuedStartQuery, id, key, at.UTC()); err != nil {
		return fmt.Errorf("failing queued agent session start: %w", err)
	}
	return nil
}

const deleteQueuedStartQuery = `DELETE FROM agent_session_queued_starts WHERE id = $1`

// Delete removes the row (a started session, a superseded start).
func (r *AgentQueuedStartRepository) Delete(ctx context.Context, id uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, deleteQueuedStartQuery, id); err != nil {
		return fmt.Errorf("deleting queued agent session start: %w", err)
	}
	return nil
}
