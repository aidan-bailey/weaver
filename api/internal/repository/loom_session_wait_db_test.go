package repository

// The tests in this file need Postgres: they are TestDB_* tests, which
// `go test` skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs.
// They cover the wait columns UpdateState maintains.

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// waitDay is the day of the times in these tests.
var waitDay = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// waitAt is a time of day on waitDay, in UTC.
func waitAt(hh, mm, ss int) time.Time {
	return waitDay.Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute + time.Duration(ss)*time.Second)
}

func waitPtr(t time.Time) *time.Time { return &t }

// waitColumns reads wait_since and wait_notified_at of a session row, in UTC.
func waitColumns(t *testing.T, db *sql.DB, id uuid.UUID) (since, notified *time.Time) {
	t.Helper()
	var s, n sql.NullTime
	if err := db.QueryRow(`SELECT wait_since, wait_notified_at FROM loom_sessions WHERE id = $1`, id).Scan(&s, &n); err != nil {
		t.Fatalf("reading the wait columns: %v", err)
	}
	if s.Valid {
		since = waitPtr(s.Time.UTC())
	}
	if n.Valid {
		notified = waitPtr(n.Time.UTC())
	}
	return since, notified
}

func sameWaitTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

func showWaitTime(p *time.Time) string {
	if p == nil {
		return "null"
	}
	return p.Format("15:04:05.000")
}

// wantWait asserts both wait columns of the row; a nil want means null.
func wantWait(t *testing.T, db *sql.DB, id uuid.UUID, step string, wantSince, wantNotified *time.Time) {
	t.Helper()
	since, notified := waitColumns(t, db, id)
	if !sameWaitTime(since, wantSince) {
		t.Errorf("%s: wait_since = %s, want %s", step, showWaitTime(since), showWaitTime(wantSince))
	}
	if !sameWaitTime(notified, wantNotified) {
		t.Errorf("%s: wait_notified_at = %s, want %s", step, showWaitTime(notified), showWaitTime(wantNotified))
	}
}

