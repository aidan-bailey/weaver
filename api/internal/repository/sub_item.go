package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

const maxHierarchyTraversalDepth = 16

// ComputeReorderedPositions merges a caller-supplied ordering for visible sub-items
// into the complete slice of a parent's child IDs, preserving the original slot indices
// of any hidden children (e.g., cross-project children the caller cannot see).
// Unknown or duplicate IDs in visibleOrderedIDs are ignored safely.
func ComputeReorderedPositions(allChildIDs []uuid.UUID, visibleOrderedIDs []uuid.UUID) []uuid.UUID {
	if len(allChildIDs) == 0 {
		return []uuid.UUID{}
	}

	allSet := make(map[uuid.UUID]struct{}, len(allChildIDs))
	for _, id := range allChildIDs {
		allSet[id] = struct{}{}
	}

	filteredVisible := make([]uuid.UUID, 0, len(visibleOrderedIDs))
	visibleSet := make(map[uuid.UUID]struct{}, len(visibleOrderedIDs))
	for _, id := range visibleOrderedIDs {
		if _, exists := allSet[id]; !exists {
			continue
		}
		if _, seen := visibleSet[id]; seen {
			continue
		}
		visibleSet[id] = struct{}{}
		filteredVisible = append(filteredVisible, id)
	}

	result := make([]uuid.UUID, len(allChildIDs))
	cursor := 0
	for i, id := range allChildIDs {
		if _, isVisible := visibleSet[id]; isVisible {
			result[i] = filteredVisible[cursor]
			cursor++
		} else {
			result[i] = id
		}
	}
	return result
}

