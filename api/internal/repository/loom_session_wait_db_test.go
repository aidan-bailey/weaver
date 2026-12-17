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

// loomSince is t as loom writes a since: RFC 3339, in UTC.
func loomSince(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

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
	needsYou := func(since string) model.LoomSessionState {
		return model.LoomSessionState{Status: "Prompting", Group: "needs_you", Verdict: "needs_you", Since: since}
	}

	// 1. The first wait starts at the floor: the previous synced_at, later than loom's old since.
	store("1", needsYou(loomSince(waitAt(9, 0, 0))), waitAt(10, 0, 30))
	wantWait(t, db, id, "1 needs_you", waitPtr(waitAt(10, 0, 0)), nil)
	// The same statement stores loom's since as loom wrote it.
	var statusSince sql.NullString
	if err := db.QueryRow(`SELECT status_since FROM loom_sessions WHERE id = $1`, id).Scan(&statusSince); err != nil {
		t.Fatalf("reading status_since: %v", err)
	}
	if want := "2026-01-01T09:00:00Z"; statusSince.String != want {
		t.Errorf("1: status_since = %q (valid %v), want %q", statusSince.String, statusSince.Valid, want)
	}

	// 2. The same wait stored again keeps its start and the mark the check set.
	runSQL(t, db, `UPDATE loom_sessions SET wait_notified_at = $2 WHERE id = $1`, id, waitAt(10, 1, 0))
	store("2", needsYou(loomSince(waitAt(9, 0, 0))), waitAt(10, 1, 30))
	wantWait(t, db, id, "2 needs_you again", waitPtr(waitAt(10, 0, 0)), waitPtr(waitAt(10, 1, 0)))

	// 3. Asking, then finished, with the same since, is one wait.
	store("3", model.LoomSessionState{Status: "Done", Group: "your_turn", Verdict: "done", Since: loomSince(waitAt(9, 0, 0))}, waitAt(10, 1, 40))
	wantWait(t, db, id, "3 your_turn done", waitPtr(waitAt(10, 0, 0)), waitPtr(waitAt(10, 1, 0)))

	// 4. A later since on a session that still waits is a new wait: new start, mark cleared.
	store("4", needsYou(loomSince(waitAt(10, 2, 0))), waitAt(10, 2, 10))
	wantWait(t, db, id, "4 later since", waitPtr(waitAt(10, 2, 0)), nil)

	// 5. Working is not waiting.
	runSQL(t, db, `UPDATE loom_sessions SET wait_notified_at = $2 WHERE id = $1`, id, waitAt(10, 2, 40))
	store("5", model.LoomSessionState{Status: "Running", Group: "working", Since: loomSince(waitAt(10, 2, 30))}, waitAt(10, 3, 0))
	wantWait(t, db, id, "5 working", nil, nil)

	// 6. A wait with no since starts when it is stored.
	store("6", needsYou(""), waitAt(10, 4, 0))
	wantWait(t, db, id, "6 no since", waitPtr(waitAt(10, 4, 0)), nil)

	// 7. The same again, no since: unchanged.
	store("7", needsYou(""), waitAt(10, 4, 30))
	wantWait(t, db, id, "7 no since again", waitPtr(waitAt(10, 4, 0)), nil)

	// 8. Working, then a wait whose since is ahead of the clock: the start is loom's since, not
	// capped at this store.
	store("8a", model.LoomSessionState{Status: "Running", Group: "working"}, waitAt(10, 5, 0))
	wantWait(t, db, id, "8a working", nil, nil)
	store("8b", needsYou(loomSince(waitAt(10, 6, 0))), waitAt(10, 5, 10))
	wantWait(t, db, id, "8b future since", waitPtr(waitAt(10, 6, 0)), nil)

	// The same since stored again is the same wait: nothing moves and the mark survives.
	runSQL(t, db, `UPDATE loom_sessions SET wait_notified_at = $2 WHERE id = $1`, id, waitAt(10, 5, 20))
	store("8c", needsYou(loomSince(waitAt(10, 6, 0))), waitAt(10, 5, 40))
	wantWait(t, db, id, "8c same future since", waitPtr(waitAt(10, 6, 0)), waitPtr(waitAt(10, 5, 20)))
	store("8d", needsYou(loomSince(waitAt(10, 6, 0))), waitAt(10, 6, 30))
	wantWait(t, db, id, "8d the clock has passed it", waitPtr(waitAt(10, 6, 0)), waitPtr(waitAt(10, 5, 20)))

	// 9. A your_turn with no verdict is not on the Feed.
	store("9", model.LoomSessionState{Status: "Idle", Group: "your_turn", Since: loomSince(waitAt(10, 5, 15))}, waitAt(10, 5, 20))
	wantWait(t, db, id, "9 your_turn without verdict", nil, nil)
}

