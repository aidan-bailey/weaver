package repository

// The tests in this file need Postgres: they are TestDB_* tests, which
// `go test` skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs.
//
// Skipped on purpose: ApplyCheck's and Restore's rollback paths (a failed
// statement mid-transaction) need a fault-injecting database, which costs more
// than the two unchecked `return fmt.Errorf` lines they guard.

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// findingEnv drives checks the way the worker does: mark the subject, claim
// it, apply the result. Each claim happens an hour after the last, so the
// subject is always due.
type findingEnv struct {
	itemCheckWorld
	r   *ItemCheckRepository
	now time.Time
}

func newFindingEnv(t *testing.T) *findingEnv {
	t.Helper()
	db := dbtest.Migrated(t)
	return &findingEnv{itemCheckWorld: seedItemCheckWorld(t, db), r: NewItemCheckRepository(db), now: itemCheckT0}
}

// claim marks the item changed and leases its check.
func (e *findingEnv) claim(id uuid.UUID) model.ItemCheckClaim {
	e.t.Helper()
	ctx := context.Background()
	e.now = e.now.Add(time.Hour)
	if err := e.r.MarkDue(ctx, []uuid.UUID{id}, e.now, itemCheckDelay, itemCheckMaxWait); err != nil {
		e.t.Fatalf("MarkDue: %v", err)
	}
	e.now = e.now.Add(3 * time.Minute)
	claims, err := e.r.Claim(ctx, e.now, e.now.Add(10*time.Minute), 10)
	if err != nil {
		e.t.Fatalf("Claim: %v", err)
	}
	for _, c := range claims {
		if c.WorkItemID == id {
			return c
		}
	}
	e.t.Fatalf("Claim = %v, want a claim of %s", claims, id)
	return model.ItemCheckClaim{}
}

func (e *findingEnv) applyClaimed(c model.ItemCheckClaim, hash string, fs ...model.ItemFindingUpsert) {
	e.t.Helper()
	err := e.r.ApplyCheck(context.Background(), model.ItemCheckApply{
		SubjectID: c.WorkItemID, Seq: c.Seq, InputHash: hash, Findings: fs, Now: e.now,
	})
	if err != nil {
		e.t.Fatalf("ApplyCheck: %v", err)
	}
}

// apply marks, claims and applies a check of subject.
func (e *findingEnv) apply(subject uuid.UUID, fs ...model.ItemFindingUpsert) {
	e.t.Helper()
	e.applyClaimed(e.claim(subject), "hash-"+subject.String()[:8], fs...)
}

func finding(kind string, other uuid.UUID, statement, otherStatement, explanation string) model.ItemFindingUpsert {
	return model.ItemFindingUpsert{
		Kind: kind, OtherID: other, SubjectStatement: statement, OtherStatement: otherStatement,
		Explanation: explanation, Confidence: model.FindingConfidenceHigh,
	}
}

type findingRow struct {
	ID                       uuid.UUID
	Kind                     string
	A, B                     uuid.UUID
	StatementA, StatementB   string
	Explanation              string
	Confidence               string
	ReportedByA, ReportedByB bool
	DismissedAt              *time.Time
	DismissedBy              *uuid.UUID
	CreatedAt                time.Time
}

func (f findingRow) reportedBy(id uuid.UUID) bool {
	return (f.A == id && f.ReportedByA) || (f.B == id && f.ReportedByB)
}

func (e *findingEnv) rows() []findingRow {
	e.t.Helper()
	rs, err := e.db.Query(`SELECT id, kind, item_a_id, item_b_id, statement_a, statement_b, explanation, confidence,
		reported_by_a, reported_by_b, dismissed_at, dismissed_by, created_at
		FROM item_findings ORDER BY created_at, id`)
	if err != nil {
		e.t.Fatalf("reading findings: %v", err)
	}
	defer rs.Close()
	var out []findingRow
	for rs.Next() {
		var f findingRow
		if err := rs.Scan(&f.ID, &f.Kind, &f.A, &f.B, &f.StatementA, &f.StatementB, &f.Explanation, &f.Confidence,
			&f.ReportedByA, &f.ReportedByB, &f.DismissedAt, &f.DismissedBy, &f.CreatedAt); err != nil {
			e.t.Fatalf("scanning a finding: %v", err)
		}
		out = append(out, f)
	}
	if err := rs.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// onlyRow fails unless there is exactly one finding row.
func (e *findingEnv) onlyRow() findingRow {
	e.t.Helper()
	rows := e.rows()
	if len(rows) != 1 {
		e.t.Fatalf("item_findings has %d rows, want 1: %+v", len(rows), rows)
	}
	return rows[0]
}

func (e *findingEnv) hash(id uuid.UUID) *string {
	e.t.Helper()
	var h *string
	if err := e.db.QueryRow(`SELECT input_hash FROM item_check_queue WHERE work_item_id = $1`, id).Scan(&h); err != nil {
		e.t.Fatalf("reading input_hash: %v", err)
	}
	return h
}

func (e *findingEnv) list(item uuid.UUID, includeDismissed bool) []model.ItemFinding {
	e.t.Helper()
	got, err := e.r.ListForItem(context.Background(), item, includeDismissed)
	if err != nil {
		e.t.Fatalf("ListForItem: %v", err)
	}
	return got
}

func (e *findingEnv) count(items ...uuid.UUID) map[uuid.UUID]int {
	e.t.Helper()
	got, err := e.r.CountOpen(context.Background(), items)
	if err != nil {
		e.t.Fatalf("CountOpen: %v", err)
	}
	return got
}

// items seeds n open items of P1.
func (e *findingEnv) items(n int) []uuid.UUID {
	ids := make([]uuid.UUID, n)
	for i := range ids {
		ids[i] = e.item(e.P1, "open", string(rune('a'+i)))
	}
	return ids
}

func TestDB_ItemFindings_ApplyInsertsAndUpdates(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]

	e.apply(x, finding(model.FindingStale, y, "x says", "y says", "first"))
	first := e.onlyRow()
	if first.Kind != model.FindingStale || first.A != x || first.B != y || first.StatementA != "x says" ||
		first.StatementB != "y says" || first.Explanation != "first" || !first.ReportedByA || first.ReportedByB {
		t.Errorf("stored row = %+v, want stale x->y with x's mark", first)
	}

	e.apply(x, finding(model.FindingStale, y, "x says 2", "y says 2", "second"))
	second := e.onlyRow()
	if second.ID != first.ID || second.Explanation != "second" || second.StatementA != "x says 2" || second.StatementB != "y says 2" ||
		!second.CreatedAt.Equal(first.CreatedAt) {
		t.Errorf("row after a second apply = %+v, want the same row with the new text and created_at %v", second, first.CreatedAt)
	}
}