// ListSubItems returns the direct non-deleted sub-items of parentID in non-deleted
// projects, ordered by parent_position ASC, created_at ASC, enriched with nested
// direct sub-item rollup summaries.
func (r *WorkItemRepository) ListSubItems(ctx context.Context, parentID uuid.UUID) ([]model.SubItemDetail, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT wi.id, wi.project_id, p.key, wi.item_number, wi.display_id,
		        wi.type, wi.title, wi.status, COALESCE(ws.category, ''), wi.priority,
		        wi.assignee_id, u.display_name, wi.parent_position
		 FROM work_items wi
		 JOIN projects p ON p.id = wi.project_id AND p.deleted_at IS NULL
		 LEFT JOIN project_type_workflows ptw ON ptw.project_id = p.id AND ptw.work_item_type = wi.type
		 LEFT JOIN workflow_statuses ws ON ws.workflow_id = COALESCE(ptw.workflow_id, p.default_workflow_id) AND ws.name = wi.status
		 LEFT JOIN users u ON u.id = wi.assignee_id
		 WHERE wi.parent_id = $1 AND wi.deleted_at IS NULL
		 ORDER BY wi.parent_position ASC, wi.created_at ASC`, parentID)
	if err != nil {
		return nil, fmt.Errorf("listing sub-items: %w", err)
	}

	items := make([]model.SubItemDetail, 0)
	childIDs := make([]uuid.UUID, 0)
	for rows.Next() {
		var (
			item         model.SubItemDetail
			assigneeID   uuid.NullUUID
			assigneeName sql.NullString
		)
		if err := rows.Scan(
			&item.ID, &item.ProjectID, &item.ProjectKey, &item.ItemNumber, &item.DisplayID,
			&item.Type, &item.Title, &item.Status, &item.StatusCategory, &item.Priority,
			&assigneeID, &assigneeName, &item.Position,
		); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scanning sub-item: %w", err)
		}
		if assigneeID.Valid {
			item.AssigneeID = &assigneeID.UUID
		}
		if assigneeName.Valid {
			name := assigneeName.String
			item.AssigneeDisplayName = &name
		}
		items = append(items, item)
		childIDs = append(childIDs, item.ID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterating sub-items: %w", err)
	}
	rows.Close()

	if len(childIDs) == 0 {
		return items, nil
	}

	summaries, err := r.GetSubItemSummaries(ctx, childIDs)
	if err != nil {
		return nil, fmt.Errorf("fetching nested sub-item summaries: %w", err)
	}
	for i := range items {
		if summary, ok := summaries[items[i].ID]; ok {
			s := summary
			items[i].SubItemSummary = &s
		}
	}

	return items, nil
}

// openBlockerExistsSQL is true when the work item aliased wi has an open
// blocker, in either link spelling.
const openBlockerExistsSQL = `EXISTS (SELECT 1 FROM blocking_edges be
	JOIN work_item_categories bc ON bc.work_item_id = be.blocker_id
	WHERE be.blocked_id = wi.id AND bc.category NOT IN ('done', 'cancelled'))`

// subItemSummariesQuery counts each parent's direct sub-items: total, completed
// (done or cancelled) and blocked (open with an open blocker). Blocked never
// feeds total or completed.
const subItemSummariesQuery = `SELECT wi.parent_id,
	        COUNT(*)::int,
	        COUNT(*) FILTER (WHERE ws.category IN ('done', 'cancelled'))::int,
	        COUNT(*) FILTER (WHERE COALESCE(ws.category, '') NOT IN ('done', 'cancelled')
	                           AND ` + openBlockerExistsSQL + `)::int
	 FROM work_items wi
	 JOIN projects p ON p.id = wi.project_id AND p.deleted_at IS NULL
	 LEFT JOIN project_type_workflows ptw ON ptw.project_id = p.id AND ptw.work_item_type = wi.type
	 LEFT JOIN workflow_statuses ws ON ws.workflow_id = COALESCE(ptw.workflow_id, p.default_workflow_id) AND ws.name = wi.status
	 WHERE wi.parent_id = ANY($1) AND wi.deleted_at IS NULL
	 GROUP BY wi.parent_id`

// blockerSummariesQuery counts the distinct open blockers of each given item
// that is itself open; other items get no row.
const blockerSummariesQuery = `SELECT c.work_item_id, COUNT(DISTINCT be.blocker_id)::int
	 FROM work_item_categories c
	 JOIN blocking_edges be ON be.blocked_id = c.work_item_id
	 JOIN work_item_categories bc ON bc.work_item_id = be.blocker_id
	 WHERE c.work_item_id = ANY($1)
	   AND c.category NOT IN ('done', 'cancelled')
	   AND bc.category NOT IN ('done', 'cancelled')
	 GROUP BY c.work_item_id`

// GetBlockerSummaries returns open-blocker counts keyed by item ID. Items that
// are done, cancelled, deleted or unblocked are absent from the map.
func (r *WorkItemRepository) GetBlockerSummaries(ctx context.Context, itemIDs []uuid.UUID) (map[uuid.UUID]model.BlockerSummary, error) {
	summaries := make(map[uuid.UUID]model.BlockerSummary)
	if len(itemIDs) == 0 {
		return summaries, nil
	}

	rows, err := r.db.QueryContext(ctx, blockerSummariesQuery, pq.Array(itemIDs))
	if err != nil {
		return nil, fmt.Errorf("querying blocker summaries: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			itemID  uuid.UUID
			summary model.BlockerSummary
		)
		if err := rows.Scan(&itemID, &summary.Open); err != nil {
			return nil, fmt.Errorf("scanning blocker summary: %w", err)
		}
		summaries[itemID] = summary
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating blocker summaries: %w", err)
	}
	return summaries, nil
}

// GetSubItemSummaries returns direct sub-item rollup counts (total and completed,
// where completion is defined by workflow status category 'done' or 'cancelled')
// keyed by parent ID.
func (r *WorkItemRepository) GetSubItemSummaries(ctx context.Context, parentIDs []uuid.UUID) (map[uuid.UUID]model.SubItemSummary, error) {
	summaries := make(map[uuid.UUID]model.SubItemSummary)
	if len(parentIDs) == 0 {
		return summaries, nil
	}

	rows, err := r.db.QueryContext(ctx, subItemSummariesQuery, pq.Array(parentIDs))
	if err != nil {
		return nil, fmt.Errorf("querying sub-item summaries: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			parentID uuid.UUID
			summary  model.SubItemSummary
		)
		if err := rows.Scan(&parentID, &summary.Total, &summary.Completed, &summary.Blocked); err != nil {
			return nil, fmt.Errorf("scanning sub-item summary: %w", err)
		}
		summaries[parentID] = summary
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating sub-item summaries: %w", err)
	}

	return summaries, nil
}

// CategoriesFor returns the workflow status category of each given work item,
// keyed by item ID. Items missing from work_item_categories are absent.
func (r *WorkItemRepository) CategoriesFor(ctx context.Context, itemIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	categories := make(map[uuid.UUID]string)
	if len(itemIDs) == 0 {
		return categories, nil
	}

	rows, err := r.db.QueryContext(ctx,
		`SELECT work_item_id, category FROM work_item_categories WHERE work_item_id = ANY($1)`,
		pq.Array(itemIDs))
	if err != nil {
		return nil, fmt.Errorf("querying work item categories: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			id       uuid.UUID
			category string
		)
		if err := rows.Scan(&id, &category); err != nil {
			return nil, fmt.Errorf("scanning work item category: %w", err)
		}
		categories[id] = category
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating work item categories: %w", err)
	}

	return categories, nil
}

// GetParentSummaries returns parent summaries keyed by child work item ID for
// children whose parent and both items' projects are non-deleted.
func (r *WorkItemRepository) GetParentSummaries(ctx context.Context, childIDs []uuid.UUID) (map[uuid.UUID]model.ParentSummary, error) {
	summaries := make(map[uuid.UUID]model.ParentSummary)
	if len(childIDs) == 0 {
		return summaries, nil
	}

	rows, err := r.db.QueryContext(ctx,
		`SELECT wi.id,
		        pw.id, pp.key, pw.item_number, pw.display_id, pw.title, pw.status, COALESCE(pws.category, '')
		 FROM work_items wi
		 JOIN projects cp ON cp.id = wi.project_id AND cp.deleted_at IS NULL
		 JOIN work_items pw ON pw.id = wi.parent_id AND pw.deleted_at IS NULL
		 JOIN projects pp ON pp.id = pw.project_id AND pp.deleted_at IS NULL
		 LEFT JOIN project_type_workflows pptw ON pptw.project_id = pp.id AND pptw.work_item_type = pw.type
		 LEFT JOIN workflow_statuses pws ON pws.workflow_id = COALESCE(pptw.workflow_id, pp.default_workflow_id) AND pws.name = pw.status
		 WHERE wi.id = ANY($1) AND wi.deleted_at IS NULL`, pq.Array(childIDs))
	if err != nil {
		return nil, fmt.Errorf("querying parent summaries: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			childID uuid.UUID
			summary model.ParentSummary
		)
		if err := rows.Scan(
			&childID,
			&summary.ID, &summary.ProjectKey, &summary.ItemNumber,
			&summary.DisplayID, &summary.Title, &summary.Status, &summary.StatusCategory,
		); err != nil {
			return nil, fmt.Errorf("scanning parent summary: %w", err)
		}
		summaries[childID] = summary
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating parent summaries: %w", err)
	}

	return summaries, nil
}

// GetAncestorChain walks parent_id upward from itemID (up to MaxSubItemDepth+2 rows,
// guarding against legacy cycles) and returns the ordered chain starting with itemID.
func (r *WorkItemRepository) GetAncestorChain(ctx context.Context, itemID uuid.UUID) ([]uuid.UUID, error) {
	maxRows := model.MaxSubItemDepth + 2
	rows, err := r.db.QueryContext(ctx,
		`WITH RECURSIVE ancestors AS (
			SELECT wi.id, wi.parent_id, 1 AS depth, ARRAY[wi.id] AS path
			FROM work_items wi
			JOIN projects p ON p.id = wi.project_id AND p.deleted_at IS NULL
			WHERE wi.id = $1 AND wi.deleted_at IS NULL
			UNION ALL
			SELECT pw.id, pw.parent_id, a.depth + 1, a.path || pw.id
			FROM work_items pw
			JOIN projects p ON p.id = pw.project_id AND p.deleted_at IS NULL
			JOIN ancestors a ON pw.id = a.parent_id
			WHERE pw.deleted_at IS NULL
			  AND NOT (pw.id = ANY(a.path))
			  AND a.depth < $2
		)
		SELECT id FROM ancestors ORDER BY depth ASC`, itemID, maxRows)
	if err != nil {
		return nil, fmt.Errorf("querying ancestor chain: %w", err)
	}
	defer rows.Close()

	var chain []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning ancestor ID: %w", err)
		}
		chain = append(chain, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating ancestor chain: %w", err)
	}

	return chain, nil
}

// GetMaxDescendantDepth returns the maximum depth below itemID (0 if itemID is a leaf
// or has no active children, 1 if it has only direct children, etc.).
func (r *WorkItemRepository) GetMaxDescendantDepth(ctx context.Context, itemID uuid.UUID) (int, error) {
	var maxDepth int
	err := r.db.QueryRowContext(ctx,
		`WITH RECURSIVE desc_tree AS (
			SELECT wi.id, 0 AS depth, ARRAY[wi.id] AS path
			FROM work_items wi
			JOIN projects p ON p.id = wi.project_id AND p.deleted_at IS NULL
			WHERE wi.id = $1 AND wi.deleted_at IS NULL
			UNION ALL
			SELECT cw.id, d.depth + 1, d.path || cw.id
			FROM work_items cw
			JOIN projects p ON p.id = cw.project_id AND p.deleted_at IS NULL
			JOIN desc_tree d ON cw.parent_id = d.id
			WHERE cw.deleted_at IS NULL
			  AND NOT (cw.id = ANY(d.path))
			  AND d.depth < $2
		)
		SELECT COALESCE(MAX(depth), 0) FROM desc_tree`, itemID, maxHierarchyTraversalDepth).Scan(&maxDepth)
	if err != nil {
		return 0, fmt.Errorf("querying max descendant depth: %w", err)
	}
	return maxDepth, nil
}

// CountIncompleteDescendants counts all non-deleted descendants of itemID in
// non-deleted projects whose resolved workflow status category is not 'done' or 'cancelled'.
func (r *WorkItemRepository) CountIncompleteDescendants(ctx context.Context, itemID uuid.UUID) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx,
		`WITH RECURSIVE desc_tree AS (
			SELECT wi.id, wi.project_id, wi.type, wi.status, 0 AS depth, ARRAY[wi.id] AS path
			FROM work_items wi
			JOIN projects p ON p.id = wi.project_id AND p.deleted_at IS NULL
			WHERE wi.id = $1 AND wi.deleted_at IS NULL
			UNION ALL
			SELECT cw.id, cw.project_id, cw.type, cw.status, d.depth + 1, d.path || cw.id
			FROM work_items cw
			JOIN projects p ON p.id = cw.project_id AND p.deleted_at IS NULL
			JOIN desc_tree d ON cw.parent_id = d.id
			WHERE cw.deleted_at IS NULL
			  AND NOT (cw.id = ANY(d.path))
			  AND d.depth < $2
		)
		SELECT COUNT(*)
		FROM desc_tree d
		JOIN projects p ON p.id = d.project_id AND p.deleted_at IS NULL
		LEFT JOIN project_type_workflows ptw ON ptw.project_id = p.id AND ptw.work_item_type = d.type
		LEFT JOIN workflow_statuses ws ON ws.workflow_id = COALESCE(ptw.workflow_id, p.default_workflow_id) AND ws.name = d.status
		WHERE d.depth > 0
		  AND COALESCE(ws.category, '') NOT IN ('done', 'cancelled')`,
		itemID, maxHierarchyTraversalDepth).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("counting incomplete descendants: %w", err)
	}
	return count, nil
}

// NextSubItemPosition returns the next parent_position value for a new child of parentID.
func (r *WorkItemRepository) NextSubItemPosition(ctx context.Context, parentID uuid.UUID) (int, error) {
	var nextPos int
	err := r.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(wi.parent_position) + 1, 0)
		 FROM work_items wi
		 JOIN projects p ON p.id = wi.project_id AND p.deleted_at IS NULL
		 WHERE wi.parent_id = $1 AND wi.deleted_at IS NULL`, parentID).Scan(&nextPos)
	if err != nil {
		return 0, fmt.Errorf("computing next sub-item position: %w", err)
	}
	return nextPos, nil
}

