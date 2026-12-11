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
		ID: uuid.New(), WorkItemID: item, AfterSessionID: after, Prompt: prompt, PostOutput: true,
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

	if err := r.Fail(ctx, b.ID, "some_key", time.Now()); err != nil {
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
	if err := r.Fail(ctx, a.ID, "k", time.Now()); err != nil {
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

	got, err := r.ListDue(ctx, now.Add(-5*time.Minute), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != qs[0].ID || got[1].ID != qs[1].ID {
		t.Fatalf("ListDue = %+v, want the queued row then the stale starting one", got)
	}
	if got, _ = r.ListDue(ctx, now.Add(-5*time.Minute), 1); len(got) != 1 {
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
	if err := starts.Fail(ctx, otherStart.ID, "earlier_key", failedAt); err != nil {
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
	due, err := r.ListDue(ctx, time.Now().Add(time.Hour), 10)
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
