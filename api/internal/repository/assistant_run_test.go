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
			"AND state = 'running'", "started_at = NULL", "unattended_rule = NULL",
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

// TestAssistantRunQueries_CarryTheAgentAndRule pins that a run is queued with
// its agent's id and name and a nullable skill, and that its unattended rule
// is written as it turns running and read back with every run.
func TestAssistantRunQueries_CarryTheAgentAndRule(t *testing.T) {
	for _, w := range []string{"agent_id", "agent_name", "unattended_rule"} {
		if !strings.Contains(assistantRunColumns, w) {
			t.Errorf("assistantRunColumns lacks %q", w)
		}
	}
	if !strings.Contains(enqueueAssistantRunQuery, "agent_id, agent_name)") ||
		!strings.Contains(enqueueAssistantRunQuery, "$12::jsonb, $13, $14)") {
		t.Errorf("enqueueAssistantRunQuery does not write the agent:\n%s", enqueueAssistantRunQuery)
	}
	if !strings.Contains(markAssistantRunRunningQuery, "unattended_rule = $3") ||
		!strings.Contains(markAssistantRunRunningQuery, "started_at = $4, updated_at = $4") {
		t.Errorf("markAssistantRunRunningQuery does not write the rule:\n%s", markAssistantRunRunningQuery)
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
