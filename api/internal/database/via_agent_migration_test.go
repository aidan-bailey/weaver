package database_test

// Coverage: like TestDB_AssistantAgentsMigration, this runs only under `make test-db`.

import (
	"context"
	"testing"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_ViaAgentMigration pins 000102: a comment gains a nullable
// via_agent_id (NULL on existing rows), the key-lookup index exists, and the
// down migration drops both without touching any comment.
func TestDB_ViaAgentMigration(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Open(t)

	if err := database.MigrateTo(ctx, db, 101); err != nil {
		t.Fatalf("migrating to 101: %v", err)
	}

	scan := func(query string, args ...any) string {
		t.Helper()
		var s string
		if err := db.QueryRow(query, args...).Scan(&s); err != nil {
			t.Fatalf("querying (%s): %v", query, err)
		}
		return s
	}

	user := scan(`INSERT INTO users (email, display_name) VALUES ('seed@example.com', 'Seed') RETURNING id`)
	project := scan(`INSERT INTO projects (name, key) VALUES ('P1', 'P1') RETURNING id`)
	item := scan(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id)
		VALUES ($1, 1, 'P1-1', 'task', 'seed', $2) RETURNING id`, project, user)
	before := scan(`INSERT INTO comments (id, work_item_id, author_id, body) VALUES (gen_random_uuid(), $1, $2, 'before') RETURNING id`, item, user)

	if err := database.MigrateTo(ctx, db, 102); err != nil {
		t.Fatalf("migrating to 102: %v", err)
	}

	if got := scan(`SELECT coalesce(via_agent_id::text, 'NULL') FROM comments WHERE id = $1`, before); got != "NULL" {
		t.Errorf("an existing comment's via_agent_id = %s, want NULL", got)
	}
	if n := scan(`SELECT count(*) FROM pg_indexes WHERE indexname = 'idx_assistant_conversations_api_key'`); n != "1" {
		t.Errorf("idx_assistant_conversations_api_key count = %s, want 1", n)
	}
	assistantID := scan(`SELECT id FROM assistant_agents WHERE key = 'assistant'`)
	marked := scan(`INSERT INTO comments (id, work_item_id, author_id, body, via_agent_id) VALUES (gen_random_uuid(), $1, $2, 'marked', $3) RETURNING id`,
		item, user, assistantID)

	if err := database.MigrateTo(ctx, db, 101); err != nil {
		t.Fatalf("migrating back to 101: %v", err)
	}
	if n := scan(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'comments' AND column_name = 'via_agent_id'`); n != "0" {
		t.Errorf("comments.via_agent_id survived the down migration")
	}
	if n := scan(`SELECT count(*) FROM pg_indexes WHERE indexname = 'idx_assistant_conversations_api_key'`); n != "0" {
		t.Errorf("idx_assistant_conversations_api_key survived the down migration")
	}
	if n := scan(`SELECT count(*) FROM comments WHERE id IN ($1, $2)`, before, marked); n != "2" {
		t.Errorf("%s of the two comments remain after the down migration, want 2", n)
	}

	if err := database.MigrateTo(ctx, db, 102); err != nil {
		t.Fatalf("migrating to 102 again: %v", err)
	}
}
