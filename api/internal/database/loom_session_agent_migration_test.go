package database_test

// Coverage: like TestDB_AssistantAgentPlaceMigration, this runs only under `make test-db`.

import (
	"context"
	"testing"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_LoomSessionAgentMigration pins 000118: a session and a queued start
// that exist before it have no agent, the agent column holds an assistant
// agent's id and refuses any other, and the down migration drops both columns
// and the pending-keys index, which the up migration then recreates.
func TestDB_LoomSessionAgentMigration(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Open(t)

	if err := database.MigrateTo(ctx, db, 117); err != nil {
		t.Fatalf("migrating to 117: %v", err)
	}
	runSQL := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatalf("executing (%s): %v", query, err)
		}
	}
	var item string
	if err := db.QueryRow(`WITH u AS (INSERT INTO users (email, display_name) VALUES ('seed@example.com', 'Seed') RETURNING id),
		p AS (INSERT INTO projects (name, key) VALUES ('P1', 'P1') RETURNING id)
		INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id)
		SELECT p.id, 1, 'P1-1', 'task', 'seed', u.id FROM p, u RETURNING id`).Scan(&item); err != nil {
		t.Fatalf("seeding a work item: %v", err)
	}
	runSQL(`INSERT INTO loom_sessions (work_item_id, loom_workspace, title, status, ended_at)
		VALUES ($1, 'ws', 't', 'ended', now())`, item)

	if err := database.MigrateTo(ctx, db, 118); err != nil {
		t.Fatalf("migrating to 118: %v", err)
	}
	var agent *string
	if err := db.QueryRow(`SELECT agent_id::text FROM loom_sessions`).Scan(&agent); err != nil || agent != nil {
		t.Fatalf("an existing session's agent_id = %v, %v; want NULL", agent, err)
	}
	var id string
	if err := db.QueryRow(`SELECT id::text FROM assistant_agents WHERE key = 'assistant'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	runSQL(`UPDATE loom_sessions SET agent_id = $1`, id)
	if _, err := db.Exec(`UPDATE loom_sessions SET agent_id = gen_random_uuid()`); err == nil {
		t.Error("a session took an agent_id no assistant agent has")
	}
	var queued int
	if err := db.QueryRow(`SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'agent_session_queued_starts' AND column_name = 'agent_id'`).Scan(&queued); err != nil || queued != 1 {
		t.Errorf("agent_session_queued_starts.agent_id columns = %d, %v; want 1", queued, err)
	}

	indexes := func() int {
		t.Helper()
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM pg_indexes WHERE indexname = 'idx_loom_sessions_pending_keys'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := indexes(); n != 1 {
		t.Errorf("pending-keys indexes after up = %d, want 1", n)
	}
	if err := database.MigrateTo(ctx, db, 117); err != nil {
		t.Fatalf("migrating down to 117: %v", err)
	}
	var columns int
	if err := db.QueryRow(`SELECT count(*) FROM information_schema.columns
		WHERE table_name IN ('loom_sessions', 'agent_session_queued_starts') AND column_name = 'agent_id'`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 0 || indexes() != 0 {
		t.Errorf("after the down migration: %d agent_id columns, %d pending-keys indexes; want none", columns, indexes())
	}
	if err := database.MigrateTo(ctx, db, 118); err != nil {
		t.Fatalf("migrating up again to 118: %v", err)
	}
	if n := indexes(); n != 1 {
		t.Errorf("pending-keys indexes after up again = %d, want 1", n)
	}
}
