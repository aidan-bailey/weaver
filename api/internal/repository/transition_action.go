package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

const transitionActionColumns = `a.id, a.transition_id, a.action_type, a.prompt, a.context_fields,
	a.session_policy, a.post_output_as_comment, a.allow_home_repo, a.continue_branch, a.enabled, a.position, a.created_by,
	a.created_at, a.updated_at, a.skill_name, a.agent_id, ag.key`

// transitionActionFrom joins the agent's key, with no deleted_at filter: a
// deleted agent's action still shows what it names.
const transitionActionFrom = `workflow_transition_actions a
	LEFT JOIN assistant_agents ag ON ag.id = a.agent_id`

// transitionScopeQuery finds a transition only within the given workflow.
const transitionScopeQuery = `SELECT t.id, t.workflow_id, t.from_status, t.to_status, t.name, w.project_id
	FROM workflow_transitions t
	JOIN workflows w ON w.id = t.workflow_id
	WHERE t.id = $1 AND t.workflow_id = $2`

// listTransitionActionsQuery lists a transition's actions, disabled ones
// included, in run order.
const listTransitionActionsQuery = `SELECT ` + transitionActionColumns + `
	FROM ` + transitionActionFrom + `
	WHERE a.transition_id = $1
	ORDER BY a.position, a.created_at, a.id`

const getTransitionActionQuery = `SELECT ` + transitionActionColumns + `
	FROM ` + transitionActionFrom + `
	WHERE a.id = $1 AND a.transition_id = $2`

// lockTransitionQuery serializes creates and reorders on one transition, so
// concurrent creates take distinct positions.
const lockTransitionQuery = `SELECT id FROM workflow_transitions WHERE id = $1 FOR UPDATE`

const nextTransitionActionPositionQuery = `SELECT COALESCE(MAX(position) + 1, 0)
	FROM workflow_transition_actions WHERE transition_id = $1`

const insertTransitionActionQuery = `INSERT INTO workflow_transition_actions
	(id, transition_id, action_type, prompt, context_fields, session_policy,
	 post_output_as_comment, allow_home_repo, enabled, position, created_by, skill_name, agent_id, continue_branch)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
	RETURNING created_at, updated_at`

const updateTransitionActionQuery = `UPDATE workflow_transition_actions
	SET action_type = $1, prompt = $2, context_fields = $3, session_policy = $4,
	    post_output_as_comment = $5, allow_home_repo = $6, enabled = $7, skill_name = $8, agent_id = $9, updated_at = now(),
	    continue_branch = $12
	WHERE id = $10 AND transition_id = $11`

const deleteTransitionActionQuery = `DELETE FROM workflow_transition_actions WHERE id = $1 AND transition_id = $2`

// countTransitionActionsQuery runs under the transition lock, so Reorder
// can tell an order that misses an action created since the service's check.
const countTransitionActionsQuery = `SELECT COUNT(*) FROM workflow_transition_actions WHERE transition_id = $1`

// countTransitionActionsByAgentQuery counts every action naming the agent,
// disabled ones too: a disabled action runs again once it is enabled.
const countTransitionActionsByAgentQuery = `SELECT COUNT(*) FROM workflow_transition_actions WHERE agent_id = $1`

const reorderTransitionActionQuery = `UPDATE workflow_transition_actions
	SET position = $1, updated_at = now()
	WHERE id = $2 AND transition_id = $3`

// actionsForQuery is the trigger engine's lookup: the enabled actions on a
// system-wide workflow's from→to transition, in run order.
const actionsForQuery = `SELECT ` + transitionActionColumns + `
	FROM ` + transitionActionFrom + `
	JOIN workflow_transitions t ON t.id = a.transition_id
	JOIN workflows w ON w.id = t.workflow_id
	WHERE t.workflow_id = $1 AND t.from_status = $2 AND t.to_status = $3
	  AND a.enabled
	  AND w.project_id IS NULL
	ORDER BY a.position, a.created_at, a.id`

// TransitionActionRepository handles workflow transition action persistence.
type TransitionActionRepository struct {
	db *sql.DB
}

// NewTransitionActionRepository creates a new TransitionActionRepository.
func NewTransitionActionRepository(db *sql.DB) *TransitionActionRepository {
	return &TransitionActionRepository{db: db}
}

// GetTransitionScope returns a transition of the given workflow with the
// workflow's project_id, or ErrNotFound.
func (r *TransitionActionRepository) GetTransitionScope(ctx context.Context, workflowID, transitionID uuid.UUID) (*model.TransitionScope, error) {
	var sc model.TransitionScope
	var name sql.NullString
	var projectID uuid.NullUUID
	err := r.db.QueryRowContext(ctx, transitionScopeQuery, transitionID, workflowID).Scan(
		&sc.Transition.ID, &sc.Transition.WorkflowID, &sc.Transition.FromStatus, &sc.Transition.ToStatus,
		&name, &projectID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("loading transition scope: %w", err)
	}
	if name.Valid {
		sc.Transition.Name = &name.String
	}
	if projectID.Valid {
		sc.WorkflowProjectID = &projectID.UUID
	}
	return &sc, nil
}

// ListByTransition returns a transition's actions in run order.
func (r *TransitionActionRepository) ListByTransition(ctx context.Context, transitionID uuid.UUID) ([]model.TransitionAction, error) {
	return r.query(ctx, listTransitionActionsQuery, transitionID)
}

