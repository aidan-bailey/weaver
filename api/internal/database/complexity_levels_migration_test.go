package database_test

// Coverage: like TestDB_AssistantAgentsMigration, this runs only under `make test-db`.

import (
	"context"
	"strings"
	"testing"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_ComplexityLevelsMigration pins 000110: every complexity number is
// cleared with one system event per item that had one, the column then only
// holds a level or NULL, and the down migration returns it to an integer
// without touching the events.
func TestDB_ComplexityLevelsMigration(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Open(t)

	if err := database.MigrateTo(ctx, db, 109); err != nil {
		t.Fatalf("migrating to 109: %v", err)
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
	itemA := scan(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id, complexity)
		VALUES ($1, 1, 'P1-1', 'task', 'rated', $2, 3) RETURNING id`, project, user)
	itemB := scan(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id)
		VALUES ($1, 2, 'P1-2', 'task', 'unrated', $2) RETURNING id`, project, user)

	if err := database.MigrateTo(ctx, db, 110); err != nil {
		t.Fatalf("migrating to 110: %v", err)
	}

	for _, id := range []string{itemA, itemB} {
		if got := scan(`SELECT coalesce(complexity, 'NULL') FROM work_items WHERE id = $1`, id); got != "NULL" {
			t.Errorf("item %s complexity = %s after the migration, want NULL", id, got)
		}
	}
	if n := scan(`SELECT count(*) FROM work_item_events WHERE event_type = 'complexity_cleared'`); n != "1" {
		t.Fatalf("complexity_cleared events = %s, want 1", n)
	}
	got := scan(`SELECT concat_ws('|', work_item_id::text, event_type, field_name, old_value,
			coalesce(new_value, 'NULL'), coalesce(actor_id::text, 'NULL'), actor_type)
		FROM work_item_events WHERE event_type = 'complexity_cleared'`)
	want := strings.Join([]string{itemA, "complexity_cleared", "complexity", "3", "NULL", "NULL", "system_key"}, "|")
	if got != want {
		t.Errorf("event = %s, want %s", got, want)
	}

	if _, err := db.Exec(`UPDATE work_items SET complexity = 'high' WHERE id = $1`, itemA); err != nil {
		t.Errorf("setting complexity to high: %v", err)
	}
	if _, err := db.Exec(`UPDATE work_items SET complexity = 'extreme' WHERE id = $1`, itemA); err == nil {
		t.Errorf("setting complexity to extreme succeeded, want a check violation")
	} else if !strings.Contains(err.Error(), "work_items_complexity_check") {
		t.Errorf("setting complexity to extreme failed with %v, want work_items_complexity_check", err)
	}

	if err := database.MigrateTo(ctx, db, 109); err != nil {
		t.Fatalf("migrating back to 109: %v", err)
	}
	if got := scan(`SELECT data_type FROM information_schema.columns WHERE table_name = 'work_items' AND column_name = 'complexity'`); got != "integer" {
		t.Errorf("complexity data_type = %s after the down migration, want integer", got)
	}
	if n := scan(`SELECT count(*) FROM work_item_events WHERE event_type = 'complexity_cleared'`); n != "1" {
		t.Errorf("complexity_cleared events = %s after the down migration, want 1", n)
	}
	if got := scan(`SELECT coalesce(complexity::text, 'NULL') FROM work_items WHERE id = $1`, itemA); got != "NULL" {
		t.Errorf("item A complexity = %s after the down migration, want NULL", got)
	}

	if err := database.MigrateTo(ctx, db, 110); err != nil {
		t.Fatalf("migrating to 110 again: %v", err)
	}
}
