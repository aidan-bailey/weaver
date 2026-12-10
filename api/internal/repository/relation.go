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

// WorkItemRelationRepository handles work item relation persistence.
type WorkItemRelationRepository struct {
	db *sql.DB
}

// NewWorkItemRelationRepository creates a new WorkItemRelationRepository.
func NewWorkItemRelationRepository(db *sql.DB) *WorkItemRelationRepository {
	return &WorkItemRelationRepository{db: db}
}

// Create inserts a new work item relation.
func (r *WorkItemRelationRepository) Create(ctx context.Context, relation *model.WorkItemRelation) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO work_item_relations (id, source_id, target_id, relation_type, created_by)
		 VALUES ($1, $2, $3, $4, $5)`,
		relation.ID, relation.SourceID, relation.TargetID, relation.RelationType, relation.CreatedBy)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return fmt.Errorf("inserting work item relation: %w", model.ErrConflict)
		}
		return fmt.Errorf("inserting work item relation: %w", err)
	}
	return nil
}

// GetByID returns a relation by its ID.
func (r *WorkItemRelationRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.WorkItemRelation, error) {
	var rel model.WorkItemRelation
	err := r.db.QueryRowContext(ctx,
		`SELECT id, source_id, target_id, relation_type, created_by, created_at
		 FROM work_item_relations WHERE id = $1`, id).Scan(
		&rel.ID, &rel.SourceID, &rel.TargetID, &rel.RelationType,
		&rel.CreatedBy, &rel.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("querying relation: %w", err)
	}
	return &rel, nil
}

// ListByWorkItem returns all relations where the given work item is source or target.
func (r *WorkItemRelationRepository) ListByWorkItem(ctx context.Context, workItemID uuid.UUID) ([]model.WorkItemRelation, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, source_id, target_id, relation_type, created_by, created_at
		 FROM work_item_relations
		 WHERE source_id = $1 OR target_id = $1
		 ORDER BY created_at ASC`, workItemID)
	if err != nil {
		return nil, fmt.Errorf("querying relations: %w", err)
	}
	defer rows.Close()

	var relations []model.WorkItemRelation
	for rows.Next() {
		var rel model.WorkItemRelation
		if err := rows.Scan(
			&rel.ID, &rel.SourceID, &rel.TargetID, &rel.RelationType,
			&rel.CreatedBy, &rel.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scanning relation: %w", err)
		}
		relations = append(relations, rel)
	}

	return relations, rows.Err()
}

// ListByWorkItemWithDetails returns all relations with display info for both
// sides, leaving out any whose other side, or its project, is soft-deleted.
func (r *WorkItemRelationRepository) ListByWorkItemWithDetails(ctx context.Context, workItemID uuid.UUID) ([]model.WorkItemRelationWithDetails, error) {
	rows, err := r.db.QueryContext(ctx, relationsWithDetailsQuery, workItemID)
	if err != nil {
		return nil, fmt.Errorf("querying relations with details: %w", err)
	}
	return scanRelationsWithDetails(rows)
}

const relationsWithDetailsQuery = `SELECT r.id, r.source_id, r.target_id, r.relation_type, r.created_by, r.created_at,
		        sp.key, sw.item_number, sw.title, sw.status, COALESCE(sws.category, ''), sw.priority,
		        tp.key, tw.item_number, tw.title, tw.status, COALESCE(tws.category, ''), tw.priority
		 FROM work_item_relations r
		 JOIN work_items sw ON sw.id = r.source_id
		 JOIN projects sp ON sp.id = sw.project_id
		 LEFT JOIN project_type_workflows sptw ON sptw.project_id = sp.id AND sptw.work_item_type = sw.type
		 LEFT JOIN workflow_statuses sws ON sws.workflow_id = COALESCE(sptw.workflow_id, sp.default_workflow_id) AND sws.name = sw.status
		 JOIN work_items tw ON tw.id = r.target_id
		 JOIN projects tp ON tp.id = tw.project_id
		 LEFT JOIN project_type_workflows tptw ON tptw.project_id = tp.id AND tptw.work_item_type = tw.type
		 LEFT JOIN workflow_statuses tws ON tws.workflow_id = COALESCE(tptw.workflow_id, tp.default_workflow_id) AND tws.name = tw.status
		 WHERE (r.source_id = $1 OR r.target_id = $1)
		   AND sw.deleted_at IS NULL AND tw.deleted_at IS NULL
		   AND sp.deleted_at IS NULL AND tp.deleted_at IS NULL
		 ORDER BY r.created_at ASC`

