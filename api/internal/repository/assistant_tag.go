package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// AssistantTagRepository runs the read-only queries behind the assistant
// chat's @ tags: the popup's search and the tag context block's details.
type AssistantTagRepository struct {
	db *sql.DB
}

// NewAssistantTagRepository creates an AssistantTagRepository.
func NewAssistantTagRepository(db *sql.DB) *AssistantTagRepository {
	return &AssistantTagRepository{db: db}
}

// tagSearchItemsQuery finds undeleted work items in the given projects by
// prefix of the display ID ("KEY-12"), of the title or of a title word, or, in
// the context project, of the bare number. A word starts after any character
// that is not a letter or digit (a space, "/", "(", ...), the rule the
// project and namespace search applies: the title is read with each such
// character as a space, and a word after a literal space still matches as
// typed (a query like "fix-login"). $2 is the raw query (empty lists the
// most recently updated), $3 its LIKE-escaped form and $4 the context project.
// An exact display ID ranks first, then the context project, then recency.
const tagSearchItemsQuery = `SELECT wi.project_id, wi.item_number, wi.title, wi.status
	FROM work_items wi
	JOIN projects p ON p.id = wi.project_id AND p.deleted_at IS NULL
	WHERE wi.deleted_at IS NULL AND wi.project_id = ANY($1)
	  AND ($2 = ''
	    OR (p.key || '-' || wi.item_number::text) ILIKE $3 || '%' ESCAPE '\'
	    OR wi.title ILIKE $3 || '%' ESCAPE '\'
	    OR wi.title ILIKE '% ' || $3 || '%' ESCAPE '\'
	    OR regexp_replace(wi.title, '[^[:alnum:]]', ' ', 'g') ILIKE '% ' || $3 || '%' ESCAPE '\'
	    OR (wi.project_id = $4 AND wi.item_number::text LIKE $3 || '%'))
	ORDER BY lower(p.key || '-' || wi.item_number::text) = lower($2) DESC, wi.project_id = $4 DESC, wi.updated_at DESC
	LIMIT $5`

// tagSearchMilestonesQuery finds milestones in the given projects by prefix of
// the name or of a name word, a word starting by the same rule as in
// tagSearchItemsQuery. Parameters mirror tagSearchItemsQuery. An exact
// name ranks first, then the context project, open before closed, then the
// soonest due date.
const tagSearchMilestonesQuery = `SELECT m.id, m.project_id, m.name, m.status, m.due_date
	FROM milestones m
	WHERE m.project_id = ANY($1)
	  AND ($2 = ''
	    OR m.name ILIKE $3 || '%' ESCAPE '\'
	    OR m.name ILIKE '% ' || $3 || '%' ESCAPE '\'
	    OR regexp_replace(m.name, '[^[:alnum:]]', ' ', 'g') ILIKE '% ' || $3 || '%' ESCAPE '\')
	ORDER BY lower(m.name) = lower($2) DESC, m.project_id = $4 DESC, m.status = 'open' DESC, m.due_date ASC NULLS LAST
	LIMIT $5`

// tagWorkItemDetailQuery reads one undeleted work item with its assignee and
// milestone names and its workflow status category. A status missing from its
// workflow yields an empty category.
const tagWorkItemDetailQuery = `SELECT wi.title, wi.type, wi.status, COALESCE(c.category, ''), wi.priority, wi.complexity,
	u.display_name, m.name, ` + itemLabelNames + `, wi.due_date, wi.description
	FROM work_items wi
	LEFT JOIN work_item_categories c ON c.work_item_id = wi.id
	LEFT JOIN users u ON u.id = wi.assignee_id
	LEFT JOIN milestones m ON m.id = wi.milestone_id
	WHERE wi.project_id = $1 AND wi.item_number = $2 AND wi.deleted_at IS NULL`

