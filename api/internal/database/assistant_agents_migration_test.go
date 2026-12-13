package database_test

// Coverage: like TestDB_LabelsMigration, this runs only under `make test-db`.

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_AssistantAgentsMigration pins 000097: the built-in Assistant's row
// matches code, every existing chat becomes the Assistant's, a user holds one
// chat per item and agent, and the down migration keeps only the Assistant's
// chats so the old one-per-item index can come back.
func TestDB_AssistantAgentsMigration(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Open(t)

	if err := database.MigrateTo(ctx, db, 96); err != nil {
		t.Fatalf("migrating to 96: %v", err)
	}

	scan := func(query string, args ...any) string {
		t.Helper()
		var s string
		if err := db.QueryRow(query, args...).Scan(&s); err != nil {
			t.Fatalf("querying (%s): %v", query, err)
		}
		return s
	}
	wantUniqueViolation := func(what, query string, args ...any) {
		t.Helper()
		_, err := db.Exec(query, args...)
		var pqErr *pq.Error
		if !errors.As(err, &pqErr) || pqErr.Code != "23505" {
			t.Fatalf("%s: err = %v, want a unique violation (23505)", what, err)
		}
	}

	user := scan(`INSERT INTO users (email, display_name) VALUES ('seed@example.com', 'Seed') RETURNING id`)
	project := scan(`INSERT INTO projects (name, key) VALUES ('P1', 'P1') RETURNING id`)
	item := scan(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id)
		VALUES ($1, 1, 'P1-1', 'task', 'seed', $2) RETURNING id`, project, user)
	general := scan(`INSERT INTO assistant_conversations (id, user_id, work_item_id) VALUES ($1, $1, NULL) RETURNING id`, user)
	itemChat := scan(`INSERT INTO assistant_conversations (id, user_id, work_item_id) VALUES (gen_random_uuid(), $1, $2) RETURNING id`, user, item)
	temp := scan(`INSERT INTO assistant_conversations (id, user_id, work_item_id, temporary) VALUES (gen_random_uuid(), $1, NULL, true) RETURNING id`, user)

	if err := database.MigrateTo(ctx, db, 97); err != nil {
		t.Fatalf("migrating to 97: %v", err)
	}

	b, ok := assistant.BuiltinAgentByKey(assistant.AgentKeyAssistant)
	if !ok {
		t.Fatal("code has no built-in Assistant")
	}
	var (
		assistantID, name, description, icon, toolSet, rule string
		instructions                                        sql.NullString
		builtin                                             bool
	)
	if err := db.QueryRow(`SELECT id, name, description, icon, instructions, tool_set, unattended_rule, builtin
		FROM assistant_agents WHERE key = 'assistant'`).Scan(&assistantID, &name, &description, &icon, &instructions, &toolSet, &rule, &builtin); err != nil {
		t.Fatalf("reading the assistant row: %v", err)
	}
	if !builtin || name != b.Name || description != b.Description || icon != b.Icon || toolSet != b.ToolSet || rule != b.UnattendedRule || instructions.Valid {
		t.Errorf("assistant row = builtin %v, %q, %q, %q, set %q, rule %q, instructions %v; want code's %q, %q, %q, set %q, rule %q with NULL instructions",
			builtin, name, description, icon, toolSet, rule, instructions, b.Name, b.Description, b.Icon, b.ToolSet, b.UnattendedRule)
	}
	for what, id := range map[string]string{"general": general, "item": itemChat, "temp": temp} {
		if got := scan(`SELECT agent_id FROM assistant_conversations WHERE id = $1`, id); got != assistantID {
			t.Errorf("%s chat's agent_id = %s, want the Assistant's %s", what, got, assistantID)
		}
	}
	wantUniqueViolation("a second item chat for the same user, item and agent",
		`INSERT INTO assistant_conversations (id, user_id, work_item_id, agent_id) VALUES (gen_random_uuid(), $1, $2, $3)`,
		user, item, assistantID)

	custom := scan(`INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set)
		VALUES ('reader', 'Reader', 'Reads', 'book-open', 'Read things.', 'reader') RETURNING id`)
	customChat := scan(`INSERT INTO assistant_conversations (id, user_id, work_item_id, agent_id) VALUES (gen_random_uuid(), $1, $2, $3) RETURNING id`,
		user, item, custom)

	if err := database.MigrateTo(ctx, db, 96); err != nil {
		t.Fatalf("migrating back to 96: %v", err)
	}
	if n := scan(`SELECT count(*) FROM assistant_conversations WHERE id = $1`, customChat); n != "0" {
		t.Errorf("the custom agent's chat survived the down migration")
	}
	if n := scan(`SELECT count(*) FROM assistant_conversations WHERE id IN ($1, $2, $3)`, general, itemChat, temp); n != "3" {
		t.Errorf("%s of the Assistant's three chats remain after the down migration, want 3", n)
	}
	wantUniqueViolation("a second item chat for the same user and item after the down migration",
		`INSERT INTO assistant_conversations (id, user_id, work_item_id) VALUES (gen_random_uuid(), $1, $2)`, user, item)

	if err := database.MigrateTo(ctx, db, 97); err != nil {
		t.Fatalf("migrating to 97 again: %v", err)
	}
}
