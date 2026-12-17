package repository

// The tests in this file need Postgres: they are TestDB_* tests, which
// `go test` skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs.

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// itemCheckWorld is seedLabelWorld with a workflow on projects P1 to P4 whose
// statuses map open to todo and done to done, so work_item_categories sees
// items of those statuses, plus helpers that insert items, embeddings and
// comments.
type itemCheckWorld struct {
	labelWorld
	t  *testing.T
	db *sql.DB
}

func seedItemCheckWorld(t *testing.T, db *sql.DB) itemCheckWorld {
	t.Helper()
	w := itemCheckWorld{labelWorld: seedLabelWorld(t, db), t: t, db: db}
	var workflowID uuid.UUID
	if err := db.QueryRow(`INSERT INTO workflows (name) VALUES ('item check') RETURNING id`).Scan(&workflowID); err != nil {
		t.Fatalf("seeding a workflow: %v", err)
	}
	for i, s := range [][2]string{{"open", "todo"}, {"done", "done"}} {
		if _, err := db.Exec(`INSERT INTO workflow_statuses (workflow_id, name, display_name, category, position)
			VALUES ($1, $2, $2, $3, $4)`, workflowID, s[0], s[1], i); err != nil {
			t.Fatalf("seeding status %s: %v", s[0], err)
		}
	}
	if _, err := db.Exec(`UPDATE projects SET default_workflow_id = $1 WHERE id = ANY($2::uuid[])`,
		workflowID, pq.Array([]uuid.UUID{w.P1, w.P2, w.P3, w.P4})); err != nil {
		t.Fatalf("setting the default workflow: %v", err)
	}
	return w
}

// item inserts a task with the next item number of the project.
func (w itemCheckWorld) item(project uuid.UUID, status, title string) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.db.QueryRow(`WITH n AS (
			SELECT p.key, COALESCE(MAX(wi.item_number), 0) + 1 AS num
			FROM projects p LEFT JOIN work_items wi ON wi.project_id = p.id
			WHERE p.id = $1::uuid GROUP BY p.key)
		INSERT INTO work_items (project_id, item_number, display_id, type, title, status, reporter_id)
		SELECT $1::uuid, n.num, n.key || '-' || n.num::text, 'task', $3::text, $2::text, $4::uuid FROM n
		RETURNING id`, project, status, title, w.User).Scan(&id); err != nil {
		w.t.Fatalf("seeding item %q: %v", title, err)
	}
	return id
}

// embed stores the item's work_item embedding: vec padded with zeros to 768
// dimensions.
func (w itemCheckWorld) embed(itemID uuid.UUID, vec ...float32) {
	w.t.Helper()
	full := make([]float32, 768)
	copy(full, vec)
	if _, err := w.db.Exec(`INSERT INTO embeddings (entity_type, entity_id, project_id, content, embedding)
		SELECT 'work_item', id, project_id, 'content', $2::vector FROM work_items WHERE id = $1`,
		itemID, vectorToString(full)); err != nil {
		w.t.Fatalf("seeding embedding: %v", err)
	}
}

// comment inserts an internal comment written by the seed user.
func (w itemCheckWorld) comment(itemID uuid.UUID, body string) uuid.UUID {
	w.t.Helper()
	var id uuid.UUID
	if err := w.db.QueryRow(`INSERT INTO comments (work_item_id, author_id, body) VALUES ($1, $2, $3) RETURNING id`,
		itemID, w.User, body).Scan(&id); err != nil {
		w.t.Fatalf("seeding comment: %v", err)
	}
	return id
}

func (w itemCheckWorld) exec(query string, args ...any) {
	w.t.Helper()
	if _, err := w.db.Exec(query, args...); err != nil {
		w.t.Fatalf("%s: %v", query, err)
	}
}

// queueRow is one item_check_queue row as the tests read it.
type queueRow struct {
	Seq        int64
	Due        *time.Time
	FirstAt    *time.Time
	Leased     *time.Time
	Attempts   int
	NextTry    *time.Time
	LastError  *string
	RowPresent bool
}

