package repository

// The tests in this file need Postgres: they are TestDB_* tests, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. They run the
// loom set-up queries against the real tables: the guarantee that a workspace
// set by hand is never overwritten lives in SQL alone.

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
)

// loomSetupRepo inserts a repository of namespace n1 named name; it is
// assigned to project p1 (a live project of the namespace) unless noProject.
func loomSetupRepo(t *testing.T, db *sql.DB, w labelWorld, name string, deleted, noProject bool, workspace *string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := db.QueryRow(`INSERT INTO source_repositories (namespace_id, name, url, provider, created_by, loom_workspace, deleted_at)
		VALUES ($1, $2, 'https://example.com/' || $2, 'generic', $3, $4, CASE WHEN $5 THEN now() END) RETURNING id`,
		w.N1, name, w.User, workspace, deleted).Scan(&id); err != nil {
		t.Fatalf("seeding repository %s: %v", name, err)
	}
	if !noProject {
		if _, err := db.Exec(`INSERT INTO project_source_repositories (project_id, source_repository_id) VALUES ($1, $2)`, w.P1, id); err != nil {
			t.Fatalf("assigning repository %s: %v", name, err)
		}
	}
	return id
}

// loomSetupRow inserts a pending set-up row for the repository, due at next.
func loomSetupRow(t *testing.T, db *sql.DB, repoID uuid.UUID, next time.Time) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO repository_loom_setups (source_repository_id, state, next_attempt_at)
		VALUES ($1, 'pending', $2)`, repoID, next); err != nil {
		t.Fatalf("seeding a set-up row: %v", err)
	}
}

// loomSetupMirror inserts a mirror row, synced once unless syncedAt is nil.
func loomSetupMirror(t *testing.T, db *sql.DB, repoID uuid.UUID, syncedAt *time.Time) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO repository_mirrors (source_repository_id, status, last_synced_at)
		VALUES ($1, 'ok', $2)`, repoID, syncedAt); err != nil {
		t.Fatalf("seeding a mirror: %v", err)
	}
}

