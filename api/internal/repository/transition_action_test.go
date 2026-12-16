package repository

import (
	"strings"
	"testing"
)

// Go tests never reach Postgres, so these pin the shape of the transition
// action SQL; test/e2e/tests/admin/transition-actions.spec.ts runs it for real.

func requireAll(t *testing.T, name, query string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(query, w) {
			t.Errorf("%s lacks %q", name, w)
		}
	}
}

// TestActionsForQuery_Shape pins what the trigger engine relies on: only
// enabled actions, of the workflow's from→to transition, on a system-wide
// workflow, in run order with a stable tiebreak.
func TestActionsForQuery_Shape(t *testing.T) {
	requireAll(t, "actionsForQuery", actionsForQuery,
		"JOIN workflow_transitions t ON t.id = a.transition_id",
		"JOIN workflows w ON w.id = t.workflow_id",
		"t.workflow_id = $1 AND t.from_status = $2 AND t.to_status = $3",
		"a.enabled",
		"w.project_id IS NULL",
		"ORDER BY a.position, a.created_at, a.id",
	)
}

func TestListTransitionActionsQuery_Shape(t *testing.T) {
	requireAll(t, "listTransitionActionsQuery", listTransitionActionsQuery,
		"WHERE a.transition_id = $1",
		"ORDER BY a.position, a.created_at, a.id",
	)
	where := listTransitionActionsQuery[strings.Index(listTransitionActionsQuery, "WHERE"):]
	if strings.Contains(where, "enabled") {
		t.Error("the admin list must include disabled actions")
	}
}

// TestTransitionScopeQuery_Shape pins that a transition is found only within
// the workflow named in the URL, with that workflow's scope.
func TestTransitionScopeQuery_Shape(t *testing.T) {
	requireAll(t, "transitionScopeQuery", transitionScopeQuery,
		"JOIN workflows w ON w.id = t.workflow_id",
		"WHERE t.id = $1 AND t.workflow_id = $2",
		"w.project_id",
	)
}

// TestTransitionActionWrites_ScopedToTransition pins that an action is read,
// changed or deleted only through the transition in the URL.
func TestTransitionActionWrites_ScopedToTransition(t *testing.T) {
	requireAll(t, "getTransitionActionQuery", getTransitionActionQuery, "WHERE a.id = $1 AND a.transition_id = $2")
	requireAll(t, "updateTransitionActionQuery", updateTransitionActionQuery, "WHERE id = $10 AND transition_id = $11", "updated_at = now()")
	requireAll(t, "deleteTransitionActionQuery", deleteTransitionActionQuery, "WHERE id = $1 AND transition_id = $2")
	requireAll(t, "reorderTransitionActionQuery", reorderTransitionActionQuery, "WHERE id = $2 AND transition_id = $3")
}

// TestLockTransitionQuery_Shape pins that creates and reorders serialize on the
// transition row, so two concurrent creates cannot take the same position.
func TestLockTransitionQuery_Shape(t *testing.T) {
	requireAll(t, "lockTransitionQuery", lockTransitionQuery, "FROM workflow_transitions", "WHERE id = $1", "FOR UPDATE")
	requireAll(t, "nextTransitionActionPositionQuery", nextTransitionActionPositionQuery,
		"COALESCE(MAX(position) + 1, 0)", "WHERE transition_id = $1")
}

// TestReplaceTransitionsQueries_KeepSurvivingRows pins that a workflow edit
// keeps the transitions it still lists (and their IDs), so their actions,
// which cascade from workflow_transitions, survive the edit.
func TestReplaceTransitionsQueries_KeepSurvivingRows(t *testing.T) {
	requireAll(t, "deleteRemovedTransitionsQuery", deleteRemovedTransitionsQuery,
		"WHERE workflow_id = $1",
		"(from_status, to_status) NOT IN (SELECT * FROM unnest($2::text[], $3::text[]))",
	)
	requireAll(t, "upsertTransitionQuery", upsertTransitionQuery,
		"ON CONFLICT (workflow_id, from_status, to_status) DO UPDATE SET name = EXCLUDED.name",
		"RETURNING id",
	)
}

// TestCountTransitionActionsQuery_Shape pins the count Reorder compares with
// the new order inside its locked transaction, so an action created after
// the service's check still makes the order incomplete.
func TestCountTransitionActionsQuery_Shape(t *testing.T) {
	requireAll(t, "countTransitionActionsQuery", countTransitionActionsQuery,
		"SELECT COUNT(*) FROM workflow_transition_actions WHERE transition_id = $1")
}

// TestTransitionActionQueries_CarrySkillName pins that the skill an action
// runs is read, inserted and updated with the rest of the row, beside the
// home-repository switch.
func TestTransitionActionQueries_CarrySkillName(t *testing.T) {
	requireAll(t, "transitionActionColumns", transitionActionColumns, "a.allow_home_repo", "a.skill_name")
	requireAll(t, "insertTransitionActionQuery", insertTransitionActionQuery,
		"allow_home_repo", "skill_name", "agent_id", "VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)")
	requireAll(t, "updateTransitionActionQuery", updateTransitionActionQuery,
		"allow_home_repo = $6", "skill_name = $8", "agent_id = $9")
}

// TestTransitionActionQueries_CarryContinueBranch pins that the continue-branch
// switch is read, inserted and updated with the rest of the row.
func TestTransitionActionQueries_CarryContinueBranch(t *testing.T) {
	requireAll(t, "transitionActionColumns", transitionActionColumns, "a.continue_branch")
	requireAll(t, "insertTransitionActionQuery", insertTransitionActionQuery, "continue_branch", "$13, $14)")
	requireAll(t, "updateTransitionActionQuery", updateTransitionActionQuery,
		"continue_branch = $12", "WHERE id = $10 AND transition_id = $11")
}

// TestTransitionActionQueries_ReadTheAgentKey pins that every read joins the
// agent's key without hiding a deleted agent, so an action whose agent was
// deleted still says what it names, and that the in-use count has no filter on
// the action's state.
func TestTransitionActionQueries_ReadTheAgentKey(t *testing.T) {
	requireAll(t, "transitionActionColumns", transitionActionColumns, "a.agent_id", "ag.key")
	requireAll(t, "transitionActionFrom", transitionActionFrom,
		"LEFT JOIN assistant_agents ag ON ag.id = a.agent_id")
	if strings.Contains(transitionActionFrom, "deleted_at") {
		t.Error("the agent join must not filter deleted agents")
	}
	for name, q := range map[string]string{
		"listTransitionActionsQuery": listTransitionActionsQuery,
		"getTransitionActionQuery":   getTransitionActionQuery,
		"actionsForQuery":            actionsForQuery,
	} {
		requireAll(t, name, q, "LEFT JOIN assistant_agents ag ON ag.id = a.agent_id")
	}
	requireAll(t, "countTransitionActionsByAgentQuery", countTransitionActionsByAgentQuery,
		"WHERE agent_id = $1")
	if strings.Contains(countTransitionActionsByAgentQuery, "enabled") {
		t.Error("the in-use count must include disabled actions")
	}
}
