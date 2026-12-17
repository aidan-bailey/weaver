package repository

// The tests in this file need Postgres: they are TestDB_* tests, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. They run the
// merge columns' statements against the real table.

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

func TestDB_SetBranch_StoresOnce(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()

	var id uuid.UUID
	if err := db.QueryRow(`INSERT INTO loom_sessions (work_item_id, loom_workspace, title, status)
		VALUES ($1, 'ws', 'session', 'running') RETURNING id`, w.I1).Scan(&id); err != nil {
		t.Fatalf("seeding a session: %v", err)
	}

	for _, branch := range []string{"a", "b"} {
		if err := r.SetBranch(ctx, id, branch); err != nil {
			t.Fatalf("SetBranch(%q): %v", branch, err)
		}
	}

	got, err := r.GetForItem(ctx, id, w.I1)
	if err != nil {
		t.Fatalf("GetForItem: %v", err)
	}
	if got.Branch == nil || *got.Branch != "a" {
		t.Errorf("Branch = %v, want a (the first write stays)", got.Branch)
	}
	if got.MergedAt != nil || got.MergeCommit != nil {
		t.Errorf("MergedAt = %v, MergeCommit = %v, want both nil", got.MergedAt, got.MergeCommit)
	}
}

func TestDB_PendingMerges_AndSetMergedOnce(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	// seed inserts a session; a nil repo means no repository, a nil branch no branch,
	// and a nil endedAgo a live session. Live sessions need their own work item.
	seed := func(item uuid.UUID, repo *uuid.UUID, branch *string, endedAgo *time.Duration, createdAgo time.Duration) uuid.UUID {
		t.Helper()
		var ended *time.Time
		if endedAgo != nil {
			e := now.Add(-*endedAgo)
			ended = &e
		}
		var id uuid.UUID
		if err := db.QueryRow(`INSERT INTO loom_sessions (work_item_id, source_repository_id, loom_workspace, title, status, branch, ended_at, created_at)
			VALUES ($1, $2, 'ws', 'session', 'running', $3, $4, $5) RETURNING id`,
			item, repo, branch, ended, now.Add(-createdAgo)).Scan(&id); err != nil {
			t.Fatalf("seeding a session: %v", err)
		}
		return id
	}
	br := func(s string) *string { return &s }
	ago := func(d time.Duration) *time.Duration { return &d }
	day := 24 * time.Hour

	b := seed(w.I1, &w.R1, br("b"), ago(2*day), 5*day)
	seed(w.I1, &w.R1, br("c"), ago(40*day), 50*day)
	a := seed(w.I1, &w.R1, br("a"), nil, 3*day)
	seed(w.I2, &w.R1, nil, nil, 3*day)
	seed(w.I3, &w.R3, br("e"), nil, 3*day)
	seed(w.I4, nil, br("f"), nil, 3*day)

	got, err := r.PendingMerges(ctx, now.Add(-30*day))
	if err != nil {
		t.Fatalf("PendingMerges: %v", err)
	}
	var ids []uuid.UUID
	for _, p := range got {
		ids = append(ids, p.SessionID)
	}
	if want := []uuid.UUID{b, a}; !slices.Equal(ids, want) {
		t.Fatalf("PendingMerges = %v, want %v (b then a: created_at order)", ids, want)
	}
	if got[0].RepositoryID != w.R1 || got[0].Branch != "b" || !got[0].StartedAt.Equal(now.Add(-5*day)) {
		t.Errorf("first row = %+v, want repository %v, branch b, started %v", got[0], w.R1, now.Add(-5*day))
	}

	t1, t2 := now.Add(-time.Hour), now
	for _, c := range []struct {
		at     time.Time
		commit string
	}{{t1, "h1"}, {t2, "h2"}} {
		if err := r.SetMerged(ctx, a, c.at, c.commit); err != nil {
			t.Fatalf("SetMerged(%q): %v", c.commit, err)
		}
	}
	row, err := r.GetForItem(ctx, a, w.I1)
	if err != nil {
		t.Fatalf("GetForItem: %v", err)
	}
	if row.MergedAt == nil || !row.MergedAt.Equal(t1) || row.MergeCommit == nil || *row.MergeCommit != "h1" {
		t.Errorf("MergedAt = %v, MergeCommit = %v, want %v and h1 (the first write stays)", row.MergedAt, row.MergeCommit, t1)
	}

	got, err = r.PendingMerges(ctx, now.Add(-30*day))
	if err != nil {
		t.Fatalf("PendingMerges after the merge: %v", err)
	}
	if len(got) != 1 || got[0].SessionID != b {
		t.Errorf("PendingMerges after the merge = %+v, want only b", got)
	}
}