func TestDB_UpdateState_TwoCallersStoringTheSameChangeAgree(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	id := seedLoomSession(t, db, w.I1)
	runSQL(t, db, `UPDATE loom_sessions SET synced_at = $2 WHERE id = $1`, id, waitAt(10, 0, 0))

	st := model.LoomSessionState{Status: "Prompting", Group: "needs_you", Verdict: "needs_you", Since: loomSince(waitAt(10, 0, 20))}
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

// A loom read that failed moves synced_at, and the floor of a new wait is the previous synced_at,
// so a wait found after an outage starts at the last failed read, not at loom's older since.
func TestDB_UpdateState_FailedReadsMoveTheFloor(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	id := seedLoomSession(t, db, w.I1)
	runSQL(t, db, `UPDATE loom_sessions SET synced_at = $2 WHERE id = $1`, id, waitAt(10, 0, 0))

	if err := r.SetSyncError(ctx, id, "loom_unreachable", waitAt(10, 10, 0)); err != nil {
		t.Fatalf("SetSyncError: %v", err)
	}
	wantWait(t, db, id, "after the failed read", nil, nil)

	st := model.LoomSessionState{Status: "Prompting", Group: "needs_you", Verdict: "needs_you", Since: loomSince(waitAt(10, 1, 0))}
	if err := r.UpdateState(ctx, id, st, waitAt(10, 10, 30)); err != nil {
		t.Fatalf("UpdateState: %v", err)
	}
	wantWait(t, db, id, "a wait found after the outage", waitPtr(waitAt(10, 10, 0)), nil)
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

	st := model.LoomSessionState{Status: "Prompting", Group: "needs_you", Verdict: "needs_you", Since: loomSince(waitAt(9, 0, 0))}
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

// claimWorld is a session waiting on the world's user, who is the item's assignee and a member
// of its project, put in needs_you through UpdateState so that wait_since is known.
type claimWorld struct {
	labelWorld
	db      *sql.DB
	repo    *LoomSessionRepository
	session uuid.UUID
	since   time.Time
}

func seedClaimWorld(t *testing.T) claimWorld {
	t.Helper()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	runSQL(t, db, `UPDATE work_items SET assignee_id = $2, title = 'A title' WHERE id = $1`, w.I1, w.User)
	runSQL(t, db, `INSERT INTO project_members (id, project_id, user_id, role) VALUES (gen_random_uuid(), $1, $2, 'member')`, w.P1, w.User)
	c := claimWorld{labelWorld: w, db: db, repo: NewLoomSessionRepository(db), session: seedLoomSession(t, db, w.I1), since: waitAt(10, 0, 0)}
	runSQL(t, db, `UPDATE loom_sessions SET synced_at = $2 WHERE id = $1`, c.session, c.since)
	c.store(t, model.LoomSessionState{Status: "Prompting", Group: "needs_you", Verdict: "needs_you", WaitReason: "Which database?"}, c.since)
	wantWait(t, db, c.session, "seed", &c.since, nil)
	return c
}

func (c claimWorld) store(t *testing.T, st model.LoomSessionState, at time.Time) {
	t.Helper()
	if err := c.repo.UpdateState(context.Background(), c.session, st, at); err != nil {
		t.Fatalf("UpdateState: %v", err)
	}
}

func (c claimWorld) claim(t *testing.T, startedBy, now time.Time) []model.DueSessionWait {
	t.Helper()
	got, err := c.repo.ClaimDueWaits(context.Background(), startedBy, now)
	if err != nil {
		t.Fatalf("ClaimDueWaits: %v", err)
	}
	return got
}

func TestDB_ClaimDueWaits_OnceEach(t *testing.T) {
	c := seedClaimWorld(t)
	now := waitAt(10, 1, 5)

	if got := c.claim(t, c.since.Add(-time.Second), now); len(got) != 0 {
		t.Fatalf("a wait younger than the delay was claimed: %+v", got)
	}
	wantWait(t, c.db, c.session, "after an early claim", &c.since, nil)

	got := c.claim(t, c.since, now)
	if len(got) != 1 {
		t.Fatalf("claimed %d waits, want 1: %+v", len(got), got)
	}
	want := model.DueSessionWait{
		SessionID: c.session, UserID: c.User, Namespace: "n1", ProjectKey: "P1", ItemNumber: 1, ItemTitle: "A title",
		Group: "needs_you", WaitReason: "Which database?", WaitSince: c.since,
	}
	if !got[0].WaitSince.Equal(want.WaitSince) {
		t.Errorf("WaitSince = %s, want %s", got[0].WaitSince, want.WaitSince)
	}
	got[0].WaitSince = want.WaitSince
	if got[0] != want {
		t.Errorf("claimed %+v, want %+v", got[0], want)
	}
	wantWait(t, c.db, c.session, "after the claim", &c.since, &now)

	if again := c.claim(t, c.since, now.Add(time.Minute)); len(again) != 0 {
		t.Errorf("the same wait was claimed twice: %+v", again)
	}
}

func TestDB_ClaimDueWaits_AnsweredInsideTheMinute(t *testing.T) {
	c := seedClaimWorld(t)
	c.store(t, model.LoomSessionState{Status: "Running", Group: "working"}, c.since.Add(30*time.Second))
	if got := c.claim(t, c.since.Add(time.Hour), c.since.Add(2*time.Hour)); len(got) != 0 {
		t.Errorf("a session that went back to work was claimed: %+v", got)
	}
}

func TestDB_ClaimDueWaits_OnlyWhatTheFeedShows(t *testing.T) {
	cases := []struct {
		name  string
		spoil string
		args  func(c claimWorld) []any
	}{
		{"no assignee", `UPDATE work_items SET assignee_id = NULL WHERE id = $1`, func(c claimWorld) []any { return []any{c.I1} }},
		{"the assignee not a member", `DELETE FROM project_members WHERE project_id = $1 AND user_id = $2`, func(c claimWorld) []any { return []any{c.P1, c.User} }},
		{"the assignee inactive", `UPDATE users SET is_active = false WHERE id = $1`, func(c claimWorld) []any { return []any{c.User} }},
		{"the item deleted", `UPDATE work_items SET deleted_at = now() WHERE id = $1`, func(c claimWorld) []any { return []any{c.I1} }},
		{"the project deleted", `UPDATE projects SET deleted_at = now() WHERE id = $1`, func(c claimWorld) []any { return []any{c.P1} }},
		{"a close requested", `UPDATE loom_sessions SET close_requested_at = now() WHERE id = $1`, func(c claimWorld) []any { return []any{c.session} }},
		{"the row ended", `UPDATE loom_sessions SET ended_at = now() WHERE id = $1`, func(c claimWorld) []any { return []any{c.session} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := seedClaimWorld(t)
			runSQL(t, c.db, tc.spoil, tc.args(c)...)
			if got := c.claim(t, c.since.Add(time.Hour), c.since.Add(2*time.Hour)); len(got) != 0 {
				t.Errorf("claimed a wait the Feed does not show: %+v", got)
			}
			wantWait(t, c.db, c.session, "unclaimed", &c.since, nil)
		})
	}
}

// The Feed lists a wait only for an assignee who is a non-customer member of the project.
func TestDB_ClaimDueWaits_CustomerRoleIsNotClaimed(t *testing.T) {
	c := seedClaimWorld(t)
	now := c.since.Add(time.Hour)
	runSQL(t, c.db, `UPDATE project_members SET role = 'customer' WHERE project_id = $1 AND user_id = $2`, c.P1, c.User)
	if got := c.claim(t, now.Add(-time.Minute), now); len(got) != 0 {
		t.Fatalf("a wait of a customer-role assignee was claimed: %+v", got)
	}
	wantWait(t, c.db, c.session, "customer", &c.since, nil)

	runSQL(t, c.db, `UPDATE project_members SET role = 'member' WHERE project_id = $1 AND user_id = $2`, c.P1, c.User)
	got := c.claim(t, now.Add(-time.Minute), now.Add(time.Second))
	if len(got) != 1 || got[0].UserID != c.User {
		t.Errorf("after the role became member, claimed %+v, want the one wait for the user", got)
	}
}

func TestDB_ClaimDueWaits_AssignedLater(t *testing.T) {
	c := seedClaimWorld(t)
	runSQL(t, c.db, `UPDATE work_items SET assignee_id = NULL WHERE id = $1`, c.I1)
	now := c.since.Add(time.Hour)
	if got := c.claim(t, now.Add(-time.Minute), now); len(got) != 0 {
		t.Fatalf("an unassigned wait was claimed: %+v", got)
	}
	runSQL(t, c.db, `UPDATE work_items SET assignee_id = $2 WHERE id = $1`, c.I1, c.User)
	got := c.claim(t, now.Add(-time.Minute), now.Add(time.Second))
	if len(got) != 1 || got[0].UserID != c.User {
		t.Errorf("after assigning, claimed %+v, want the one wait for the user", got)
	}
}

func TestDB_ClaimDueWaits_NewWaitAfterAClaim(t *testing.T) {
	c := seedClaimWorld(t)
	if got := c.claim(t, c.since, c.since.Add(time.Minute)); len(got) != 1 {
		t.Fatalf("first claim: %d waits, want 1", len(got))
	}
	// A new wait: loom's later since, a different reason.
	later := waitAt(10, 5, 0)
	c.store(t, model.LoomSessionState{Status: "Prompting", Group: "needs_you", Verdict: "needs_you", WaitReason: "Which port?", Since: loomSince(later)}, waitAt(10, 5, 10))
	wantWait(t, c.db, c.session, "new wait", &later, nil)

	if got := c.claim(t, later.Add(-time.Second), waitAt(10, 5, 30)); len(got) != 0 {
		t.Errorf("the new wait was claimed before its minute: %+v", got)
	}
	got := c.claim(t, later, waitAt(10, 6, 5))
	if len(got) != 1 || got[0].WaitReason != "Which port?" || !got[0].WaitSince.Equal(later) {
		t.Errorf("a minute after the new wait, claimed %+v", got)
	}
}
