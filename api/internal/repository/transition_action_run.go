package repository

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// TransitionActionRunRepository persists the transition action runs whose
// agent output Weaver posts as a comment (transition_action_runs).
type TransitionActionRunRepository struct {
	db *sql.DB
}

// NewTransitionActionRunRepository creates a TransitionActionRunRepository.
func NewTransitionActionRunRepository(db *sql.DB) *TransitionActionRunRepository {
	return &TransitionActionRunRepository{db: db}
}

const transitionActionRunColumns = `id, action_id, action_type, action_position, work_item_id, loom_session_row_id,
	workflow_id, outcome, from_status, to_status, triggered_by, sent_at, since_before, status_before,
	state, reply_turn_id, comment_id, comment_body, comment_posted_at, error, created_at, updated_at`

type transitionActionRunScanner interface {
	Scan(dest ...any) error
}

func scanTransitionActionRun(s transitionActionRunScanner, r *model.TransitionActionRun) error {
	var actionID, workflowID, triggeredBy, commentID uuid.NullUUID
	var replyTurn sql.NullInt64
	var sinceBefore, statusBefore, body, runErr sql.NullString
	var sent, posted sql.NullTime
	if err := s.Scan(&r.ID, &actionID, &r.ActionType, &r.ActionPosition, &r.WorkItemID, &r.LoomSessionRowID,
		&workflowID, &r.Outcome, &r.FromStatus, &r.ToStatus, &triggeredBy, &sent, &sinceBefore, &statusBefore,
		&r.State, &replyTurn, &commentID, &body, &posted, &runErr, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return err
	}
	if actionID.Valid {
		r.ActionID = &actionID.UUID
	}
	if workflowID.Valid {
		r.WorkflowID = &workflowID.UUID
	}
	if triggeredBy.Valid {
		r.TriggeredBy = &triggeredBy.UUID
	}
	if commentID.Valid {
		r.CommentID = &commentID.UUID
	}
	if replyTurn.Valid {
		r.ReplyTurnID = &replyTurn.Int64
	}
	if sent.Valid {
		t := sent.Time.UTC()
		r.SentAt = &t
	}
	if posted.Valid {
		t := posted.Time.UTC()
		r.CommentPostedAt = &t
	}
	r.SinceBefore = sourceRepoNullString(sinceBefore)
	r.StatusBefore = sourceRepoNullString(statusBefore)
	r.CommentBody = sourceRepoNullString(body)
	r.Error = sourceRepoNullString(runErr)
	r.CreatedAt = r.CreatedAt.UTC()
	r.UpdatedAt = r.UpdatedAt.UTC()
	return nil
}

