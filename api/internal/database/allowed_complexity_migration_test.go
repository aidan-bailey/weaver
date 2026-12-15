package database_test

// Coverage: like TestDB_ViaAgentMigration, this runs only under `make test-db`.

import (
	"context"
	"testing"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_DropAllowedComplexityValuesMigration pins 000107: the per-project
// allowed_complexity_values column goes, and the down migration brings it
// back as a nullable column holding NULL (the old lists are not restored).
func TestDB_DropAllowedComplexityValuesMigration(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Open(t)

	if err := database.MigrateTo(ctx, db, 106); err != nil {
		t.Fatalf("migrating to 105: %v", err)
	}

	scan := func(query string, args ...any) string {
		t.Helper()
		var s string
		if err := db.QueryRow(query, args...).Scan(&s); err != nil {
			t.Fatalf("querying (%s): %v", query, err)
		}
		return s
	}
	const columnCount = `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'projects' AND column_name = 'allowed_complexity_values'`

	project := scan(`INSERT INTO projects (name, key, allowed_complexity_values) VALUES ('P1', 'P1', '{1,2,3}') RETURNING id`)
	if n := scan(columnCount); n != "1" {
		t.Fatalf("projects.allowed_complexity_values count at 105 = %s, want 1", n)
	}

	if err := database.MigrateTo(ctx, db, 107); err != nil {
		t.Fatalf("migrating to 106: %v", err)
	}
	if n := scan(columnCount); n != "0" {
		t.Errorf("projects.allowed_complexity_values survived the up migration")
	}
	if n := scan(`SELECT count(*) FROM projects WHERE id = $1`, project); n != "1" {
		t.Errorf("the project is gone after the up migration")
	}

	if err := database.MigrateTo(ctx, db, 106); err != nil {
		t.Fatalf("migrating back to 105: %v", err)
	}
	if n := scan(columnCount); n != "1" {
		t.Errorf("projects.allowed_complexity_values count after the down migration = %s, want 1", n)
	}
	if got := scan(`SELECT coalesce(allowed_complexity_values::text, 'NULL') FROM projects WHERE id = $1`, project); got != "NULL" {
		t.Errorf("allowed_complexity_values after the down migration = %s, want NULL", got)
	}

	if err := database.MigrateTo(ctx, db, 107); err != nil {
		t.Fatalf("migrating to 106 again: %v", err)
	}
}