// tagCategoryCountsQuery counts undeleted work items per project and status
// category (the view already leaves out deleted items and projects).
const tagCategoryCountsQuery = `SELECT c.project_id, c.category, COUNT(*)
	FROM work_item_categories c
	WHERE c.project_id = ANY($1)
	GROUP BY c.project_id, c.category`

// tagInProgressQuery lists a project's in-progress items, most recently
// updated first.
const tagInProgressQuery = `SELECT wi.item_number, wi.title, u.display_name
	FROM work_items wi
	JOIN work_item_categories c ON c.work_item_id = wi.id
	LEFT JOIN users u ON u.id = wi.assignee_id
	WHERE wi.project_id = $1 AND c.category = 'in_progress' AND wi.deleted_at IS NULL
	ORDER BY wi.updated_at DESC
	LIMIT $2`

// tagActivityQuery lists a project's events since $2, newest first. The actor
// is the API key's name for a system key, else the user's display name, else
// "System" for a system key's event that names no key (as the web timeline
// shows it), else empty.
const tagActivityQuery = `SELECT e.created_at,
	COALESCE(CASE WHEN e.actor_type = 'system_key' THEN e.metadata->>'key_name' END, u.display_name,
		CASE WHEN e.actor_type = 'system_key' THEN 'System' END, ''),
	wi.item_number, e.event_type, e.field_name, e.old_value, e.new_value
	FROM work_item_events e
	JOIN work_items wi ON wi.id = e.work_item_id
	LEFT JOIN users u ON u.id = e.actor_id
	WHERE wi.project_id = $1 AND wi.deleted_at IS NULL AND e.created_at >= $2
	ORDER BY e.created_at DESC
	LIMIT $3`

// tagMemoryCountsQuery counts the live memory files that have a current
// version, per source repository.
const tagMemoryCountsQuery = `SELECT f.source_repository_id, COUNT(*)
	FROM memory_files f
	WHERE f.source_repository_id = ANY($1) AND f.deleted_at IS NULL AND f.current_version_id IS NOT NULL
	GROUP BY f.source_repository_id`

// SearchWorkItems returns up to s.Limit work items matching the query.
func (r *AssistantTagRepository) SearchWorkItems(ctx context.Context, s model.TagItemSearch) ([]model.TagItemHit, error) {
	rows, err := r.db.QueryContext(ctx, tagSearchItemsQuery,
		pq.Array(s.ProjectIDs), s.Query, s.Pattern, s.ContextProject, s.Limit)
	if err != nil {
		return nil, fmt.Errorf("searching tag work items: %w", err)
	}
	defer rows.Close()

	var hits []model.TagItemHit
	for rows.Next() {
		var h model.TagItemHit
		if err := rows.Scan(&h.ProjectID, &h.Number, &h.Title, &h.Status); err != nil {
			return nil, fmt.Errorf("scanning tag work item: %w", err)
		}
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating tag work items: %w", err)
	}
	return hits, nil
}

// SearchMilestones returns up to limit milestones matching the query.
func (r *AssistantTagRepository) SearchMilestones(ctx context.Context, projectIDs []uuid.UUID, query, pattern string, contextProject uuid.UUID, limit int) ([]model.TagMilestoneHit, error) {
	rows, err := r.db.QueryContext(ctx, tagSearchMilestonesQuery,
		pq.Array(projectIDs), query, pattern, contextProject, limit)
	if err != nil {
		return nil, fmt.Errorf("searching tag milestones: %w", err)
	}
	defer rows.Close()

	var hits []model.TagMilestoneHit
	for rows.Next() {
		var h model.TagMilestoneHit
		if err := rows.Scan(&h.ID, &h.ProjectID, &h.Name, &h.Status, &h.DueDate); err != nil {
			return nil, fmt.Errorf("scanning tag milestone: %w", err)
		}
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating tag milestones: %w", err)
	}
	return hits, nil
}