func loomSetupRowCount(t *testing.T, db *sql.DB, repoID uuid.UUID) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM repository_loom_setups WHERE source_repository_id = $1`, repoID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func loomWorkspaceOf(t *testing.T, db *sql.DB, repoID uuid.UUID) *string {
	t.Helper()
	var ws *string
	if err := db.QueryRow(`SELECT loom_workspace FROM source_repositories WHERE id = $1`, repoID).Scan(&ws); err != nil {
		t.Fatal(err)
	}
	return ws
}

func TestDB_LoomSetup_Complete(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSetupRepository(db)
	ctx := context.Background()
	now := time.Now().UTC()
	handSet := "by-hand"

	t.Run("a repository with no workspace gets it and loses its row", func(t *testing.T) {
		id := loomSetupRepo(t, db, w, "normal", false, false, nil)
		loomSetupRow(t, db, id, now)
		set, err := r.Complete(ctx, id, "loom-ws")
		if err != nil || !set {
			t.Fatalf("Complete = %v, %v; want true", set, err)
		}
		if ws := loomWorkspaceOf(t, db, id); ws == nil || *ws != "loom-ws" {
			t.Errorf("loom_workspace = %v, want loom-ws", ws)
		}
		if n := loomSetupRowCount(t, db, id); n != 0 {
			t.Errorf("%d set-up rows left, want 0", n)
		}
	})

	t.Run("a workspace set by hand is kept, the row goes, and it answers false", func(t *testing.T) {
		id := loomSetupRepo(t, db, w, "by-hand", false, false, &handSet)
		loomSetupRow(t, db, id, now)
		set, err := r.Complete(ctx, id, "loom-ws")
		if err != nil || set {
			t.Fatalf("Complete = %v, %v; want false", set, err)
		}
		if ws := loomWorkspaceOf(t, db, id); ws == nil || *ws != handSet {
			t.Errorf("loom_workspace = %v, want %s kept", ws, handSet)
		}
		if n := loomSetupRowCount(t, db, id); n != 0 {
			t.Errorf("%d set-up rows left, want 0", n)
		}
	})

	t.Run("a soft-deleted repository is not set and its row goes", func(t *testing.T) {
		id := loomSetupRepo(t, db, w, "gone", true, false, nil)
		loomSetupRow(t, db, id, now)
		set, err := r.Complete(ctx, id, "loom-ws")
		if err != nil || set {
			t.Fatalf("Complete = %v, %v; want false", set, err)
		}
		if ws := loomWorkspaceOf(t, db, id); ws != nil {
			t.Errorf("loom_workspace = %v, want none", *ws)
		}
		if n := loomSetupRowCount(t, db, id); n != 0 {
			t.Errorf("%d set-up rows left, want 0", n)
		}
	})
}

func TestDB_LoomSetup_ListDue(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSetupRepository(db)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	synced := now.Add(-time.Hour)
	handSet := "by-hand"

	// due makes a repository that qualifies in every way, due `ago` before now.
	due := func(name string, ago time.Duration) uuid.UUID {
		id := loomSetupRepo(t, db, w, name, false, false, nil)
		loomSetupMirror(t, db, id, &synced)
		loomSetupRow(t, db, id, now.Add(-ago))
		return id
	}
	third := due("third", time.Minute)
	first := due("first", 3*time.Minute)
	second := due("second", 2*time.Minute)

	// The ones that must not come back.
	notDue := loomSetupRepo(t, db, w, "not-due", false, false, nil)
	loomSetupMirror(t, db, notDue, &synced)
	loomSetupRow(t, db, notDue, now.Add(time.Minute))

	deleted := loomSetupRepo(t, db, w, "deleted", true, false, nil)
	loomSetupMirror(t, db, deleted, &synced)
	loomSetupRow(t, db, deleted, now.Add(-time.Hour))

	withWorkspace := loomSetupRepo(t, db, w, "with-workspace", false, false, &handSet)
	loomSetupMirror(t, db, withWorkspace, &synced)
	loomSetupRow(t, db, withWorkspace, now.Add(-time.Hour))

	noProject := loomSetupRepo(t, db, w, "no-project", false, true, nil)
	loomSetupMirror(t, db, noProject, &synced)
	loomSetupRow(t, db, noProject, now.Add(-time.Hour))

	deletedProject := loomSetupRepo(t, db, w, "deleted-project", false, true, nil)
	if _, err := db.Exec(`INSERT INTO project_source_repositories (project_id, source_repository_id) VALUES ($1, $2)`, w.P5, deletedProject); err != nil {
		t.Fatal(err)
	}
	loomSetupMirror(t, db, deletedProject, &synced)
	loomSetupRow(t, db, deletedProject, now.Add(-time.Hour))

	neverSynced := loomSetupRepo(t, db, w, "never-synced", false, false, nil)
	loomSetupMirror(t, db, neverSynced, nil)
	loomSetupRow(t, db, neverSynced, now.Add(-time.Hour))

	noMirror := loomSetupRepo(t, db, w, "no-mirror", false, false, nil)
	loomSetupRow(t, db, noMirror, now.Add(-time.Hour))

	got, err := r.ListDue(ctx, now, 10)
	if err != nil {
		t.Fatal(err)
	}
	want := []uuid.UUID{first, second, third}
	if len(got) != len(want) {
		t.Fatalf("ListDue returned %d rows, want %d: %+v", len(got), len(want), got)
	}
	for i, row := range got {
		if row.RepoID != want[i] {
			t.Errorf("row %d = %s, want %s (ordered by next_attempt_at)", i, row.RepoID, want[i])
		}
	}

	got, err = r.ListDue(ctx, now, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].RepoID != first || got[1].RepoID != second {
		t.Errorf("with limit 2: %+v, want the two oldest", got)
	}
}

func TestDB_LoomSetup_Postpone(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLoomSetupRepository(db)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	id := loomSetupRepo(t, db, w, "postponed", false, false, nil)
	loomSetupRow(t, db, id, now.Add(-time.Minute))
	if err := r.RecordFailed(ctx, id, "loom_clone_failed", "no space", true, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	next := now.Add(10 * time.Minute)
	if err := r.Postpone(ctx, id, next); err != nil {
		t.Fatal(err)
	}
	got, err := r.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !got.NextAttemptAt.Equal(next) {
		t.Errorf("NextAttemptAt = %v, want %v", got.NextAttemptAt, next)
	}
	if got.State != "failed" || got.Attempts != 1 || got.ErrorKey == nil || *got.ErrorKey != "loom_clone_failed" || got.Detail == nil || *got.Detail != "no space" {
		t.Errorf("state, error and attempts must stay: %+v", got)
	}
	due, err := r.ListDue(ctx, now, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range due {
		if row.RepoID == id {
			t.Error("a postponed row is not due")
		}
	}
}
