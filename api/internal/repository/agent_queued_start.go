package repository

import (
	"context"
	"database/sql"
	"encoding/json"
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

const agentQueuedStartColumns = `id, work_item_id, after_session_id, wait_for, prompt, post_output, allow_home_repo, continue_branch, action_id,
	action_type, action_position, action_number, workflow_id, from_status, to_status, from_name, to_name, requested_by,
	state, error, error_params, failed_at, attempts, next_attempt_at, retry_until, retry_error, agent_id, created_at, updated_at`

type agentQueuedStartScanner interface {
	Scan(dest ...any) error
}

// utcPtr returns t in UTC, or nil when t is nil.
func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func scanAgentQueuedStart(s agentQueuedStartScanner, q *model.AgentQueuedStart) error {
	var actionID, workflowID, afterID uuid.NullUUID
	var qErr, retryErr sql.NullString
	var errParams []byte
	var failedAt, nextAt, retryUntil sql.NullTime
	var agentID uuid.NullUUID
	if err := s.Scan(&q.ID, &q.WorkItemID, &afterID, &q.WaitFor, &q.Prompt, &q.PostOutput, &q.AllowHomeRepo, &q.ContinueBranch, &actionID,
		&q.ActionType, &q.ActionPosition, &q.ActionNumber, &workflowID, &q.FromStatus, &q.ToStatus, &q.FromName, &q.ToName,
		&q.RequestedBy, &q.State, &qErr, &errParams, &failedAt, &q.Attempts, &nextAt, &retryUntil, &retryErr, &agentID,
		&q.CreatedAt, &q.UpdatedAt); err != nil {
		return err
	}
	if afterID.Valid {
		q.AfterSessionID = &afterID.UUID
	}
	if agentID.Valid {
		q.AgentID = &agentID.UUID
	}
	if actionID.Valid {
		q.ActionID = &actionID.UUID
	}
	if workflowID.Valid {
		q.WorkflowID = &workflowID.UUID
	}
	q.Error = nullStringToPtr(qErr)
	if len(errParams) > 0 {
		if err := json.Unmarshal(errParams, &q.ErrorParams); err != nil {
			return fmt.Errorf("decoding error params: %w", err)
		}
	}
	if failedAt.Valid {
		t := failedAt.Time.UTC()
		q.FailedAt = &t
	}
	q.RetryError = nullStringToPtr(retryErr)
	if nextAt.Valid {
		t := nextAt.Time.UTC()
		q.NextAttemptAt = &t
	}
	if retryUntil.Valid {
		t := retryUntil.Time.UTC()
		q.RetryUntil = &t
	}
	q.CreatedAt = q.CreatedAt.UTC()
	q.UpdatedAt = q.UpdatedAt.UTC()
	return nil
}

// upsertQueuedStartQuery inserts the item's row as queued, or replaces every
// column of the one it has. The WHERE leaves a row in starting alone (zero rows
// affected), so a start already under way is never replaced.
const upsertQueuedStartQuery = `INSERT INTO agent_session_queued_starts (id, work_item_id, after_session_id, wait_for, prompt,
		post_output, allow_home_repo, action_id, action_type, action_position, action_number, workflow_id, from_status,
		to_status, from_name, to_name, requested_by, attempts, next_attempt_at, retry_until, retry_error, state, error,
		failed_at, created_at, updated_at, continue_branch, agent_id)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21,
		'queued', NULL, NULL, $22, $22, $23, $24)
	ON CONFLICT (work_item_id) DO UPDATE SET
		id = EXCLUDED.id, after_session_id = EXCLUDED.after_session_id, wait_for = EXCLUDED.wait_for,
		prompt = EXCLUDED.prompt,
		post_output = EXCLUDED.post_output, allow_home_repo = EXCLUDED.allow_home_repo,
		continue_branch = EXCLUDED.continue_branch, action_id = EXCLUDED.action_id,
		action_type = EXCLUDED.action_type, action_position = EXCLUDED.action_position, action_number = EXCLUDED.action_number,
		workflow_id = EXCLUDED.workflow_id, from_status = EXCLUDED.from_status, to_status = EXCLUDED.to_status,
		from_name = EXCLUDED.from_name, to_name = EXCLUDED.to_name, requested_by = EXCLUDED.requested_by,
		attempts = EXCLUDED.attempts, next_attempt_at = EXCLUDED.next_attempt_at, retry_until = EXCLUDED.retry_until,
		retry_error = EXCLUDED.retry_error, agent_id = EXCLUDED.agent_id,
		state = 'queued', error = NULL, error_params = NULL, failed_at = NULL,
		created_at = EXCLUDED.created_at, updated_at = EXCLUDED.updated_at
	WHERE agent_session_queued_starts.state <> 'starting'
	RETURNING created_at, updated_at`

// Upsert makes q the item's queued row: it inserts it, or replaces every column
// of the item's existing row (id included; error, its params and failed_at
// cleared; an empty WaitFor means closed, and the retry columns come from q).
// A row in starting is not replaced and Upsert returns model.ErrConflict. The
// caller sets ID (UUIDv7); State is ignored, and CreatedAt and UpdatedAt are
// read back.
func (r *AgentQueuedStartRepository) Upsert(ctx context.Context, q *model.AgentQueuedStart) error {
	waitFor := q.WaitFor
	if waitFor == "" {
		waitFor = model.AgentQueuedStartWaitClosed
	}
	err := r.db.QueryRowContext(ctx, upsertQueuedStartQuery,
		q.ID, q.WorkItemID, q.AfterSessionID, waitFor, q.Prompt, q.PostOutput, q.AllowHomeRepo, q.ActionID, q.ActionType,
		q.ActionPosition, q.ActionNumber, q.WorkflowID, q.FromStatus, q.ToStatus, q.FromName, q.ToName,
		q.RequestedBy, q.Attempts, utcPtr(q.NextAttemptAt), utcPtr(q.RetryUntil), q.RetryError, time.Now().UTC(), q.ContinueBranch, q.AgentID,
	).Scan(&q.CreatedAt, &q.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("queuing agent session start: %w", model.ErrConflict)
	}
	if err != nil {
		return fmt.Errorf("queuing agent session start: %w", err)
	}
	q.WaitFor = waitFor
	q.State = model.AgentQueuedStartQueued
	q.Error, q.ErrorParams, q.FailedAt = nil, nil, nil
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

// listDueQueuedStartsQuery reads the queued rows whose next attempt is due
// ($1; none set means due now) and the starting rows no one has touched since
// $2 (a worker that died mid-start), oldest first.
const listDueQueuedStartsQuery = `SELECT ` + agentQueuedStartColumns + `
	FROM agent_session_queued_starts
	WHERE (state = 'queued' AND (next_attempt_at IS NULL OR next_attempt_at <= $1))
	   OR (state = 'starting' AND updated_at < $2)
	ORDER BY created_at, id
	LIMIT $3`

// ListDue returns up to limit rows the worker should look at: the queued ones
// whose next attempt is due at now, and the starting ones last touched before
// staleBefore, oldest first.
func (r *AgentQueuedStartRepository) ListDue(ctx context.Context, now, staleBefore time.Time, limit int) ([]model.AgentQueuedStart, error) {
	rows, err := r.db.QueryContext(ctx, listDueQueuedStartsQuery, now.UTC(), staleBefore.UTC(), limit)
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
	SET state = 'failed', error = $2, error_params = $4::jsonb, failed_at = $3, updated_at = $3
	WHERE id = $1 AND state <> 'failed'`

// Fail marks the row failed with the error key, its params (none stores NULL)
// and the time. It fails a queued or a starting row (the worker's error path
// fails the row it claimed), and a row already failed keeps its first reason.
// It reports whether it marked the row: false means it is gone, replaced under
// a new ID, or already failed.
func (r *AgentQueuedStartRepository) Fail(ctx context.Context, id uuid.UUID, key string, params map[string]string, at time.Time) (bool, error) {
	p, err := reasonParamsArg(params)
	if err != nil {
		return false, fmt.Errorf("failing queued agent session start: %w", err)
	}
	res, err := r.db.ExecContext(ctx, failQueuedStartQuery, id, key, at.UTC(), p)
	if err != nil {
		return false, fmt.Errorf("failing queued agent session start: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failing queued agent session start: %w", err)
	}
	return n > 0, nil
}

const retryQueuedStartQuery = `UPDATE agent_session_queued_starts
	SET state = 'queued', attempts = attempts + 1, next_attempt_at = $3, retry_until = COALESCE(retry_until, $4),
	    retry_error = $2, updated_at = $5
	WHERE id = $1 AND state <> 'failed'`

// Retry puts a row back to queued after a try that failed for a transient
// reason: one more attempt, the next due at next, the error key stored, and the
// give-up time set to until unless an earlier failure already fixed it. A
// failed row is left alone, and nothing matching is not an error.
func (r *AgentQueuedStartRepository) Retry(ctx context.Context, id uuid.UUID, key string, next, until, at time.Time) error {
	if _, err := r.db.ExecContext(ctx, retryQueuedStartQuery, id, key, next.UTC(), until.UTC(), at.UTC()); err != nil {
		return fmt.Errorf("scheduling a retry of the queued agent session start: %w", err)
	}
	return nil
}

const releaseQueuedStartQuery = `UPDATE agent_session_queued_starts
	SET state = 'queued', updated_at = $2
	WHERE id = $1 AND state = 'starting'`

// Release puts a starting row back to queued, nothing else changed (the claim
// did not reach loom). A row in any other state is left alone.
func (r *AgentQueuedStartRepository) Release(ctx context.Context, id uuid.UUID, at time.Time) error {
	if _, err := r.db.ExecContext(ctx, releaseQueuedStartQuery, id, at.UTC()); err != nil {
		return fmt.Errorf("releasing the queued agent session start: %w", err)
	}
	return nil
}

// releaseReadQueuedStartQuery puts a starting row back to queued after a read
// that reached the session, and blanks the last try's transient reason to the
// empty string, not NULL: NULL means no try has failed yet, and the worker
// records the retrying event only for that first failure.
const releaseReadQueuedStartQuery = `UPDATE agent_session_queued_starts
	SET state = 'queued', retry_error = CASE WHEN retry_error IS NULL THEN NULL ELSE '' END, updated_at = $2
	WHERE id = $1 AND state = 'starting'`

// ReleaseRead puts a starting row back to queued after a read that reached the
// session it waits for, which could not take the prompt yet: the last try's
// transient reason no longer holds, so it is blanked (kept non-NULL when set,
// so that a later transient failure is not the first). A row in any other
// state is left alone.
func (r *AgentQueuedStartRepository) ReleaseRead(ctx context.Context, id uuid.UUID, at time.Time) error {
	if _, err := r.db.ExecContext(ctx, releaseReadQueuedStartQuery, id, at.UTC()); err != nil {
		return fmt.Errorf("releasing the queued agent session start after a read: %w", err)
	}
	return nil
}

const deleteQueuedStartQuery = `DELETE FROM agent_session_queued_starts WHERE id = $1`

// Delete removes the row (a started session, a superseded start). It reports
// whether it did: false means the row is gone or replaced under a new ID.
func (r *AgentQueuedStartRepository) Delete(ctx context.Context, id uuid.UUID) (bool, error) {
	res, err := r.db.ExecContext(ctx, deleteQueuedStartQuery, id)
	if err != nil {
		return false, fmt.Errorf("deleting queued agent session start: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("deleting queued agent session start: %w", err)
	}
	return n > 0, nil
}
