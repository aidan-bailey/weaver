package repository

// TestDB_* tests: they need Postgres, so `go test` skips them without
// WEAVER_TEST_DATABASE_URL and `make test-db` runs them.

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

// newPull inserts a pull request of the given state into repository repoID
// (number n), with a GitHub number when ghNumber is not 0 and closed at
// closedAt when that is not nil, and returns its ID.
func (w ciWorld) newPull(t *testing.T, db *sql.DB, repoID uuid.UUID, n int, state string, ghNumber int, closedAt *time.Time) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := db.QueryRow(`INSERT INTO pull_requests (id, source_repository_id, number, project_id, head_branch, base_branch,
			title, state, github_number, closed_at)
		VALUES (gen_random_uuid(), $1, $2::int, $3, 'feature-' || $2::int::text, 'main', 'title', $4, NULLIF($5::int, 0), $6) RETURNING id`,
		repoID, n, w.Project, state, ghNumber, closedAt).Scan(&id); err != nil {
		t.Fatalf("seeding %s pull request %d: %v", state, n, err)
	}
	return id
}

func TestDB_PullSync_Claim(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubPullSyncRepository(db)
	now := time.Now().UTC()
	closedWindow := now.Add(-model.PullSyncClosedWindow)
	claim := func(staleBefore time.Time) *model.PullSyncClaim {
		t.Helper()
		c, err := repo.ClaimDue(ctx, staleBefore, closedWindow, 3*time.Minute)
		if err != nil {
			t.Fatalf("ClaimDue: %v", err)
		}
		return c
	}
	stale := now.Add(-time.Minute)

	t.Run("a repository with no pull request is never claimed", func(t *testing.T) {
		if got := claim(stale); got != nil {
			t.Fatalf("claimed %v, want nothing", got.Repo.ID)
		}
	})

	t.Run("a merged or a long-closed pull request does not make a repository due", func(t *testing.T) {
		recent := now.Add(-time.Hour)
		old := now.Add(-model.PullSyncClosedWindow - time.Hour)
		w.newPull(t, db, w.Repo, 1, "merged", 11, &recent)
		w.newPull(t, db, w.Repo, 2, "closed", 12, &old)
		// Closed within the window but never sent to GitHub: nothing to poll.
		w.newPull(t, db, w.Repo, 3, "closed", 0, &recent)
		if got := claim(stale); got != nil {
			t.Fatalf("claimed %v, want nothing", got.Repo.ID)
		}
		if _, err := db.Exec(`DELETE FROM pull_requests`); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("a pull request closed within the window with a GitHub number makes it due", func(t *testing.T) {
		recent := now.Add(-time.Hour)
		w.newPull(t, db, w.Repo, 1, "closed", 11, &recent)
		got := claim(stale)
		if got == nil || got.Repo.ID != w.Repo {
			t.Fatalf("claim = %+v, want repository %v", got, w.Repo)
		}
		if _, err := db.Exec(`DELETE FROM pull_requests; DELETE FROM github_pull_syncs`); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("an open pull request is claimed once under its lease, then not due until stale", func(t *testing.T) {
		w.newPull(t, db, w.Repo, 1, "open", 0, nil)
		got := claim(stale)
		if got == nil || got.Repo.ID != w.Repo || got.Repo.Provider != "github" {
			t.Fatalf("first claim = %+v, want repository %v", got, w.Repo)
		}
		if got.Token == uuid.Nil || got.ETag != "" {
			t.Errorf("claim token or ETag wrong: %+v", got)
		}
		if again := claim(stale); again != nil {
			t.Errorf("second claim while the lease holds = %+v, want nil", again)
		}
		if err := repo.RecordResult(ctx, w.Repo, got.Token, model.PullSyncResult{Status: model.PullSyncOK, ETag: `W/"abc"`}); err != nil {
			t.Fatalf("RecordResult: %v", err)
		}
		if again := claim(stale); again != nil {
			t.Errorf("claim right after a sync = %+v, want nil until the interval passes", again)
		}
		next := claim(time.Now().UTC().Add(time.Minute))
		if next == nil || next.Repo.ID != w.Repo {
			t.Fatalf("claim once stale = %+v, want repository %v", next, w.Repo)
		}
		if next.ETag != `W/"abc"` {
			t.Errorf("claim ETag = %q, want the stored one", next.ETag)
		}
	})

	t.Run("a lapsed lease can be claimed again", func(t *testing.T) {
		if _, err := db.Exec(`UPDATE github_pull_syncs SET lease_until = now() - interval '1 second'`); err != nil {
			t.Fatal(err)
		}
		if got := claim(now.Add(-time.Hour)); got != nil {
			t.Errorf("claimed %v, want nothing: the attempt was just now", got.Repo.ID)
		}
		if got := claim(time.Now().UTC().Add(time.Minute)); got == nil {
			t.Error("a repository whose lease lapsed was not claimed")
		}
	})

	t.Run("a request makes a repository due at once and claimed first", func(t *testing.T) {
		other := w.newRepo(t, db, "other", "github", true, false)
		w.newPull(t, db, other, 1, "open", 0, nil)
		if _, err := db.Exec(`UPDATE github_pull_syncs SET lease_until = NULL, lease_token = NULL, last_attempt_at = now() - interval '10 seconds'`); err != nil {
			t.Fatal(err)
		}
		// other has never been attempted, so it is claimed first without a request.
		first := claim(stale)
		if first == nil || first.Repo.ID != other {
			t.Fatalf("first claim = %+v, want the never-attempted repository %v", first, other)
		}
		if err := repo.RecordResult(ctx, other, first.Token, model.PullSyncResult{Status: model.PullSyncOK}); err != nil {
			t.Fatal(err)
		}
		if got := claim(stale); got != nil {
			t.Fatalf("claimed %v before any request, want nothing", got.Repo.ID)
		}
		n, err := repo.RequestSync(ctx, []uuid.UUID{w.Repo}, 0)
		if err != nil || n != 1 {
			t.Fatalf("RequestSync = %d, %v; want 1, nil", n, err)
		}
		got := claim(stale)
		if got == nil || got.Repo.ID != w.Repo {
			t.Fatalf("claim after a request = %+v, want repository %v", got, w.Repo)
		}
	})
}

func TestDB_PullSync_RequestSync(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubPullSyncRepository(db)
	set := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	recent := w.newRepo(t, db, "recent", "github", true, false)
	old := w.newRepo(t, db, "old", "github", true, false)
	generic := w.newRepo(t, db, "generic", "generic", true, false)
	unlinked := w.newRepo(t, db, "unlinked", "github", false, false)
	deleted := w.newRepo(t, db, "deleted", "github", true, true)
	set(`INSERT INTO github_pull_syncs (source_repository_id, last_attempt_at) VALUES ($1, now() - interval '2 seconds')`, recent)
	set(`INSERT INTO github_pull_syncs (source_repository_id, last_attempt_at) VALUES ($1, now() - interval '1 minute')`, old)

	n, err := repo.RequestSync(ctx, []uuid.UUID{w.Repo, recent, old, generic, unlinked, deleted}, 10*time.Second)
	if err != nil {
		t.Fatalf("RequestSync: %v", err)
	}
	if n != 2 {
		t.Errorf("RequestSync counted %d, want 2 (the repository with no row and the one attempted a minute ago)", n)
	}
	requested := func(id uuid.UUID) bool {
		var v sql.NullTime
		err := db.QueryRow(`SELECT sync_requested_at FROM github_pull_syncs WHERE source_repository_id = $1`, id).Scan(&v)
		if errors.Is(err, sql.ErrNoRows) {
			return false
		}
		if err != nil {
			t.Fatal(err)
		}
		return v.Valid
	}
	for id, want := range map[uuid.UUID]bool{w.Repo: true, old: true, recent: false, generic: false, unlinked: false, deleted: false} {
		if requested(id) != want {
			t.Errorf("repository %v requested = %v, want %v", id, !want, want)
		}
	}
	// A minAge of 0 means now: a repository attempted a moment ago is requested.
	if n, err := repo.RequestSync(ctx, []uuid.UUID{recent}, 0); err != nil || n != 1 {
		t.Errorf("RequestSync(recent, 0) = %d, %v; want 1, nil", n, err)
	}
	if n, err := repo.RequestSync(ctx, nil, time.Second); err != nil || n != 0 {
		t.Errorf("RequestSync(none) = %d, %v", n, err)
	}
}

func TestDB_PullSync_RecordResultNeedsTheLease(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubPullSyncRepository(db)
	w.newPull(t, db, w.Repo, 1, "open", 0, nil)
	claim, err := repo.ClaimDue(ctx, time.Now().UTC().Add(-time.Minute), time.Now().UTC().Add(-model.PullSyncClosedWindow), 3*time.Minute)
	if err != nil || claim == nil {
		t.Fatalf("ClaimDue = %+v, %v", claim, err)
	}
	type stored struct {
		status             string
		errKey, etag       sql.NullString
		synced, leaseUntil sql.NullTime
		leaseToken         uuid.NullUUID
	}
	read := func() stored {
		t.Helper()
		var s stored
		if err := db.QueryRow(`SELECT status, error_key, list_etag, last_synced_at, lease_until, lease_token
			FROM github_pull_syncs WHERE source_repository_id = $1`, w.Repo).
			Scan(&s.status, &s.errKey, &s.etag, &s.synced, &s.leaseUntil, &s.leaseToken); err != nil {
			t.Fatal(err)
		}
		return s
	}

	err = repo.RecordResult(ctx, w.Repo, uuid.New(), model.PullSyncResult{Status: model.PullSyncOK, ETag: "other"})
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("RecordResult with another token = %v, want ErrNotFound", err)
	}
	if got := read(); got.status != "pending" || got.etag.Valid || got.synced.Valid || !got.leaseUntil.Valid || got.leaseToken.UUID != claim.Token {
		t.Errorf("a refused result changed the row: %+v", got)
	}

	errKey := "github_unreachable"
	if err := repo.RecordResult(ctx, w.Repo, claim.Token, model.PullSyncResult{Status: model.PullSyncError, ErrorKey: &errKey}); err != nil {
		t.Fatalf("RecordResult: %v", err)
	}
	got := read()
	if got.status != model.PullSyncError || got.errKey.String != errKey || got.etag.Valid || got.synced.Valid || got.leaseUntil.Valid || got.leaseToken.Valid {
		t.Errorf("after an error result: %+v", got)
	}

	// A second claim, then an ok result with an ETag: it stores the ETag, clears
	// the error key and stamps last_synced_at.
	claim, err = repo.ClaimDue(ctx, time.Now().UTC().Add(time.Minute), time.Now().UTC().Add(-model.PullSyncClosedWindow), 3*time.Minute)
	if err != nil || claim == nil {
		t.Fatalf("second ClaimDue = %+v, %v", claim, err)
	}
	if err := repo.RecordResult(ctx, w.Repo, claim.Token, model.PullSyncResult{Status: model.PullSyncOK, ETag: `W/"e1"`}); err != nil {
		t.Fatalf("RecordResult: %v", err)
	}
	got = read()
	if got.status != model.PullSyncOK || got.errKey.Valid || got.etag.String != `W/"e1"` || !got.synced.Valid || got.leaseUntil.Valid || got.leaseToken.Valid {
		t.Errorf("after an ok result: %+v", got)
	}
	// The lease is gone, so the same token cannot record again.
	if err := repo.RecordResult(ctx, w.Repo, claim.Token, model.PullSyncResult{Status: model.PullSyncOK}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("RecordResult twice = %v, want ErrNotFound", err)
	}
}