func (w itemCheckWorld) queue(itemID uuid.UUID) queueRow {
	w.t.Helper()
	var q queueRow
	err := w.db.QueryRow(`SELECT seq, due_at, first_change_at, leased_until, attempts, next_attempt_at, last_error
		FROM item_check_queue WHERE work_item_id = $1`, itemID).
		Scan(&q.Seq, &q.Due, &q.FirstAt, &q.Leased, &q.Attempts, &q.NextTry, &q.LastError)
	if errors.Is(err, sql.ErrNoRows) {
		return queueRow{}
	}
	if err != nil {
		w.t.Fatalf("reading queue row: %v", err)
	}
	q.RowPresent = true
	return q
}

func requireTime(t *testing.T, what string, got *time.Time, want time.Time) {
	t.Helper()
	if got == nil || !got.Equal(want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

var itemCheckT0 = time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

const (
	itemCheckDelay   = 2 * time.Minute
	itemCheckMaxWait = 10 * time.Minute
)

func TestDB_ItemCheck_MarkDueOnlyOpen(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	open, done, deleted := w.item(w.P1, "open", "open"), w.item(w.P1, "done", "done"), w.item(w.P1, "open", "deleted")
	w.exec(`UPDATE work_items SET deleted_at = now() WHERE id = $1`, deleted)

	if err := r.MarkDue(context.Background(), []uuid.UUID{open, done, deleted, uuid.New()}, itemCheckT0, itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatalf("MarkDue: %v", err)
	}
	q := w.queue(open)
	if !q.RowPresent || q.Seq != 1 {
		t.Fatalf("open item's row = %+v, want seq 1", q)
	}
	requireTime(t, "due_at", q.Due, itemCheckT0.Add(2*time.Minute))
	requireTime(t, "first_change_at", q.FirstAt, itemCheckT0)
	for name, id := range map[string]uuid.UUID{"done": done, "deleted": deleted} {
		if w.queue(id).RowPresent {
			t.Errorf("the %s item has a queue row", name)
		}
	}
	if err := r.MarkDue(context.Background(), nil, itemCheckT0, itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Errorf("MarkDue with no ids: %v", err)
	}
}

func TestDB_ItemCheck_MarkDueDebounceAndCap(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	id := w.item(w.P1, "open", "a")
	ctx := context.Background()

	for _, step := range []struct {
		at   time.Duration
		due  time.Duration
		seq  int64
		note string
	}{
		{0, 2 * time.Minute, 1, "first mark"},
		{1 * time.Minute, 3 * time.Minute, 2, "debounced by a later change"},
		{9 * time.Minute, 10 * time.Minute, 3, "capped at first_change_at + maxWait"},
	} {
		if err := r.MarkDue(ctx, []uuid.UUID{id}, itemCheckT0.Add(step.at), itemCheckDelay, itemCheckMaxWait); err != nil {
			t.Fatalf("MarkDue (%s): %v", step.note, err)
		}
		q := w.queue(id)
		requireTime(t, "due_at after "+step.note, q.Due, itemCheckT0.Add(step.due))
		requireTime(t, "first_change_at after "+step.note, q.FirstAt, itemCheckT0)
		if q.Seq != step.seq {
			t.Errorf("seq after %s = %d, want %d", step.note, q.Seq, step.seq)
		}
	}
}

func TestDB_ItemCheck_MarkDueResetsBackoff(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	id := w.item(w.P1, "open", "a")
	ctx := context.Background()
	if err := r.MarkDue(ctx, []uuid.UUID{id}, itemCheckT0, itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatal(err)
	}
	if err := r.Retry(ctx, id, 1, 2, itemCheckT0.Add(time.Hour), "x"); err != nil {
		t.Fatalf("Retry: %v", err)
	}
	q := w.queue(id)
	if q.Attempts != 2 || q.NextTry == nil || q.LastError == nil || *q.LastError != "x" {
		t.Fatalf("after Retry the row is %+v, want attempts 2, a next attempt and last_error x", q)
	}
	if err := r.MarkDue(ctx, []uuid.UUID{id}, itemCheckT0.Add(time.Minute), itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatal(err)
	}
	if q := w.queue(id); q.Attempts != 0 || q.NextTry != nil {
		t.Errorf("after a mark the row is %+v, want attempts 0 and no next attempt", q)
	}
}

func claimIDs(claims []model.ItemCheckClaim) []uuid.UUID {
	ids := make([]uuid.UUID, len(claims))
	for i, c := range claims {
		ids[i] = c.WorkItemID
	}
	return ids
}

func TestDB_ItemCheck_ClaimIsExclusive(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	ctx := context.Background()
	ids := []uuid.UUID{w.item(w.P1, "open", "a"), w.item(w.P1, "open", "b"), w.item(w.P1, "open", "c")}
	if err := r.MarkDue(ctx, ids, itemCheckT0, itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatal(err)
	}
	now := itemCheckT0.Add(3 * time.Minute)

	first, err := r.Claim(ctx, now, now.Add(10*time.Minute), 2)
	if err != nil || len(first) != 2 {
		t.Fatalf("first Claim = %v, %v; want 2 claims", first, err)
	}
	if bytes.Compare(first[0].WorkItemID[:], first[1].WorkItemID[:]) >= 0 {
		t.Errorf("claims are not sorted by work item ID: %v", claimIDs(first))
	}
	for _, c := range first {
		if c.Seq != 1 || c.Attempts != 0 || c.InputHash != "" {
			t.Errorf("claim %+v, want seq 1, no attempts, no input hash", c)
		}
	}
	second, err := r.Claim(ctx, now, now.Add(10*time.Minute), 2)
	if err != nil || len(second) != 1 {
		t.Fatalf("second Claim = %v, %v; want the third row", second, err)
	}
	if third, err := r.Claim(ctx, now, now.Add(10*time.Minute), 2); err != nil || len(third) != 0 {
		t.Fatalf("third Claim = %v, %v; want none", third, err)
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range append(claimIDs(first), claimIDs(second)...) {
		seen[id] = true
	}
	if len(seen) != 3 {
		t.Errorf("claims covered %d distinct rows, want 3", len(seen))
	}

	// The leases expire.
	later := now.Add(11 * time.Minute)
	again, err := r.Claim(ctx, later, later.Add(10*time.Minute), 10)
	if err != nil || len(again) != 3 {
		t.Fatalf("Claim after the leases ran out = %v, %v; want 3 claims", again, err)
	}
}

func TestDB_ItemCheck_ClaimReturnsStateOfRow(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	ctx := context.Background()
	id := w.item(w.P1, "open", "a")
	if err := r.MarkDue(ctx, []uuid.UUID{id}, itemCheckT0, itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatal(err)
	}
	w.exec(`UPDATE item_check_queue SET input_hash = 'abc', attempts = 3 WHERE work_item_id = $1`, id)
	now := itemCheckT0.Add(3 * time.Minute)
	got, err := r.Claim(ctx, now, now.Add(time.Minute), 1)
	if err != nil || len(got) != 1 {
		t.Fatalf("Claim = %v, %v", got, err)
	}
	if want := (model.ItemCheckClaim{WorkItemID: id, Seq: 1, Attempts: 3, InputHash: "abc"}); got[0] != want {
		t.Errorf("claim = %+v, want %+v", got[0], want)
	}
	requireTime(t, "leased_until", w.queue(id).Leased, now.Add(time.Minute))
}

func TestDB_ItemCheck_ClaimSkipsNotDueAndBackingOff(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	ctx := context.Background()
	future, backoff := w.item(w.P1, "open", "future"), w.item(w.P1, "open", "backoff")
	if err := r.MarkDue(ctx, []uuid.UUID{backoff}, itemCheckT0, itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatal(err)
	}
	if err := r.Retry(ctx, backoff, 1, 1, itemCheckT0.Add(time.Hour), "boom"); err != nil {
		t.Fatal(err)
	}
	if err := r.MarkDue(ctx, []uuid.UUID{future}, itemCheckT0.Add(30*time.Minute), itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatal(err)
	}

	now := itemCheckT0.Add(5 * time.Minute)
	if got, err := r.Claim(ctx, now, now.Add(time.Minute), 10); err != nil || len(got) != 0 {
		t.Fatalf("Claim at %v = %v, %v; want none (one row not due, one backing off)", now, got, err)
	}
	later := itemCheckT0.Add(61 * time.Minute)
	got, err := r.Claim(ctx, later, later.Add(time.Minute), 10)
	if err != nil || len(got) != 2 {
		t.Fatalf("Claim at %v = %v, %v; want both rows", later, got, err)
	}
}

func TestDB_ItemCheck_ReleaseAndDefer(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	ctx := context.Background()
	id := w.item(w.P1, "open", "a")
	if err := r.MarkDue(ctx, []uuid.UUID{id}, itemCheckT0, itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatal(err)
	}
	now := itemCheckT0.Add(3 * time.Minute)
	if got, err := r.Claim(ctx, now, now.Add(10*time.Minute), 1); err != nil || len(got) != 1 {
		t.Fatalf("Claim = %v, %v", got, err)
	}
	if err := r.Release(ctx, id); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if q := w.queue(id); q.Leased != nil || q.Due == nil {
		t.Errorf("after Release the row is %+v, want no lease and the due time kept", q)
	}
	if got, err := r.Claim(ctx, now, now.Add(10*time.Minute), 1); err != nil || len(got) != 1 {
		t.Fatalf("Claim after Release = %v, %v; want the row again", got, err)
	}
}

func TestDB_ItemCheck_DeferKeepsAttempts(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	ctx := context.Background()
	id := w.item(w.P1, "open", "a")
	if err := r.MarkDue(ctx, []uuid.UUID{id}, itemCheckT0, itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatal(err)
	}
	if err := r.Retry(ctx, id, 1, 2, itemCheckT0.Add(time.Minute), "x"); err != nil {
		t.Fatal(err)
	}
	now := itemCheckT0.Add(5 * time.Minute)
	if got, err := r.Claim(ctx, now, now.Add(10*time.Minute), 1); err != nil || len(got) != 1 {
		t.Fatalf("Claim = %v, %v", got, err)
	}
	next := now.Add(2 * time.Minute)
	if err := r.Defer(ctx, id, next); err != nil {
		t.Fatalf("Defer: %v", err)
	}
	q := w.queue(id)
	if q.Leased != nil || q.Attempts != 2 {
		t.Errorf("after Defer the row is %+v, want no lease and attempts 2", q)
	}
	requireTime(t, "next_attempt_at", q.NextTry, next)
	requireTime(t, "due_at", q.Due, itemCheckT0.Add(2*time.Minute))
	if got, err := r.Claim(ctx, now.Add(time.Minute), now.Add(time.Hour), 1); err != nil || len(got) != 0 {
		t.Errorf("Claim before the deferred time = %v, %v; want none", got, err)
	}
}

func TestDB_ItemCheck_RetryReleasesLease(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	ctx := context.Background()
	id := w.item(w.P1, "open", "a")
	if err := r.MarkDue(ctx, []uuid.UUID{id}, itemCheckT0, itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatal(err)
	}
	now := itemCheckT0.Add(3 * time.Minute)
	if got, err := r.Claim(ctx, now, now.Add(10*time.Minute), 1); err != nil || len(got) != 1 {
		t.Fatalf("Claim = %v, %v", got, err)
	}
	if err := r.Retry(ctx, id, 1, 1, now.Add(time.Minute), "boom"); err != nil {
		t.Fatal(err)
	}
	if q := w.queue(id); q.Leased != nil || q.Due == nil {
		t.Errorf("after Retry the row is %+v, want no lease and the due time kept", q)
	}
}

func TestDB_ItemCheck_RetryKeepsMarkMadeMidCheck(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	ctx := context.Background()
	quiet, marked := w.item(w.P1, "open", "quiet"), w.item(w.P1, "open", "marked")
	if err := r.MarkDue(ctx, []uuid.UUID{quiet, marked}, itemCheckT0, itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatal(err)
	}
	now := itemCheckT0.Add(3 * time.Minute)
	claims, err := r.Claim(ctx, now, now.Add(10*time.Minute), 10)
	if err != nil || len(claims) != 2 {
		t.Fatalf("Claim = %v, %v", claims, err)
	}
	// A change lands on one item while its check runs.
	if err := r.MarkDue(ctx, []uuid.UUID{marked}, now, itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatal(err)
	}
	next := now.Add(time.Hour)
	for _, c := range claims {
		if err := r.Retry(ctx, c.WorkItemID, c.Seq, 2, next, "failed"); err != nil {
			t.Fatalf("Retry: %v", err)
		}
	}

	q := w.queue(quiet)
	if q.Attempts != 2 || q.Leased != nil || q.LastError == nil || *q.LastError != "failed" || q.Due == nil {
		t.Errorf("unmarked row after Retry = %+v, want attempts 2, no lease, last_error recorded, due time kept", q)
	}
	requireTime(t, "unmarked row's next_attempt_at", q.NextTry, next)

	// The marked row is tried again without waiting out the old backoff.
	q = w.queue(marked)
	if q.Seq != 2 || q.Attempts != 0 || q.NextTry != nil || q.Leased != nil || q.LastError == nil || *q.LastError != "failed" {
		t.Errorf("marked row after Retry = %+v, want seq 2, attempts 0, no next attempt, no lease, last_error recorded", q)
	}
	requireTime(t, "marked row's due_at", q.Due, now.Add(itemCheckDelay))
	later := now.Add(itemCheckDelay)
	if got, err := r.Claim(ctx, later, later.Add(time.Minute), 10); err != nil || len(got) != 1 || got[0].WorkItemID != marked {
		t.Errorf("Claim after the mark's delay = %v, %v; want only the marked item", got, err)
	}
}

func TestDB_ItemCheck_GiveUpClearsDueUnlessMarked(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	ctx := context.Background()
	quiet, marked := w.item(w.P1, "open", "quiet"), w.item(w.P1, "open", "marked")
	if err := r.MarkDue(ctx, []uuid.UUID{quiet, marked}, itemCheckT0, itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatal(err)
	}
	now := itemCheckT0.Add(3 * time.Minute)
	claims, err := r.Claim(ctx, now, now.Add(10*time.Minute), 10)
	if err != nil || len(claims) != 2 {
		t.Fatalf("Claim = %v, %v", claims, err)
	}
	// A change lands on one item while its check runs.
	if err := r.MarkDue(ctx, []uuid.UUID{marked}, now, itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatal(err)
	}
	for _, c := range claims {
		if err := r.GiveUp(ctx, c.WorkItemID, c.Seq, 5, "gave up"); err != nil {
			t.Fatalf("GiveUp: %v", err)
		}
	}

	q := w.queue(quiet)
	if q.Due != nil || q.FirstAt != nil || q.Leased != nil || q.Attempts != 5 || q.LastError == nil || *q.LastError != "gave up" {
		t.Errorf("unmarked row after GiveUp = %+v, want no due or first-change time, no lease, attempts 5, last_error recorded", q)
	}
	// The mark that landed mid-check keeps what it set: the due time, the
	// first-change time and the reset backoff; GiveUp only releases the lease
	// and records the error.
	q = w.queue(marked)
	if q.Seq != 2 || q.Leased != nil || q.Attempts != 0 || q.NextTry != nil || q.LastError == nil || *q.LastError != "gave up" {
		t.Errorf("marked row after GiveUp = %+v, want seq 2, no lease, attempts 0, no next attempt, last_error recorded", q)
	}
	requireTime(t, "marked row's due_at", q.Due, now.Add(itemCheckDelay))
	requireTime(t, "marked row's first_change_at", q.FirstAt, itemCheckT0)
}

func TestDB_ItemCheck_CountWaiting(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	ctx := context.Background()
	a, b, closed, cleared := w.item(w.P1, "open", "a"), w.item(w.P1, "open", "b"), w.item(w.P1, "open", "closed"), w.item(w.P1, "open", "cleared")
	if err := r.MarkDue(ctx, []uuid.UUID{a, b, closed, cleared}, itemCheckT0, itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatal(err)
	}
	if n, err := r.CountWaiting(ctx); err != nil || n != 4 {
		t.Fatalf("CountWaiting = %d, %v; want 4", n, err)
	}
	w.exec(`UPDATE work_items SET status = 'done' WHERE id = $1`, closed)
	w.exec(`UPDATE item_check_queue SET due_at = NULL WHERE work_item_id = $1`, cleared)
	if n, err := r.CountWaiting(ctx); err != nil || n != 2 {
		t.Fatalf("CountWaiting after closing one and clearing one = %d, %v; want 2", n, err)
	}
}

func TestDB_ItemCheck_ItemState(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	ctx := context.Background()
	open, done, deleted := w.item(w.P1, "open", "open"), w.item(w.P1, "done", "done"), w.item(w.P1, "open", "deleted")
	w.exec(`UPDATE work_items SET deleted_at = now() WHERE id = $1`, deleted)
	noWorkflow := w.item(w.P1, "nowhere", "status outside the workflow")

	for name, c := range map[string]struct {
		id   uuid.UUID
		want string
	}{
		"open":                      {open, model.ItemCheckStateOpen},
		"done":                      {done, model.ItemCheckStateClosed},
		"status outside workflow":   {noWorkflow, model.ItemCheckStateClosed},
		"deleted":                   {deleted, model.ItemCheckStateGone},
		"unknown":                   {uuid.New(), model.ItemCheckStateGone},
		"item of a deleted project": {w.I5, model.ItemCheckStateGone},
	} {
		if got, err := r.ItemState(ctx, c.id); err != nil || got != c.want {
			t.Errorf("ItemState(%s) = %q, %v; want %q", name, got, err, c.want)
		}
	}
}

func TestDB_ItemCheck_Nearest(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	ctx := context.Background()

	subject := w.item(w.P1, "open", "subject")
	open := w.item(w.P1, "open", "open, farther")
	done := w.item(w.P1, "done", "done, nearer")
	deleted := w.item(w.P1, "open", "deleted, nearest")
	otherProject := w.item(w.P2, "open", "other project, nearest")
	unembedded := w.item(w.P1, "open", "no embedding")
	w.embed(subject, 1, 0)
	w.embed(deleted, 1, 0.01)
	w.embed(otherProject, 1, 0.02)
	w.embed(done, 1, 0.1)
	w.embed(open, 1, 0.5)
	w.exec(`UPDATE work_items SET deleted_at = now() WHERE id = $1`, deleted)

	got, embedded, err := r.Nearest(ctx, subject, 5, false)
	if err != nil || !embedded || !slices.Equal(got, []uuid.UUID{done, open}) {
		t.Errorf("Nearest(any status) = %v, %v, %v; want [done, open], true", got, embedded, err)
	}
	got, embedded, err = r.Nearest(ctx, subject, 5, true)
	if err != nil || !embedded || !slices.Equal(got, []uuid.UUID{open}) {
		t.Errorf("Nearest(open only) = %v, %v, %v; want [open], true", got, embedded, err)
	}
	got, _, err = r.Nearest(ctx, subject, 1, false)
	if err != nil || !slices.Equal(got, []uuid.UUID{done}) {
		t.Errorf("Nearest(limit 1) = %v, %v; want [done]", got, err)
	}
	got, embedded, err = r.Nearest(ctx, unembedded, 5, false)
	if err != nil || embedded || len(got) != 0 {
		t.Errorf("Nearest(no embedding) = %v, %v, %v; want none, false", got, embedded, err)
	}
}

// Nearest is exact within the project: another project's rows, however much
// nearer, never crowd out the project's own. An hnsw index scan filters by
// project only after it has returned its nearest rows, so on a large table a
// plan that uses it can return too few; the query's MATERIALIZED CTE keeps it
// out. At this test's data size Postgres never picks the hnsw index, so this
// test passes against a post-filtered query too: it pins the contract, not the
// plan. TestItemCheckNearestQuery_Shape, which pins MATERIALIZED in the query
// text, is what guards the plan.
func TestDB_ItemCheck_NearestIsExactWithinProject(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)

	subject := w.item(w.P1, "open", "subject")
	w.embed(subject, 1, 0)
	var own []uuid.UUID
	for i := 0; i < 5; i++ {
		id := w.item(w.P1, "open", fmt.Sprintf("own %d", i))
		w.embed(id, 1, 0.5+0.1*float32(i))
		own = append(own, id)
	}
	for i := 0; i < 60; i++ {
		w.embed(w.item(w.P2, "open", fmt.Sprintf("closer %d", i)), 1, 0.001*float32(i+1))
	}

	for _, openOnly := range []bool{false, true} {
		got, embedded, err := r.Nearest(context.Background(), subject, 5, openOnly)
		if err != nil || !embedded || !slices.Equal(got, own) {
			t.Errorf("Nearest(openOnly %v) = %v, %v, %v; want the project's five %v", openOnly, got, embedded, err, own)
		}
	}
}

func TestDB_ItemCheck_CheckItems(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	ctx := context.Background()

	parent := w.item(w.P2, "open", "parent")
	a := w.item(w.P1, "open", "item a")
	b := w.item(w.P1, "done", "item b")
	deleted := w.item(w.P1, "open", "deleted")
	var parentNumber int
	if err := db.QueryRow(`SELECT item_number FROM work_items WHERE id = $1`, parent).Scan(&parentNumber); err != nil {
		t.Fatal(err)
	}
	w.exec(`UPDATE work_items SET parent_id = $2, description = 'about a' WHERE id = $1`, a, parent)
	w.exec(`UPDATE work_items SET resolved_at = now() WHERE id = $1`, b)
	w.exec(`UPDATE work_items SET deleted_at = now() WHERE id = $1`, deleted)
	w.exec(`INSERT INTO work_item_relations (source_id, target_id, relation_type, created_by) VALUES ($1, $2, 'blocks', $3)`, a, b, w.User)
	w.exec(`INSERT INTO work_item_relations (source_id, target_id, relation_type, created_by) VALUES ($1, $2, 'relates_to', $3)`, deleted, a, w.User)

	// Comments: inserted newest first; a public one, an internal one, an
	// author-less one and a deleted one.
	newest := w.comment(a, "newest")
	middle := w.comment(a, "middle")
	oldest := w.comment(a, "oldest")
	gone := w.comment(a, "removed")
	w.exec(`UPDATE comments SET created_at = $2, visibility = 'public' WHERE id = $1`, oldest, itemCheckT0)
	w.exec(`UPDATE comments SET created_at = $2, author_id = NULL WHERE id = $1`, middle, itemCheckT0.Add(time.Minute))
	w.exec(`UPDATE comments SET created_at = $2 WHERE id = $1`, newest, itemCheckT0.Add(2*time.Minute))
	w.exec(`UPDATE comments SET deleted_at = now() WHERE id = $1`, gone)

	got, err := r.CheckItems(ctx, []uuid.UUID{b, deleted, a, uuid.New()})
	if err != nil {
		t.Fatalf("CheckItems: %v", err)
	}
	if len(got) != 2 || got[0].ID != b || got[1].ID != a {
		t.Fatalf("CheckItems returned %d items, want [b, a] in the order asked", len(got))
	}
	gb, ga := got[0], got[1]

	if ga.DisplayID != fmt.Sprintf("P1-%d", ga.Number) || ga.Number == 0 || ga.ProjectID != w.P1 {
		t.Errorf("a's identity = %q #%d in %v", ga.DisplayID, ga.Number, ga.ProjectID)
	}
	if ga.Type != "task" || ga.Title != "item a" || ga.Description != "about a" || ga.Status != "open" || ga.Category != model.CategoryTodo || !ga.Open() {
		t.Errorf("a's fields = %+v", ga)
	}
	if gb.Description != "" || gb.Category != model.CategoryDone || gb.Open() || gb.ResolvedAt == nil {
		t.Errorf("b's description, category and resolved_at = %q, %q, %v", gb.Description, gb.Category, gb.ResolvedAt)
	}
	if ga.ParentID == nil || *ga.ParentID != parent || ga.ParentDisplayID != fmt.Sprintf("P2-%d", parentNumber) {
		t.Errorf("a's parent = %v, %q; want %v, P2-%d", ga.ParentID, ga.ParentDisplayID, parent, parentNumber)
	}
	if gb.ParentID != nil || gb.ParentDisplayID != "" {
		t.Errorf("b's parent = %v, %q; want none", gb.ParentID, gb.ParentDisplayID)
	}

	want := model.ItemCheckRelation{SourceID: a, TargetID: b, SourceDisplayID: ga.DisplayID, TargetDisplayID: gb.DisplayID, Type: "blocks"}
	for name, rels := range map[string][]model.ItemCheckRelation{"a": ga.Relations, "b": gb.Relations} {
		if len(rels) != 1 || rels[0] != want {
			t.Errorf("%s's relations = %+v, want only %+v (the relation to a deleted item left out)", name, rels, want)
		}
	}

	if len(ga.Comments) != 3 || ga.Comments[0].Body != "oldest" || ga.Comments[1].Body != "middle" || ga.Comments[2].Body != "newest" {
		t.Fatalf("a's comments = %+v, want oldest, middle, newest", ga.Comments)
	}
	if ga.Comments[0].Author != "Seed" || ga.Comments[1].Author != "Customer" || !ga.Comments[1].CreatedAt.Equal(itemCheckT0.Add(time.Minute)) {
		t.Errorf("a's comment authors and times = %+v", ga.Comments)
	}
	if len(gb.Comments) != 0 {
		t.Errorf("b's comments = %+v, want none", gb.Comments)
	}

	if none, err := r.CheckItems(ctx, nil); err != nil || len(none) != 0 {
		t.Errorf("CheckItems(nil) = %v, %v", none, err)
	}
}

// A parent in another project that is deleted does not lend its display ID to
// the model's input; the item still knows its parent's ID.
func TestDB_ItemCheck_CheckItems_ParentInADeletedProject(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	parent := w.item(w.P2, "open", "parent")
	child := w.item(w.P1, "open", "child")
	w.exec(`UPDATE work_items SET parent_id = $2 WHERE id = $1`, child, parent)

	got, err := r.CheckItems(context.Background(), []uuid.UUID{child})
	if err != nil || len(got) != 1 || got[0].ParentDisplayID == "" {
		t.Fatalf("with a live project: %+v, %v; want the parent's display ID", got, err)
	}
	w.exec(`UPDATE projects SET deleted_at = now() WHERE id = $1`, w.P2)
	got, err = r.CheckItems(context.Background(), []uuid.UUID{child})
	if err != nil || len(got) != 1 {
		t.Fatalf("with the parent's project deleted: %+v, %v; want the item", got, err)
	}
	if got[0].ParentDisplayID != "" || got[0].ParentID == nil || *got[0].ParentID != parent {
		t.Errorf("parent = %v, %q; want its ID kept and no display ID", got[0].ParentID, got[0].ParentDisplayID)
	}
}

func TestDB_ItemCheck_CommentItem(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedItemCheckWorld(t, db)
	r := NewItemCheckRepository(db)
	ctx := context.Background()
	a := w.item(w.P1, "open", "a")
	live, removed := w.comment(a, "live"), w.comment(a, "removed")
	w.exec(`UPDATE comments SET deleted_at = now() WHERE id = $1`, removed)

	for name, id := range map[string]uuid.UUID{"live": live, "soft-deleted": removed} {
		if got, err := r.CommentItem(ctx, id); err != nil || got != a {
			t.Errorf("CommentItem(%s comment) = %v, %v; want %v", name, got, err, a)
		}
	}
	if _, err := r.CommentItem(ctx, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("CommentItem(unknown) error = %v, want model.ErrNotFound", err)
	}
}