func TestDB_ItemFindings_BothWaysIsOneRow(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]

	e.apply(x, finding(model.FindingConflict, y, "x wants A", "y wants B", "they clash"))
	e.apply(y, finding(model.FindingConflict, x, "y wants B", "x wants A", "they clash"))
	row := e.onlyRow()
	if !row.ReportedByA || !row.ReportedByB {
		t.Errorf("row = %+v, want both marks", row)
	}
	if row.A.String() >= row.B.String() {
		t.Errorf("a = %s, b = %s, want a < b", row.A, row.B)
	}
	for _, c := range []struct {
		viewer           uuid.UUID
		statement, other string
		otherItem        uuid.UUID
	}{{x, "x wants A", "y wants B", y}, {y, "y wants B", "x wants A", x}} {
		got := e.list(c.viewer, false)
		if len(got) != 1 || got[0].Statement != c.statement || got[0].OtherStatement != c.other || got[0].Other.ID != c.otherItem {
			t.Errorf("ListForItem(%s) = %+v, want statement %q against %q", c.viewer, got, c.statement, c.other)
		}
	}
}

func TestDB_ItemFindings_UnreportedIsDeleted(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	e.apply(ids[0], finding(model.FindingStale, ids[1], "a", "b", "why"))
	e.onlyRow()
	e.apply(ids[0])
	if rows := e.rows(); len(rows) != 0 {
		t.Errorf("rows after an empty result = %+v, want none", rows)
	}
}

func TestDB_ItemFindings_MirrorSurvivesOneSide(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]
	e.apply(x, finding(model.FindingDuplicate, y, "x", "y", "same"))
	e.apply(y, finding(model.FindingDuplicate, x, "y", "x", "same"))

	e.apply(x)
	row := e.onlyRow()
	if row.reportedBy(x) || !row.reportedBy(y) {
		t.Errorf("row after x's empty check = %+v, want only y's mark", row)
	}
	e.apply(y)
	if rows := e.rows(); len(rows) != 0 {
		t.Errorf("rows after y's empty check = %+v, want none", rows)
	}
}

func TestDB_ItemFindings_DismissedStays(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]
	f := finding(model.FindingStale, y, "x", "y", "why")
	e.apply(x, f)
	id := e.onlyRow().ID
	if changed, err := e.r.Dismiss(context.Background(), id, &e.User, e.now); err != nil || !changed {
		t.Fatalf("Dismiss = %v, %v", changed, err)
	}

	e.apply(x)
	row := e.onlyRow()
	if row.DismissedAt == nil || row.ReportedByA || row.ReportedByB {
		t.Errorf("row after an empty check = %+v, want dismissed with no marks", row)
	}
	e.apply(x, f)
	row = e.onlyRow()
	if row.ID != id || row.DismissedAt == nil || !row.ReportedByA {
		t.Errorf("row after the same report = %+v, want the same dismissed row with x's mark back", row)
	}
	if got := e.list(x, false); len(got) != 0 {
		t.Errorf("ListForItem(x) = %+v, want the dismissed finding hidden", got)
	}
}

func TestDB_ItemFindings_SubjectOnlyNotShownOnOther(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]
	e.apply(x, finding(model.FindingStale, y, "x", "y", "why"))
	if got := e.list(y, true); len(got) != 0 {
		t.Errorf("ListForItem(y) = %+v, want none", got)
	}
	counts := e.count(x, y)
	if _, ok := counts[y]; ok || counts[x] != 1 {
		t.Errorf("CountOpen = %v, want x: 1 and no y", counts)
	}
}

func TestDB_ItemFindings_SelfStale(t *testing.T) {
	e := newFindingEnv(t)
	x := e.items(1)[0]
	e.apply(x, finding(model.FindingSelfStale, x, "the description says A", "a comment decided B", "contradicts"))
	row := e.onlyRow()
	if row.A != x || row.B != x {
		t.Errorf("row = %+v, want a = b = x", row)
	}
	got := e.list(x, false)
	if len(got) != 1 || got[0].Other.ID != x || got[0].Statement != "the description says A" || got[0].OtherStatement != "a comment decided B" {
		t.Errorf("ListForItem(x) = %+v, want the finding once, with the item as its other", got)
	}
	if c := e.count(x); c[x] != 1 {
		t.Errorf("CountOpen = %v, want x: 1", c)
	}
}

func TestDB_ItemFindings_HiddenWhenOtherDeleted(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]
	e.apply(x, finding(model.FindingConflict, y, "x", "y", "why"))
	e.exec(`UPDATE work_items SET deleted_at = now() WHERE id = $1`, y)
	if got := e.list(x, true); len(got) != 0 {
		t.Errorf("ListForItem(x) = %+v, want none", got)
	}
	if c := e.count(x); len(c) != 0 {
		t.Errorf("CountOpen = %v, want no x", c)
	}
	e.onlyRow()
}

