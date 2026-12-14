package repository

// The tests in this file need Postgres: they are TestDB_* tests, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. They run the
// merge columns' statements against the real table.

import (
	"context"
	"testing"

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
