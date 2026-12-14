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