func TestDB_ItemFindings_HiddenWhenShowingItemClosed(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]
	e.apply(x, finding(model.FindingConflict, y, "x", "y", "why"))
	e.exec(`UPDATE work_items SET status = 'done' WHERE id = $1`, x)
	if got := e.list(x, true); len(got) != 0 {
		t.Errorf("ListForItem(x) = %+v, want none for a closed item", got)
	}
	got := e.list(y, true)
	if len(got) != 1 || got[0].Other.ID != x || got[0].Other.StatusCategory != model.CategoryDone || got[0].Other.Status != "done" {
		t.Errorf("ListForItem(y) = %+v, want the finding with x as a done item", got)
	}
	if got[0].Other.DisplayID == "" || got[0].Other.ProjectKey == "" || got[0].Other.ItemNumber == 0 || got[0].Other.Title == "" {
		t.Errorf("Other = %+v, want display ID, project key, number and title filled", got[0].Other)
	}
}

func TestDB_ItemFindings_ForgetItem(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(3)
	x, y, z := ids[0], ids[1], ids[2]
	e.apply(y, finding(model.FindingStale, x, "y", "x", "y is a"), finding(model.FindingConflict, z, "y", "z", "both ways"))
	e.apply(x, finding(model.FindingStale, y, "x", "y", "y is b"), finding(model.FindingConflict, z, "x", "z", "stays"))
	if len(e.rows()) != 4 {
		t.Fatalf("rows = %+v, want 4", e.rows())
	}

	if err := e.r.ForgetItem(context.Background(), y); err != nil {
		t.Fatalf("ForgetItem: %v", err)
	}
	rows := e.rows()
	if len(rows) != 1 || rows[0].Explanation != "stays" {
		t.Errorf("rows after ForgetItem = %+v, want only the x-z finding", rows)
	}
	if e.queue(y).RowPresent {
		t.Error("y still has a queue row")
	}
	if !e.queue(x).RowPresent {
		t.Error("x lost its queue row")
	}
}

