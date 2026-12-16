package repository

import (
	"strings"
	"testing"
)

// requireShape fails for each substring the query lacks.
func requireShape(t *testing.T, name, query string, wants []string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(query, want) {
			t.Errorf("%s lacks %q", name, want)
		}
	}
}

// TestTagSearchItemsQuery_Shape pins the work item search: undeleted items in
// the given projects, matched by display ID, title or title word prefix (with
// the LIKE escape), the bare number only in the context project, an exact
// display ID first, then the context project, then recency.
func TestTagSearchItemsQuery_Shape(t *testing.T) {
	requireShape(t, "tagSearchItemsQuery", tagSearchItemsQuery, []string{
		"wi.deleted_at IS NULL", "wi.project_id = ANY($1)",
		`(p.key || '-' || wi.item_number::text) ILIKE $3 || '%' ESCAPE '\'`,
		`wi.title ILIKE $3 || '%' ESCAPE '\'`, `wi.title ILIKE '% ' || $3 || '%' ESCAPE '\'`,
		// A word also starts after "/", "(" and any other non-alphanumeric character.
		`regexp_replace(wi.title, '[^[:alnum:]]', ' ', 'g') ILIKE '% ' || $3 || '%' ESCAPE '\'`,
		"wi.project_id = $4 AND wi.item_number::text LIKE $3 || '%'",
		"($2 = ''",
		"ORDER BY lower(p.key || '-' || wi.item_number::text) = lower($2) DESC, wi.project_id = $4 DESC, wi.updated_at DESC",
		"LIMIT $5",
	})
}

// TestTagSearchMilestonesQuery_Shape pins the milestone search: name or name
// word prefix in the given projects, an exact name first, then the context
// project, open before closed, soonest due date.
func TestTagSearchMilestonesQuery_Shape(t *testing.T) {
	requireShape(t, "tagSearchMilestonesQuery", tagSearchMilestonesQuery, []string{
		"m.project_id = ANY($1)",
		`m.name ILIKE $3 || '%' ESCAPE '\'`,
		`m.name ILIKE '% ' || $3 || '%' ESCAPE '\'`,
		`regexp_replace(m.name, '[^[:alnum:]]', ' ', 'g') ILIKE '% ' || $3 || '%' ESCAPE '\'`,
		"($2 = ''",
		"ORDER BY lower(m.name) = lower($2) DESC, m.project_id = $4 DESC, m.status = 'open' DESC, m.due_date ASC NULLS LAST",
		"LIMIT $5",
	})
}

// TestTagWorkItemDetailQuery_Shape pins that the detail is keyed by project and
// number, never reads a deleted item, and joins the status category, assignee
// and milestone without dropping an item that lacks one.
func TestTagWorkItemDetailQuery_Shape(t *testing.T) {
	requireShape(t, "tagWorkItemDetailQuery", tagWorkItemDetailQuery, []string{
		"wi.project_id = $1 AND wi.item_number = $2 AND wi.deleted_at IS NULL",
		"LEFT JOIN work_item_categories c ON c.work_item_id = wi.id",
		"LEFT JOIN users u ON u.id = wi.assignee_id",
		"LEFT JOIN milestones m ON m.id = wi.milestone_id",
	})
}

// TestTagCategoryCountsQuery_Shape pins the per-project, per-category count.
func TestTagCategoryCountsQuery_Shape(t *testing.T) {
	requireShape(t, "tagCategoryCountsQuery", tagCategoryCountsQuery, []string{
		"FROM work_item_categories c",
		"c.project_id = ANY($1)",
		"GROUP BY c.project_id, c.category",
	})
}

// TestTagInProgressQuery_Shape pins the in-progress list: undeleted items in
// the in_progress category, most recently updated first, limited.
func TestTagInProgressQuery_Shape(t *testing.T) {
	requireShape(t, "tagInProgressQuery", tagInProgressQuery, []string{
		"c.category = 'in_progress'",
		"wi.deleted_at IS NULL",
		"ORDER BY wi.updated_at DESC",
		"LIMIT $2",
	})
}

// TestTagActivityQuery_Shape pins the activity feed: events on undeleted items
// of the project since a time, with the actor's name, newest first, limited.
func TestTagActivityQuery_Shape(t *testing.T) {
	requireShape(t, "tagActivityQuery", tagActivityQuery, []string{
		"JOIN work_items wi ON wi.id = e.work_item_id",
		"wi.project_id = $1",
		"wi.deleted_at IS NULL",
		"e.created_at >= $2",
		"LEFT JOIN users u ON u.id = e.actor_id",
		"CASE WHEN e.actor_type = 'system_key' THEN e.metadata->>'key_name' END",
		"CASE WHEN e.actor_type = 'system_key' THEN 'System' END, ''",
		"ORDER BY e.created_at DESC",
		"LIMIT $3",
	})
}

// TestTagMemoryCountsQuery_Shape pins that only live files with a current
// version count, per source repository.
func TestTagMemoryCountsQuery_Shape(t *testing.T) {
	requireShape(t, "tagMemoryCountsQuery", tagMemoryCountsQuery, []string{
		"FROM memory_files f",
		"f.source_repository_id = ANY($1)",
		"f.deleted_at IS NULL",
		"f.current_version_id IS NOT NULL",
		"GROUP BY f.source_repository_id",
	})
}