func scanRelationsWithDetails(rows *sql.Rows) ([]model.WorkItemRelationWithDetails, error) {
	defer rows.Close()

	var relations []model.WorkItemRelationWithDetails
	for rows.Next() {
		var rel model.WorkItemRelationWithDetails
		if err := rows.Scan(
			&rel.ID, &rel.SourceID, &rel.TargetID, &rel.RelationType,
			&rel.CreatedBy, &rel.CreatedAt,
			&rel.SourceProjectKey, &rel.SourceItemNumber, &rel.SourceTitle,
			&rel.SourceStatus, &rel.SourceStatusCategory, &rel.SourcePriority,
			&rel.TargetProjectKey, &rel.TargetItemNumber, &rel.TargetTitle,
			&rel.TargetStatus, &rel.TargetStatusCategory, &rel.TargetPriority,
		); err != nil {
			return nil, fmt.Errorf("scanning relation with details: %w", err)
		}
		relations = append(relations, rel)
	}

	return relations, rows.Err()
}

// ListTouchingItems returns every relation with an end in itemIDs, with both
// ends' items, leaving out any whose end, or its project, is soft-deleted.
func (r *WorkItemRelationRepository) ListTouchingItems(ctx context.Context, itemIDs []uuid.UUID) ([]model.RelationWithEnds, error) {
	if len(itemIDs) == 0 {
		return []model.RelationWithEnds{}, nil
	}
	rows, err := r.db.QueryContext(ctx, relationsTouchingItemsQuery, pq.Array(itemIDs))
	if err != nil {
		return nil, fmt.Errorf("querying relations touching items: %w", err)
	}
	defer rows.Close()

	relations := []model.RelationWithEnds{}
	for rows.Next() {
		var rel model.RelationWithEnds
		if err := rows.Scan(
			&rel.ID, &rel.SourceID, &rel.TargetID, &rel.RelationType,
			&rel.CreatedBy, &rel.CreatedAt,
			&rel.Source.ProjectID, &rel.Source.ProjectKey, &rel.Source.NamespaceSlug,
			&rel.Source.ItemNumber, &rel.Source.Type, &rel.Source.Title,
			&rel.Source.Status, &rel.Source.StatusCategory,
			&rel.Target.ProjectID, &rel.Target.ProjectKey, &rel.Target.NamespaceSlug,
			&rel.Target.ItemNumber, &rel.Target.Type, &rel.Target.Title,
			&rel.Target.Status, &rel.Target.StatusCategory,
		); err != nil {
			return nil, fmt.Errorf("scanning relation with ends: %w", err)
		}
		rel.Source.ID, rel.Target.ID = rel.SourceID, rel.TargetID
		relations = append(relations, rel)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("querying relations touching items: %w", err)
	}
	return relations, nil
}

// relationsTouchingItemsQuery reads each end's status category from the
// work_item_categories view, the same source the blocking queries use.
const relationsTouchingItemsQuery = `SELECT r.id, r.source_id, r.target_id, r.relation_type, r.created_by, r.created_at,
		        sw.project_id, sp.key, COALESCE(sn.slug, 'default'), sw.item_number, sw.type, sw.title, sw.status, COALESCE(sc.category, ''),
		        tw.project_id, tp.key, COALESCE(tn.slug, 'default'), tw.item_number, tw.type, tw.title, tw.status, COALESCE(tc.category, '')
		 FROM work_item_relations r
		 JOIN work_items sw ON sw.id = r.source_id
		 JOIN projects sp ON sp.id = sw.project_id
		 LEFT JOIN namespaces sn ON sn.id = sp.namespace_id
		 LEFT JOIN work_item_categories sc ON sc.work_item_id = sw.id
		 JOIN work_items tw ON tw.id = r.target_id
		 JOIN projects tp ON tp.id = tw.project_id
		 LEFT JOIN namespaces tn ON tn.id = tp.namespace_id
		 LEFT JOIN work_item_categories tc ON tc.work_item_id = tw.id
		 WHERE (r.source_id = ANY($1) OR r.target_id = ANY($1))
		   AND sw.deleted_at IS NULL AND tw.deleted_at IS NULL
		   AND sp.deleted_at IS NULL AND tp.deleted_at IS NULL
		 ORDER BY r.created_at ASC, r.id ASC`

