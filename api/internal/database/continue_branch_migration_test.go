package database_test

// Coverage: like TestDB_PlannerAgentMigration, this runs only under `make test-db`.

import (
	"context"
	"errors"
	"testing"

	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_ContinueBranchStartSkillMigration pins 000112: a start_session action
// may carry continue_branch and a skill_name, no other type may carry
// continue_branch and a prompt_session or end_session may not carry a skill; a
// queued start gains continue_branch defaulting to false; the down migration
// keeps the start_session row with its skill cleared, removes both columns and
// refuses a skill on a start_session again; and the up applies again.
func TestDB_ContinueBranchStartSkillMigration(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Open(t)

	if err := database.MigrateTo(ctx, db, 111); err != nil {
		t.Fatalf("migrating to 111: %v", err)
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

	if err := database.MigrateTo(ctx, db, 112); err != nil {
		t.Fatalf("migrating to 112: %v", err)
	}

	const insert = `INSERT INTO workflow_transition_actions (transition_id, action_type, prompt, session_policy, continue_branch, skill_name)
		VALUES ($1, $2, $3, $4, $5, $6)`
	// insertErr returns the error of inserting an action of the given shape.
	insertErr := func(actionType string, prompt any, policy string, continueBranch bool, skill any) error {
		_, err := db.Exec(insert, transition, actionType, prompt, policy, continueBranch, skill)
		return err
	}
	checkViolation := func(label string, err error) {
		t.Helper()
		var pqErr *pq.Error
		if !errors.As(err, &pqErr) || pqErr.Code != "23514" {
			t.Errorf("%s: err = %v, want a check violation (23514)", label, err)
		}
	}

	start := scan(`INSERT INTO workflow_transition_actions (transition_id, action_type, prompt, session_policy, continue_branch, skill_name)
		VALUES ($1, 'start_session', 'go', 'new', true, 'implement') RETURNING id`, transition)
	checkViolation("prompt_session with continue_branch", insertErr("prompt_session", "go", "reuse", true, nil))
	checkViolation("prompt_session with a skill", insertErr("prompt_session", "go", "reuse", false, "implement"))
	checkViolation("end_session with a skill", insertErr("end_session", nil, "end", false, "implement"))

	var columnDefault, nullable string
	if err := db.QueryRow(`SELECT column_default, is_nullable FROM information_schema.columns
		WHERE table_name = 'agent_session_queued_starts' AND column_name = 'continue_branch'`).Scan(&columnDefault, &nullable); err != nil {
		t.Fatalf("reading the queued start's continue_branch column: %v", err)
	}
	if columnDefault != "false" || nullable != "NO" {
		t.Errorf("agent_session_queued_starts.continue_branch default %q, nullable %q; want false, NO", columnDefault, nullable)
	}

	if err := database.MigrateTo(ctx, db, 111); err != nil {
		t.Fatalf("migrating back to 111: %v", err)
	}

	if got := scan(`SELECT coalesce(skill_name, 'NULL') FROM workflow_transition_actions WHERE id = $1`, start); got != "NULL" {
		t.Errorf("the start_session action's skill_name = %s after the down migration, want NULL", got)
	}
	if n := scan(`SELECT count(*) FROM information_schema.columns
		WHERE column_name = 'continue_branch' AND table_name IN ('workflow_transition_actions', 'agent_session_queued_starts')`); n != "0" {
		t.Errorf("%s continue_branch columns remain after the down migration, want 0", n)
	}
	_, err := db.Exec(`INSERT INTO workflow_transition_actions (transition_id, action_type, prompt, session_policy, skill_name)
		VALUES ($1, 'start_session', 'go', 'new', 'implement')`, transition)
	checkViolation("start_session with a skill after the down migration", err)

	if err := database.MigrateTo(ctx, db, 112); err != nil {
		t.Fatalf("migrating to 112 again: %v", err)
	}
}