func TestDB_UpdateState_WaitRule(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	id := seedLoomSession(t, db, w.I1)
	runSQL(t, db, `UPDATE loom_sessions SET synced_at = $2 WHERE id = $1`, id, waitAt(10, 0, 0))

	store := func(step string, st model.LoomSessionState, at time.Time) {
		t.Helper()
		if err := r.UpdateState(ctx, id, st, at); err != nil {
			t.Fatalf("%s: UpdateState: %v", step, err)
		}
	}
	needsYou := func(since *time.Time) model.LoomSessionState {
		return model.LoomSessionState{Status: "Prompting", Group: "needs_you", Verdict: "needs_you", Since: since}
	}

	// 1. The first wait starts at the floor: the previous synced_at, later than loom's old since.
	store("1", needsYou(waitPtr(waitAt(9, 0, 0))), waitAt(10, 0, 30))
	wantWait(t, db, id, "1 needs_you", waitPtr(waitAt(10, 0, 0)), nil)

	// 2. The same wait stored again keeps its start and the mark the check set.
	runSQL(t, db, `UPDATE loom_sessions SET wait_notified_at = $2 WHERE id = $1`, id, waitAt(10, 1, 0))
	store("2", needsYou(waitPtr(waitAt(9, 0, 0))), waitAt(10, 1, 30))
	wantWait(t, db, id, "2 needs_you again", waitPtr(waitAt(10, 0, 0)), waitPtr(waitAt(10, 1, 0)))

	// 3. Asking, then finished, with the same since, is one wait.
	store("3", model.LoomSessionState{Status: "Done", Group: "your_turn", Verdict: "done", Since: waitPtr(waitAt(9, 0, 0))}, waitAt(10, 1, 40))
	wantWait(t, db, id, "3 your_turn done", waitPtr(waitAt(10, 0, 0)), waitPtr(waitAt(10, 1, 0)))

	// 4. A later since on a session that still waits is a new wait: new start, mark cleared.
	store("4", needsYou(waitPtr(waitAt(10, 2, 0))), waitAt(10, 2, 10))
	wantWait(t, db, id, "4 later since", waitPtr(waitAt(10, 2, 0)), nil)

	// 5. Working is not waiting.
	runSQL(t, db, `UPDATE loom_sessions SET wait_notified_at = $2 WHERE id = $1`, id, waitAt(10, 2, 40))
	store("5", model.LoomSessionState{Status: "Running", Group: "working", Since: waitPtr(waitAt(10, 2, 30))}, waitAt(10, 3, 0))
	wantWait(t, db, id, "5 working", nil, nil)

	// 6. A wait with no since starts when it is stored.
	store("6", needsYou(nil), waitAt(10, 4, 0))
	wantWait(t, db, id, "6 no since", waitPtr(waitAt(10, 4, 0)), nil)

	// 7. The same again, no since: unchanged.
	store("7", needsYou(nil), waitAt(10, 4, 30))
	wantWait(t, db, id, "7 no since again", waitPtr(waitAt(10, 4, 0)), nil)

	// 8. Working, then a wait whose since is ahead of the clock: the start is loom's since, not
	// capped at this store.
	store("8a", model.LoomSessionState{Status: "Running", Group: "working"}, waitAt(10, 5, 0))
	wantWait(t, db, id, "8a working", nil, nil)
	store("8b", needsYou(waitPtr(waitAt(10, 6, 0))), waitAt(10, 5, 10))
	wantWait(t, db, id, "8b future since", waitPtr(waitAt(10, 6, 0)), nil)

	// The same since stored again is the same wait: nothing moves and the mark survives.
	runSQL(t, db, `UPDATE loom_sessions SET wait_notified_at = $2 WHERE id = $1`, id, waitAt(10, 5, 20))
	store("8c", needsYou(waitPtr(waitAt(10, 6, 0))), waitAt(10, 5, 40))
	wantWait(t, db, id, "8c same future since", waitPtr(waitAt(10, 6, 0)), waitPtr(waitAt(10, 5, 20)))
	store("8d", needsYou(waitPtr(waitAt(10, 6, 0))), waitAt(10, 6, 30))
	wantWait(t, db, id, "8d the clock has passed it", waitPtr(waitAt(10, 6, 0)), waitPtr(waitAt(10, 5, 20)))

	// 9. A your_turn with no verdict is not on the Feed.
	store("9", model.LoomSessionState{Status: "Idle", Group: "your_turn", Since: waitPtr(waitAt(10, 5, 15))}, waitAt(10, 5, 20))
	wantWait(t, db, id, "9 your_turn without verdict", nil, nil)
}

func TestDB_UpdateState_TwoCallersStoringTheSameChangeAgree(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	id := seedLoomSession(t, db, w.I1)
	runSQL(t, db, `UPDATE loom_sessions SET synced_at = $2 WHERE id = $1`, id, waitAt(10, 0, 0))

	st := model.LoomSessionState{Status: "Prompting", Group: "needs_you", Verdict: "needs_you", Since: waitPtr(waitAt(10, 0, 20))}
	if err := r.UpdateState(ctx, id, st, waitAt(10, 0, 30)); err != nil {
		t.Fatal(err)
	}
	wantWait(t, db, id, "first caller", waitPtr(waitAt(10, 0, 20)), nil)

	// The check claims the wait between the two stores.
	runSQL(t, db, `UPDATE loom_sessions SET wait_notified_at = $2 WHERE id = $1`, id, waitAt(10, 1, 25))

	if err := r.UpdateState(ctx, id, st, waitAt(10, 1, 30)); err != nil {
		t.Fatal(err)
	}
	wantWait(t, db, id, "second caller", waitPtr(waitAt(10, 0, 20)), waitPtr(waitAt(10, 1, 25)))
}

func TestDB_UpdateState_EndedRowLeftAlone(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	id := seedLoomSession(t, db, w.I1)
	if err := r.End(ctx, id, waitAt(10, 0, 0)); err != nil {
		t.Fatal(err)
	}

	st := model.LoomSessionState{Status: "Prompting", Group: "needs_you", Verdict: "needs_you", Since: waitPtr(waitAt(9, 0, 0))}
	if err := r.UpdateState(ctx, id, st, waitAt(10, 1, 0)); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := db.QueryRow(`SELECT status FROM loom_sessions WHERE id = $1`, id).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "running" {
		t.Errorf("an ended row's status = %q, want it unchanged (running)", status)
	}
	wantWait(t, db, id, "ended row", nil, nil)
}
