package database_test

// Coverage: like TestDB_AssistantAgentsMigration, this runs only under `make test-db`.

import (
	"context"
	"errors"
	"testing"

	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_RunAgentMigration pins 000104: a run_assistant_skill action becomes a
// run_agent action naming the Assistant, a run keeps its skill and gains the
// Assistant's id and name, a started run ran under the 'standard' rule, and
// the combination check refuses a run_agent action with no agent or with
// neither skill nor prompt, and a session action with an agent. The down
// migration drops what the old shape cannot hold.
func TestDB_RunAgentMigration(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Open(t)

	if err := database.MigrateTo(ctx, db, 103); err != nil {
		t.Fatalf("migrating to 103: %v", err)
	}

	scan := func(query string, args ...any) string {
		t.Helper()
		var s string
		if err := db.QueryRow(query, args...).Scan(&s); err != nil {
			t.Fatalf("querying (%s): %v", query, err)
		}
		return s
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatalf("executing (%s): %v", query, err)
		}
	}

	user := scan(`INSERT INTO users (email, display_name) VALUES ('seed@example.com', 'Seed') RETURNING id`)
	project := scan(`INSERT INTO projects (name, key) VALUES ('P1', 'P1') RETURNING id`)
	item := scan(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id)
		VALUES ($1, 1, 'P1-1', 'task', 'seed', $2) RETURNING id`, project, user)
	workflow := scan(`INSERT INTO workflows (name, project_id) VALUES ('wf', $1) RETURNING id`, project)
	transition := scan(`INSERT INTO workflow_transitions (workflow_id, from_status, to_status)
		VALUES ($1, 'backlog', 'triage') RETURNING id`, workflow)
	skillAction := scan(`INSERT INTO workflow_transition_actions (transition_id, action_type, session_policy, skill_name, prompt, post_output_as_comment)
		VALUES ($1, 'run_assistant_skill', 'item_chat', 'triage', 'extra words', false) RETURNING id`, transition)
	sessionAction := scan(`INSERT INTO workflow_transition_actions (transition_id, action_type, session_policy, prompt)
		VALUES ($1, 'start_session', 'new', 'go') RETURNING id`, transition)
	insertRun := func(state string) string {
		t.Helper()
		return scan(`INSERT INTO assistant_runs (id, action_id, action_number, work_item_id, user_id, from_status, to_status, from_name, to_name,
				skill_name, message, state)
			VALUES (gen_random_uuid(), $1, 1, $2, $3, 'backlog', 'triage', 'Backlog', 'Triage', 'triage', '/triage', $4) RETURNING id`,
			skillAction, item, user, state)
	}
	queuedRun, doneRun := insertRun("queued"), insertRun("done")

	if err := database.MigrateTo(ctx, db, 104); err != nil {
		t.Fatalf("migrating to 104: %v", err)
	}

	assistantID := scan(`SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin`)
	if got := scan(`SELECT action_type || '/' || agent_id::text || '/' || skill_name || '/' || prompt FROM workflow_transition_actions WHERE id = $1`, skillAction); got != "run_agent/"+assistantID+"/triage/extra words" {
		t.Errorf("the skill action = %s, want run_agent naming the Assistant with its skill and prompt kept", got)
	}
	if got := scan(`SELECT action_type || '/' || coalesce(agent_id::text, 'NULL') FROM workflow_transition_actions WHERE id = $1`, sessionAction); got != "start_session/NULL" {
		t.Errorf("the session action = %s, want start_session with no agent", got)
	}
	for _, id := range []string{queuedRun, doneRun} {
		if got := scan(`SELECT agent_id::text || '/' || agent_name || '/' || skill_name FROM assistant_runs WHERE id = $1`, id); got != assistantID+"/Assistant/triage" {
			t.Errorf("run %s = %s, want the Assistant's id and name and its skill", id, got)
		}
	}
	if got := scan(`SELECT coalesce(unattended_rule, 'NULL') FROM assistant_runs WHERE id = $1`, doneRun); got != "standard" {
		t.Errorf("the done run's unattended_rule = %s, want standard", got)
	}
	if got := scan(`SELECT coalesce(unattended_rule, 'NULL') FROM assistant_runs WHERE id = $1`, queuedRun); got != "NULL" {
		t.Errorf("the queued run's unattended_rule = %s, want NULL", got)
	}
	if n := scan(`SELECT count(*) FROM pg_indexes WHERE indexname = 'idx_workflow_transition_actions_agent'`); n != "1" {
		t.Errorf("idx_workflow_transition_actions_agent count = %s, want 1", n)
	}

	// Each case names the check it must break: any other insert error (a NOT
	// NULL, a foreign key) would say the row was wrong for another reason.
	const typePolicy, typeCheck = "workflow_transition_actions_type_policy", "workflow_transition_actions_action_type_check"
	for name, c := range map[string]struct{ query, constraint string }{
		"run_agent with no agent": {`INSERT INTO workflow_transition_actions (transition_id, action_type, session_policy, skill_name, post_output_as_comment)
			VALUES ('` + transition + `', 'run_agent', 'item_chat', 'triage', false)`, typePolicy},
		"run_agent with neither skill nor prompt": {`INSERT INTO workflow_transition_actions (transition_id, action_type, session_policy, agent_id, post_output_as_comment)
			VALUES ('` + transition + `', 'run_agent', 'item_chat', '` + assistantID + `', false)`, typePolicy},
		"start_session with an agent": {`INSERT INTO workflow_transition_actions (transition_id, action_type, session_policy, prompt, agent_id)
			VALUES ('` + transition + `', 'start_session', 'new', 'go', '` + assistantID + `')`, typePolicy},
		"the old type": {`INSERT INTO workflow_transition_actions (transition_id, action_type, session_policy, skill_name, post_output_as_comment)
			VALUES ('` + transition + `', 'run_assistant_skill', 'item_chat', 'triage', false)`, typeCheck},
	} {
		_, err := db.Exec(c.query)
		var pqErr *pq.Error
		if !errors.As(err, &pqErr) || pqErr.Code != "23514" || pqErr.Constraint != c.constraint {
			t.Errorf("%s: err = %v, want a check violation (23514) of %s", name, err, c.constraint)
		}
	}

	// What the old shape cannot hold: a prompt-only action of the Assistant, a
	// skill action of another agent, a run of a prompt alone, and a skill run
	// of another agent.
	custom := scan(`INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set, unattended_rule)
		VALUES ('reviewer', 'Reviewer', 'd', 'search', 'Review.', 'assistant', 'read_only') RETURNING id`)
	promptOnly := scan(`INSERT INTO workflow_transition_actions (transition_id, action_type, session_policy, prompt, agent_id, post_output_as_comment)
		VALUES ($1, 'run_agent', 'item_chat', 'Look.', $2, false) RETURNING id`, transition, assistantID)
	otherAgent := scan(`INSERT INTO workflow_transition_actions (transition_id, action_type, session_policy, skill_name, agent_id, post_output_as_comment)
		VALUES ($1, 'run_agent', 'item_chat', 'triage', $2, false) RETURNING id`, transition, custom)
	exec(`INSERT INTO assistant_runs (id, action_id, action_number, work_item_id, user_id, from_status, to_status, from_name, to_name,
			message, state, agent_id, agent_name)
		VALUES (gen_random_uuid(), $1, 2, $2, $3, 'backlog', 'triage', 'Backlog', 'Triage', 'Look.', 'done', $4, 'Assistant')`,
		promptOnly, item, user, assistantID)
	otherAgentRun := scan(`INSERT INTO assistant_runs (id, action_id, action_number, work_item_id, user_id, from_status, to_status, from_name, to_name,
			skill_name, message, state, agent_id, agent_name)
		VALUES (gen_random_uuid(), $1, 3, $2, $3, 'backlog', 'triage', 'Backlog', 'Triage', 'triage', '/triage', 'done', $4, 'Reviewer') RETURNING id`,
		otherAgent, item, user, custom)

	if err := database.MigrateTo(ctx, db, 103); err != nil {
		t.Fatalf("migrating back to 103: %v", err)
	}
	if got := scan(`SELECT action_type FROM workflow_transition_actions WHERE id = $1`, skillAction); got != "run_assistant_skill" {
		t.Errorf("the skill action is %s after the down migration, want run_assistant_skill", got)
	}
	if n := scan(`SELECT count(*) FROM workflow_transition_actions WHERE id IN ($1, $2)`, promptOnly, otherAgent); n != "0" {
		t.Errorf("%s of the actions the old shape cannot hold remain, want 0", n)
	}
	if got := scan(`SELECT action_type FROM workflow_transition_actions WHERE id = $1`, sessionAction); got != "start_session" {
		t.Errorf("the session action is %s after the down migration, want start_session", got)
	}
	if n := scan(`SELECT count(*) FROM assistant_runs WHERE id IN ($1, $2)`, queuedRun, doneRun); n != "2" {
		t.Errorf("%s of the skill runs remain, want 2", n)
	}
	if n := scan(`SELECT count(*) FROM assistant_runs WHERE skill_name IS NULL OR message = 'Look.'`); n != "0" {
		t.Errorf("%s runs of a prompt alone remain, want 0", n)
	}
	if n := scan(`SELECT count(*) FROM assistant_runs WHERE id = $1`, otherAgentRun); n != "0" {
		t.Errorf("the other agent's skill run survived the down migration")
	}
	if n := scan(`SELECT count(*) FROM information_schema.columns
		WHERE (table_name = 'workflow_transition_actions' AND column_name = 'agent_id')
		   OR (table_name = 'assistant_runs' AND column_name IN ('agent_id', 'agent_name', 'unattended_rule'))`); n != "0" {
		t.Errorf("%s of the run_agent columns survived the down migration, want 0", n)
	}
	if n := scan(`SELECT count(*) FROM pg_indexes WHERE indexname = 'idx_workflow_transition_actions_agent'`); n != "0" {
		t.Errorf("idx_workflow_transition_actions_agent survived the down migration")
	}

	if err := database.MigrateTo(ctx, db, 104); err != nil {
		t.Fatalf("migrating to 104 again: %v", err)
	}
}