func TestDB_ItemFindings_StopReportingKeepsMirror(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(3)
	x, y, z := ids[0], ids[1], ids[2]
	e.apply(y, finding(model.FindingDuplicate, x, "y", "x", "same"))
	e.apply(x, finding(model.FindingDuplicate, y, "x", "y", "same"), finding(model.FindingStale, z, "x", "z", "old"))
	// x is marked, leased and has failed twice; then it is closed.
	c := e.claim(x)
	if err := e.r.Retry(context.Background(), x, c.Seq, 2, e.now.Add(time.Hour), "boom"); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE work_items SET status = 'done' WHERE id = $1`, x)
	if q := e.queue(x); e.hash(x) == nil || q.Due == nil || q.Attempts != 2 || q.NextTry == nil || q.LastError == nil {
		t.Fatalf("setup: x's row = %+v, hash %v, want a hash, a due time and a retry state", q, e.hash(x))
	}

	if err := e.r.StopReporting(context.Background(), x); err != nil {
		t.Fatalf("StopReporting: %v", err)
	}
	row := e.onlyRow()
	if row.Kind != model.FindingDuplicate || row.reportedBy(x) || !row.reportedBy(y) {
		t.Errorf("remaining row = %+v, want the duplicate with only y's mark", row)
	}
	if q := e.queue(x); q.Due != nil || q.FirstAt != nil || q.Leased != nil || q.Attempts != 0 || q.NextTry != nil ||
		q.LastError != nil || e.hash(x) != nil {
		t.Errorf("x's queue row = %+v, hash %v, want no due time, first change, lease, retry state or hash", q, e.hash(x))
	}
}

// A close event that arrives after a reopen must not clear an open item.
func TestDB_ItemFindings_StopReportingLeavesOpenItem(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]
	e.apply(x, finding(model.FindingConflict, y, "x", "y", "why"))
	c := e.claim(x)
	if err := e.r.StopReporting(context.Background(), x); err != nil {
		t.Fatalf("StopReporting: %v", err)
	}
	if row := e.onlyRow(); !row.reportedBy(x) {
		t.Errorf("row = %+v, want x's mark kept", row)
	}
	if q := e.queue(x); q.Due == nil || q.Leased == nil || q.Seq != c.Seq {
		t.Errorf("x's queue row = %+v, want it still due and leased", q)
	}
	if h := e.hash(x); h == nil {
		t.Error("x's input_hash was cleared")
	}
}

// holdQueueLock opens a transaction that holds the item's queue-row lock, as
// a check being applied does, and returns it.
func (e *findingEnv) holdQueueLock(item uuid.UUID) *sql.Tx {
	e.t.Helper()
	tx, err := e.db.BeginTx(context.Background(), nil)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { tx.Rollback() }) //nolint:errcheck // a no-op once committed
	var seq int64
	if err := tx.QueryRow(itemCheckLockQuery, item).Scan(&seq); err != nil {
		e.t.Fatalf("locking the queue row: %v", err)
	}
	return tx
}

// insertMarked inserts, in tx, a both-ways conflict finding of item and other
// that only item reports, as an in-flight apply of item would.
func (e *findingEnv) insertMarked(tx *sql.Tx, item, other uuid.UUID) {
	e.t.Helper()
	a, b, itemIsA := model.FindingKey(model.FindingConflict, item, other)
	if _, err := tx.Exec(`INSERT INTO item_findings (project_id, kind, item_a_id, item_b_id, statement_a, statement_b,
		explanation, confidence, reported_by_a, reported_by_b) VALUES ($1, 'conflict', $2, $3, 'a', 'b', 'racing', 'high', $4, $5)`,
		e.P1, a, b, itemIsA, !itemIsA); err != nil {
		e.t.Fatalf("inserting a finding in the transaction: %v", err)
	}
}

// runBlocked runs fn in a goroutine, asserts it is still waiting after a short
// time, then commits tx and asserts fn finishes without error.
func (e *findingEnv) runBlocked(tx *sql.Tx, fn func() error) {
	e.t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		e.t.Fatalf("returned while the item's queue row was locked: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		e.t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			e.t.Fatalf("after the lock was released: %v", err)
		}
	case <-time.After(10 * time.Second):
		e.t.Fatal("still waiting 10s after the lock was released")
	}
}

// StopReporting waits for a check of the item that is running, so the
// findings that check stored lose the item's mark too.
func TestDB_ItemFindings_StopReportingWaitsForApply(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]
	e.apply(x)
	e.exec(`UPDATE work_items SET status = 'done' WHERE id = $1`, x)
	tx := e.holdQueueLock(x)
	e.insertMarked(tx, x, y)

	e.runBlocked(tx, func() error { return e.r.StopReporting(context.Background(), x) })
	if rows := e.rows(); len(rows) != 0 {
		t.Errorf("rows = %+v, want the finding the check stored unmarked and deleted", rows)
	}
}

// ForgetItem waits for a check of the item that is running, so the findings
// that check stored are deleted too.
func TestDB_ItemFindings_ForgetItemWaitsForApply(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]
	e.apply(x)
	tx := e.holdQueueLock(x)
	e.insertMarked(tx, x, y)

	e.runBlocked(tx, func() error { return e.r.ForgetItem(context.Background(), x) })
	if rows := e.rows(); len(rows) != 0 {
		t.Errorf("rows = %+v, want the finding the check stored deleted", rows)
	}
	if e.queue(x).RowPresent {
		t.Error("x still has a queue row")
	}
}

// Two checks that share two both-ways rows and report them in opposite orders
// must not deadlock: ApplyCheck stores its findings in the order of the rows'
// keys. Unsorted, each round has a fair chance of failing with 40P01.
func TestDB_ItemFindings_ApplyStoresInKeyOrder(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]
	for round := 0; round < 25; round++ {
		cx, cy := e.claim(x), e.claim(y)
		errs := make(chan error, 2)
		for _, c := range []struct {
			claim model.ItemCheckClaim
			fs    []model.ItemFindingUpsert
		}{
			{cx, []model.ItemFindingUpsert{finding(model.FindingOverlap, y, "x", "y", "o"), finding(model.FindingConflict, y, "x", "y", "c")}},
			{cy, []model.ItemFindingUpsert{finding(model.FindingConflict, x, "y", "x", "c"), finding(model.FindingOverlap, x, "y", "x", "o")}},
		} {
			go func() {
				errs <- e.r.ApplyCheck(context.Background(), model.ItemCheckApply{
					SubjectID: c.claim.WorkItemID, Seq: c.claim.Seq, InputHash: "h", Findings: c.fs, Now: e.now,
				})
			}()
		}
		for range 2 {
			if err := <-errs; err != nil {
				t.Fatalf("round %d: ApplyCheck: %v", round, err)
			}
		}
	}
	if rows := e.rows(); len(rows) != 2 || !rows[0].reportedBy(x) || !rows[0].reportedBy(y) {
		t.Errorf("rows = %+v, want the two both-ways findings reported by both items", rows)
	}
}

// A check locks every finding naming its subject, in key order, before it
// stores what it reports: while another transaction holds the first of the
// subject's rows, the check waits without holding a later one. Upserting
// first would take the reported row before the others, out of key order, and
// a stop of the other item, locking both in key order, would deadlock with it.
func TestDB_ItemFindings_ApplyLocksFindingsInKeyOrderBeforeUpserting(t *testing.T) {
	e := newFindingEnv(t)
	ctx := context.Background()
	ids := e.items(2)
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	s, o := ids[0], ids[1]
	e.apply(s, finding(model.FindingConflict, o, "s", "o", "c"), finding(model.FindingDuplicate, o, "s", "o", "d"))
	var first, second uuid.UUID // (s, o, conflict) sorts before (s, o, duplicate)
	for _, row := range e.rows() {
		if row.Kind == model.FindingConflict {
			first = row.ID
		} else {
			second = row.ID
		}
	}
	c := e.claim(s)

	holder, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { holder.Rollback() }) //nolint:errcheck // a no-op once committed
	var id uuid.UUID
	if err := holder.QueryRowContext(ctx, `SELECT id FROM item_findings WHERE id = $1 FOR UPDATE`, first).Scan(&id); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		done <- e.r.ApplyCheck(ctx, model.ItemCheckApply{
			SubjectID: s, Seq: c.Seq, InputHash: "h", Now: e.now,
			Findings: []model.ItemFindingUpsert{finding(model.FindingDuplicate, o, "s", "o", "d again")},
		})
	}()
	select {
	case err := <-done:
		t.Fatalf("ApplyCheck returned while the subject's first finding was locked: %v", err)
	case <-time.After(500 * time.Millisecond):
	}

	probe, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = probe.QueryRowContext(ctx, `SELECT id FROM item_findings WHERE id = $1 FOR UPDATE NOWAIT`, second).Scan(&id)
	if rbErr := probe.Rollback(); rbErr != nil {
		t.Fatal(rbErr)
	}
	if err != nil {
		t.Errorf("locking the reported finding while the check waits for the first: %v; want it not yet locked", err)
	}

	if err := holder.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ApplyCheck after the lock was released: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("ApplyCheck still waiting 10s after the lock was released")
	}
	row := e.onlyRow()
	if row.ID != second || row.Explanation != "d again" {
		t.Errorf("row = %+v, want only the duplicate, with the new text", row)
	}
}

func TestDB_ItemCheck_MarkCheckedLeavesFindings(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]
	ctx := context.Background()
	e.applyClaimed(e.claim(x), "h", finding(model.FindingStale, y, "x", "y", "why"))
	before := e.onlyRow()

	c := e.claim(x)
	if err := e.r.MarkChecked(ctx, x, c.Seq, e.now); err != nil {
		t.Fatalf("MarkChecked: %v", err)
	}
	if q := e.queue(x); q.Due != nil || q.FirstAt != nil || q.Leased != nil {
		t.Errorf("row after MarkChecked = %+v, want no due time, first change or lease", q)
	}
	if h := e.hash(x); h == nil || *h != "h" {
		t.Errorf("input_hash = %v, want h", h)
	}
	var checkedAt time.Time
	if err := e.db.QueryRow(`SELECT checked_at FROM item_check_queue WHERE work_item_id = $1`, x).Scan(&checkedAt); err != nil || !checkedAt.Equal(e.now) {
		t.Errorf("checked_at = %v, %v, want %v", checkedAt, err, e.now)
	}
	after := e.onlyRow()
	if after.ID != before.ID || after.Explanation != before.Explanation || after.ReportedByA != before.ReportedByA ||
		after.ReportedByB != before.ReportedByB || after.DismissedAt != nil || !after.CreatedAt.Equal(before.CreatedAt) {
		t.Errorf("finding changed: %+v, want %+v", after, before)
	}

	c = e.claim(x)
	if err := e.r.MarkChecked(ctx, x, c.Seq-1, e.now); err != nil {
		t.Fatalf("MarkChecked with a stale seq: %v", err)
	}
	if q := e.queue(x); q.Due == nil || q.FirstAt == nil {
		t.Errorf("row after a stale MarkChecked = %+v, want the due time kept", q)
	}
}

func TestDB_ItemCheck_ApplyKeepsDueWhenMarkedMidCheck(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	marked, quiet := ids[0], ids[1]

	c := e.claim(marked)
	if err := e.r.MarkDue(context.Background(), []uuid.UUID{marked}, e.now, itemCheckDelay, itemCheckMaxWait); err != nil {
		t.Fatal(err)
	}
	e.applyClaimed(c, "h1")
	if q := e.queue(marked); q.Due == nil || q.FirstAt == nil || q.Leased != nil || q.Seq != c.Seq+1 {
		t.Errorf("marked row = %+v, want it still due, unleased, at seq %d", q, c.Seq+1)
	}
	if h := e.hash(marked); h == nil || *h != "h1" {
		t.Errorf("marked row's input_hash = %v, want h1", h)
	}

	e.applyClaimed(e.claim(quiet), "h2")
	if q := e.queue(quiet); q.Due != nil || q.FirstAt != nil || q.Attempts != 0 || q.NextTry != nil || q.LastError != nil {
		t.Errorf("quiet row = %+v, want nothing due and the retry state cleared", q)
	}
}

func TestDB_ItemCheck_ApplyClearsRetryState(t *testing.T) {
	e := newFindingEnv(t)
	x := e.items(1)[0]
	c := e.claim(x)
	if err := e.r.Retry(context.Background(), x, c.Seq, 2, e.now.Add(time.Hour), "boom"); err != nil {
		t.Fatal(err)
	}
	e.applyClaimed(c, "h")
	if q := e.queue(x); q.Attempts != 0 || q.NextTry != nil || q.LastError != nil || q.Leased != nil {
		t.Errorf("row after a successful check = %+v, want the retry state cleared", q)
	}
}

func TestDB_ItemCheck_ApplyOnClosedSubjectStopsReporting(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(3)
	x, y, z := ids[0], ids[1], ids[2]
	e.apply(y, finding(model.FindingDuplicate, x, "y", "x", "same"))
	e.apply(x, finding(model.FindingDuplicate, y, "x", "y", "same"), finding(model.FindingStale, y, "x", "y", "old"))
	if len(e.rows()) != 2 {
		t.Fatalf("rows = %+v, want 2", e.rows())
	}

	c := e.claim(x)
	e.exec(`UPDATE work_items SET status = 'done' WHERE id = $1`, x)
	e.applyClaimed(c, "late", finding(model.FindingStale, z, "x", "z", "never stored"))

	row := e.onlyRow()
	if row.Kind != model.FindingDuplicate || row.reportedBy(x) || !row.reportedBy(y) {
		t.Errorf("remaining row = %+v, want the duplicate with only y's mark", row)
	}
	if q := e.queue(x); q.Due != nil || q.FirstAt != nil || q.Leased != nil || e.hash(x) != nil {
		t.Errorf("x's queue row = %+v, hash %v, want it stopped", q, e.hash(x))
	}
}

func TestDB_ItemCheck_ApplyOnDeletedSubjectIsNotAnError(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]
	c := e.claim(x)
	e.exec(`UPDATE work_items SET deleted_at = now() WHERE id = $1`, x)
	e.applyClaimed(c, "late", finding(model.FindingStale, y, "x", "y", "never stored"))
	if rows := e.rows(); len(rows) != 0 {
		t.Errorf("rows = %+v, want none", rows)
	}
}

func TestDB_ItemCheck_ApplySkipsDeletedOther(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(3)
	x, y, z := ids[0], ids[1], ids[2]
	c := e.claim(x)
	e.exec(`UPDATE work_items SET deleted_at = now() WHERE id = $1`, y)
	e.applyClaimed(c, "h", finding(model.FindingStale, y, "x", "y", "y is gone"), finding(model.FindingStale, z, "x", "z", "kept"))
	row := e.onlyRow()
	if row.B != z {
		t.Errorf("row = %+v, want only the finding against z", row)
	}
}

func TestDB_ItemFindings_Partners(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(4)
	x, y, z, w := ids[0], ids[1], ids[2], ids[3]
	e.apply(x, finding(model.FindingStale, y, "x", "y", "1"), finding(model.FindingStale, z, "x", "z", "2"))
	e.apply(w, finding(model.FindingStale, x, "w", "x", "3"))
	e.exec(`UPDATE work_items SET status = 'done' WHERE id = $1`, z)

	got, err := e.r.FindingPartners(context.Background(), x)
	if err != nil {
		t.Fatalf("FindingPartners: %v", err)
	}
	want := []uuid.UUID{y, w}
	slices.SortFunc(want, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	if !slices.Equal(got, want) {
		t.Errorf("FindingPartners = %v, want %v (y and w, not the closed z or x itself)", got, want)
	}
}

func TestDB_ItemFindings_ListOrder(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(4)
	x, y, z, w := ids[0], ids[1], ids[2], ids[3]
	medium := finding(model.FindingStale, y, "x", "y", "open medium")
	medium.Confidence = model.FindingConfidenceMedium
	e.apply(x, finding(model.FindingOverlap, w, "x", "w", "dismissed high"), medium, finding(model.FindingStale, z, "x", "z", "open high"))
	for _, f := range e.rows() {
		if f.Explanation == "dismissed high" {
			if _, err := e.r.Dismiss(context.Background(), f.ID, nil, e.now); err != nil {
				t.Fatal(err)
			}
		}
	}

	explanations := func(fs []model.ItemFinding) []string {
		var out []string
		for _, f := range fs {
			out = append(out, f.Explanation)
		}
		return out
	}
	if got, want := explanations(e.list(x, true)), []string{"open high", "open medium", "dismissed high"}; !slices.Equal(got, want) {
		t.Errorf("ListForItem(x, true) = %v, want %v", got, want)
	}
	if got, want := explanations(e.list(x, false)), []string{"open high", "open medium"}; !slices.Equal(got, want) {
		t.Errorf("ListForItem(x, false) = %v, want %v", got, want)
	}
	if c := e.count(x); c[x] != 2 {
		t.Errorf("CountOpen = %v, want x: 2", c)
	}
	dismissed := e.list(x, true)[2]
	if dismissed.DismissedAt == nil || dismissed.DismissedBy != nil || dismissed.Confidence != model.FindingConfidenceHigh {
		t.Errorf("dismissed finding = %+v, want a dismissal time, no dismisser and high confidence", dismissed)
	}
}

func TestDB_ItemFindings_DismissAndRestore(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]
	ctx := context.Background()
	e.apply(x, finding(model.FindingStale, y, "x", "y", "why"))
	id := e.onlyRow().ID

	if got, err := e.r.Restore(ctx, id); err != nil || got != model.FindingRestoreUnchanged {
		t.Errorf("Restore of an open finding = %q, %v, want unchanged", got, err)
	}
	at := e.now.Add(time.Minute)
	if changed, err := e.r.Dismiss(ctx, id, &e.User, at); err != nil || !changed {
		t.Fatalf("Dismiss = %v, %v, want true", changed, err)
	}
	row := e.onlyRow()
	requireTime(t, "dismissed_at", row.DismissedAt, at)
	if row.DismissedBy == nil || *row.DismissedBy != e.User {
		t.Errorf("dismissed_by = %v, want %s", row.DismissedBy, e.User)
	}
	if changed, err := e.r.Dismiss(ctx, id, &e.User, at.Add(time.Hour)); err != nil || changed {
		t.Errorf("second Dismiss = %v, %v, want false", changed, err)
	}
	requireTime(t, "dismissed_at after a second Dismiss", e.onlyRow().DismissedAt, at)

	if got, err := e.r.Restore(ctx, id); err != nil || got != model.FindingRestored {
		t.Fatalf("Restore = %q, %v, want restored", got, err)
	}
	if row := e.onlyRow(); row.DismissedAt != nil || row.DismissedBy != nil || !row.ReportedByA {
		t.Errorf("row after Restore = %+v, want it open and still reported", row)
	}

	// A dismissed finding nobody reports any more is deleted on restore.
	if _, err := e.r.Dismiss(ctx, id, nil, at); err != nil {
		t.Fatal(err)
	}
	e.apply(x)
	e.onlyRow()
	if got, err := e.r.Restore(ctx, id); err != nil || got != model.FindingRestoreRemoved {
		t.Errorf("Restore of an unreported finding = %q, %v, want removed", got, err)
	}
	if rows := e.rows(); len(rows) != 0 {
		t.Errorf("rows after restoring an unreported finding = %+v, want none", rows)
	}
	if changed, err := e.r.Dismiss(ctx, uuid.New(), nil, at); err != nil || changed {
		t.Errorf("Dismiss of an unknown finding = %v, %v, want false", changed, err)
	}
}

// A restore whose un-dismiss statement finds the finding unreported (a check
// stopped reporting it, or has not yet reported it again) must not bring it
// back: the un-dismiss touches nothing and the delete removes the row.
func TestDB_ItemFindings_RestoreOfAnUnreportedFindingNeverReopensIt(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]
	ctx := context.Background()
	e.apply(x, finding(model.FindingStale, y, "x", "y", "why"))
	id := e.onlyRow().ID
	if _, err := e.r.Dismiss(ctx, id, nil, e.now); err != nil {
		t.Fatal(err)
	}
	e.apply(x) // nobody reports it any more; the dismissal keeps the row
	if row := e.onlyRow(); row.ReportedByA || row.ReportedByB || row.DismissedAt == nil {
		t.Fatalf("row = %+v, want dismissed and unreported", row)
	}

	res, err := e.r.db.ExecContext(ctx, itemFindingRestoreQuery, id)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 0 {
		t.Fatalf("the un-dismiss statement changed %d rows of an unreported finding, want 0", n)
	}
	if row := e.onlyRow(); row.DismissedAt == nil {
		t.Fatalf("row = %+v, want it still dismissed", row)
	}

	if got, err := e.r.Restore(ctx, id); err != nil || got != model.FindingRestoreRemoved {
		t.Fatalf("Restore = %q, %v, want removed", got, err)
	}
	if rows := e.rows(); len(rows) != 0 {
		t.Fatalf("rows = %+v, want the unreported finding deleted", rows)
	}
	// A second restore finds nothing to do.
	if got, err := e.r.Restore(ctx, id); err != nil || got != model.FindingRestoreUnchanged {
		t.Errorf("second Restore = %q, %v, want unchanged", got, err)
	}
}

// Restore's three outcomes, one call after another: a dismissed finding some
// item reports is restored, a dismissed one nobody reports is deleted, and one
// that is not dismissed is left as it is.
func TestDB_ItemFindings_RestoreOutcomes(t *testing.T) {
	for _, c := range []struct {
		name               string
		dismiss, unreport  bool
		want               model.FindingRestoreResult
		wantRow, wantShown bool
	}{
		{"dismissed and reported", true, false, model.FindingRestored, true, true},
		{"dismissed and unreported", true, true, model.FindingRestoreRemoved, false, false},
		{"not dismissed", false, false, model.FindingRestoreUnchanged, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newFindingEnv(t)
			ids := e.items(2)
			x, y := ids[0], ids[1]
			ctx := context.Background()
			e.apply(x, finding(model.FindingStale, y, "x", "y", "why"))
			id := e.onlyRow().ID
			if c.dismiss {
				if _, err := e.r.Dismiss(ctx, id, nil, e.now); err != nil {
					t.Fatal(err)
				}
			}
			if c.unreport {
				e.apply(x)
			}

			got, err := e.r.Restore(ctx, id)
			if err != nil || got != c.want {
				t.Fatalf("Restore = %q, %v, want %q", got, err, c.want)
			}
			rows := e.rows()
			if (len(rows) == 1) != c.wantRow {
				t.Fatalf("rows = %+v, want a row: %v", rows, c.wantRow)
			}
			if c.wantRow && rows[0].DismissedAt != nil {
				t.Errorf("row = %+v, want it not dismissed", rows[0])
			}
			if got := e.list(x, false); (len(got) == 1) != c.wantShown {
				t.Errorf("ListForItem(x) = %+v, want it shown: %v", got, c.wantShown)
			}
		})
	}
}

// A check that reports a dismissed finding again while a restore runs, after
// the restore's un-dismiss found it unreported and before its delete reads it,
// leaves the delete nothing to do; the restore then clears the dismissal of
// the finding that is reported again. The check's uncommitted report holds
// the row, so the delete waits for it: the un-dismiss skips a row whose
// committed version does not match without waiting, and the delete, which
// does match it, waits and then re-reads the reported row.
func TestDB_ItemFindings_RestoreRacingAReportRestoresIt(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(2)
	x, y := ids[0], ids[1]
	ctx := context.Background()
	e.apply(x, finding(model.FindingStale, y, "x", "y", "why"))
	id := e.onlyRow().ID
	if _, err := e.r.Dismiss(ctx, id, nil, e.now); err != nil {
		t.Fatal(err)
	}
	e.apply(x) // nobody reports it; the dismissal keeps the row

	report := e.holdQueueLock(x)
	if _, err := report.ExecContext(ctx, `UPDATE item_findings SET reported_by_a = true WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	type result struct {
		got model.FindingRestoreResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		got, err := e.r.Restore(ctx, id)
		done <- result{got, err}
	}()
	select {
	case r := <-done:
		t.Fatalf("Restore returned while the report held the row: %q, %v", r.got, r.err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := report.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil || r.got != model.FindingRestored {
			t.Errorf("Restore = %q, %v, want restored", r.got, r.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Restore still waiting 10s after the report committed")
	}
	if row := e.onlyRow(); row.DismissedAt != nil || !row.ReportedByA {
		t.Errorf("row = %+v, want it reported and no longer dismissed", row)
	}
}

func TestDB_ItemFindings_GetForItem(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(3)
	x, y, z := ids[0], ids[1], ids[2]
	ctx := context.Background()
	e.apply(x, finding(model.FindingConflict, y, "x", "y", "both"), finding(model.FindingStale, z, "x", "z", "one way"))
	var bothID, staleID uuid.UUID
	for _, f := range e.rows() {
		if f.Kind == model.FindingConflict {
			bothID = f.ID
		} else {
			staleID = f.ID
		}
	}

	for _, item := range []uuid.UUID{x, y} {
		got, err := e.r.GetForItem(ctx, item, bothID)
		if err != nil || got.ID != bothID || got.Kind != model.FindingConflict || got.Explanation != "both" {
			t.Errorf("GetForItem(%s, both-ways) = %+v, %v", item, got, err)
		}
	}
	got, err := e.r.GetForItem(ctx, x, staleID)
	if err != nil || got.Statement != "x" || got.OtherStatement != "z" || got.Other.ID != z {
		t.Errorf("GetForItem(x, stale) = %+v, %v", got, err)
	}
	for name, c := range map[string]struct{ item, finding uuid.UUID }{
		"the b item of a stale": {z, staleID},
		"an item not on it":     {y, staleID},
		"a random item":         {uuid.New(), bothID},
		"an unknown finding":    {x, uuid.New()},
	} {
		if got, err := e.r.GetForItem(ctx, c.item, c.finding); !errors.Is(err, model.ErrNotFound) || got != nil {
			t.Errorf("GetForItem(%s) = %+v, %v, want model.ErrNotFound", name, got, err)
		}
	}

	// A dismissed finding is still found.
	if _, err := e.r.Dismiss(ctx, bothID, nil, e.now); err != nil {
		t.Fatal(err)
	}
	if got, err := e.r.GetForItem(ctx, x, bothID); err != nil || got.DismissedAt == nil {
		t.Errorf("GetForItem of a dismissed finding = %+v, %v", got, err)
	}
}

func TestDB_ItemCheck_MarkAllOpenDue(t *testing.T) {
	e := newFindingEnv(t)
	open, fresh := e.item(e.P1, "open", "open"), e.item(e.P1, "open", "fresh")
	closing, gone := e.item(e.P1, "open", "closing"), e.item(e.P1, "open", "gone")
	e.apply(closing, finding(model.FindingDuplicate, open, "c", "o", "same"), finding(model.FindingStale, open, "c", "o", "only closing"))
	e.apply(open, finding(model.FindingDuplicate, closing, "o", "c", "same"), finding(model.FindingStale, gone, "o", "g", "about gone"))
	if len(e.rows()) != 3 {
		t.Fatalf("rows = %+v, want 3", e.rows())
	}
	e.exec(`UPDATE work_items SET status = 'done' WHERE id = $1`, closing)
	e.exec(`UPDATE work_items SET deleted_at = now() WHERE id = $1`, gone)

	now := e.now.Add(24 * time.Hour)
	n, err := e.r.MarkAllOpenDue(context.Background(), now)
	if err != nil {
		t.Fatalf("MarkAllOpenDue: %v", err)
	}
	var openItems int64 // the seeded world holds open items besides this test's
	if err := e.db.QueryRow(`SELECT count(*) FROM work_item_categories WHERE category IN ('todo', 'in_progress')`).Scan(&openItems); err != nil {
		t.Fatal(err)
	}
	if n != openItems || n < 2 {
		t.Errorf("MarkAllOpenDue = %d, want the %d open items", n, openItems)
	}
	var due int64
	if err := e.db.QueryRow(`SELECT count(*) FROM item_check_queue WHERE due_at = $1`, now).Scan(&due); err != nil || due != openItems {
		t.Errorf("%d queue rows are due at now (%v), want %d", due, err, openItems)
	}
	for _, id := range []uuid.UUID{open, fresh} {
		q := e.queue(id)
		if !q.RowPresent {
			t.Errorf("open item %s has no queue row", id)
			continue
		}
		requireTime(t, "due_at", q.Due, now)
		requireTime(t, "first_change_at", q.FirstAt, now)
	}
	if h := e.hash(closing); h != nil {
		t.Errorf("the closed item's input_hash = %q, want it cleared", *h)
	}
	if h := e.hash(open); h == nil {
		t.Error("the open item's input_hash was cleared")
	}
	row := e.onlyRow()
	if row.Kind != model.FindingDuplicate || row.reportedBy(closing) || !row.reportedBy(open) {
		t.Errorf("remaining row = %+v, want the duplicate with only the open item's mark", row)
	}
}

// The backfill takes the queue-row locks before it touches a finding, in the
// order ApplyCheck takes them: while a check holds an open item's queue row,
// the backfill waits without holding any finding row, so neither can wait for
// the other in a cycle.
func TestDB_ItemCheck_MarkAllOpenDueLocksQueueRowsFirst(t *testing.T) {
	e := newFindingEnv(t)
	ctx := context.Background()
	ids := e.items(2)
	x, gone := ids[0], ids[1]
	e.apply(x, finding(model.FindingStale, gone, "x", "g", "about gone"))
	findingID := e.onlyRow().ID
	if _, err := e.db.ExecContext(ctx, `UPDATE work_items SET deleted_at = now() WHERE id = $1`, gone); err != nil {
		t.Fatal(err)
	}
	held := e.holdQueueLock(x)

	done := make(chan error, 1)
	go func() {
		_, err := e.r.MarkAllOpenDue(ctx, e.now.Add(time.Hour))
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("MarkAllOpenDue returned while x's queue row was locked: %v", err)
	case <-time.After(500 * time.Millisecond):
	}

	probe, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var locked uuid.UUID
	err = probe.QueryRowContext(ctx, `SELECT id FROM item_findings WHERE id = $1 FOR UPDATE NOWAIT`, findingID).Scan(&locked)
	if rbErr := probe.Rollback(); rbErr != nil {
		t.Fatal(rbErr)
	}
	if err != nil {
		t.Errorf("locking the finding the backfill deletes, while the backfill waits: %v; want it not yet locked", err)
	}

	if err := held.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("MarkAllOpenDue after the lock was released: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("MarkAllOpenDue still waiting 10s after the lock was released")
	}
	if rows := e.rows(); len(rows) != 0 {
		t.Errorf("rows = %+v, want the finding naming the deleted item deleted", rows)
	}
}

// The has_problems list filter and the open count are two queries for one rule;
// a finding shown by one and not the other would show a row with no badge, or a
// badge the filter never finds.
func TestDB_WorkItemList_HasProblemsAgreesWithCountOpen(t *testing.T) {
	e := newFindingEnv(t)
	ids := e.items(7)
	a, b, c, d, self, f, g := ids[0], ids[1], ids[2], ids[3], ids[4], ids[5], ids[6]
	e.apply(a, finding(model.FindingConflict, b, "a", "b", "why"))
	e.apply(c, finding(model.FindingStale, d, "c", "d", "why"))
	e.apply(self, finding(model.FindingSelfStale, self, "e", "e", "why"))
	e.apply(f, finding(model.FindingDuplicate, g, "f", "g", "why"))
	// A both-ways finding is stored with its items in UUID order, so f may be
	// item a or item b of its row: pick the row by kind, and require exactly one.
	dismissed := 0
	for _, row := range e.rows() {
		if row.Kind != model.FindingDuplicate {
			continue
		}
		if changed, err := e.r.Dismiss(context.Background(), row.ID, &e.User, e.now); err != nil || !changed {
			t.Fatalf("Dismiss = %v, %v", changed, err)
		}
		dismissed++
	}
	if dismissed != 1 {
		t.Fatalf("dismissed %d duplicate findings, want exactly 1", dismissed)
	}

	items := NewWorkItemRepository(e.db)
	listed := func() []uuid.UUID {
		t.Helper()
		res, err := items.List(context.Background(), e.P1, &model.WorkItemFilter{
			HasProblems: true, Limit: 100, Sort: "created_at", Order: "desc",
		})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		var got []uuid.UUID
		for _, it := range res.Items {
			got = append(got, it.ID)
		}
		return got
	}
	counted := func() []uuid.UUID {
		var got []uuid.UUID
		for id, n := range e.count(ids...) {
			if n > 0 {
				got = append(got, id)
			}
		}
		return got
	}
	same := func(step string, want ...uuid.UUID) {
		t.Helper()
		l, n := listed(), counted()
		for _, got := range [][]uuid.UUID{l, n} {
			slices.SortFunc(got, func(x, y uuid.UUID) int { return slices.Compare(x[:], y[:]) })
		}
		slices.SortFunc(want, func(x, y uuid.UUID) int { return slices.Compare(x[:], y[:]) })
		if !slices.Equal(l, want) || !slices.Equal(n, want) {
			t.Errorf("%s: list = %v, count > 0 = %v, want %v", step, l, n, want)
		}
	}

	same("open findings", a, b, c, self)

	e.exec(`UPDATE work_items SET deleted_at = now() WHERE id = $1`, b)
	same("b deleted", c, self)

	e.exec(`UPDATE work_items SET status = 'done' WHERE id = $1`, c)
	same("c done", self)
}
