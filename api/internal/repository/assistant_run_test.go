package repository

import (
	"strings"
	"testing"
)

// The run queries run only against Postgres, which no Go test here reaches.
// This pins the clauses the dispatcher depends on: at most one queued run per
// (item, action), oldest first and bounded, and every state change guarded by
// the state it leaves so a second caller changes nothing.
func TestAssistantRunQueries_Shape(t *testing.T) {
	for name, c := range map[string]struct {
		query string
		wants []string
	}{
		"enqueue": {enqueueAssistantRunQuery, []string{
			"ON CONFLICT (work_item_id, action_id) WHERE state = 'queued' DO NOTHING",
		}},
		"list queued": {listQueuedAssistantRunsQuery, []string{
			"WHERE state = 'queued'", "ORDER BY created_at, id", "LIMIT $1",
		}},
		"list running": {listRunningAssistantRunsQuery, []string{
			"WHERE state = 'running'", "ORDER BY started_at, id",
		}},
		"mark running": {markAssistantRunRunningQuery, []string{
			"WHERE id = $1 AND state = 'queued'",
		}},
		"requeue": {requeueAssistantRunQuery, []string{
			"AND state = 'running'", "started_at = NULL",
		}},
		"end queued": {endQueuedAssistantRunQuery, []string{
			"AND state = 'queued'",
		}},
		"end running": {endRunningAssistantRunQuery, []string{
			"AND state = 'running'", "NULLIF($3, '')",
		}},
		"add refusal": {addAssistantRunRefusalQuery, []string{
			"refused || ",
		}},
	} {
		for _, w := range c.wants {
			if !strings.Contains(c.query, w) {
				t.Errorf("%s query lacks %q:\n%s", name, w, c.query)
			}
		}
	}
}

// TestGetItemRefByWorkItemQuery_FiltersDeleted pins that an item ref found by
// work item id leaves out a soft-deleted item or project.
func TestGetItemRefByWorkItemQuery_FiltersDeleted(t *testing.T) {
	for _, want := range []string{
		"wi.id = $1",
		"wi.deleted_at IS NULL",
		"p.deleted_at IS NULL",
	} {
		if !strings.Contains(getItemRefByWorkItemQuery, want) {
			t.Errorf("getItemRefByWorkItemQuery lacks %q", want)
		}
	}
}