// SetParent sets parent_id and parent_position for a non-deleted work item.
func (r *WorkItemRepository) SetParent(ctx context.Context, childID uuid.UUID, parentID *uuid.UUID, position int) error {
	result, err := r.db.ExecContext(ctx,
		`UPDATE work_items
		 SET parent_id = $1, parent_position = $2, updated_at = now()
		 WHERE id = $3 AND deleted_at IS NULL`,
		parentID, position, childID)
	if err != nil {
		return fmt.Errorf("setting work item parent: %w", err)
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

// ReorderSubItems reorders direct children of parentID within a single transaction
// according to orderedIDs, preserving the positions of any hidden children via
// ComputeReorderedPositions.
func (r *WorkItemRepository) ReorderSubItems(ctx context.Context, parentID uuid.UUID, orderedIDs []uuid.UUID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning reorder transaction: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx,
		`SELECT wi.id
		 FROM work_items wi
		 JOIN projects p ON p.id = wi.project_id AND p.deleted_at IS NULL
		 WHERE wi.parent_id = $1 AND wi.deleted_at IS NULL
		 ORDER BY wi.parent_position ASC, wi.created_at ASC
		 FOR UPDATE OF wi`, parentID)
	if err != nil {
		return fmt.Errorf("querying current sub-item order: %w", err)
	}

	var allChildIDs []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("scanning child ID: %w", err)
		}
		allChildIDs = append(allChildIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterating current sub-item order: %w", err)
	}
	rows.Close()

	merged := ComputeReorderedPositions(allChildIDs, orderedIDs)
	for pos, childID := range merged {
		if _, err := tx.ExecContext(ctx,
			`UPDATE work_items
			 SET parent_position = $1, updated_at = now()
			 WHERE id = $2 AND parent_id = $3 AND deleted_at IS NULL`,
			pos, childID, parentID); err != nil {
			return fmt.Errorf("updating sub-item position: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing reorder transaction: %w", err)
	}
	return nil
}

// DetachDirectChildren clears parent_id and resets parent_position for all direct
// non-deleted children of parentID in non-deleted projects, returning the detached items.
func (r *WorkItemRepository) DetachDirectChildren(ctx context.Context, parentID uuid.UUID) ([]model.WorkItem, error) {
	rows, err := r.db.QueryContext(ctx,
		`WITH detached AS (
			UPDATE work_items wi
			SET parent_id = NULL, parent_position = 0, updated_at = now()
			FROM projects p
			WHERE wi.parent_id = $1
			  AND wi.deleted_at IS NULL
			  AND p.id = wi.project_id
			  AND p.deleted_at IS NULL
			RETURNING wi.*
		)
		SELECT `+workItemSelectColumns+`
		FROM detached wi
		LEFT JOIN users u ON u.id = wi.reporter_id
		ORDER BY wi.item_number ASC`, parentID)
	if err != nil {
		return nil, fmt.Errorf("detaching direct children: %w", err)
	}
	defer rows.Close()

	items, err := scanWorkItems(rows, 0)
	if err != nil {
		return nil, fmt.Errorf("scanning detached children: %w", err)
	}
	return items, nil
}

// DetachCrossProjectLinksForProject severs all cross-project parent-child links where
// either child or parent belongs to projectID (and child.project_id != parent.project_id),
// returning metadata about each severed link.
func (r *WorkItemRepository) DetachCrossProjectLinksForProject(ctx context.Context, projectID uuid.UUID) ([]model.DetachedSubItemLink, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("beginning cross-project detach transaction: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx,
		`SELECT cw.id, cw.display_id, cw.title,
		        pw.id, pw.display_id, pw.title
		 FROM work_items cw
		 JOIN projects cp ON cp.id = cw.project_id AND (cp.deleted_at IS NULL OR cp.id = $1)
		 JOIN work_items pw ON pw.id = cw.parent_id AND pw.deleted_at IS NULL
		 JOIN projects pp ON pp.id = pw.project_id AND (pp.deleted_at IS NULL OR pp.id = $1)
		 WHERE cw.deleted_at IS NULL
		   AND cw.project_id != pw.project_id
		   AND (cw.project_id = $1 OR pw.project_id = $1)
		 ORDER BY cw.item_number ASC
		 FOR UPDATE OF cw`, projectID)
	if err != nil {
		return nil, fmt.Errorf("querying cross-project links: %w", err)
	}

	var (
		links    []model.DetachedSubItemLink
		childIDs []uuid.UUID
	)
	for rows.Next() {
		var link model.DetachedSubItemLink
		if err := rows.Scan(
			&link.ChildID, &link.ChildDisplayID, &link.ChildTitle,
			&link.ParentID, &link.ParentDisplayID, &link.ParentTitle,
		); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scanning cross-project link: %w", err)
		}
		links = append(links, link)
		childIDs = append(childIDs, link.ChildID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterating cross-project links: %w", err)
	}
	rows.Close()

	if len(childIDs) > 0 {
		if _, err := tx.ExecContext(ctx,
			`UPDATE work_items
			 SET parent_id = NULL, parent_position = 0, updated_at = now()
			 WHERE id = ANY($1) AND deleted_at IS NULL`,
			pq.Array(childIDs)); err != nil {
			return nil, fmt.Errorf("detaching cross-project links: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing cross-project detach transaction: %w", err)
	}
	return links, nil
}

// CreateWithParentDescriptionUpdate atomically locks the parent work item row,
// verifies its description still matches expectedOldDesc, assigns the next
// sub-item position and sequential item number, rewrites the parent description
// via rewriteFn, inserts the new child work item, and updates the parent's
// description in a single database transaction.
func (r *WorkItemRepository) CreateWithParentDescriptionUpdate(
	ctx context.Context,
	child *model.WorkItem,
	parentID uuid.UUID,
	expectedOldDesc *string,
	rewriteFn func(displayID string) (string, error),
) (string, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("beginning checkbox promotion transaction: %w", err)
	}
	defer tx.Rollback()

	var currentDesc sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT description FROM work_items WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`,
		parentID).Scan(&currentDesc)
	if err == sql.ErrNoRows {
		return "", model.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("locking parent work item: %w", err)
	}

	expectedStr := ""
	if expectedOldDesc != nil {
		expectedStr = *expectedOldDesc
	}
	currentStr := ""
	if currentDesc.Valid {
		currentStr = currentDesc.String
	}
	if currentStr != expectedStr {
		return "", model.NewKeyedError(model.ErrConflict, "description_changed",
			"description has changed since it was loaded", nil)
	}

	var nextPos int
	if err := tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(parent_position), -1) + 1
		 FROM work_items
		 WHERE parent_id = $1 AND deleted_at IS NULL`,
		parentID).Scan(&nextPos); err != nil {
		return "", fmt.Errorf("computing next sub-item position: %w", err)
	}
	child.ParentPosition = nextPos

	var itemNumber int
	var projectKey string
	if err := tx.QueryRowContext(ctx,
		`UPDATE projects SET item_counter = item_counter + 1 WHERE id = $1 RETURNING item_counter, key`,
		child.ProjectID).Scan(&itemNumber, &projectKey); err != nil {
		return "", fmt.Errorf("incrementing item counter: %w", err)
	}
	child.ItemNumber = itemNumber
	child.DisplayID = fmt.Sprintf("%s-%d", projectKey, itemNumber)

	newDesc, err := rewriteFn(child.DisplayID)
	if err != nil {
		return "", err
	}

	customFieldsJSON, err := json.Marshal(child.CustomFields)
	if err != nil {
		return "", fmt.Errorf("marshaling custom fields: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO work_items (
			id, project_id, queue_id, milestone_id, parent_id, parent_position, item_number, display_id, type, title, description,
			status, priority, assignee_id, reporter_id, portal_contact_id, visibility,
			labels, complexity, custom_fields, due_date, sla_target_at, estimated_seconds
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23)`,
		child.ID, child.ProjectID, child.QueueID, child.MilestoneID, child.ParentID, child.ParentPosition, child.ItemNumber, child.DisplayID,
		child.Type, child.Title, child.Description, child.Status, child.Priority,
		child.AssigneeID, child.ReporterID, child.PortalContactID, child.Visibility,
		pq.Array(child.Labels), child.Complexity, customFieldsJSON, child.DueDate, child.SLATargetAt, child.EstimatedSeconds); err != nil {
		return "", fmt.Errorf("inserting sub-item: %w", err)
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE work_items SET description = $2, updated_at = now() WHERE id = $1 AND deleted_at IS NULL`,
		parentID, newDesc); err != nil {
		return "", fmt.Errorf("updating parent description: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("committing checkbox promotion transaction: %w", err)
	}

	return newDesc, nil
}