// WorkItemDetail returns one work item's tag block fields, or model.ErrNotFound
// when it is absent or deleted.
func (r *AssistantTagRepository) WorkItemDetail(ctx context.Context, projectID uuid.UUID, number int) (*model.TagWorkItemDetail, error) {
	var d model.TagWorkItemDetail
	err := r.db.QueryRowContext(ctx, tagWorkItemDetailQuery, projectID, number).Scan(
		&d.Title, &d.Type, &d.Status, &d.StatusCategory, &d.Priority, &d.Complexity,
		&d.AssigneeName, &d.MilestoneName, pq.Array(&d.Labels), &d.DueDate, &d.Description)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting tag work item detail: %w", err)
	}
	return &d, nil
}

// CategoryCounts returns, per project, the number of work items in each status
// category.
func (r *AssistantTagRepository) CategoryCounts(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID]map[string]int, error) {
	rows, err := r.db.QueryContext(ctx, tagCategoryCountsQuery, pq.Array(projectIDs))
	if err != nil {
		return nil, fmt.Errorf("counting tag work items by category: %w", err)
	}
	defer rows.Close()

	counts := make(map[uuid.UUID]map[string]int)
	for rows.Next() {
		var (
			projectID uuid.UUID
			category  string
			n         int
		)
		if err := rows.Scan(&projectID, &category, &n); err != nil {
			return nil, fmt.Errorf("scanning tag category count: %w", err)
		}
		if counts[projectID] == nil {
			counts[projectID] = make(map[string]int)
		}
		counts[projectID][category] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating tag category counts: %w", err)
	}
	return counts, nil
}

// InProgressItems returns up to limit of the project's in-progress items.
func (r *AssistantTagRepository) InProgressItems(ctx context.Context, projectID uuid.UUID, limit int) ([]model.TagItemLine, error) {
	rows, err := r.db.QueryContext(ctx, tagInProgressQuery, projectID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing tag in-progress items: %w", err)
	}
	defer rows.Close()

	var lines []model.TagItemLine
	for rows.Next() {
		var l model.TagItemLine
		if err := rows.Scan(&l.Number, &l.Title, &l.AssigneeName); err != nil {
			return nil, fmt.Errorf("scanning tag in-progress item: %w", err)
		}
		lines = append(lines, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating tag in-progress items: %w", err)
	}
	return lines, nil
}

// ProjectActivity returns up to limit of the project's events since the given
// time, newest first.
func (r *AssistantTagRepository) ProjectActivity(ctx context.Context, projectID uuid.UUID, since time.Time, limit int) ([]model.TagActivity, error) {
	rows, err := r.db.QueryContext(ctx, tagActivityQuery, projectID, since.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("listing tag project activity: %w", err)
	}
	defer rows.Close()

	var events []model.TagActivity
	for rows.Next() {
		var a model.TagActivity
		if err := rows.Scan(&a.At, &a.Actor, &a.ItemNumber, &a.EventType, &a.FieldName, &a.OldValue, &a.NewValue); err != nil {
			return nil, fmt.Errorf("scanning tag activity: %w", err)
		}
		events = append(events, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating tag activity: %w", err)
	}
	return events, nil
}

// MemoryFileCounts returns, per source repository, the number of live memory
// files. A repository without any has no entry.
func (r *AssistantTagRepository) MemoryFileCounts(ctx context.Context, repoIDs []uuid.UUID) (map[uuid.UUID]int, error) {
	rows, err := r.db.QueryContext(ctx, tagMemoryCountsQuery, pq.Array(repoIDs))
	if err != nil {
		return nil, fmt.Errorf("counting tag memory files: %w", err)
	}
	defer rows.Close()

	counts := make(map[uuid.UUID]int)
	for rows.Next() {
		var (
			repoID uuid.UUID
			n      int
		)
		if err := rows.Scan(&repoID, &n); err != nil {
			return nil, fmt.Errorf("scanning tag memory count: %w", err)
		}
		counts[repoID] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating tag memory counts: %w", err)
	}
	return counts, nil
}