func (r *TransitionActionRunRepository) exec(ctx context.Context, what, query string, args ...any) error {
	if _, err := r.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

// Create inserts run, which the service has given an ID (UUIDv7). A zero State
// stays pending, and CreatedAt and UpdatedAt are read back.
func (r *TransitionActionRunRepository) Create(ctx context.Context, run *model.TransitionActionRun) error {
	if run.State == "" {
		run.State = model.TransitionRunPending
	}
	var sentAt *time.Time
	if run.SentAt != nil {
		t := run.SentAt.UTC()
		sentAt = &t
	}
	err := r.db.QueryRowContext(ctx,
		`INSERT INTO transition_action_runs (id, action_id, action_type, action_position, work_item_id,
			loom_session_row_id, workflow_id, outcome, from_status, to_status, triggered_by, sent_at,
			since_before, status_before, state)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		 RETURNING created_at, updated_at`,
		run.ID, run.ActionID, run.ActionType, run.ActionPosition, run.WorkItemID,
		run.LoomSessionRowID, run.WorkflowID, run.Outcome, run.FromStatus, run.ToStatus, run.TriggeredBy, sentAt,
		run.SinceBefore, run.StatusBefore, run.State,
	).Scan(&run.CreatedAt, &run.UpdatedAt)
	if err != nil {
		return fmt.Errorf("inserting transition action run: %w", err)
	}
	run.CreatedAt = run.CreatedAt.UTC()
	run.UpdatedAt = run.UpdatedAt.UTC()
	return nil
}

const listPendingRunsQuery = `SELECT ` + transitionActionRunColumns + `
	FROM transition_action_runs
	WHERE state = 'pending'
	ORDER BY created_at, id
	LIMIT $1`

const listUndeliveredRunsQuery = `SELECT ` + transitionActionRunColumns + `
	FROM transition_action_runs
	WHERE comment_id IS NOT NULL AND comment_posted_at IS NULL
	ORDER BY created_at, id
	LIMIT $1`

func (r *TransitionActionRunRepository) list(ctx context.Context, what, query string, limit int) ([]model.TransitionActionRun, error) {
	rows, err := r.db.QueryContext(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("listing %s transition action runs: %w", what, err)
	}
	defer rows.Close()
	var out []model.TransitionActionRun
	for rows.Next() {
		var run model.TransitionActionRun
		if err := scanTransitionActionRun(rows, &run); err != nil {
			return nil, fmt.Errorf("scanning transition action run: %w", err)
		}
		out = append(out, run)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing %s transition action runs: %w", what, err)
	}
	return out, nil
}

// ListPending returns up to limit runs still waiting for their reply, oldest
// first.
func (r *TransitionActionRunRepository) ListPending(ctx context.Context, limit int) ([]model.TransitionActionRun, error) {
	return r.list(ctx, "pending", listPendingRunsQuery, limit)
}

// ListUndelivered returns up to limit runs whose comment id is fixed but whose
// comment row is not yet written, oldest first.
func (r *TransitionActionRunRepository) ListUndelivered(ctx context.Context, limit int) ([]model.TransitionActionRun, error) {
	return r.list(ctx, "undelivered", listUndeliveredRunsQuery, limit)
}

const hasPendingForSessionQuery = `SELECT EXISTS (
	SELECT 1 FROM transition_action_runs
	WHERE loom_session_row_id = $1 AND state = 'pending')`

// HasPendingForSession reports whether the session row has a run still
// waiting for its reply.
func (r *TransitionActionRunRepository) HasPendingForSession(ctx context.Context, rowID uuid.UUID) (bool, error) {
	var has bool
	if err := r.db.QueryRowContext(ctx, hasPendingForSessionQuery, rowID).Scan(&has); err != nil {
		return false, fmt.Errorf("checking for pending transition action runs: %w", err)
	}
	return has, nil
}

// decideRunQuery applies only to a run still pending, so the first decision
// wins and a second one changes nothing.
const decideRunQuery = `UPDATE transition_action_runs
	SET state = $2, reply_turn_id = $3, comment_id = $4, comment_body = $5, error = $6, updated_at = $7
	WHERE id = $1 AND state = 'pending'`

// Decide settles a pending run into d. It reports whether it changed a row:
// false means the run was already decided (or is gone).
func (r *TransitionActionRunRepository) Decide(ctx context.Context, id uuid.UUID, d model.TransitionRunDecision, at time.Time) (bool, error) {
	res, err := r.db.ExecContext(ctx, decideRunQuery,
		id, d.State, d.ReplyTurnID, d.CommentID, d.CommentBody, d.Error, at.UTC())
	if err != nil {
		return false, fmt.Errorf("deciding transition action run: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("deciding transition action run: %w", err)
	}
	return n > 0, nil
}

const markRunDeliveredQuery = `UPDATE transition_action_runs
	SET comment_posted_at = $2, updated_at = $2
	WHERE id = $1 AND comment_posted_at IS NULL`

// MarkDelivered records that the run's comment row exists.
func (r *TransitionActionRunRepository) MarkDelivered(ctx context.Context, id uuid.UUID, at time.Time) error {
	return r.exec(ctx, "marking transition action run delivered", markRunDeliveredQuery, id, at.UTC())
}

// clearUndeliverableQuery drops the comment id of a run whose comment can never
// be written, and keeps the reason beside any earlier one. A run whose comment
// row exists is left alone.
const clearUndeliverableQuery = `UPDATE transition_action_runs
	SET comment_id = NULL,
	    error = CASE WHEN error IS NULL THEN $2 ELSE error || '; ' || $2 END,
	    updated_at = $3
	WHERE id = $1 AND comment_posted_at IS NULL`

// ClearUndeliverable gives up on the run's comment: the id is cleared so the
// run leaves ListUndelivered, and reason is appended to its error.
func (r *TransitionActionRunRepository) ClearUndeliverable(ctx context.Context, id uuid.UUID, reason string, at time.Time) error {
	return r.exec(ctx, "clearing undeliverable transition action run", clearUndeliverableQuery, id, reason, at.UTC())
}

const replyTurnTakenQuery = `SELECT EXISTS (
	SELECT 1 FROM transition_action_runs
	WHERE loom_session_row_id = $1 AND reply_turn_id = $2 AND id <> $3)`

// ReplyTurnTaken reports whether another run of the session row has already
// decided on loom turn turnID, so one merged turn is not posted twice. Loom
// turn IDs are offsets within one conversation, so the check assumes a
// session's runs all read one conversation. The check and the Decide that
// follows are not atomic: they rely on the one worker process running
// loom.transition_outputs one pass at a time.
func (r *TransitionActionRunRepository) ReplyTurnTaken(ctx context.Context, rowID uuid.UUID, turnID int64, exceptID uuid.UUID) (bool, error) {
	var taken bool
	if err := r.db.QueryRowContext(ctx, replyTurnTakenQuery, rowID, turnID, exceptID).Scan(&taken); err != nil {
		return false, fmt.Errorf("checking the reply turn: %w", err)
	}
	return taken, nil
}
