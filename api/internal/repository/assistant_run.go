package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// AssistantRunRepository persists the assistant skill runs a move queues
// (assistant_runs).
type AssistantRunRepository struct {
	db *sql.DB
}

// NewAssistantRunRepository creates an AssistantRunRepository.
func NewAssistantRunRepository(db *sql.DB) *AssistantRunRepository {
	return &AssistantRunRepository{db: db}
}

const assistantRunColumns = `id, action_id, action_number, work_item_id, user_id, conversation_id,
	from_status, to_status, from_name, to_name, skill_name, message, state, reason, reason_params, refused,
	created_at, updated_at, started_at, finished_at, agent_id, agent_name, unattended_rule`

type assistantRunScanner interface {
	Scan(dest ...any) error
}

func scanAssistantRun(s assistantRunScanner, r *model.AssistantRun) error {
	var actionID, conversationID uuid.NullUUID
	var reason, skillName, rule sql.NullString
	var reasonParams, refused []byte
	var started, finished sql.NullTime
	if err := s.Scan(&r.ID, &actionID, &r.ActionNumber, &r.WorkItemID, &r.UserID, &conversationID,
		&r.FromStatus, &r.ToStatus, &r.FromName, &r.ToName, &skillName, &r.Message, &r.State, &reason,
		&reasonParams, &refused, &r.CreatedAt, &r.UpdatedAt, &started, &finished, &r.AgentID, &r.AgentName, &rule); err != nil {
		return err
	}
	if actionID.Valid {
		r.ActionID = &actionID.UUID
	}
	if conversationID.Valid {
		r.ConversationID = &conversationID.UUID
	}
	r.Reason = sourceRepoNullString(reason)
	r.SkillName = sourceRepoNullString(skillName)
	r.UnattendedRule = rule.String
	if len(reasonParams) > 0 {
		if err := json.Unmarshal(reasonParams, &r.ReasonParams); err != nil {
			return fmt.Errorf("decoding reason params: %w", err)
		}
	}
	if len(refused) > 0 {
		if err := json.Unmarshal(refused, &r.Refused); err != nil {
			return fmt.Errorf("decoding refusals: %w", err)
		}
	}
	if started.Valid {
		t := started.Time.UTC()
		r.StartedAt = &t
	}
	if finished.Valid {
		t := finished.Time.UTC()
		r.FinishedAt = &t
	}
	r.CreatedAt = r.CreatedAt.UTC()
	r.UpdatedAt = r.UpdatedAt.UTC()
	return nil
}

func (r *AssistantRunRepository) exec(ctx context.Context, what, query string, args ...any) error {
	if _, err := r.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

// execChanged runs query and reports whether it changed a row.
func (r *AssistantRunRepository) execChanged(ctx context.Context, what, query string, args ...any) (bool, error) {
	res, err := r.db.ExecContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, err)
	}
	return n > 0, nil
}

// reasonParamsArg encodes params for a JSONB column; nil or empty params store
// NULL. The value is a string because lib/pq sends []byte as bytea.
func reasonParamsArg(params map[string]string) (any, error) {
	if len(params) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("encoding reason params: %w", err)
	}
	return string(b), nil
}

// enqueueAssistantRunQuery inserts a queued run. The conflict target repeats
// the partial unique index's predicate, which Postgres needs to infer it; a
// queued run for the same (item, action) makes the insert a no-op with no row
// returned.
const enqueueAssistantRunQuery = `INSERT INTO assistant_runs (id, action_id, action_number, work_item_id, user_id,
		from_status, to_status, from_name, to_name, skill_name, message, state, refused, agent_id, agent_name)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'queued', $12::jsonb, $13, $14)
	ON CONFLICT (work_item_id, action_id) WHERE state = 'queued' DO NOTHING
	RETURNING created_at, updated_at`

// Enqueue inserts r, which the service has given an ID (UUIDv7), as queued. It
// reports false, and inserts nothing, when a queued run for the same item and
// action already exists. On success CreatedAt, UpdatedAt and State are set.
func (r *AssistantRunRepository) Enqueue(ctx context.Context, run *model.AssistantRun) (bool, error) {
	refused := run.Refused
	if refused == nil {
		refused = []model.AssistantRunRefusal{}
	}
	refusedJSON, err := json.Marshal(refused)
	if err != nil {
		return false, fmt.Errorf("encoding refusals: %w", err)
	}
	err = r.db.QueryRowContext(ctx, enqueueAssistantRunQuery,
		run.ID, run.ActionID, run.ActionNumber, run.WorkItemID, run.UserID,
		run.FromStatus, run.ToStatus, run.FromName, run.ToName, run.SkillName, run.Message, string(refusedJSON), run.AgentID, run.AgentName,
	).Scan(&run.CreatedAt, &run.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("enqueuing assistant run: %w", err)
	}
	run.State = model.AssistantRunQueued
	run.CreatedAt = run.CreatedAt.UTC()
	run.UpdatedAt = run.UpdatedAt.UTC()
	return true, nil
}

const getAssistantRunQuery = `SELECT ` + assistantRunColumns + `
	FROM assistant_runs
	WHERE id = $1`

// GetByID returns the run, or model.ErrNotFound when it is missing.
func (r *AssistantRunRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.AssistantRun, error) {
	var run model.AssistantRun
	err := scanAssistantRun(r.db.QueryRowContext(ctx, getAssistantRunQuery, id), &run)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting assistant run: %w", err)
	}
	return &run, nil
}

const listQueuedAssistantRunsQuery = `SELECT ` + assistantRunColumns + `
	FROM assistant_runs
	WHERE state = 'queued'
	ORDER BY created_at, id
	LIMIT $1`

