package database_test

// Coverage: like TestDB_LabelsMigration, this runs only under `make test-db`.

import (
	"context"
	"testing"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_ProjectAgentWallsMigration pins 000129: a project that was there
// before it gets all four switches on, and the down migration takes the
// columns away and keeps the project.
func TestDB_ProjectAgentWallsMigration(t *testing.T) {
	const version, previous = 129, 128
	ctx := context.Background()
	db := dbtest.Open(t)

	migrate := func(v uint) {
		t.Helper()
		if err := database.MigrateTo(ctx, db, v); err != nil {
			t.Fatalf("migrating to %d: %v", v, err)
		}
	}
	scan := func(query string) string {
		t.Helper()
		var s string
		if err := db.QueryRow(query).Scan(&s); err != nil {
			t.Fatalf("querying (%s): %v", query, err)
		}
		return s
	}

	migrate(previous)
	if _, err := db.ExecContext(ctx, `INSERT INTO projects (name, key) VALUES ('P', 'P')`); err != nil {
		t.Fatalf("seeding: %v", err)
	}

	migrate(version)
	const allOn = `SELECT (agent_wall_merge AND agent_wall_push AND agent_wall_done AND agent_wall_delete)::text FROM projects WHERE key = 'P'`
	if got := scan(allOn); got != "true" {
		t.Errorf("an existing project's switches after up: all on = %s, want true", got)
	}

	migrate(previous)
	if n := scan(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'projects' AND column_name LIKE 'agent_wall_%'`); n != "0" {
		t.Errorf("%s agent_wall columns left after the down migration", n)
	}
	if n := scan(`SELECT count(*) FROM projects WHERE key = 'P'`); n != "1" {
		t.Errorf("%s projects after the down migration, want 1", n)
	}

	migrate(version)
}
