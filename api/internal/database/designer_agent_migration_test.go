package database_test

// Coverage: like TestDB_AssistantAgentsMigration, this runs only under `make test-db`.

import (
	"context"
	"database/sql"
	"testing"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_DesignerAgentMigration pins 000108: the built-in Designer's row
// matches code, with opus at xhigh and no stored instructions; a custom agent
// that held the key keeps its row and chats under a new key; the down migration
// removes the Designer, everything that pointed at it and its chats' API keys, moves its runs to the
// Assistant, and turns an own_item rule, on an agent or a run, into read_only.
func TestDB_DesignerAgentMigration(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Open(t)

	if err := database.MigrateTo(ctx, db, 107); err != nil {
		t.Fatalf("migrating to 107: %v", err)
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
	oldDesigner := scan(`INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set, unattended_rule)
		VALUES ('designer', 'Old designer', 'd', 'search', 'Design.', 'reader', 'off') RETURNING id`)
	oldChat := scan(`INSERT INTO assistant_conversations (id, user_id, work_item_id, agent_id) VALUES (gen_random_uuid(), $1, $2, $3) RETURNING id`,
		user, item, oldDesigner)
	checker := scan(`INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set, unattended_rule)
		VALUES ('checker', 'Checker', 'd', 'search', 'Check.', 'reader', 'standard') RETURNING id`)

	if err := database.MigrateTo(ctx, db, 108); err != nil {
		t.Fatalf("migrating to 108: %v", err)
	}

	b, ok := assistant.BuiltinAgentByKey(assistant.AgentKeyDesigner)
	if !ok {
		t.Fatal("code has no built-in Designer")
	}
	var (
		designerID, name, description, icon, toolSet, rule, modelName, effort string
		instructions                                                          sql.NullString
	)
	if err := db.QueryRow(`SELECT id, name, description, icon, instructions, tool_set, unattended_rule, model, effort
		FROM assistant_agents WHERE key = 'designer' AND builtin`).Scan(&designerID, &name, &description, &icon, &instructions, &toolSet, &rule, &modelName, &effort); err != nil {
		t.Fatalf("reading the designer row: %v", err)
	}
	if name != b.Name || description != b.Description || icon != b.Icon || toolSet != b.ToolSet || rule != b.UnattendedRule ||
		modelName != "opus" || effort != "xhigh" || instructions.Valid {
		t.Errorf("designer row = %q, %q, %q, set %q, rule %q, model %q, effort %q, instructions %v; want code's %q, %q, %q, set %q, rule %q with opus, xhigh and NULL instructions",
			name, description, icon, toolSet, rule, modelName, effort, instructions, b.Name, b.Description, b.Icon, b.ToolSet, b.UnattendedRule)
	}
	renamed := "designer-" + oldDesigner[:8]
	if got := scan(`SELECT key FROM assistant_agents WHERE id = $1`, oldDesigner); got != renamed {
		t.Errorf("the custom agent's key = %s, want %s", got, renamed)
	}
	if got := scan(`SELECT agent_id FROM assistant_conversations WHERE id = $1`, oldChat); got != oldDesigner {
		t.Errorf("the custom agent's chat points at %s, want %s", got, oldDesigner)
	}

	// Everything that can point at the Designer, and a rule the down migration must lower.
	// Both chats hold a key; only the Designer's goes with its chat.
	designerKey := scan(`INSERT INTO api_keys (user_id, name, key_hash, key_prefix) VALUES ($1, 'designer chat', 'hash-designer', 'wvr_d') RETURNING id`, user)
	customKey := scan(`INSERT INTO api_keys (user_id, name, key_hash, key_prefix) VALUES ($1, 'custom chat', 'hash-custom', 'wvr_c') RETURNING id`, user)
	exec(`UPDATE assistant_conversations SET api_key_id = $2 WHERE id = $1`, oldChat, customKey)
	designerChat := scan(`INSERT INTO assistant_conversations (id, user_id, work_item_id, agent_id, api_key_id) VALUES (gen_random_uuid(), $1, $2, $3, $4) RETURNING id`,
		user, item, designerID, designerKey)
	comment := scan(`INSERT INTO comments (work_item_id, author_id, body, via_agent_id) VALUES ($1, $2, 'hand-off', $3) RETURNING id`,
		item, user, designerID)
	workflow := scan(`INSERT INTO workflows (name, project_id) VALUES ('wf', $1) RETURNING id`, project)
	transition := scan(`INSERT INTO workflow_transitions (workflow_id, from_status, to_status)
		VALUES ($1, 'backlog', 'triage') RETURNING id`, workflow)
	action := scan(`INSERT INTO workflow_transition_actions (transition_id, action_type, session_policy, prompt, agent_id, post_output_as_comment)
		VALUES ($1, 'run_agent', 'item_chat', 'Design it.', $2, false) RETURNING id`, transition, designerID)
	run := scan(`INSERT INTO assistant_runs (id, action_id, action_number, work_item_id, user_id, conversation_id, from_status, to_status, from_name, to_name,
			message, state, agent_id, agent_name)
		VALUES (gen_random_uuid(), $1, 1, $2, $3, $4, 'backlog', 'triage', 'Backlog', 'Triage', 'Design it.', 'done', $5, 'Designer') RETURNING id`,
		action, item, user, designerChat, designerID)
	exec(`UPDATE assistant_agents SET unattended_rule = 'own_item' WHERE id = $1`, checker)
	// A run of the checker that started under own_item, and one under standard that must stay.
	runRule := func(rule string) string {
		t.Helper()
		return scan(`INSERT INTO assistant_runs (id, action_id, action_number, work_item_id, user_id, from_status, to_status, from_name, to_name,
				message, state, agent_id, agent_name, unattended_rule)
			VALUES (gen_random_uuid(), $1, 1, $2, $3, 'backlog', 'triage', 'Backlog', 'Triage', 'Check it.', 'done', $4, 'Checker', $5) RETURNING id`,
			action, item, user, checker, rule)
	}
	ownItemRun, standardRun := runRule("own_item"), runRule("standard")

	if err := database.MigrateTo(ctx, db, 107); err != nil {
		t.Fatalf("migrating back to 107: %v", err)
	}

	if n := scan(`SELECT count(*) FROM assistant_agents WHERE key = 'designer' AND builtin`); n != "0" {
		t.Errorf("%s built-in designer rows remain after the down migration, want 0", n)
	}
	if got := scan(`SELECT coalesce(via_agent_id::text, 'NULL') FROM comments WHERE id = $1`, comment); got != "NULL" {
		t.Errorf("the comment's via_agent_id = %s after the down migration, want NULL", got)
	}
	assistantID := scan(`SELECT id FROM assistant_agents WHERE key = 'assistant' AND builtin`)
	if got := scan(`SELECT agent_id::text || '/' || agent_name || '/' || coalesce(conversation_id::text, 'NULL') FROM assistant_runs WHERE id = $1`, run); got != assistantID+"/Designer/NULL" {
		t.Errorf("the run = %s, want the Assistant's id, the name Designer and no conversation", got)
	}
	if n := scan(`SELECT count(*) FROM workflow_transition_actions WHERE id = $1`, action); n != "0" {
		t.Errorf("the designer's transition action survived the down migration")
	}
	if n := scan(`SELECT count(*) FROM assistant_conversations WHERE id = $1`, designerChat); n != "0" {
		t.Errorf("the designer's chat survived the down migration")
	}
	if n := scan(`SELECT count(*) FROM api_keys WHERE id = $1`, designerKey); n != "0" {
		t.Errorf("the designer chat's API key survived the down migration")
	}
	if n := scan(`SELECT count(*) FROM api_keys WHERE id = $1`, customKey); n != "1" {
		t.Errorf("the custom agent chat's API key was removed by the down migration")
	}
	if got := scan(`SELECT unattended_rule FROM assistant_agents WHERE id = $1`, checker); got != "read_only" {
		t.Errorf("checker's rule = %s after the down migration, want read_only", got)
	}
	// An older build reattaching a run with a rule it does not know refuses every call.
	if got := scan(`SELECT unattended_rule FROM assistant_runs WHERE id = $1`, ownItemRun); got != "read_only" {
		t.Errorf("a run's own_item rule = %s after the down migration, want read_only", got)
	}
	if got := scan(`SELECT unattended_rule FROM assistant_runs WHERE id = $1`, standardRun); got != "standard" {
		t.Errorf("a run's standard rule = %s after the down migration, want it kept", got)
	}
	if got := scan(`SELECT key FROM assistant_agents WHERE id = $1`, oldDesigner); got != renamed {
		t.Errorf("the custom agent's key = %s after the down migration, want it to keep %s", got, renamed)
	}
	if got := scan(`SELECT agent_id FROM assistant_conversations WHERE id = $1`, oldChat); got != oldDesigner {
		t.Errorf("the custom agent's chat points at %s after the down migration, want %s", got, oldDesigner)
	}

	if err := database.MigrateTo(ctx, db, 108); err != nil {
		t.Fatalf("migrating to 108 again: %v", err)
	}
}
