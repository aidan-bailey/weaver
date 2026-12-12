package database_test

// Coverage: like TestDB_LabelsMigration, this runs only under `make test-db`.

import (
	"context"
	"testing"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// 000094 lets a queued start have no anchor session and keeps it when the
// session is deleted; its down migration restores NOT NULL and the cascade, and
// deletes the starts that have no anchor, since the old schema cannot hold them.
func TestDB_QueuedStartRetriesMigration(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Open(t)
	if err := database.MigrateTo(ctx, db, 93); err != nil {
		t.Fatalf("migrating to 93: %v", err)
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
	project := scan(`INSERT INTO projects (name, key) VALUES ('P', 'P') RETURNING id`)
	item := func(n int) string {
		return scan(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id)
			VALUES ($1, $2, $3, 'task', 'seed', $4) RETURNING id`, project, n, "P-"+string(rune('0'+n)), user)
	}
	session := func(itemID string) string {
		return scan(`INSERT INTO loom_sessions (work_item_id, loom_workspace, title, status)
			VALUES ($1, 'ws', 't', 'running') RETURNING id`, itemID)
	}
	start := func(itemID string, anchor any) {
		exec(`INSERT INTO agent_session_queued_starts (id, work_item_id, after_session_id, prompt, action_type,
				action_position, action_number, from_status, to_status, from_name, to_name, requested_by, state)
			VALUES (gen_random_uuid(), $1, $2, 'p', 'start_session', 1, 1, 'a', 'b', 'A', 'B', $3, 'queued')`, itemID, anchor, user)
	}
	count := func(itemID string) string {
		return scan(`SELECT count(*) FROM agent_session_queued_starts WHERE work_item_id = $1`, itemID)
	}

	i1, i2 := item(1), item(2)
	s1 := session(i1)
	start(i1, s1)

	if err := database.MigrateTo(ctx, db, 94); err != nil {
		t.Fatalf("migrating to 94: %v", err)
	}
	if got := scan(`SELECT wait_for || ':' || attempts FROM agent_session_queued_starts WHERE work_item_id = $1`, i1); got != "closed:0" {
		t.Errorf("an existing start after the migration = %q, want closed:0", got)
	}
	start(i2, nil) // no anchor
	exec(`DELETE FROM loom_sessions WHERE id = $1`, s1)
	if got := scan(`SELECT coalesce(after_session_id::text, 'null') FROM agent_session_queued_starts WHERE work_item_id = $1`, i1); got != "null" {
		t.Errorf("anchor after the session was deleted = %q, want null (the start kept)", got)
	}

	// Down: the start with no anchor goes, and the anchor is NOT NULL again.
	i3 := item(3)
	s3 := session(i3)
	start(i3, s3)
	if err := database.MigrateTo(ctx, db, 93); err != nil {
		t.Fatalf("migrating back to 93: %v", err)
	}
	if n := count(i1) + count(i2) + count(i3); n != "001" {
		t.Errorf("starts left after the down migration (item 1, 2, 3) = %q, want only item 3's", n)
	}
	exec(`DELETE FROM loom_sessions WHERE id = $1`, s3)
	if n := count(i3); n != "0" {
		t.Errorf("start after its session was deleted in the old schema = %s, want 0 (cascade restored)", n)
	}
	if _, err := db.Exec(`INSERT INTO agent_session_queued_starts (id, work_item_id, prompt, action_type, action_position,
			action_number, from_status, to_status, from_name, to_name, requested_by, state)
		VALUES (gen_random_uuid(), $1, 'p', 'start_session', 1, 1, 'a', 'b', 'A', 'B', $2, 'queued')`, i1, user); err == nil {
		t.Error("the old schema accepted a start with no anchor")
	}

	// And up again.
	if err := database.MigrateTo(ctx, db, 94); err != nil {
		t.Fatalf("migrating to 94 again: %v", err)
	}
}