func TestDB_LatestAcross(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSessionRepository(db)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	day := 24 * time.Hour

	// seed inserts a session created createdAgo ago; ended sessions end an hour after.
	seed := func(item uuid.UUID, ended bool, createdAgo time.Duration) uuid.UUID {
		t.Helper()
		created := now.Add(-createdAgo)
		var endedAt *time.Time
		if ended {
			e := created.Add(time.Hour)
			endedAt = &e
		}
		var id uuid.UUID
		if err := db.QueryRow(`INSERT INTO loom_sessions (work_item_id, loom_workspace, title, status, ended_at, created_at)
			VALUES ($1, 'ws', 'session', 'running', $2, $3) RETURNING id`, item, endedAt, created).Scan(&id); err != nil {
			t.Fatalf("seeding a session: %v", err)
		}
		return id
	}
	var deletedItem uuid.UUID
	if err := db.QueryRow(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id, deleted_at)
		VALUES ($1, 100, 'SEED-100', 'task', 'gone', $2, now()) RETURNING id`, w.P1, w.User).Scan(&deletedItem); err != nil {
		t.Fatalf("seeding a deleted item: %v", err)
	}

	aOlder := seed(w.I1, true, 5*day)  // item A: an older ended session ...
	aLatest := seed(w.I1, true, 2*day) // ... and a later one, merged
	bLive := seed(w.I2, false, 4*day)  // item B: a live session ...
	bEnded := seed(w.I2, true, 1*day)  // ... and an ended one created after it
	seed(w.I3, true, 3*day)            // item C: a project outside the scope
	seed(deletedItem, true, 3*day)     // item D: soft-deleted

	mergedAt := now.Add(-time.Hour)
	if _, err := db.Exec(`UPDATE loom_sessions SET branch = 'agent/a', merged_at = $2, merge_commit = 'c0ffee' WHERE id = $1`,
		aLatest, mergedAt); err != nil {
		t.Fatalf("seeding the merge columns: %v", err)
	}

	scope := []uuid.UUID{w.P1, w.P2}
	got, hasMore, err := r.LatestAcross(ctx, scope, nil, 10)
	if err != nil {
		t.Fatalf("LatestAcross: %v", err)
	}
	var ids []uuid.UUID
	for _, s := range got {
		ids = append(ids, s.ID)
	}
	if want := []uuid.UUID{aLatest, bLive}; !slices.Equal(ids, want) || hasMore {
		t.Fatalf("LatestAcross = %v (hasMore %v), want %v (A's later session, B's live one, newest first) and no more", ids, hasMore, want)
	}
	if got[0].ProjectID != w.P1 || got[0].ItemNumber != 1 || got[0].ItemTitle != "seed" {
		t.Errorf("first row's joined columns = project %v number %d title %q, want item A's", got[0].ProjectID, got[0].ItemNumber, got[0].ItemTitle)
	}
	if a := got[0]; a.Branch == nil || *a.Branch != "agent/a" || a.MergedAt == nil || !a.MergedAt.Equal(mergedAt) ||
		a.MergeCommit == nil || *a.MergeCommit != "c0ffee" {
		t.Errorf("A's merge columns = branch %v merged %v commit %v, want agent/a, %v and c0ffee", a.Branch, a.MergedAt, a.MergeCommit, mergedAt)
	}
	if b := got[1]; b.Branch != nil || b.MergedAt != nil || b.MergeCommit != nil {
		t.Errorf("B's merge columns = branch %v merged %v commit %v, want all nil", b.Branch, b.MergedAt, b.MergeCommit)
	}

	page, hasMore, err := r.LatestAcross(ctx, scope, nil, 1)
	if err != nil || len(page) != 1 || page[0].ID != aLatest || !hasMore {
		t.Fatalf("first page = %+v, hasMore %v, err %v, want A's later session and hasMore", page, hasMore, err)
	}
	page, hasMore, err = r.LatestAcross(ctx, scope, &page[0].ID, 1)
	if err != nil || len(page) != 1 || page[0].ID != bLive || hasMore {
		t.Fatalf("second page = %+v, hasMore %v, err %v, want B's live session and no more", page, hasMore, err)
	}

	// A cursor that is no longer an item's latest session (B's ended one,
	// superseded by its live one) still pages: the rows older than it follow.
	page, hasMore, err = r.LatestAcross(ctx, scope, &bEnded, 10)
	ids = ids[:0]
	for _, s := range page {
		ids = append(ids, s.ID)
	}
	if want := []uuid.UUID{aLatest, bLive}; err != nil || !slices.Equal(ids, want) || hasMore {
		t.Fatalf("page after B's ended session = %v, hasMore %v, err %v, want %v and no more", ids, hasMore, err, want)
	}
	// A's older session is older than every latest row, so nothing follows it.
	page, hasMore, err = r.LatestAcross(ctx, scope, &aOlder, 10)
	if err != nil || len(page) != 0 || hasMore {
		t.Fatalf("page after A's older session = %+v, hasMore %v, err %v, want none", page, hasMore, err)
	}
}
