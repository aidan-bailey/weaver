package repository

// The tests in this file need Postgres: they are TestDB_* tests, which
// `go test` skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs.

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// seedLoomSession inserts an active session row for item and returns its id.
func seedLoomSession(t *testing.T, db *sql.DB, item uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := db.QueryRow(`INSERT INTO loom_sessions (id, work_item_id, loom_workspace, title, status)
		VALUES (gen_random_uuid(), $1, 'ws', 't', 'running') RETURNING id`, item).Scan(&id); err != nil {
		t.Fatalf("seeding loom session: %v", err)
	}
	return id
}

func newQueuedStart(w labelWorld, item, after uuid.UUID, prompt string) *model.AgentQueuedStart {
	return &model.AgentQueuedStart{
		ID: uuid.New(), WorkItemID: item, AfterSessionID: &after, Prompt: prompt, PostOutput: true,
		ActionType: "start_session", ActionPosition: 1, ActionNumber: 2,
		FromStatus: "todo", ToStatus: "doing", FromName: "To do", ToName: "Doing", RequestedBy: w.User,
	}
}

func TestDB_AgentQueuedStart_UpsertReplaces(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	s := seedLoomSession(t, db, w.I1)

	a, b, c := newQueuedStart(w, w.I1, s, "A"), newQueuedStart(w, w.I1, s, "B"), newQueuedStart(w, w.I1, s, "C")
	for _, q := range []*model.AgentQueuedStart{a, b} {
		if err := r.Upsert(ctx, q); err != nil {
			t.Fatalf("Upsert %s: %v", q.Prompt, err)
		}
	}
	got, err := r.GetForItem(ctx, w.I1)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != b.ID || got.Prompt != "B" || got.State != model.AgentQueuedStartQueued || !got.PostOutput {
		t.Fatalf("row after replace = %+v, want B queued", got)
	}
	if got.FromName != "To do" || got.ActionNumber != 2 || got.RequestedBy != w.User {
		t.Errorf("snapshot columns lost: %+v", got)
	}

	if _, err := r.Fail(ctx, b.ID, "some_key", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, _ = r.GetForItem(ctx, w.I1); got.State != model.AgentQueuedStartFailed || got.Error == nil || *got.Error != "some_key" || got.FailedAt == nil {
		t.Fatalf("after Fail = %+v", got)
	}
	if err := r.Upsert(ctx, c); err != nil {
		t.Fatal(err)
	}
	got, _ = r.GetForItem(ctx, w.I1)
	if got.ID != c.ID || got.Prompt != "C" || got.State != model.AgentQueuedStartQueued || got.Error != nil || got.FailedAt != nil {
		t.Fatalf("row after upsert over failed = %+v, want C queued with no error", got)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM agent_session_queued_starts`).Scan(&n); err != nil || n != 1 {
		t.Errorf("rows = %d, %v; want 1", n, err)
	}
}

// Fail stores the error key's params with it, and the next move's Upsert clears
// them with the error.
func TestDB_AgentQueuedStart_FailStoresParamsAndUpsertClearsThem(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	s := seedLoomSession(t, db, w.I1)

	a := newQueuedStart(w, w.I1, s, "A")
	if err := r.Upsert(ctx, a); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.Fail(ctx, a.ID, "loom_rejected", map[string]string{"message": "no such workspace"}, time.Now()); err != nil || !ok {
		t.Fatalf("Fail = %v, %v; want true", ok, err)
	}
	got, err := r.GetForItem(ctx, w.I1)
	if err != nil {
		t.Fatal(err)
	}
	if got.ErrorParams["message"] != "no such workspace" || len(got.ErrorParams) != 1 {
		t.Fatalf("params after Fail = %v, want the message", got.ErrorParams)
	}

	if err := r.Upsert(ctx, newQueuedStart(w, w.I1, s, "B")); err != nil {
		t.Fatal(err)
	}
	if got, err = r.GetForItem(ctx, w.I1); err != nil || got.Error != nil || got.ErrorParams != nil {
		t.Fatalf("row after Upsert = %+v, %v; want no error and no params", got, err)
	}

	// A key without params stores none.
	if _, err := r.Fail(ctx, got.ID, "agent_not_assignee", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	var stored sql.NullString
	if err := db.QueryRow(`SELECT error_params::text FROM agent_session_queued_starts WHERE work_item_id = $1`, w.I1).Scan(&stored); err != nil || stored.Valid {
		t.Fatalf("error_params = %v, %v; want NULL", stored, err)
	}
}

func TestDB_AgentQueuedStart_UpsertRefusesStarting(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	s := seedLoomSession(t, db, w.I1)

	a := newQueuedStart(w, w.I1, s, "A")
	if err := r.Upsert(ctx, a); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.Claim(ctx, a.ID, time.Now()); err != nil || !ok {
		t.Fatalf("Claim = %v, %v", ok, err)
	}
	err := r.Upsert(ctx, newQueuedStart(w, w.I1, s, "B"))
	if !errors.Is(err, model.ErrConflict) {
		t.Fatalf("Upsert over starting = %v, want ErrConflict", err)
	}
	got, err := r.GetForItem(ctx, w.I1)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != a.ID || got.State != model.AgentQueuedStartStarting || got.Prompt != "A" {
		t.Errorf("row changed: %+v", got)
	}
}

func TestDB_AgentQueuedStart_ClaimOnce(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	a := newQueuedStart(w, w.I1, seedLoomSession(t, db, w.I1), "A")
	if err := r.Upsert(ctx, a); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.Claim(ctx, a.ID, time.Now()); err != nil || !ok {
		t.Fatalf("first Claim = %v, %v; want true", ok, err)
	}
	if ok, err := r.Claim(ctx, a.ID, time.Now()); err != nil || ok {
		t.Fatalf("second Claim = %v, %v; want false", ok, err)
	}
}

func TestDB_AgentQueuedStart_CancelOnlyQueued(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	s := seedLoomSession(t, db, w.I1)
	a := newQueuedStart(w, w.I1, s, "A")
	if err := r.Upsert(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Fail(ctx, a.ID, "k", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := r.CancelQueued(ctx, w.I1); err != nil {
		t.Fatal(err)
	}
	if got, err := r.GetForItem(ctx, w.I1); err != nil || got.State != model.AgentQueuedStartFailed {
		t.Fatalf("failed row after CancelQueued = %+v, %v; want kept", got, err)
	}

	if err := r.Upsert(ctx, newQueuedStart(w, w.I1, s, "B")); err != nil {
		t.Fatal(err)
	}
	if err := r.CancelQueued(ctx, w.I1); err != nil {
		t.Fatal(err)
	}
	if _, err := r.GetForItem(ctx, w.I1); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("GetForItem after cancelling a queued row = %v, want ErrNotFound", err)
	}
}

func TestDB_AgentQueuedStart_ListDue(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	now := time.Now().UTC()

	items := []uuid.UUID{w.I1, w.I2, w.I3, w.I4}
	qs := make([]*model.AgentQueuedStart, len(items))
	for i, item := range items {
		qs[i] = newQueuedStart(w, item, seedLoomSession(t, db, item), "p")
		if err := r.Upsert(ctx, qs[i]); err != nil {
			t.Fatal(err)
		}
	}
	// qs[0] queued (oldest), qs[1] starting 10 min ago, qs[2] starting now, qs[3] failed.
	set := func(q *model.AgentQueuedStart, state string, created, updated time.Time) {
		t.Helper()
		if _, err := db.Exec(`UPDATE agent_session_queued_starts SET state = $2, created_at = $3, updated_at = $4 WHERE id = $1`,
			q.ID, state, created, updated); err != nil {
			t.Fatal(err)
		}
	}
	set(qs[0], "queued", now.Add(-30*time.Minute), now.Add(-30*time.Minute))
	set(qs[1], "starting", now.Add(-20*time.Minute), now.Add(-10*time.Minute))
	set(qs[2], "starting", now.Add(-15*time.Minute), now)
	set(qs[3], "failed", now.Add(-40*time.Minute), now.Add(-40*time.Minute))

	got, err := r.ListDue(ctx, now, now.Add(-5*time.Minute), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != qs[0].ID || got[1].ID != qs[1].ID {
		t.Fatalf("ListDue = %+v, want the queued row then the stale starting one", got)
	}
	if got, _ = r.ListDue(ctx, now, now.Add(-5*time.Minute), 1); len(got) != 1 {
		t.Errorf("ListDue limit 1 returned %d rows", len(got))
	}
}

func TestDB_FailClose_FailsQueuedStart(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	starts := NewAgentQueuedStartRepository(db)
	sessions := NewLoomSessionRepository(db)
	ctx := context.Background()

	closing := seedLoomSession(t, db, w.I1)
	if _, err := db.Exec(`UPDATE loom_sessions SET close_requested_at = now(), close_step = 'archiving' WHERE id = $1`, closing); err != nil {
		t.Fatal(err)
	}
	waiting := newQueuedStart(w, w.I1, closing, "waiting")
	if err := starts.Upsert(ctx, waiting); err != nil {
		t.Fatal(err)
	}
	// A failed start on another item's session stays as it is.
	other := seedLoomSession(t, db, w.I2)
	otherStart := newQueuedStart(w, w.I2, other, "other")
	if err := starts.Upsert(ctx, otherStart); err != nil {
		t.Fatal(err)
	}
	failedAt := time.Now().Add(-time.Hour)
	if _, err := starts.Fail(ctx, otherStart.ID, "earlier_key", nil, failedAt); err != nil {
		t.Fatal(err)
	}

	at := time.Now()
	if err := sessions.FailClose(ctx, closing, "archive_failed", at); err != nil {
		t.Fatal(err)
	}

	var requested sql.NullTime
	var step, closeErr sql.NullString
	if err := db.QueryRow(`SELECT close_requested_at, close_step, close_error FROM loom_sessions WHERE id = $1`, closing).
		Scan(&requested, &step, &closeErr); err != nil {
		t.Fatal(err)
	}
	if requested.Valid || step.String != model.LoomCloseStepFailed || closeErr.String != "archive_failed" {
		t.Errorf("session after FailClose: requested=%v step=%q error=%q", requested, step.String, closeErr.String)
	}
	got, err := starts.GetForItem(ctx, w.I1)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.AgentQueuedStartFailed || got.Error == nil || *got.Error != "queued_start_close_failed" ||
		got.FailedAt == nil || got.FailedAt.Sub(at).Abs() > time.Second {
		t.Errorf("waiting start after FailClose = %+v", got)
	}
	untouched, err := starts.GetForItem(ctx, w.I2)
	if err != nil {
		t.Fatal(err)
	}
	if untouched.Error == nil || *untouched.Error != "earlier_key" || untouched.FailedAt == nil || untouched.FailedAt.Sub(failedAt).Abs() > time.Second {
		t.Errorf("other item's failed start changed: %+v", untouched)
	}
}

// A failed close fails only the start waiting on that session: another item's
// queued start, waiting on its own closing session, stays queued.
func TestDB_FailClose_LeavesAnotherSessionsStartQueued(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	starts := NewAgentQueuedStartRepository(db)
	sessions := NewLoomSessionRepository(db)
	ctx := context.Background()

	closing := func(item uuid.UUID) uuid.UUID {
		t.Helper()
		id := seedLoomSession(t, db, item)
		if _, err := db.Exec(`UPDATE loom_sessions SET close_requested_at = now(), close_step = 'archiving' WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	first, second := closing(w.I1), closing(w.I2)
	for _, q := range []*model.AgentQueuedStart{newQueuedStart(w, w.I1, first, "first"), newQueuedStart(w, w.I2, second, "second")} {
		if err := starts.Upsert(ctx, q); err != nil {
			t.Fatal(err)
		}
	}

	if err := sessions.FailClose(ctx, first, "archive_failed", time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, err := starts.GetForItem(ctx, w.I1); err != nil || got.State != model.AgentQueuedStartFailed {
		t.Fatalf("the start waiting on the failed close = %+v, %v; want failed", got, err)
	}
	got, err := starts.GetForItem(ctx, w.I2)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.AgentQueuedStartQueued || got.Error != nil || got.FailedAt != nil {
		t.Errorf("the start waiting on another session = %+v, want it still queued", got)
	}
}

// A second Fail leaves the first reason and its time: it reports false and
// changes nothing.
func TestDB_AgentQueuedStart_FailKeepsFirstReason(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	q := newQueuedStart(w, w.I1, seedLoomSession(t, db, w.I1), "A")
	if err := r.Upsert(ctx, q); err != nil {
		t.Fatal(err)
	}
	first := time.Now().UTC().Add(-time.Hour)
	if ok, err := r.Fail(ctx, q.ID, "a", map[string]string{"count": "2"}, first); err != nil || !ok {
		t.Fatalf("first Fail = %v, %v; want true", ok, err)
	}
	if ok, err := r.Fail(ctx, q.ID, "b", map[string]string{"max": "9"}, time.Now()); err != nil || ok {
		t.Fatalf("second Fail = %v, %v; want false", ok, err)
	}
	got, err := r.GetForItem(ctx, w.I1)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.AgentQueuedStartFailed || got.Error == nil || *got.Error != "a" ||
		got.ErrorParams["count"] != "2" || len(got.ErrorParams) != 1 ||
		got.FailedAt == nil || got.FailedAt.Sub(first).Abs() > time.Millisecond {
		t.Errorf("after a second Fail = %+v, want the first reason, its params and its time", got)
	}
}

// Delete removes the row and reports it; a second Delete finds none.
func TestDB_AgentQueuedStart_Delete(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	q := newQueuedStart(w, w.I1, seedLoomSession(t, db, w.I1), "A")
	if err := r.Upsert(ctx, q); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.Delete(ctx, q.ID); err != nil || !ok {
		t.Fatalf("Delete = %v, %v; want true", ok, err)
	}
	if _, err := r.GetForItem(ctx, w.I1); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("GetForItem after Delete = %v, want ErrNotFound", err)
	}
	if ok, err := r.Delete(ctx, q.ID); err != nil || ok {
		t.Fatalf("second Delete = %v, %v; want false", ok, err)
	}
}

// The home-repository switch survives the upsert, a replace and both reads.
func TestDB_AgentQueuedStart_KeepsAllowHomeRepo(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	s := seedLoomSession(t, db, w.I1)

	on := newQueuedStart(w, w.I1, s, "on")
	on.AllowHomeRepo = true
	if err := r.Upsert(ctx, on); err != nil {
		t.Fatal(err)
	}
	got, err := r.GetForItem(ctx, w.I1)
	if err != nil || !got.AllowHomeRepo {
		t.Fatalf("GetForItem = %+v, %v; want AllowHomeRepo", got, err)
	}
	due, err := r.ListDue(ctx, time.Now(), time.Now().Add(time.Hour), 10)
	if err != nil || len(due) != 1 || !due[0].AllowHomeRepo {
		t.Fatalf("ListDue = %+v, %v; want one row with AllowHomeRepo", due, err)
	}

	if err := r.Upsert(ctx, newQueuedStart(w, w.I1, s, "off")); err != nil {
		t.Fatal(err)
	}
	if got, err = r.GetForItem(ctx, w.I1); err != nil || got.AllowHomeRepo {
		t.Fatalf("after replace = %+v, %v; want AllowHomeRepo false", got, err)
	}
}

// A start with no anchor session and a ready wait round-trips; an empty WaitFor
// reads back closed, and the retry columns come from the row given.
func TestDB_AgentQueuedStart_NullAnchorAndWaitFor(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()

	next, until := time.Now().Add(time.Minute).UTC().Truncate(time.Microsecond), time.Now().Add(time.Hour).UTC().Truncate(time.Microsecond)
	errKey := "loom_unreachable"
	ready := newQueuedStart(w, w.I1, uuid.Nil, "ready")
	ready.AfterSessionID, ready.WaitFor = nil, model.AgentQueuedStartWaitReady
	ready.Attempts, ready.NextAttemptAt, ready.RetryUntil, ready.RetryError = 3, &next, &until, &errKey
	if err := r.Upsert(ctx, ready); err != nil {
		t.Fatal(err)
	}
	got, err := r.GetForItem(ctx, w.I1)
	if err != nil {
		t.Fatal(err)
	}
	if got.AfterSessionID != nil || got.WaitFor != model.AgentQueuedStartWaitReady || got.Attempts != 3 ||
		got.NextAttemptAt == nil || !got.NextAttemptAt.Equal(next) || got.RetryUntil == nil || !got.RetryUntil.Equal(until) ||
		got.RetryError == nil || *got.RetryError != errKey {
		t.Fatalf("ready row = %+v, want nil anchor, ready, and the retry columns", got)
	}

	closed := newQueuedStart(w, w.I2, seedLoomSession(t, db, w.I2), "closed")
	if err := r.Upsert(ctx, closed); err != nil {
		t.Fatal(err)
	}
	if closed.WaitFor != model.AgentQueuedStartWaitClosed {
		t.Errorf("Upsert left WaitFor %q on the row given, want closed", closed.WaitFor)
	}
	got, err = r.GetForItem(ctx, w.I2)
	if err != nil {
		t.Fatal(err)
	}
	if got.WaitFor != model.AgentQueuedStartWaitClosed || got.AfterSessionID == nil || got.Attempts != 0 ||
		got.NextAttemptAt != nil || got.RetryUntil != nil || got.RetryError != nil {
		t.Errorf("closed row = %+v, want closed, anchored, no retry state", got)
	}
}

func TestDB_AgentQueuedStart_DeletingTheSessionKeepsTheStart(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	s := seedLoomSession(t, db, w.I1)
	if err := r.Upsert(ctx, newQueuedStart(w, w.I1, s, "A")); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM loom_sessions WHERE id = $1`, s); err != nil {
		t.Fatal(err)
	}
	got, err := r.GetForItem(ctx, w.I1)
	if err != nil {
		t.Fatalf("GetForItem after the session was deleted = %v, want the start kept", err)
	}
	if got.AfterSessionID != nil {
		t.Errorf("AfterSessionID = %v, want nil", got.AfterSessionID)
	}
}

func TestDB_AgentQueuedStart_ListDueSkipsFutureAttempts(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	now := time.Now().UTC()

	items := []uuid.UUID{w.I1, w.I2, w.I3}
	offsets := []*time.Duration{ptrDuration(time.Minute), ptrDuration(-time.Second), nil}
	want := map[uuid.UUID]bool{}
	for i, item := range items {
		q := newQueuedStart(w, item, seedLoomSession(t, db, item), "p")
		if offsets[i] != nil {
			at := now.Add(*offsets[i])
			q.NextAttemptAt = &at
		}
		if err := r.Upsert(ctx, q); err != nil {
			t.Fatal(err)
		}
		want[q.ID] = offsets[i] == nil || *offsets[i] < 0
	}
	got, err := r.ListDue(ctx, now, now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[uuid.UUID]bool{}
	for _, q := range got {
		seen[q.ID] = true
	}
	for id, due := range want {
		if seen[id] != due {
			t.Errorf("row %s listed = %v, want %v", id, seen[id], due)
		}
	}
}

func ptrDuration(d time.Duration) *time.Duration { return &d }

func TestDB_AgentQueuedStart_Retry(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	q := newQueuedStart(w, w.I1, seedLoomSession(t, db, w.I1), "A")
	if err := r.Upsert(ctx, q); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if ok, err := r.Claim(ctx, q.ID, now); err != nil || !ok {
		t.Fatalf("Claim = %v, %v", ok, err)
	}

	next1, until1 := now.Add(15*time.Second), now.Add(time.Hour)
	if err := r.Retry(ctx, q.ID, "loom_unreachable", next1, until1, now); err != nil {
		t.Fatal(err)
	}
	got, _ := r.GetForItem(ctx, w.I1)
	if got.State != model.AgentQueuedStartQueued || got.Attempts != 1 || got.NextAttemptAt == nil || !got.NextAttemptAt.Equal(next1) ||
		got.RetryUntil == nil || !got.RetryUntil.Equal(until1) || got.RetryError == nil || *got.RetryError != "loom_unreachable" {
		t.Fatalf("after the first Retry = %+v", got)
	}

	next2 := now.Add(45 * time.Second)
	if err := r.Retry(ctx, q.ID, "loom_unreachable", next2, until1.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	got, _ = r.GetForItem(ctx, w.I1)
	if got.Attempts != 2 || !got.NextAttemptAt.Equal(next2) || !got.RetryUntil.Equal(until1) {
		t.Fatalf("after the second Retry = attempts %d next %v until %v; want 2, %v, the first give-up %v",
			got.Attempts, got.NextAttemptAt, got.RetryUntil, next2, until1)
	}

	if _, err := r.Fail(ctx, q.ID, "k", nil, now); err != nil {
		t.Fatal(err)
	}
	if err := r.Retry(ctx, q.ID, "loom_unreachable", next1, until1, now); err != nil {
		t.Fatal(err)
	}
	if got, _ = r.GetForItem(ctx, w.I1); got.State != model.AgentQueuedStartFailed || got.Attempts != 2 {
		t.Errorf("a failed row after Retry = %+v, want untouched", got)
	}
}

func TestDB_AgentQueuedStart_Release(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	q := newQueuedStart(w, w.I1, seedLoomSession(t, db, w.I1), "A")
	if err := r.Upsert(ctx, q); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := r.Retry(ctx, q.ID, "loom_unreachable", now, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.Claim(ctx, q.ID, now); err != nil || !ok {
		t.Fatalf("Claim = %v, %v", ok, err)
	}
	if err := r.Release(ctx, q.ID, now); err != nil {
		t.Fatal(err)
	}
	got, _ := r.GetForItem(ctx, w.I1)
	if got.State != model.AgentQueuedStartQueued || got.Attempts != 1 || got.RetryError == nil || got.RetryUntil == nil {
		t.Fatalf("after Release = %+v, want queued with the retry state kept", got)
	}

	if _, err := r.Fail(ctx, q.ID, "k", nil, now); err != nil {
		t.Fatal(err)
	}
	if err := r.Release(ctx, q.ID, now); err != nil {
		t.Fatal(err)
	}
	if got, _ = r.GetForItem(ctx, w.I1); got.State != model.AgentQueuedStartFailed {
		t.Errorf("a failed row after Release = %+v, want untouched", got)
	}
}

// ReleaseRead puts a starting row back to queued with a set retry reason
// blanked to the empty string and an unset one left NULL, the rest of the
// retry state kept; a row not starting is left alone.
func TestDB_AgentQueuedStart_ReleaseRead(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	s := seedLoomSession(t, db, w.I1)
	now := time.Now().UTC()

	q := newQueuedStart(w, w.I1, s, "A")
	if err := r.Upsert(ctx, q); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.Claim(ctx, q.ID, now); err != nil || !ok {
		t.Fatalf("Claim = %v, %v", ok, err)
	}
	if err := r.ReleaseRead(ctx, q.ID, now); err != nil {
		t.Fatal(err)
	}
	got, _ := r.GetForItem(ctx, w.I1)
	if got.State != model.AgentQueuedStartQueued || got.RetryError != nil {
		t.Fatalf("after ReleaseRead with no reason = %+v, want queued with a NULL reason", got)
	}

	if err := r.Retry(ctx, q.ID, "loom_unreachable", now, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.Claim(ctx, q.ID, now); err != nil || !ok {
		t.Fatalf("Claim = %v, %v", ok, err)
	}
	if err := r.ReleaseRead(ctx, q.ID, now); err != nil {
		t.Fatal(err)
	}
	got, _ = r.GetForItem(ctx, w.I1)
	if got.State != model.AgentQueuedStartQueued || got.RetryError == nil || *got.RetryError != "" ||
		got.Attempts != 1 || got.RetryUntil == nil {
		t.Fatalf("after ReleaseRead = %+v, want queued with a blank reason and the retry state kept", got)
	}

	// A queued row (not starting) keeps its reason.
	if err := r.Retry(ctx, q.ID, "loom_unreachable", now, now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	if err := r.ReleaseRead(ctx, q.ID, now); err != nil {
		t.Fatal(err)
	}
	if got, _ = r.GetForItem(ctx, w.I1); got.RetryError == nil || *got.RetryError != "loom_unreachable" {
		t.Errorf("a queued row after ReleaseRead = %+v, want untouched", got)
	}
}

// A failed close fails a start waiting on the session to close, and leaves one
// waiting only for loom to be ready queued.
func TestDB_FailClose_LeavesAReadyStartQueued(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	starts := NewAgentQueuedStartRepository(db)
	sessions := NewLoomSessionRepository(db)
	ctx := context.Background()

	for _, item := range []uuid.UUID{w.I1, w.I2} {
		closing := seedLoomSession(t, db, item)
		if _, err := db.Exec(`UPDATE loom_sessions SET close_requested_at = now(), close_step = 'archiving' WHERE id = $1`, closing); err != nil {
			t.Fatal(err)
		}
		q := newQueuedStart(w, item, closing, "p")
		if item == w.I2 {
			q.WaitFor = model.AgentQueuedStartWaitReady
		}
		if err := starts.Upsert(ctx, q); err != nil {
			t.Fatal(err)
		}
		if err := sessions.FailClose(ctx, closing, "archive_failed", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := starts.GetForItem(ctx, w.I1); got.State != model.AgentQueuedStartFailed {
		t.Errorf("closed-wait start after FailClose = %+v, want failed", got)
	}
	if got, _ := starts.GetForItem(ctx, w.I2); got.State != model.AgentQueuedStartQueued || got.Error != nil {
		t.Errorf("ready-wait start after FailClose = %+v, want queued", got)
	}
}

func TestDB_LoomSession_MarkAndPendingKeys(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()

	mark := uuid.New()
	s := &model.LoomSession{ID: uuid.New(), WorkItemID: w.I1, LoomWorkspace: "ws", Title: "t", Status: model.LoomSessionStarting, QueuedStartID: &mark}
	if err := r.Create(ctx, s); err != nil {
		t.Fatal(err)
	}
	got, err := r.GetByQueuedStart(ctx, mark)
	if err != nil || got.ID != s.ID || got.QueuedStartID == nil || *got.QueuedStartID != mark {
		t.Fatalf("GetByQueuedStart = %+v, %v; want the session carrying the mark", got, err)
	}
	if _, err := r.GetByQueuedStart(ctx, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("GetByQueuedStart of an unknown mark = %v, want ErrNotFound", err)
	}
	if len(got.PendingKeyIDs) != 0 {
		t.Errorf("a new row's PendingKeyIDs = %v, want none", got.PendingKeyIDs)
	}

	// A hand start has no mark and is never listed as unconfirmed.
	hand := &model.LoomSession{ID: uuid.New(), WorkItemID: w.I2, LoomWorkspace: "ws", Title: "t", Status: model.LoomSessionStarting}
	if err := r.Create(ctx, hand); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.GetForItem(ctx, hand.ID, w.I2); got.QueuedStartID != nil {
		t.Errorf("a hand start's QueuedStartID = %v, want nil", got.QueuedStartID)
	}
	unconfirmed, err := r.ListUnconfirmed(ctx, 10)
	if err != nil || len(unconfirmed) != 1 || unconfirmed[0].ID != s.ID {
		t.Fatalf("ListUnconfirmed = %+v, %v; want only the marked session", unconfirmed, err)
	}
	if unconfirmed, _ = r.ListUnconfirmed(ctx, 0); len(unconfirmed) != 0 {
		t.Errorf("ListUnconfirmed limit 0 = %d rows", len(unconfirmed))
	}

	k1, k2 := uuid.New(), uuid.New()
	for _, k := range []uuid.UUID{k1, k2, k1} {
		if err := r.AddPendingKey(ctx, s.ID, k); err != nil {
			t.Fatal(err)
		}
	}
	got, _ = r.GetByQueuedStart(ctx, mark)
	if len(got.PendingKeyIDs) != 2 || got.PendingKeyIDs[0] != k1 || got.PendingKeyIDs[1] != k2 {
		t.Fatalf("PendingKeyIDs = %v, want [%v %v] (k1 added twice, once kept)", got.PendingKeyIDs, k1, k2)
	}
	if err := r.ClearPendingKeys(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ = r.GetByQueuedStart(ctx, mark); len(got.PendingKeyIDs) != 0 {
		t.Errorf("after ClearPendingKeys = %v, want none", got.PendingKeyIDs)
	}

	// Once it has a loom ID the session is confirmed and no longer listed.
	if err := r.SetLoomSessionID(ctx, s.ID, 42); err != nil {
		t.Fatal(err)
	}
	if unconfirmed, _ = r.ListUnconfirmed(ctx, 10); len(unconfirmed) != 0 {
		t.Errorf("ListUnconfirmed after SetLoomSessionID = %+v, want none", unconfirmed)
	}

	// An ended session is not listed either, and End empties the pending keys.
	other := &model.LoomSession{ID: uuid.New(), WorkItemID: w.I3, LoomWorkspace: "ws", Title: "t", Status: model.LoomSessionStarting, QueuedStartID: &mark}
	if err := r.Create(ctx, other); err != nil {
		t.Fatal(err)
	}
	if err := r.AddPendingKey(ctx, other.ID, k1); err != nil {
		t.Fatal(err)
	}
	if got, _ = r.GetByQueuedStart(ctx, mark); got.ID != other.ID {
		t.Errorf("GetByQueuedStart with two marked rows = %v, want the newest %v", got.ID, other.ID)
	}
	if err := r.End(ctx, other.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if unconfirmed, _ = r.ListUnconfirmed(ctx, 10); len(unconfirmed) != 0 {
		t.Errorf("ListUnconfirmed after End = %+v, want none", unconfirmed)
	}
	if got, _ = r.GetByQueuedStart(ctx, mark); got.ID != other.ID || got.EndedAt == nil || len(got.PendingKeyIDs) != 0 {
		t.Errorf("an ended session = %+v, want found (ended or not) with no pending keys", got)
	}
}

// EndClose and EndGone empty the pending keys as End does.
func TestDB_LoomSession_EndersEmptyPendingKeys(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	closeErr := "x"

	for name, end := range map[string]func(id uuid.UUID) error{
		"EndClose": func(id uuid.UUID) error { return r.EndClose(ctx, id, model.LoomCloseStepClosed, &closeErr, time.Now()) },
		"EndGone":  func(id uuid.UUID) error { return r.EndGone(ctx, id, time.Now()) },
	} {
		item := w.I1
		if name == "EndGone" {
			item = w.I2
		}
		id := seedLoomSession(t, db, item)
		if err := r.AddPendingKey(ctx, id, uuid.New()); err != nil {
			t.Fatal(err)
		}
		if err := end(id); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := r.GetForItem(ctx, id, item)
		if err != nil || got.EndedAt == nil || len(got.PendingKeyIDs) != 0 {
			t.Errorf("%s: session = %+v, %v; want ended with no pending keys", name, got, err)
		}
	}
}

// LoomSessionIDHeld sees every other row's loom ID, ended or not, and never the
// asking row's own; AddPendingKey leaves an ended session alone; RemovePendingKey
// drops one key.
func TestDB_LoomSession_IDHeldAndPendingKeyWrites(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()

	holder := seedLoomSession(t, db, w.I1)
	if err := r.SetLoomSessionID(ctx, holder, 5); err != nil {
		t.Fatal(err)
	}
	asker := seedLoomSession(t, db, w.I2)
	for _, c := range []struct {
		loomID int64
		except uuid.UUID
		want   bool
	}{{5, asker, true}, {5, holder, false}, {6, asker, false}} {
		if got, err := r.LoomSessionIDHeld(ctx, c.loomID, c.except); err != nil || got != c.want {
			t.Errorf("LoomSessionIDHeld(%d, except %v) = %v, %v; want %v", c.loomID, c.except, got, err, c.want)
		}
	}
	if err := r.End(ctx, holder, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got, err := r.LoomSessionIDHeld(ctx, 5, asker); err != nil || !got {
		t.Errorf("LoomSessionIDHeld of an ended row's ID = %v, %v; want held", got, err)
	}

	if err := r.AddPendingKey(ctx, holder, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.GetForItem(ctx, holder, w.I1); len(got.PendingKeyIDs) != 0 {
		t.Errorf("an ended session's PendingKeyIDs after AddPendingKey = %v, want none", got.PendingKeyIDs)
	}

	// RemovePendingKey drops one key and keeps the others in order.
	k1, k2, k3 := uuid.New(), uuid.New(), uuid.New()
	for _, k := range []uuid.UUID{k1, k2, k3} {
		if err := r.AddPendingKey(ctx, asker, k); err != nil {
			t.Fatal(err)
		}
	}
	for _, k := range []uuid.UUID{k2, uuid.New()} {
		if err := r.RemovePendingKey(ctx, asker, k); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := r.GetForItem(ctx, asker, w.I2); len(got.PendingKeyIDs) != 2 || got.PendingKeyIDs[0] != k1 || got.PendingKeyIDs[1] != k3 {
		t.Errorf("PendingKeyIDs after RemovePendingKey = %v, want [%v %v]", got.PendingKeyIDs, k1, k3)
	}
}

// The upsert writes the agent the start will run as, replaces it with the rest
// of the snapshot, and every read returns it.
func TestDB_AgentQueuedStart_CarriesTheAgent(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentQueuedStartRepository(db)
	ctx := context.Background()
	s := seedLoomSession(t, db, w.I1)

	var agentID uuid.UUID
	if err := db.QueryRow(`SELECT id FROM assistant_agents WHERE key = 'assistant'`).Scan(&agentID); err != nil {
		t.Fatal(err)
	}
	with := newQueuedStart(w, w.I1, s, "with")
	with.AgentID = &agentID
	if err := r.Upsert(ctx, with); err != nil {
		t.Fatalf("Upsert with an agent: %v", err)
	}
	got, err := r.GetForItem(ctx, w.I1)
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentID == nil || *got.AgentID != agentID {
		t.Fatalf("GetForItem: AgentID = %v, want %s", got.AgentID, agentID)
	}
	due, err := r.ListDue(ctx, time.Now().Add(time.Minute), time.Now(), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) != 1 || due[0].AgentID == nil || *due[0].AgentID != agentID {
		t.Errorf("ListDue = %+v, want the one start with its agent", due)
	}

	// A replacement with no agent clears it: the snapshot is replaced whole.
	without := newQueuedStart(w, w.I1, s, "without")
	if err := r.Upsert(ctx, without); err != nil {
		t.Fatalf("Upsert without an agent: %v", err)
	}
	if got, err = r.GetForItem(ctx, w.I1); err != nil || got.AgentID != nil || got.Prompt != "without" {
		t.Errorf("after a replacement with no agent: %+v, %v; want AgentID nil", got, err)
	}
}
