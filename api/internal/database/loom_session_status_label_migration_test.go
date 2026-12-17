package database_test

// Coverage: like TestDB_AssistantAgentPlaceMigration, this runs only under `make test-db`.

import (
	"context"
	"testing"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_LoomSessionStatusLabelMigration pins 000123: up adds a nullable status_label that an
// existing session reads as NULL and that holds loom's word as text, and down drops it.
func TestDB_LoomSessionStatusLabelMigration(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Open(t)

	if err := database.MigrateTo(ctx, db, 122); err != nil {
		t.Fatalf("migrating to 122: %v", err)
	}
	var item string
	if err := db.QueryRow(`WITH u AS (INSERT INTO users (email, display_name) VALUES ('seed@example.com', 'Seed') RETURNING id),
		p AS (INSERT INTO projects (name, key) VALUES ('P1', 'P1') RETURNING id)
		INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id)
		SELECT p.id, 1, 'P1-1', 'task', 'seed', u.id FROM p, u RETURNING id`).Scan(&item); err != nil {
		t.Fatalf("seeding a work item: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO loom_sessions (work_item_id, loom_workspace, title, status)
		VALUES ($1, 'ws', 't', 'Running')`, item); err != nil {
		t.Fatalf("seeding a session: %v", err)
	}

	column := func() (nullable string, n int) {
		t.Helper()
		rows, err := db.Query(`SELECT is_nullable FROM information_schema.columns
			WHERE table_name = 'loom_sessions' AND column_name = 'status_label'`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			n++
			if err := rows.Scan(&nullable); err != nil {
				t.Fatal(err)
			}
		}
		return nullable, n
	}
	if _, n := column(); n != 0 {
		t.Fatalf("status_label columns before the migration = %d, want 0", n)
	}

	if err := database.MigrateTo(ctx, db, 123); err != nil {
		t.Fatalf("migrating to 123: %v", err)
	}
	if nullable, n := column(); n != 1 || nullable != "YES" {
		t.Fatalf("status_label after up: %d columns, nullable %q; want 1, YES", n, nullable)
	}
	var label *string
	if err := db.QueryRow(`SELECT status_label FROM loom_sessions`).Scan(&label); err != nil || label != nil {
		t.Fatalf("an existing session's status_label = %v, %v; want NULL", label, err)
	}
	if _, err := db.Exec(`UPDATE loom_sessions SET status_label = 'Asks you'`); err != nil {
		t.Fatalf("storing a label: %v", err)
	}

	if err := database.MigrateTo(ctx, db, 122); err != nil {
		t.Fatalf("migrating down to 122: %v", err)
	}
	if _, n := column(); n != 0 {
		t.Errorf("status_label columns after down = %d, want 0", n)
	}
	if err := database.MigrateTo(ctx, db, 123); err != nil {
		t.Fatalf("migrating to 123 again: %v", err)
	}
}
