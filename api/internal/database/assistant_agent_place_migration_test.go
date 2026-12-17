package database_test

// Coverage: like TestDB_AssistantAgentsMigration, this runs only under `make test-db`.

import (
	"context"
	"errors"
	"testing"

	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_AssistantAgentPlaceMigration pins 000118: an agent that exists before
// it is a chat agent with no account or permission mode, a session agent keeps
// its fields, the checks refuse an unknown place and a chat agent with a
// session's fields, and the down migration soft-deletes the session agents
// (and only those) before it drops the columns.
func TestDB_AssistantAgentPlaceMigration(t *testing.T) {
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
	runSQL(`INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set)
		VALUES ('old', 'Old', 'd', 'x', 'i', 'assistant')`)

	if err := database.MigrateTo(ctx, db, 118); err != nil {
		t.Fatalf("migrating to 118: %v", err)
	}
	wantCheck := func(what, query string) {
		t.Helper()
		_, err := db.Exec(query)
		var pqErr *pq.Error
		if !errors.As(err, &pqErr) || pqErr.Code != "23514" {
			t.Fatalf("%s: err = %v, want a check violation (23514)", what, err)
		}
	}
	for _, key := range []string{"assistant", "old"} {
		var place string
		var account, mode *string
		if err := db.QueryRow(`SELECT place, account, permission_mode FROM assistant_agents WHERE key = $1`, key).Scan(&place, &account, &mode); err != nil {
			t.Fatal(err)
		}
		if place != "chat" || account != nil || mode != nil {
			t.Errorf("%s = place %q, account %v, mode %v; want a chat agent with neither", key, place, account, mode)
		}
	}
	runSQL(`INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set, place, account, permission_mode)
		VALUES ('sess', 'Sess', 'd', 'x', 'i', 'assistant', 'session', 'work', 'plan')`)
	runSQL(`INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set, place)
		VALUES ('sess-bare', 'Bare', 'd', 'x', 'i', 'assistant', 'session')`)
	wantCheck("an unknown place", `INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set, place)
		VALUES ('bogus', 'Bogus', 'd', 'x', 'i', 'assistant', 'bogus')`)
	wantCheck("a chat agent with an account", `INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set, account)
		VALUES ('mixed', 'Mixed', 'd', 'x', 'i', 'assistant', 'work')`)
	wantCheck("a chat agent with a permission mode", `INSERT INTO assistant_agents (key, name, description, icon, instructions, tool_set, permission_mode)
		VALUES ('mixed', 'Mixed', 'd', 'x', 'i', 'assistant', 'plan')`)

	if err := database.MigrateTo(ctx, db, 117); err != nil {
		t.Fatalf("migrating down to 117: %v", err)
	}
	live := map[string]bool{}
	rows, err := db.Query(`SELECT key, deleted_at IS NULL FROM assistant_agents`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var isLive bool
		if err := rows.Scan(&key, &isLive); err != nil {
			t.Fatal(err)
		}
		live[key] = isLive
	}
	for _, key := range []string{"assistant", "designer", "planner"} {
		if !live[key] {
			t.Errorf("the built-in %s is not live after the down migration: %v", key, live)
		}
	}
	if !live["old"] || live["sess"] || live["sess-bare"] || len(live) != 6 {
		t.Errorf("after the down migration live = %v, want the chat agents live and both session agents soft-deleted", live)
	}
	var columns int
	if err := db.QueryRow(`SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'assistant_agents' AND column_name IN ('place', 'account', 'permission_mode')`).Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != 0 {
		t.Errorf("%d of the three columns remain after the down migration", columns)
	}
}