const listRunningAssistantRunsQuery = `SELECT ` + assistantRunColumns + `
	FROM assistant_runs
	WHERE state = 'running'
	ORDER BY started_at, id`

func (r *AssistantRunRepository) list(ctx context.Context, what, query string, args ...any) ([]model.AssistantRun, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing %s assistant runs: %w", what, err)
	}
	defer rows.Close()
	var out []model.AssistantRun
	for rows.Next() {
		var run model.AssistantRun
		if err := scanAssistantRun(rows, &run); err != nil {
			return nil, fmt.Errorf("scanning assistant run: %w", err)
		}
		out = append(out, run)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing %s assistant runs: %w", what, err)
	}
	return out, nil
}

// ListQueued returns up to limit queued runs, oldest first.
func (r *AssistantRunRepository) ListQueued(ctx context.Context, limit int) ([]model.AssistantRun, error) {
	return r.list(ctx, "queued", listQueuedAssistantRunsQuery, limit)
}

// ListRunning returns the running runs, the longest running first.
func (r *AssistantRunRepository) ListRunning(ctx context.Context) ([]model.AssistantRun, error) {
	return r.list(ctx, "running", listRunningAssistantRunsQuery)
}

// markAssistantRunRunningQuery applies only to a still-queued run, so the first
// claim wins.
const markAssistantRunRunningQuery = `UPDATE assistant_runs
	SET state = 'running', conversation_id = $2, unattended_rule = $3, started_at = $4, updated_at = $4
	WHERE id = $1 AND state = 'queued'`

// MarkRunning moves a queued run to running on conversationID, writing the
// unattended rule it is judged by. It reports whether it changed a row: false
// means the run was no longer queued.
func (r *AssistantRunRepository) MarkRunning(ctx context.Context, id, conversationID uuid.UUID, rule string, at time.Time) (bool, error) {
	return r.execChanged(ctx, "marking assistant run running", markAssistantRunRunningQuery, id, conversationID, rule, at.UTC())
}

// requeueAssistantRunQuery puts a running run back in line, with no rule: a
// queued run has none until it starts. The queued unique index may refuse it
// when a newer move has queued the same action.
const requeueAssistantRunQuery = `UPDATE assistant_runs
	SET state = 'queued', started_at = NULL, unattended_rule = NULL, updated_at = now()
	WHERE id = $1 AND state = 'running'`

// Requeue returns a running run to queued, for a run that could not start its
// turn. It returns model.ErrConflict when a newer move has queued the same
// action for the item meanwhile (the unique queued index refuses the row); the
// caller then ends the run instead. It returns nil, changing nothing, for a
// run that is not running (one that has ended, or is queued already), so a
// nil error does not say the run was requeued.
func (r *AssistantRunRepository) Requeue(ctx context.Context, id uuid.UUID) error {
	_, err := r.db.ExecContext(ctx, requeueAssistantRunQuery, id)
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		return fmt.Errorf("requeuing assistant run: %w", model.ErrConflict)
	}
	if err != nil {
		return fmt.Errorf("requeuing assistant run: %w", err)
	}
	return nil
}

const endQueuedAssistantRunQuery = `UPDATE assistant_runs
	SET state = $2, reason = NULLIF($3, ''), reason_params = $4::jsonb, finished_at = $5, updated_at = $5
	WHERE id = $1 AND state = 'queued'`

const endRunningAssistantRunQuery = `UPDATE assistant_runs
	SET state = $2, reason = NULLIF($3, ''), reason_params = $4::jsonb, finished_at = $5, updated_at = $5
	WHERE id = $1 AND state = 'running'`

func (r *AssistantRunRepository) end(ctx context.Context, what, query string, id uuid.UUID, state, reason string, params map[string]string, at time.Time) (bool, error) {
	p, err := reasonParamsArg(params)
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, err)
	}
	return r.execChanged(ctx, what, query, id, state, reason, p, at.UTC())
}

// EndQueued ends a run that never started (cancelled, or failed before its
// turn) in state, with a reason key and its params; a reason of "" stores NULL.
// It reports whether it changed a row: false means the run was no longer queued.
func (r *AssistantRunRepository) EndQueued(ctx context.Context, id uuid.UUID, state, reason string, params map[string]string, at time.Time) (bool, error) {
	return r.end(ctx, "ending queued assistant run", endQueuedAssistantRunQuery, id, state, reason, params, at)
}

// EndRunning ends a running run in state, with a reason key and its params; a
// reason of "" stores NULL. It reports whether it changed a row: false means the
// run was no longer running.
func (r *AssistantRunRepository) EndRunning(ctx context.Context, id uuid.UUID, state, reason string, params map[string]string, at time.Time) (bool, error) {
	return r.end(ctx, "ending running assistant run", endRunningAssistantRunQuery, id, state, reason, params, at)
}

// addAssistantRunRefusalQuery appends one refusal; $2 is a one-element JSON
// array so the concatenation joins two arrays.
const addAssistantRunRefusalQuery = `UPDATE assistant_runs
	SET refused = refused || $2::jsonb, updated_at = now()
	WHERE id = $1`

// AddRefusal appends a refused tool call to the run's record.
func (r *AssistantRunRepository) AddRefusal(ctx context.Context, id uuid.UUID, refusal model.AssistantRunRefusal) error {
	b, err := json.Marshal([]model.AssistantRunRefusal{refusal})
	if err != nil {
		return fmt.Errorf("encoding refusal: %w", err)
	}
	return r.exec(ctx, "adding assistant run refusal", addAssistantRunRefusalQuery, id, string(b))
}