// GetByID returns one of a transition's actions, or ErrNotFound.
func (r *TransitionActionRepository) GetByID(ctx context.Context, transitionID, actionID uuid.UUID) (*model.TransitionAction, error) {
	a, err := scanTransitionAction(r.db.QueryRowContext(ctx, getTransitionActionQuery, actionID, transitionID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("loading transition action: %w", err)
	}
	return a, nil
}

// Create stores an action after the transition's last one, setting its
// Position, CreatedAt and UpdatedAt. It returns ErrNotFound if the transition
// no longer exists.
func (r *TransitionActionRepository) Create(ctx context.Context, a *model.TransitionAction) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	if err := lockTransition(ctx, tx, a.TransitionID); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, nextTransitionActionPositionQuery, a.TransitionID).Scan(&a.Position); err != nil {
		return fmt.Errorf("finding next action position: %w", err)
	}
	err = tx.QueryRowContext(ctx, insertTransitionActionQuery,
		a.ID, a.TransitionID, a.ActionType, a.Prompt, pq.Array(a.ContextFields), a.SessionPolicy,
		a.PostOutputAsComment, a.AllowHomeRepo, a.Enabled, a.Position, a.CreatedBy, a.SkillName, a.AgentID, a.ContinueBranch,
	).Scan(&a.CreatedAt, &a.UpdatedAt)
	if err != nil {
		return fmt.Errorf("inserting transition action: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing transition action: %w", err)
	}
	return nil
}

// Update stores every field of an action but its position and creator.
func (r *TransitionActionRepository) Update(ctx context.Context, a *model.TransitionAction) error {
	res, err := r.db.ExecContext(ctx, updateTransitionActionQuery,
		a.ActionType, a.Prompt, pq.Array(a.ContextFields), a.SessionPolicy,
		a.PostOutputAsComment, a.AllowHomeRepo, a.Enabled, a.SkillName, a.AgentID, a.ID, a.TransitionID, a.ContinueBranch)
	if err != nil {
		return fmt.Errorf("updating transition action: %w", err)
	}
	return requireOneRow(res)
}

// Delete removes one of a transition's actions.
func (r *TransitionActionRepository) Delete(ctx context.Context, transitionID, actionID uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, deleteTransitionActionQuery, actionID, transitionID)
	if err != nil {
		return fmt.Errorf("deleting transition action: %w", err)
	}
	return requireOneRow(res)
}

// Reorder sets each action's position to its index in ids in one
// transaction, returning ErrNotFound (and changing nothing) unless ids holds
// exactly as many IDs as the transition has actions and each is one of them.
// The caller checks ids for duplicates.
func (r *TransitionActionRepository) Reorder(ctx context.Context, transitionID uuid.UUID, ids []uuid.UUID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	if err := lockTransition(ctx, tx, transitionID); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, countTransitionActionsQuery, transitionID).Scan(&count); err != nil {
		return fmt.Errorf("counting transition actions: %w", err)
	}
	if count != len(ids) {
		return model.ErrNotFound
	}
	for i, id := range ids {
		res, err := tx.ExecContext(ctx, reorderTransitionActionQuery, i, id, transitionID)
		if err != nil {
			return fmt.Errorf("setting action position: %w", err)
		}
		if err := requireOneRow(res); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing action order: %w", err)
	}
	return nil
}

// ActionsFor returns the enabled actions on a system-wide workflow's from→to
// transition, in run order.
func (r *TransitionActionRepository) ActionsFor(ctx context.Context, workflowID uuid.UUID, from, to string) ([]model.TransitionAction, error) {
	return r.query(ctx, actionsForQuery, workflowID, from, to)
}

// CountByAgent counts the actions that name the agent, disabled ones included.
func (r *TransitionActionRepository) CountByAgent(ctx context.Context, agentID uuid.UUID) (int, error) {
	var n int
	if err := r.db.QueryRowContext(ctx, countTransitionActionsByAgentQuery, agentID).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting the agent's transition actions: %w", err)
	}
	return n, nil
}

func (r *TransitionActionRepository) query(ctx context.Context, q string, args ...any) ([]model.TransitionAction, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("querying transition actions: %w", err)
	}
	defer rows.Close()

	actions := []model.TransitionAction{}
	for rows.Next() {
		a, err := scanTransitionAction(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning transition action: %w", err)
		}
		actions = append(actions, *a)
	}
	return actions, rows.Err()
}

func lockTransition(ctx context.Context, tx *sql.Tx, transitionID uuid.UUID) error {
	var id uuid.UUID
	err := tx.QueryRowContext(ctx, lockTransitionQuery, transitionID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("locking transition: %w", err)
	}
	return nil
}

func requireOneRow(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

func scanTransitionAction(row interface{ Scan(dest ...any) error }) (*model.TransitionAction, error) {
	var a model.TransitionAction
	var prompt sql.NullString
	var fields pq.StringArray
	var createdBy uuid.NullUUID
	var skillName, agentKey sql.NullString
	var agentID uuid.NullUUID
	if err := row.Scan(&a.ID, &a.TransitionID, &a.ActionType, &prompt, &fields,
		&a.SessionPolicy, &a.PostOutputAsComment, &a.AllowHomeRepo, &a.ContinueBranch, &a.Enabled, &a.Position, &createdBy,
		&a.CreatedAt, &a.UpdatedAt, &skillName, &agentID, &agentKey); err != nil {
		return nil, err
	}
	if prompt.Valid {
		a.Prompt = &prompt.String
	}
	a.ContextFields = []string(fields)
	if a.ContextFields == nil {
		a.ContextFields = []string{}
	}
	if skillName.Valid {
		a.SkillName = &skillName.String
	}
	if agentID.Valid {
		a.AgentID = &agentID.UUID
	}
	if agentKey.Valid {
		a.Agent = &agentKey.String
	}
	if createdBy.Valid {
		a.CreatedBy = &createdBy.UUID
	}
	return &a, nil
}