// Delete hard-deletes a relation.
func (r *WorkItemRelationRepository) Delete(ctx context.Context, id uuid.UUID) error {
	result, err := r.db.ExecContext(ctx,
		`DELETE FROM work_item_relations WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("deleting relation: %w", err)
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

// blockingEdgeExistsQuery reports whether $1 blocks $2, in either spelling.
const blockingEdgeExistsQuery = `SELECT EXISTS (
	SELECT 1 FROM blocking_edges WHERE blocker_id = $1 AND blocked_id = $2)`

// blockingPathExistsQuery walks blocker -> blocked edges from $1, whatever the
// items' status, up to depth $3. UNION (not UNION ALL) collapses repeated
// (node, depth) rows, and the depth bound stops a cycle already in the data.
// It returns whether $2 was reached, and whether a node at depth $3 still has
// an edge to a node the walk hasn't already seen at a lower depth.
const blockingPathExistsQuery = `WITH RECURSIVE reach(node, depth) AS (
	    SELECT $1::uuid, 0
	  UNION
	    SELECT be.blocked_id, r.depth + 1
	      FROM reach r
	      JOIN blocking_edges be ON be.blocker_id = r.node
	     WHERE r.depth < $3
	)
	SELECT
	  EXISTS (SELECT 1 FROM reach WHERE node = $2::uuid),
	  EXISTS (SELECT 1 FROM reach r
	            JOIN blocking_edges be ON be.blocker_id = r.node
	           WHERE r.depth = $3
	             AND NOT EXISTS (SELECT 1 FROM reach r2
	                              WHERE r2.node = be.blocked_id AND r2.depth < $3))`

// listOpenBlockersQuery returns the open items that block $1.
const listOpenBlockersQuery = `SELECT DISTINCT wi.id, wi.project_id, wi.display_id, wi.title
	 FROM blocking_edges be
	 JOIN work_item_categories bc ON bc.work_item_id = be.blocker_id
	 JOIN work_items wi ON wi.id = be.blocker_id
	 WHERE be.blocked_id = $1 AND bc.category NOT IN ('done', 'cancelled')
	 ORDER BY wi.display_id`

// listUnblockedByQuery returns the open items $1 blocks that have no open
// blocker left. Run it after $1 has closed.
const listUnblockedByQuery = `SELECT DISTINCT wi.id, wi.project_id, p.key, wi.item_number, wi.title, wi.assignee_id
	 FROM blocking_edges bx
	 JOIN work_item_categories c ON c.work_item_id = bx.blocked_id
	 JOIN work_items wi ON wi.id = bx.blocked_id
	 JOIN projects p ON p.id = wi.project_id
	 WHERE bx.blocker_id = $1
	   AND c.category NOT IN ('done', 'cancelled')
	   AND NOT ` + openBlockerExistsSQL + `
	 ORDER BY p.key, wi.item_number`

// BlockingEdgeExists reports whether blockerID blocks blockedID, in either spelling.
func (r *WorkItemRelationRepository) BlockingEdgeExists(ctx context.Context, blockerID, blockedID uuid.UUID) (bool, error) {
	var exists bool
	if err := r.db.QueryRowContext(ctx, blockingEdgeExistsQuery, blockerID, blockedID).Scan(&exists); err != nil {
		return false, fmt.Errorf("checking blocking edge: %w", err)
	}
	return exists, nil
}

// BlockingPathExists reports whether toID is reachable from fromID along
// blocker -> blocked edges, and whether the walk hit maxDepth with edges left.
func (r *WorkItemRelationRepository) BlockingPathExists(ctx context.Context, fromID, toID uuid.UUID, maxDepth int) (bool, bool, error) {
	var found, depthExceeded bool
	if err := r.db.QueryRowContext(ctx, blockingPathExistsQuery, fromID, toID, maxDepth).Scan(&found, &depthExceeded); err != nil {
		return false, false, fmt.Errorf("walking blocking path: %w", err)
	}
	return found, depthExceeded, nil
}

// ListOpenBlockers returns the open items that block blockedID, ordered by display ID.
func (r *WorkItemRelationRepository) ListOpenBlockers(ctx context.Context, blockedID uuid.UUID) ([]model.BlockerRef, error) {
	rows, err := r.db.QueryContext(ctx, listOpenBlockersQuery, blockedID)
	if err != nil {
		return nil, fmt.Errorf("querying open blockers: %w", err)
	}
	defer rows.Close()

	var blockers []model.BlockerRef
	for rows.Next() {
		var b model.BlockerRef
		if err := rows.Scan(&b.ID, &b.ProjectID, &b.DisplayID, &b.Title); err != nil {
			return nil, fmt.Errorf("scanning open blocker: %w", err)
		}
		blockers = append(blockers, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating open blockers: %w", err)
	}
	return blockers, nil
}

// ListUnblockedBy returns the open items blockerID blocks that have no open
// blocker left.
func (r *WorkItemRelationRepository) ListUnblockedBy(ctx context.Context, blockerID uuid.UUID) ([]model.UnblockedItem, error) {
	rows, err := r.db.QueryContext(ctx, listUnblockedByQuery, blockerID)
	if err != nil {
		return nil, fmt.Errorf("querying unblocked items: %w", err)
	}
	defer rows.Close()

	var items []model.UnblockedItem
	for rows.Next() {
		var it model.UnblockedItem
		if err := rows.Scan(&it.ID, &it.ProjectID, &it.ProjectKey, &it.ItemNumber, &it.Title, &it.AssigneeID); err != nil {
			return nil, fmt.Errorf("scanning unblocked item: %w", err)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating unblocked items: %w", err)
	}
	return items, nil
}
