package database_test

// Coverage: like TestDB_LoomSessionAgentMigration, this runs only under `make test-db`.

import (
	"context"
	"errors"
	"testing"

	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_StartSessionAgentMigration pins 000119: a start_session action may
// name an agent, a prompt_session or end_session still may not, and a
// run_agent action keeps its agent; the down migration clears the start_session
// action's agent, keeps the row and the run_agent action, and refuses an agent
// on a start_session again; and the up applies again.
func TestDB_StartSessionAgentMigration(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Open(t)

	if err := database.MigrateTo(ctx, db, 118); err != nil {
		t.Fatalf("migrating to 118: %v", err)
	}
	scan := func(query string, args ...any) string {
		t.Helper()
		var s string
		if err := db.QueryRow(query, args...).Scan(&s); err != nil {
			t.Fatalf("querying (%s): %v", query, err)
		}
		return s
	}
	project := scan(`INSERT INTO projects (name, key) VALUES ('P1', 'P1') RETURNING id`)
	workflow := scan(`INSERT INTO workflows (name, project_id) VALUES ('wf', $1) RETURNING id`, project)
	transition := scan(`INSERT INTO workflow_transitions (workflow_id, from_status, to_status)
		VALUES ($1, 'design', 'plan') RETURNING id`, workflow)
	agent := scan(`INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set, place)
		VALUES ('impl', 'Impl', 'd', 'x', 'i', 'assistant', 'session') RETURNING id`)

	// post_output_as_comment is false for every row: a run_agent action's CHECK requires it.
	const insert = `INSERT INTO workflow_transition_actions (transition_id, action_type, prompt, session_policy, agent_id, post_output_as_comment)
		VALUES ($1, $2, $3, $4, $5, false)`
	insertErr := func(actionType string, prompt any, policy string, agentID any) error {
		_, err := db.Exec(insert, transition, actionType, prompt, policy, agentID)
		return err
	}
	checkViolation := func(label string, err error) {
		t.Helper()
		var pqErr *pq.Error
		if !errors.As(err, &pqErr) || pqErr.Code != "23514" {
			t.Errorf("%s: err = %v, want a check violation (23514)", label, err)
		}
	}

	// Before the migration a start_session may not name an agent.
	checkViolation("start_session with an agent before 119", insertErr("start_session", "go", "new", agent))
	// A start_session without one exists before it, and a run_agent action.
	plain := scan(insert+` RETURNING id`, transition, "start_session", "go", "new", nil)
	runAgent := scan(insert+` RETURNING id`, transition, "run_agent", "go", "item_chat", agent)

	if err := database.MigrateTo(ctx, db, 119); err != nil {
		t.Fatalf("migrating to 119: %v", err)
	}
	if got := scan(`SELECT coalesce(agent_id::text, 'NULL') FROM workflow_transition_actions WHERE id = $1`, plain); got != "NULL" {
		t.Errorf("an existing start_session's agent_id = %s after the up migration, want NULL", got)
	}
	withAgent := scan(insert+` RETURNING id`, transition, "start_session", "go", "reuse_or_new", agent)
	checkViolation("prompt_session with an agent", insertErr("prompt_session", "go", "reuse", agent))
	checkViolation("end_session with an agent", insertErr("end_session", nil, "end", agent))
	checkViolation("start_session without a prompt", insertErr("start_session", nil, "new", agent))

	if err := database.MigrateTo(ctx, db, 118); err != nil {
		t.Fatalf("migrating back to 118: %v", err)
	}
	if got := scan(`SELECT coalesce(agent_id::text, 'NULL') FROM workflow_transition_actions WHERE id = $1`, withAgent); got != "NULL" {
		t.Errorf("the start_session action's agent_id = %s after the down migration, want NULL", got)
	}
	if got := scan(`SELECT prompt FROM workflow_transition_actions WHERE id = $1`, withAgent); got != "go" {
		t.Errorf("the start_session action's prompt = %q after the down migration, want it kept", got)
	}
	if got := scan(`SELECT agent_id::text FROM workflow_transition_actions WHERE id = $1`, runAgent); got != agent {
		t.Errorf("the run_agent action's agent_id = %s after the down migration, want %s", got, agent)
	}
	checkViolation("start_session with an agent after the down migration", insertErr("start_session", "go", "new", agent))

	if err := database.MigrateTo(ctx, db, 119); err != nil {
		t.Fatalf("migrating to 119 again: %v", err)
	}
	if err := insertErr("start_session", "go", "new", agent); err != nil {
		t.Errorf("start_session with an agent after the up again: %v", err)
	}
}
