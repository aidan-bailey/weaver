package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// WorkflowRepository handles workflow persistence.
type WorkflowRepository struct {
	db *sql.DB
}

// NewWorkflowRepository creates a new WorkflowRepository.
func NewWorkflowRepository(db *sql.DB) *WorkflowRepository {
	return &WorkflowRepository{db: db}
}

// Create inserts a workflow with its statuses and transitions in a single transaction.
func (r *WorkflowRepository) Create(ctx context.Context, wf *model.Workflow) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	if err := insertWorkflow(ctx, tx, wf); err != nil {
		return err
	}
	return tx.Commit()
}

// CreateWithActions inserts a workflow, its statuses, its transitions and the
// given transition actions in one transaction. Each action's TransitionID names
// a transition of wf, whose ID the caller set; its Position is its order among
// the actions of that transition, as given. An action naming any other
// transition fails the call and leaves no workflow row.
func (r *WorkflowRepository) CreateWithActions(ctx context.Context, wf *model.Workflow, actions []model.TransitionAction) error {
	// The foreign key accepts any transition, so check here that each belongs to wf.
	own := make(map[uuid.UUID]bool, len(wf.Transitions))
	for _, t := range wf.Transitions {
		own[t.ID] = true
	}
	for i := range actions {
		if !own[actions[i].TransitionID] {
			return fmt.Errorf("transition action %s names transition %s, which is not one of the workflow's", actions[i].ID, actions[i].TransitionID)
		}
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	if err := insertWorkflow(ctx, tx, wf); err != nil {
		return err
	}
	for i := range actions {
		a := &actions[i]
		if a.ID == uuid.Nil {
			a.ID = uuid.New()
		}
		contextFields := a.ContextFields
		if contextFields == nil {
			contextFields = []string{} // the column is NOT NULL
		}
		err = tx.QueryRowContext(ctx, insertTransitionActionQuery,
			a.ID, a.TransitionID, a.ActionType, a.Prompt, pq.Array(contextFields), a.SessionPolicy,
			a.PostOutputAsComment, a.AllowHomeRepo, a.Enabled, a.Position, a.CreatedBy, a.SkillName, a.AgentID, a.ContinueBranch,
		).Scan(&a.CreatedAt, &a.UpdatedAt)
		if err != nil {
			return fmt.Errorf("inserting transition action %s: %w", a.ID, err)
		}
	}
	return tx.Commit()
}

// insertWorkflow inserts wf, its statuses and its transitions in tx, giving
// each status and transition without an ID a new one.
func insertWorkflow(ctx context.Context, tx *sql.Tx, wf *model.Workflow) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO workflows (id, project_id, name, description, is_default, agent_moves_items, merged_status)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		wf.ID, wf.ProjectID, wf.Name, wf.Description, wf.IsDefault, wf.AgentMovesItems, wf.MergedStatus)
	if err != nil {
		return fmt.Errorf("inserting workflow: %w", err)
	}

	for i := range wf.Statuses {
		s := &wf.Statuses[i]
		if s.ID == uuid.Nil {
			s.ID = uuid.New()
		}
		s.WorkflowID = wf.ID
		_, err = tx.ExecContext(ctx,
			`INSERT INTO workflow_statuses (id, workflow_id, name, display_name, category, position, color)
			 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			s.ID, s.WorkflowID, s.Name, s.DisplayName, s.Category, s.Position, s.Color)
		if err != nil {
			return fmt.Errorf("inserting workflow status %q: %w", s.Name, err)
		}
	}

	for i := range wf.Transitions {
		t := &wf.Transitions[i]
		if t.ID == uuid.Nil {
			t.ID = uuid.New()
		}
		t.WorkflowID = wf.ID
		_, err = tx.ExecContext(ctx,
			`INSERT INTO workflow_transitions (id, workflow_id, from_status, to_status, name)
			 VALUES ($1, $2, $3, $4, $5)`,
			t.ID, t.WorkflowID, t.FromStatus, t.ToStatus, t.Name)
		if err != nil {
			return fmt.Errorf("inserting workflow transition %q->%q: %w", t.FromStatus, t.ToStatus, err)
		}
	}
	return nil
}

// workflowColumns is the column list every workflow read selects, in the
// order scanWorkflow scans it.
const workflowColumns = `id, project_id, name, description, is_default, agent_moves_items, merged_status, created_at, updated_at`

// scanWorkflow scans a workflow row including project_id.
func scanWorkflow(row interface {
	Scan(dest ...interface{}) error
}) (*model.Workflow, error) {
	var wf model.Workflow
	var description sql.NullString
	var projectID sql.NullString
	var mergedStatus sql.NullString

	err := row.Scan(&wf.ID, &projectID, &wf.Name, &description, &wf.IsDefault, &wf.AgentMovesItems, &mergedStatus, &wf.CreatedAt, &wf.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if description.Valid {
		wf.Description = &description.String
	}
	if mergedStatus.Valid {
		wf.MergedStatus = &mergedStatus.String
	}
	if projectID.Valid {
		pid, err := uuid.Parse(projectID.String)
		if err == nil {
			wf.ProjectID = &pid
		}
	}
	return &wf, nil
}

// GetByID returns a workflow by ID, including statuses and transitions.
func (r *WorkflowRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.Workflow, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+workflowColumns+`
		 FROM workflows WHERE id = $1`, id)

	wf, err := scanWorkflow(row)
	if err == sql.ErrNoRows {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scanning workflow: %w", err)
	}

	statuses, err := r.listStatuses(ctx, id)
	if err != nil {
		return nil, err
	}
	wf.Statuses = statuses

	transitions, err := r.listTransitions(ctx, id)
	if err != nil {
		return nil, err
	}
	wf.Transitions = transitions

	return wf, nil
}

// List returns all system-wide workflows (project_id IS NULL).
func (r *WorkflowRepository) List(ctx context.Context) ([]model.Workflow, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+workflowColumns+`
		 FROM workflows WHERE project_id IS NULL ORDER BY is_default DESC, name`)
	if err != nil {
		return nil, fmt.Errorf("querying workflows: %w", err)
	}
	defer rows.Close()

	return r.scanWorkflowRows(rows)
}

// ListByProject returns workflows available to a project (system-wide + project-specific).
func (r *WorkflowRepository) ListByProject(ctx context.Context, projectID uuid.UUID) ([]model.Workflow, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+workflowColumns+`
		 FROM workflows WHERE project_id IS NULL OR project_id = $1
		 ORDER BY is_default DESC, project_id NULLS FIRST, name`, projectID)
	if err != nil {
		return nil, fmt.Errorf("querying project workflows: %w", err)
	}
	defer rows.Close()

	return r.scanWorkflowRows(rows)
}

// ListProjectOnly returns only project-scoped workflows (not system-wide).
func (r *WorkflowRepository) ListProjectOnly(ctx context.Context, projectID uuid.UUID) ([]model.Workflow, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+workflowColumns+`
		 FROM workflows WHERE project_id = $1 ORDER BY name`, projectID)
	if err != nil {
		return nil, fmt.Errorf("querying project-only workflows: %w", err)
	}
	defer rows.Close()

	return r.scanWorkflowRows(rows)
}

func (r *WorkflowRepository) scanWorkflowRows(rows *sql.Rows) ([]model.Workflow, error) {
	var workflows []model.Workflow
	for rows.Next() {
		wf, err := scanWorkflow(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning workflow row: %w", err)
		}
		workflows = append(workflows, *wf)
	}
	return workflows, rows.Err()
}

// Update modifies a workflow's name, description and agent settings.
func (r *WorkflowRepository) Update(ctx context.Context, wf *model.Workflow) error {
	result, err := r.db.ExecContext(ctx,
		`UPDATE workflows SET name = $1, description = $2, agent_moves_items = $3, merged_status = $4, updated_at = now()
		 WHERE id = $5`,
		wf.Name, wf.Description, wf.AgentMovesItems, wf.MergedStatus, wf.ID)
	if err != nil {
		return fmt.Errorf("updating workflow: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// ReplaceStatusesAndTransitions replaces all statuses and transitions for a
// workflow. Transitions are matched by their from→to pair: one the new set
// keeps keeps its ID (and its transition actions), one it drops is deleted.
func (r *WorkflowRepository) ReplaceStatusesAndTransitions(ctx context.Context, wf *model.Workflow) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning transaction: %w", err)
	}
	defer tx.Rollback()

	// Update name, description and agent settings
	_, err = tx.ExecContext(ctx,
		`UPDATE workflows SET name = $1, description = $2, agent_moves_items = $3, merged_status = $4, updated_at = now()
		 WHERE id = $5`,
		wf.Name, wf.Description, wf.AgentMovesItems, wf.MergedStatus, wf.ID)
	if err != nil {
		return fmt.Errorf("updating workflow: %w", err)
	}

	// Delete only the transitions the new set drops: the ones it keeps hold
	// their IDs, and with them their transition actions, which cascade from
	// workflow_transitions.
	from := make([]string, len(wf.Transitions))
	to := make([]string, len(wf.Transitions))
	for i, t := range wf.Transitions {
		from[i], to[i] = t.FromStatus, t.ToStatus
	}
	_, err = tx.ExecContext(ctx, deleteRemovedTransitionsQuery, wf.ID, pq.Array(from), pq.Array(to))
	if err != nil {
		return fmt.Errorf("deleting removed transitions: %w", err)
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM workflow_statuses WHERE workflow_id = $1`, wf.ID)
	if err != nil {
		return fmt.Errorf("deleting statuses: %w", err)
	}

	// Re-insert statuses
	for i := range wf.Statuses {
		s := &wf.Statuses[i]
		if s.ID == uuid.Nil {
			s.ID = uuid.New()
		}
		s.WorkflowID = wf.ID
		_, err = tx.ExecContext(ctx,
			`INSERT INTO workflow_statuses (id, workflow_id, name, display_name, category, position, color)
			 VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			s.ID, s.WorkflowID, s.Name, s.DisplayName, s.Category, s.Position, s.Color)
		if err != nil {
			return fmt.Errorf("inserting workflow status %q: %w", s.Name, err)
		}
	}

	// Insert new transitions and rename kept ones; a kept one keeps its ID.
	for i := range wf.Transitions {
		t := &wf.Transitions[i]
		if t.ID == uuid.Nil {
			t.ID = uuid.New()
		}
		t.WorkflowID = wf.ID
		err = tx.QueryRowContext(ctx, upsertTransitionQuery,
			t.ID, t.WorkflowID, t.FromStatus, t.ToStatus, t.Name).Scan(&t.ID)
		if err != nil {
			return fmt.Errorf("upserting workflow transition %q->%q: %w", t.FromStatus, t.ToStatus, err)
		}
	}

	return tx.Commit()
}

// deleteRemovedTransitionsQuery deletes a workflow's transitions whose
// from→to pair is not in the new set ($2 and $3 hold the pairs' halves).
const deleteRemovedTransitionsQuery = `DELETE FROM workflow_transitions
	WHERE workflow_id = $1
	  AND (from_status, to_status) NOT IN (SELECT * FROM unnest($2::text[], $3::text[]))`

// upsertTransitionQuery inserts a transition, or renames the existing one
// with the same from→to pair; either way it returns the row's ID.
const upsertTransitionQuery = `INSERT INTO workflow_transitions (id, workflow_id, from_status, to_status, name)
	VALUES ($1, $2, $3, $4, $5)
	ON CONFLICT (workflow_id, from_status, to_status) DO UPDATE SET name = EXCLUDED.name
	RETURNING id`

// Delete removes a workflow and all its statuses and transitions.
func (r *WorkflowRepository) Delete(ctx context.Context, id uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM workflows WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("deleting workflow: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// IsInUse checks whether a workflow is referenced by any project default or type mapping.
func (r *WorkflowRepository) IsInUse(ctx context.Context, id uuid.UUID) (bool, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`SELECT (SELECT COUNT(*) FROM projects WHERE default_workflow_id = $1 AND deleted_at IS NULL) +
		        (SELECT COUNT(*) FROM project_type_workflows WHERE workflow_id = $1)`,
		id).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("checking workflow usage: %w", err)
	}
	return count > 0, nil
}

// GetDefaultByName returns a default workflow by name, or ErrNotFound.
func (r *WorkflowRepository) GetDefaultByName(ctx context.Context, name string) (*model.Workflow, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+workflowColumns+`
		 FROM workflows WHERE name = $1 AND is_default = true`, name)

	wf, err := scanWorkflow(row)
	if err == sql.ErrNoRows {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scanning workflow: %w", err)
	}
	return wf, nil
}

// ListDefaultNames returns the names of all default/system workflows.
func (r *WorkflowRepository) ListDefaultNames(ctx context.Context) ([]string, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT name FROM workflows WHERE is_default = true ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("querying default workflow names: %w", err)
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scanning default workflow name: %w", err)
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// ValidateTransition checks if a transition from fromStatus to toStatus is valid.
func (r *WorkflowRepository) ValidateTransition(ctx context.Context, workflowID uuid.UUID, fromStatus, toStatus string) (bool, error) {
	var exists bool
	err := r.db.QueryRowContext(ctx,
		`SELECT EXISTS(
			SELECT 1 FROM workflow_transitions
			WHERE workflow_id = $1 AND from_status = $2 AND to_status = $3
		)`, workflowID, fromStatus, toStatus).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("validating transition: %w", err)
	}
	return exists, nil
}

// GetInitialStatus returns the status with position 0 for a workflow.
func (r *WorkflowRepository) GetInitialStatus(ctx context.Context, workflowID uuid.UUID) (*model.WorkflowStatus, error) {
	var s model.WorkflowStatus
	var color sql.NullString

	err := r.db.QueryRowContext(ctx,
		`SELECT id, workflow_id, name, display_name, category, position, color
		 FROM workflow_statuses WHERE workflow_id = $1 ORDER BY position ASC LIMIT 1`,
		workflowID).
		Scan(&s.ID, &s.WorkflowID, &s.Name, &s.DisplayName, &s.Category, &s.Position, &color)
	if err == sql.ErrNoRows {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("scanning initial status: %w", err)
	}
	if color.Valid {
		s.Color = &color.String
	}
	return &s, nil
}

// GetStatusCategory returns the category of a named status in a workflow.
func (r *WorkflowRepository) GetStatusCategory(ctx context.Context, workflowID uuid.UUID, statusName string) (string, error) {
	var category string
	err := r.db.QueryRowContext(ctx,
		`SELECT category FROM workflow_statuses
		 WHERE workflow_id = $1 AND name = $2`,
		workflowID, statusName).Scan(&category)
	if err == sql.ErrNoRows {
		return "", model.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("getting status category: %w", err)
	}
	return category, nil
}

// ListTransitions returns transitions for a workflow.
func (r *WorkflowRepository) ListTransitions(ctx context.Context, workflowID uuid.UUID) ([]model.WorkflowTransition, error) {
	return r.listTransitions(ctx, workflowID)
}

// ListStatuses returns statuses for a workflow.
func (r *WorkflowRepository) ListStatuses(ctx context.Context, workflowID uuid.UUID) ([]model.WorkflowStatus, error) {
	return r.listStatuses(ctx, workflowID)
}

// ListAllStatuses returns one status per name across all system workflows
// (project_id IS NULL): a built-in workflow's row when one has the name, else
// the oldest workflow's, so a renamed copy never relabels a built-in status.
func (r *WorkflowRepository) ListAllStatuses(ctx context.Context) ([]model.WorkflowStatus, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, workflow_id, name, display_name, category, position, color FROM (
			SELECT DISTINCT ON (ws.name) ws.id, ws.workflow_id, ws.name, ws.display_name, ws.category, ws.position, ws.color
			FROM workflow_statuses ws
			JOIN workflows w ON ws.workflow_id = w.id
			WHERE w.project_id IS NULL
			ORDER BY ws.name, w.is_default DESC, w.created_at, ws.position
		 ) sub ORDER BY position, name`)
	if err != nil {
		return nil, fmt.Errorf("querying all statuses: %w", err)
	}
	defer rows.Close()

	var statuses []model.WorkflowStatus
	for rows.Next() {
		var s model.WorkflowStatus
		var color sql.NullString
		if err := rows.Scan(&s.ID, &s.WorkflowID, &s.Name, &s.DisplayName, &s.Category, &s.Position, &color); err != nil {
			return nil, fmt.Errorf("scanning status row: %w", err)
		}
		if color.Valid {
			s.Color = &color.String
		}
		statuses = append(statuses, s)
	}
	return statuses, rows.Err()
}

func (r *WorkflowRepository) listStatuses(ctx context.Context, workflowID uuid.UUID) ([]model.WorkflowStatus, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, workflow_id, name, display_name, category, position, color
		 FROM workflow_statuses WHERE workflow_id = $1 ORDER BY position`, workflowID)
	if err != nil {
		return nil, fmt.Errorf("querying workflow statuses: %w", err)
	}
	defer rows.Close()

	var statuses []model.WorkflowStatus
	for rows.Next() {
		var s model.WorkflowStatus
		var color sql.NullString
		if err := rows.Scan(&s.ID, &s.WorkflowID, &s.Name, &s.DisplayName, &s.Category, &s.Position, &color); err != nil {
			return nil, fmt.Errorf("scanning status row: %w", err)
		}
		if color.Valid {
			s.Color = &color.String
		}
		statuses = append(statuses, s)
	}
	return statuses, rows.Err()
}

func (r *WorkflowRepository) listTransitions(ctx context.Context, workflowID uuid.UUID) ([]model.WorkflowTransition, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, workflow_id, from_status, to_status, name
		 FROM workflow_transitions WHERE workflow_id = $1
		 ORDER BY from_status, to_status`, workflowID)
	if err != nil {
		return nil, fmt.Errorf("querying workflow transitions: %w", err)
	}
	defer rows.Close()

	var transitions []model.WorkflowTransition
	for rows.Next() {
		var t model.WorkflowTransition
		var name sql.NullString
		if err := rows.Scan(&t.ID, &t.WorkflowID, &t.FromStatus, &t.ToStatus, &name); err != nil {
			return nil, fmt.Errorf("scanning transition row: %w", err)
		}
		if name.Valid {
			t.Name = &name.String
		}
		transitions = append(transitions, t)
	}
	return transitions, rows.Err()
}
