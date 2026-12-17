package database_test

// Coverage: like TestDB_AssistantAgentsMigration, this runs only under `make test-db`.

import (
	"context"
	"testing"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_LoomSessionMergeMigration pins 000101's down migration: it drops the
// branch, merged_at and merge_commit columns and the pending-merge index, and
// keeps the session row that held them; 000101 then applies again.
func TestDB_LoomSessionMergeMigration(t *testing.T) {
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
	mergeColumns := `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'loom_sessions' AND column_name IN ('branch', 'merged_at', 'merge_commit')`
	pendingIndex := `SELECT count(*) FROM pg_indexes WHERE indexname = 'idx_loom_sessions_pending_merge'`

	user := scan(`INSERT INTO users (email, display_name) VALUES ('seed@example.com', 'Seed') RETURNING id`)
	project := scan(`INSERT INTO projects (name, key) VALUES ('P1', 'P1') RETURNING id`)
	item := scan(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id)
		VALUES ($1, 1, 'P1-1', 'task', 'seed', $2) RETURNING id`, project, user)
	session := scan(`INSERT INTO loom_sessions (work_item_id, loom_workspace, title, status, branch, merged_at, merge_commit)
		VALUES ($1, 'ws', 'session', 'running', 'agent/7', now(), $2) RETURNING id`, item, "ab12cd34ef56ab12cd34ef56ab12cd34ef56ab12")
	if n := scan(mergeColumns); n != "3" {
		t.Fatalf("merge column count at 101 = %s, want 3", n)
	}
	if n := scan(pendingIndex); n != "1" {
		t.Fatalf("idx_loom_sessions_pending_merge count at 101 = %s, want 1", n)
	}

	if err := database.MigrateTo(ctx, db, 100); err != nil {
		t.Fatalf("migrating down to 100: %v", err)
	}
	if n := scan(mergeColumns); n != "0" {
		t.Errorf("%s of the merge columns survived the down migration", n)
	}
	if n := scan(pendingIndex); n != "0" {
		t.Errorf("idx_loom_sessions_pending_merge survived the down migration")
	}
	if got := scan(`SELECT title FROM loom_sessions WHERE id = $1`, session); got != "session" {
		t.Errorf("the session's title after the down migration = %q, want session", got)
	}

	if err := database.MigrateTo(ctx, db, 101); err != nil {
		t.Fatalf("migrating to 101 again: %v", err)
	}
	if got := scan(`SELECT coalesce(branch, 'NULL') || ' ' || coalesce(merge_commit, 'NULL') FROM loom_sessions WHERE id = $1`, session); got != "NULL NULL" {
		t.Errorf("the session's branch and merge commit after 101 again = %q, want both NULL", got)
	}
	if n := scan(pendingIndex); n != "1" {
		t.Errorf("idx_loom_sessions_pending_merge count after 101 again = %s, want 1", n)
	}
}
