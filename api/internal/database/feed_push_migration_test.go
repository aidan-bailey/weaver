package database_test

// Coverage: like TestDB_LabelsMigration, this runs only under `make test-db`.

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	"github.com/aidan-bailey/weaver/internal/database"
	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// TestDB_FeedPushMigration_BackfillMarksWhatAlreadyWaits pins 000122: a live
// session already waiting on the user (needs_you, or your_turn with verdict
// done) and a chat that already holds a verdict are marked as notified when
// the migration runs, so nothing buzzes on deploy; every other row is left
// unmarked; the down migration drops the columns and tables and keeps the
// rows; and the pair applies again.
func TestDB_FeedPushMigration_BackfillMarksWhatAlreadyWaits(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Open(t)

	if err := database.MigrateTo(ctx, db, 121); err != nil {
		t.Fatalf("migrating to 121: %v", err)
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
	number := 0
	item := func() string {
		number++
		return scan(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id)
			VALUES ($1, $2, $3, 'task', 'seed', $4) RETURNING id`, project, number, fmt.Sprintf("P1-%d", number), user)
	}
	// At most one live session per item, so each live row gets its own item.
	session := func(group string, verdict *string, ended bool) string {
		return scan(`INSERT INTO loom_sessions (work_item_id, loom_workspace, title, status, session_group, verdict, ended_at)
			VALUES ($1, 'ws', 'seed', 'running', $2, $3, CASE WHEN $4 THEN now() END) RETURNING id`,
			item(), group, verdict, ended)
	}
	done := "done"
	needsYou := session("needs_you", nil, false)
	yourTurnDone := session("your_turn", &done, false)
	yourTurnOpen := session("your_turn", nil, false)
	working := session("working", nil, false)
	endedNeedsYou := session("needs_you", nil, true)

	agent := scan(`SELECT id FROM assistant_agents ORDER BY created_at, id LIMIT 1`)
	chat := func(verdict *string) string {
		return scan(`INSERT INTO assistant_conversations (id, user_id, work_item_id, agent_id, attention_verdict, attention_gist, attention_at)
			VALUES (gen_random_uuid(), $1, $2, $3, $4::text, CASE WHEN $4::text IS NULL THEN NULL ELSE 'gist' END,
			        CASE WHEN $4::text IS NULL THEN NULL ELSE now() END) RETURNING id`,
			user, item(), agent, verdict)
	}
	needsYouVerdict := "needs_you"
	chatWithVerdict := chat(&needsYouVerdict)
	chatWithout := chat(nil)

	type sessionRow struct {
		status, group, verdict string
		waitSince, notifiedAt  bool
		equalMarks             bool
	}
	readSession := func(id string) sessionRow {
		t.Helper()
		var r sessionRow
		if err := db.QueryRow(`SELECT status, session_group, COALESCE(verdict, ''),
				wait_since IS NOT NULL, wait_notified_at IS NOT NULL, wait_since IS NOT DISTINCT FROM wait_notified_at
			FROM loom_sessions WHERE id = $1`, id).Scan(&r.status, &r.group, &r.verdict, &r.waitSince, &r.notifiedAt, &r.equalMarks); err != nil {
			t.Fatalf("reading session %s: %v", id, err)
		}
		return r
	}
	readBase := func(id string) (status, group, verdict string) {
		t.Helper()
		if err := db.QueryRow(`SELECT status, session_group, COALESCE(verdict, '') FROM loom_sessions WHERE id = $1`, id).
			Scan(&status, &group, &verdict); err != nil {
			t.Fatalf("reading session %s: %v", id, err)
		}
		return status, group, verdict
	}
	readChatVerdict := func(id string) string {
		t.Helper()
		var v string
		if err := db.QueryRow(`SELECT COALESCE(attention_verdict, '') FROM assistant_conversations WHERE id = $1`, id).Scan(&v); err != nil {
			t.Fatalf("reading chat %s: %v", id, err)
		}
		return v
	}
	chatNotified := func(id string) bool {
		t.Helper()
		var b bool
		if err := db.QueryRow(`SELECT attention_notified_at IS NOT NULL FROM assistant_conversations WHERE id = $1`, id).Scan(&b); err != nil {
			t.Fatalf("reading chat %s: %v", id, err)
		}
		return b
	}

	if err := database.MigrateTo(ctx, db, 122); err != nil {
		t.Fatalf("migrating to 122: %v", err)
	}

	for name, id := range map[string]string{"needs_you": needsYou, "your_turn with verdict done": yourTurnDone} {
		r := readSession(id)
		if !r.waitSince || !r.notifiedAt || !r.equalMarks {
			t.Errorf("%s session: wait_since set %v, wait_notified_at set %v, equal %v; want both set and equal", name, r.waitSince, r.notifiedAt, r.equalMarks)
		}
	}
	for name, id := range map[string]string{"your_turn without a verdict": yourTurnOpen, "working": working, "ended needs_you": endedNeedsYou} {
		r := readSession(id)
		if r.waitSince || r.notifiedAt {
			t.Errorf("%s session: wait_since set %v, wait_notified_at set %v; want both null", name, r.waitSince, r.notifiedAt)
		}
	}
	if !chatNotified(chatWithVerdict) {
		t.Errorf("chat with a verdict: attention_notified_at is null, want set")
	}
	if chatNotified(chatWithout) {
		t.Errorf("chat without a verdict: attention_notified_at is set, want null")
	}
	if got := readSession(needsYou); got.status != "running" || got.group != "needs_you" || got.verdict != "" {
		t.Errorf("needs_you session changed: %+v", got)
	}
	if got := readSession(yourTurnDone); got.status != "running" || got.group != "your_turn" || got.verdict != "done" {
		t.Errorf("your_turn/done session changed: %+v", got)
	}
	if got := readChatVerdict(chatWithVerdict); got != "needs_you" {
		t.Errorf("chat verdict = %q, want needs_you", got)
	}

	if err := database.MigrateTo(ctx, db, 121); err != nil {
		t.Fatalf("migrating down to 121: %v", err)
	}

	for _, c := range []struct{ table, column string }{
		{"loom_sessions", "wait_since"},
		{"loom_sessions", "wait_notified_at"},
		{"assistant_conversations", "attention_notified_at"},
	} {
		if n := countRows(t, db, `SELECT count(*) FROM information_schema.columns WHERE table_name = $1 AND column_name = $2`, c.table, c.column); n != 0 {
			t.Errorf("column %s.%s survived the down migration", c.table, c.column)
		}
	}
	for _, table := range []string{"push_subscriptions", "push_vapid_keys"} {
		if n := countRows(t, db, `SELECT count(*) FROM information_schema.tables WHERE table_name = $1`, table); n != 0 {
			t.Errorf("table %s survived the down migration", table)
		}
	}
	want := map[string][3]string{
		needsYou:      {"running", "needs_you", ""},
		yourTurnDone:  {"running", "your_turn", "done"},
		yourTurnOpen:  {"running", "your_turn", ""},
		working:       {"running", "working", ""},
		endedNeedsYou: {"running", "needs_you", ""},
	}
	for id, w := range want {
		status, group, verdict := readBase(id)
		if got := [3]string{status, group, verdict}; got != w {
			t.Errorf("session %s after down = %v, want %v", id, got, w)
		}
	}
	if got := readChatVerdict(chatWithVerdict); got != "needs_you" {
		t.Errorf("chat verdict after down = %q, want needs_you", got)
	}
	if n := countRows(t, db, `SELECT count(*) FROM assistant_conversations WHERE id = ANY($1::uuid[])`, "{"+chatWithVerdict+","+chatWithout+"}"); n != 2 {
		t.Errorf("chats after down = %d, want 2", n)
	}

	if err := database.MigrateTo(ctx, db, 122); err != nil {
		t.Fatalf("migrating up again: %v", err)
	}
}

func countRows(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("counting (%s): %v", query, err)
	}
	return n
}
