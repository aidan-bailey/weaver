package repository

// TestDB_* tests: they need Postgres, so `go test` skips them without
// WEAVER_TEST_DATABASE_URL and `make test-db` runs them. The CI sync store is
// all SQL, so make test-db is what covers its methods; the shape tests in
// github_ci_sync_test.go run everywhere.

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

func ciPtr[T any](v T) *T { return &v }

// ciWorld is a namespace with one project and one wanted GitHub repository.
type ciWorld struct {
	User, NS, Project, Repo uuid.UUID
}

func seedCIWorld(t *testing.T, db *sql.DB) ciWorld {
	t.Helper()
	var w ciWorld
	insert := func(query string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := db.QueryRow(query, args...).Scan(&id); err != nil {
			t.Fatalf("seeding (%s): %v", query, err)
		}
		return id
	}
	w.User = insert(`INSERT INTO users (email, display_name) VALUES ('ci@example.com', 'CI') RETURNING id`)
	w.NS = insert(`INSERT INTO namespaces (slug, display_name, created_by) VALUES ('ci', 'ci', $1) RETURNING id`, w.User)
	w.Project = insert(`INSERT INTO projects (name, key, namespace_id) VALUES ('CI', 'CI', $1) RETURNING id`, w.NS)
	w.Repo = w.newRepo(t, db, "main", "github", true, false)
	return w
}

// newRepo inserts a repository named name, optionally linked to the project
// and soft-deleted, and returns its ID.
func (w ciWorld) newRepo(t *testing.T, db *sql.DB, name, provider string, linked, deleted bool) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := db.QueryRow(`INSERT INTO source_repositories (namespace_id, name, url, provider, created_by, deleted_at)
		VALUES ($1, $2, 'https://example.com/' || $2, $3, $4, CASE WHEN $5::bool THEN now() END) RETURNING id`,
		w.NS, name, provider, w.User, deleted).Scan(&id); err != nil {
		t.Fatalf("seeding repository %s: %v", name, err)
	}
	if linked {
		if _, err := db.Exec(`INSERT INTO project_source_repositories (project_id, source_repository_id) VALUES ($1, $2)`, w.Project, id); err != nil {
			t.Fatalf("linking repository %s: %v", name, err)
		}
	}
	return id
}

// ciRun is a run with the given GitHub run ID, status and conclusion, created
// at created.
func ciRun(runID int64, status string, conclusion *string, created time.Time) model.GitHubCIRun {
	return model.GitHubCIRun{
		RunID: runID, WorkflowID: 7, Name: "CI", Title: "title", Path: ".github/workflows/ci.yml",
		RunNumber: int(runID % 1000000), RunAttempt: 1, Event: "push", Status: status, Conclusion: conclusion,
		HeadBranch: ciPtr("main"), HeadSHA: "abc", HTMLURL: "https://github.com/o/r/actions/runs/1",
		GitHubCreatedAt: created, GitHubUpdatedAt: created,
	}
}

func ciJob(jobID int64, status string, conclusion *string) model.GitHubCIJob {
	return model.GitHubCIJob{JobID: jobID, RunAttempt: 1, Name: "job", Status: status, Conclusion: conclusion, HTMLURL: "https://github.com/o/r/job"}
}

type ciRunFlags struct {
	Wanted, Final bool
	ReadAt        *time.Time
	Attempt       int
	Status        string
	ETag          *string
}

func runFlags(t *testing.T, db *sql.DB, repoID uuid.UUID, runID int64) ciRunFlags {
	t.Helper()
	var f ciRunFlags
	var readAt sql.NullTime
	var etag sql.NullString
	if err := db.QueryRow(`SELECT jobs_wanted, jobs_final, jobs_read_at, run_attempt, status, jobs_etag
		FROM github_ci_runs WHERE source_repository_id = $1 AND run_id = $2`, repoID, runID).
		Scan(&f.Wanted, &f.Final, &readAt, &f.Attempt, &f.Status, &etag); err != nil {
		t.Fatalf("reading run %d: %v", runID, err)
	}
	f.ReadAt = nullTimeUTC(readAt)
	f.ETag = sourceRepoNullString(etag)
	return f
}

func setRunFlags(t *testing.T, db *sql.DB, repoID uuid.UUID, runID int64, wanted, final bool) {
	t.Helper()
	if _, err := db.Exec(`UPDATE github_ci_runs SET jobs_wanted = $3, jobs_final = $4 WHERE source_repository_id = $1 AND run_id = $2`,
		repoID, runID, wanted, final); err != nil {
		t.Fatalf("setting run flags: %v", err)
	}
}

func ciCount(t *testing.T, db *sql.DB, table string, repoID uuid.UUID) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM `+table+` WHERE source_repository_id = $1`, repoID).Scan(&n); err != nil {
		t.Fatalf("counting %s: %v", table, err)
	}
	return n
}

func TestDB_CIClaimDue(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCISyncRepository(db)
	now := time.Now().UTC()
	stale, activeStale, anonStale := now.Add(-time.Minute), now.Add(-15*time.Second), now.Add(-30*time.Minute)
	claim := func(allowAnonymous bool) *model.CISyncClaim {
		t.Helper()
		c, err := repo.ClaimDue(ctx, stale, activeStale, anonStale, allowAnonymous, 3*time.Minute)
		if err != nil {
			t.Fatalf("ClaimDue: %v", err)
		}
		return c
	}

	t.Run("a wanted GitHub repository with no row is claimed once under its lease", func(t *testing.T) {
		got := claim(true)
		if got == nil || got.Repo.ID != w.Repo {
			t.Fatalf("first claim = %+v, want repository %v", got, w.Repo)
		}
		if got.Token == uuid.Nil || got.Repo.Provider != "github" {
			t.Errorf("claim token or repository wrong: %+v", got)
		}
		if !reflect.DeepEqual(got.Progress, model.CISyncProgress{}) {
			t.Errorf("a new row's progress = %+v, want zero", got.Progress)
		}
		if again := claim(true); again != nil {
			t.Errorf("second claim while the lease holds = %+v, want nil", again)
		}
		if _, err := db.Exec(`DELETE FROM github_ci_syncs`); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("generic, unlinked and deleted repositories are never claimed", func(t *testing.T) {
		if _, err := db.Exec(`UPDATE source_repositories SET deleted_at = now() WHERE id = $1`, w.Repo); err != nil {
			t.Fatal(err)
		}
		w.newRepo(t, db, "generic", "generic", true, false)
		w.newRepo(t, db, "unlinked", "github", false, false)
		w.newRepo(t, db, "deleted", "github", true, true)
		if got := claim(true); got != nil {
			t.Errorf("claimed %v, want nothing", got.Repo.ID)
		}
		if _, err := db.Exec(`UPDATE source_repositories SET deleted_at = NULL WHERE id = $1`, w.Repo); err != nil {
			t.Fatal(err)
		}
	})

	// Each case is the one sync row of the one wanted repository.
	type row struct {
		status                      string
		caughtUp, active, anonymous bool
		attemptAgo, requestedAgo    time.Duration // 0: null
		leased                      bool
	}
	cases := []struct {
		name string
		row  row
		anon bool // allowAnonymous
		due  bool
	}{
		{"never attempted", row{status: "pending", caughtUp: true}, true, true},
		{"requested since the last attempt", row{status: "ok", caughtUp: true, attemptAgo: 10 * time.Second, requestedAgo: time.Second}, true, true},
		{"requested before the last attempt", row{status: "ok", caughtUp: true, attemptAgo: 10 * time.Second, requestedAgo: 20 * time.Second}, true, false},
		{"credentialed, ok, not caught up", row{status: "ok", attemptAgo: time.Second}, true, true},
		{"credentialed, error, not caught up, within the interval", row{status: "error", attemptAgo: time.Second}, true, false},
		{"credentialed, error, not caught up, past the interval", row{status: "error", attemptAgo: 2 * time.Minute}, true, true},
		{"anonymous, not caught up, before the anonymous interval", row{status: "ok", anonymous: true, attemptAgo: 2 * time.Minute}, true, false},
		{"anonymous, past the anonymous interval", row{status: "ok", caughtUp: true, anonymous: true, attemptAgo: 31 * time.Minute}, true, true},
		{"anonymous and due, but anonymous not allowed", row{status: "ok", caughtUp: true, anonymous: true, attemptAgo: 31 * time.Minute}, false, false},
		{"anonymous and requested, but anonymous not allowed", row{status: "ok", caughtUp: true, anonymous: true, attemptAgo: 10 * time.Second, requestedAgo: time.Second}, false, false},
		{"credentialed, active, past the active interval", row{status: "ok", caughtUp: true, active: true, attemptAgo: 20 * time.Second}, true, true},
		{"credentialed, active, within the active interval", row{status: "ok", caughtUp: true, active: true, attemptAgo: 5 * time.Second}, true, false},
		{"credentialed, idle, past the active interval only", row{status: "ok", caughtUp: true, attemptAgo: 20 * time.Second}, true, false},
		{"anonymous, active, past the active interval only", row{status: "ok", caughtUp: true, active: true, anonymous: true, attemptAgo: 20 * time.Second}, true, false},
		{"credentialed, past the interval", row{status: "ok", caughtUp: true, attemptAgo: 2 * time.Minute}, true, true},
		{"credentialed, within the interval", row{status: "ok", caughtUp: true, attemptAgo: 30 * time.Second}, true, false},
		{"due but leased", row{status: "ok", attemptAgo: 2 * time.Minute, leased: true}, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := db.Exec(`DELETE FROM github_ci_syncs`); err != nil {
				t.Fatal(err)
			}
			var attempt, requested, lease any
			if c.row.attemptAgo > 0 {
				attempt = now.Add(-c.row.attemptAgo)
			}
			if c.row.requestedAgo > 0 {
				requested = now.Add(-c.row.requestedAgo)
			}
			if c.row.leased {
				lease = now.Add(time.Hour)
			}
			if _, err := db.Exec(`INSERT INTO github_ci_syncs (source_repository_id, status, caught_up, active, anonymous,
				last_attempt_at, sync_requested_at, lease_until, lease_token) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, CASE WHEN $8::timestamptz IS NULL THEN NULL ELSE gen_random_uuid() END)`,
				w.Repo, c.row.status, c.row.caughtUp, c.row.active, c.row.anonymous, attempt, requested, lease); err != nil {
				t.Fatal(err)
			}
			got := claim(c.anon)
			if (got != nil) != c.due {
				t.Errorf("claimed = %v, want %v", got != nil, c.due)
			}
		})
	}

	t.Run("a claim returns the row's progress and starts a fresh attempt", func(t *testing.T) {
		if _, err := db.Exec(`DELETE FROM github_ci_syncs`); err != nil {
			t.Fatal(err)
		}
		floor := now.Add(-48 * time.Hour).Truncate(time.Microsecond)
		if _, err := db.Exec(`INSERT INTO github_ci_syncs (source_repository_id, status, runs_etag, list_floor_at, active_workflow_ids,
			seeded_branch, caught_up, active, anonymous, last_attempt_at) VALUES ($1, 'ok', 'W/"x"', $2, '{3,4}', 'main', false, true, false, $3)`,
			w.Repo, floor, now.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		got := claim(true)
		if got == nil {
			t.Fatal("not claimed")
		}
		want := model.CISyncProgress{RunsETag: `W/"x"`, ListFloorAt: &floor, ActiveWorkflowIDs: []int64{3, 4}, SeededBranch: ciPtr("main"), Active: true}
		if !reflect.DeepEqual(got.Progress, want) {
			t.Errorf("progress = %+v, want %+v", got.Progress, want)
		}
		var attempted time.Time
		if err := db.QueryRow(`SELECT last_attempt_at FROM github_ci_syncs WHERE source_repository_id = $1`, w.Repo).Scan(&attempted); err != nil {
			t.Fatal(err)
		}
		if time.Since(attempted) > time.Minute {
			t.Errorf("last_attempt_at = %v, want now", attempted)
		}
	})

	t.Run("a requested repository comes before an overdue one", func(t *testing.T) {
		if _, err := db.Exec(`DELETE FROM github_ci_syncs`); err != nil {
			t.Fatal(err)
		}
		other := w.newRepo(t, db, "other", "github", true, false)
		if _, err := db.Exec(`INSERT INTO github_ci_syncs (source_repository_id, status, caught_up, last_attempt_at) VALUES ($1, 'ok', true, $2)`, w.Repo, now.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO github_ci_syncs (source_repository_id, status, caught_up, last_attempt_at, sync_requested_at) VALUES ($1, 'ok', true, $2, now())`, other, now.Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
		if got := claim(true); got == nil || got.Repo.ID != other {
			t.Errorf("claimed %+v, want the requested repository %v first", got, other)
		}
	})
}

// TestDB_ClaimDue_SkipsARepositoryAnotherClaimHolds stands in for two workers
// claiming at once: a transaction holding the row lock of the most overdue
// repository is what a claim in flight holds on its candidate. A second claim
// must take the next due repository, not wait for the first or return nothing,
// and the held one is claimable once the lock is released.
func TestDB_ClaimDue_SkipsARepositoryAnotherClaimHolds(t *testing.T) {
	type claimFn func(ctx context.Context, db *sql.DB) (repoID uuid.UUID, claimed bool, err error)
	now := time.Now().UTC()
	stale := now.Add(-time.Minute)
	kinds := []struct {
		name  string
		table string
		claim claimFn
	}{
		{"CI sync", "github_ci_syncs", func(ctx context.Context, db *sql.DB) (uuid.UUID, bool, error) {
			c, err := NewGitHubCISyncRepository(db).ClaimDue(ctx, stale, stale, stale, true, time.Minute)
			if c == nil || err != nil {
				return uuid.Nil, false, err
			}
			return c.Repo.ID, true, nil
		}},
		{"issue sync", "github_issue_syncs", func(ctx context.Context, db *sql.DB) (uuid.UUID, bool, error) {
			c, err := NewGitHubIssueSyncRepository(db).ClaimDue(ctx, stale, stale, true, time.Minute)
			if c == nil || err != nil {
				return uuid.Nil, false, err
			}
			return c.Repo.ID, true, nil
		}},
	}
	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			db := dbtest.Migrated(t)
			w := seedCIWorld(t, db)
			// w.Repo has no sync row, so it is the most overdue; second is due
			// too, its last attempt long past.
			second := w.newRepo(t, db, "second", "github", true, false)
			if _, err := db.Exec(`INSERT INTO `+k.table+` (source_repository_id, status, caught_up, last_attempt_at)
				VALUES ($1, 'ok', true, $2)`, second, now.Add(-time.Hour)); err != nil {
				t.Fatal(err)
			}

			holder, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = holder.Rollback() }()
			if _, err := holder.Exec(`SELECT id FROM source_repositories WHERE id = $1 FOR UPDATE`, w.Repo); err != nil {
				t.Fatal(err)
			}

			// Without SKIP LOCKED this claim waits on the held row until the
			// context ends.
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			got, ok, err := k.claim(ctx, db)
			if err != nil || !ok || got != second {
				t.Fatalf("claim while %v is held = %v, claimed %v, err %v; want the other due repository %v", w.Repo, got, ok, err, second)
			}

			if err := holder.Rollback(); err != nil {
				t.Fatal(err)
			}
			got, ok, err = k.claim(ctx, db)
			if err != nil || !ok || got != w.Repo {
				t.Fatalf("claim after the lock is released = %v, claimed %v, err %v; want %v", got, ok, err, w.Repo)
			}
		})
	}
}

func TestDB_CIRuns_Upsert(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCISyncRepository(db)
	created := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	upsert := func(runs ...model.GitHubCIRun) int {
		t.Helper()
		n, err := repo.UpsertRuns(ctx, w.Repo, runs)
		if err != nil {
			t.Fatalf("UpsertRuns: %v", err)
		}
		return n
	}

	if n := upsert(); n != 0 {
		t.Errorf("an empty upsert changed %d", n)
	}
	if n := upsert(ciRun(1, "in_progress", nil, created), ciRun(2, "completed", ciPtr("success"), created),
		ciRun(3, "completed", ciPtr("failure"), created), ciRun(4, "completed", ciPtr("timed_out"), created),
		ciRun(5, "completed", ciPtr("cancelled"), created), ciRun(6, "completed", ciPtr("startup_failure"), created)); n != 6 {
		t.Fatalf("inserting six runs changed %d", n)
	}
	for runID, want := range map[int64]bool{1: true, 2: false, 3: true, 4: true, 5: false, 6: true} {
		if got := runFlags(t, db, w.Repo, runID).Wanted; got != want {
			t.Errorf("run %d jobs_wanted = %v, want %v", runID, got, want)
		}
	}

	// A completed run with no conclusion (GitHub can send one) stores, and is
	// not wanted for jobs unless it was seen unfinished; a NULL must not reach NOT NULL jobs_wanted.
	if n := upsert(ciRun(10, "completed", nil, created), ciRun(11, "in_progress", nil, created)); n != 2 {
		t.Fatalf("inserting runs with a nil conclusion changed %d, want 2", n)
	}
	if n := upsert(ciRun(11, "completed", nil, created)); n != 1 {
		t.Fatalf("a run completing with a nil conclusion changed %d, want 1", n)
	}
	for runID, want := range map[int64]bool{10: false, 11: true} {
		if got := runFlags(t, db, w.Repo, runID).Wanted; got != want {
			t.Errorf("run %d (completed, no conclusion) jobs_wanted = %v, want %v", runID, got, want)
		}
	}

	// A poll that changes nothing writes nothing.
	if n := upsert(ciRun(1, "in_progress", nil, created), ciRun(2, "completed", ciPtr("success"), created)); n != 0 {
		t.Errorf("an unchanged poll changed %d, want 0", n)
	}

	// from_fork is stored, and an update that changes only it writes it.
	fromFork := func(runID int64) bool {
		t.Helper()
		var v bool
		if err := db.QueryRow(`SELECT from_fork FROM github_ci_runs WHERE source_repository_id = $1 AND run_id = $2`, w.Repo, runID).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	forked := ciRun(12, "completed", ciPtr("success"), created)
	forked.FromFork = true
	if n := upsert(forked); n != 1 || !fromFork(12) {
		t.Errorf("inserting a fork run changed %d with from_fork %v, want 1 and true", n, fromFork(12))
	}
	forked.FromFork = false
	if n := upsert(forked); n != 1 || fromFork(12) {
		t.Errorf("clearing from_fork changed %d with from_fork %v, want 1 and false", n, fromFork(12))
	}

	// A change to one run counts one, and the run keeps its stored ID.
	var idBefore uuid.UUID
	if err := db.QueryRow(`SELECT id FROM github_ci_runs WHERE source_repository_id = $1 AND run_id = 2`, w.Repo).Scan(&idBefore); err != nil {
		t.Fatal(err)
	}
	renamed := ciRun(2, "completed", ciPtr("success"), created)
	renamed.Title = "renamed"
	if n := upsert(renamed); n != 1 {
		t.Errorf("a changed title changed %d, want 1", n)
	}
	var idAfter uuid.UUID
	var title string
	if err := db.QueryRow(`SELECT id, title FROM github_ci_runs WHERE source_repository_id = $1 AND run_id = 2`, w.Repo).Scan(&idAfter, &title); err != nil {
		t.Fatal(err)
	}
	if idAfter != idBefore || title != "renamed" {
		t.Errorf("after update id %v title %q, want id %v title renamed", idAfter, title, idBefore)
	}

	// A run that finishes keeps jobs_wanted, whatever its conclusion.
	if n := upsert(ciRun(1, "completed", ciPtr("success"), created)); n != 1 {
		t.Errorf("finishing a run changed %d, want 1", n)
	}
	if f := runFlags(t, db, w.Repo, 1); !f.Wanted {
		t.Error("jobs_wanted was cleared when the run finished successfully")
	}

	// A re-run raising run_attempt of a completed, successful run clears
	// jobs_final and leaves jobs_wanted as it was: false stays false, true stays true.
	setRunFlags(t, db, w.Repo, 2, false, true)
	rerun := ciRun(2, "completed", ciPtr("success"), created)
	rerun.Title = "renamed"
	rerun.RunAttempt = 2
	if n := upsert(rerun); n != 1 {
		t.Errorf("a raised run_attempt changed %d, want 1", n)
	}
	if f := runFlags(t, db, w.Repo, 2); f.Final || f.Attempt != 2 || f.Wanted {
		t.Errorf("after a re-run: final %v attempt %d wanted %v, want final false attempt 2 wanted false", f.Final, f.Attempt, f.Wanted)
	}
	setRunFlags(t, db, w.Repo, 2, true, true)
	rerun.RunAttempt = 3
	if n := upsert(rerun); n != 1 {
		t.Errorf("a second raised run_attempt changed %d, want 1", n)
	}
	if f := runFlags(t, db, w.Repo, 2); f.Final || f.Attempt != 3 || !f.Wanted {
		t.Errorf("after a second re-run: final %v attempt %d wanted %v, want final false attempt 3 wanted true", f.Final, f.Attempt, f.Wanted)
	}

	// A completed run returned to in_progress clears jobs_final and sets jobs_wanted.
	setRunFlags(t, db, w.Repo, 5, false, true)
	if n := upsert(ciRun(5, "in_progress", nil, created)); n != 1 {
		t.Errorf("returning a run to in_progress changed %d, want 1", n)
	}
	if f := runFlags(t, db, w.Repo, 5); f.Final || !f.Wanted {
		t.Errorf("after returning to in_progress: final %v wanted %v, want false true", f.Final, f.Wanted)
	}

	// A finished run whose jobs were read whole keeps jobs_final through an unchanged poll.
	setRunFlags(t, db, w.Repo, 3, true, true)
	if n := upsert(ciRun(3, "completed", ciPtr("failure"), created)); n != 0 {
		t.Errorf("an unchanged failed run changed %d, want 0", n)
	}
	if f := runFlags(t, db, w.Repo, 3); !f.Final {
		t.Error("an unchanged poll cleared jobs_final")
	}

	// jobs_wanted is never cleared: a run that was failed and is now cancelled stays wanted.
	if n := upsert(ciRun(3, "completed", ciPtr("cancelled"), created)); n != 1 {
		t.Errorf("a changed conclusion changed %d, want 1", n)
	}
	if f := runFlags(t, db, w.Repo, 3); !f.Wanted {
		t.Error("jobs_wanted was cleared")
	}

	// Nullable fields round-trip, and the repository owns the row.
	full := ciRun(9, "completed", ciPtr("success"), created)
	full.ActorLogin, full.ActorAvatarURL, full.HeadBranch = ciPtr("octo"), ciPtr("https://a/x.png"), nil
	started := created.Add(time.Minute)
	full.RunStartedAt = &started
	upsert(full)
	var login, avatar, branch sql.NullString
	var runStarted sql.NullTime
	if err := db.QueryRow(`SELECT actor_login, actor_avatar_url, head_branch, run_started_at FROM github_ci_runs WHERE source_repository_id = $1 AND run_id = 9`, w.Repo).
		Scan(&login, &avatar, &branch, &runStarted); err != nil {
		t.Fatal(err)
	}
	if login.String != "octo" || avatar.String != "https://a/x.png" || branch.Valid || !runStarted.Time.Equal(started) {
		t.Errorf("stored actor %v %v branch %v started %v", login, avatar, branch, runStarted)
	}
}

func TestDB_CIRuns_BigRunID(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCISyncRepository(db)
	const big = int64(41234567890)
	created := time.Now().UTC().Add(-time.Hour)
	run := ciRun(big, "completed", ciPtr("failure"), created)
	run.WorkflowID = big + 1
	if _, err := repo.UpsertRuns(ctx, w.Repo, []model.GitHubCIRun{run}); err != nil {
		t.Fatalf("UpsertRuns: %v", err)
	}
	if _, err := repo.ReplaceJobs(ctx, w.Repo, big, []model.GitHubCIJob{ciJob(big+2, "completed", ciPtr("failure"))}, "", true); err != nil {
		t.Fatalf("ReplaceJobs: %v", err)
	}
	var runID, workflowID, jobID int64
	if err := db.QueryRow(`SELECT r.run_id, r.workflow_id, j.job_id FROM github_ci_runs r JOIN github_ci_jobs j ON j.ci_run_id = r.id
		WHERE r.source_repository_id = $1`, w.Repo).Scan(&runID, &workflowID, &jobID); err != nil {
		t.Fatal(err)
	}
	if runID != big || workflowID != big+1 || jobID != big+2 {
		t.Errorf("round-trip = %d %d %d, want %d %d %d", runID, workflowID, jobID, big, big+1, big+2)
	}
	// The run was read whole, so it is no jobs target until its flag is cleared.
	targets, err := repo.ListJobsTargets(ctx, w.Repo, 10, 10)
	if err != nil || len(targets) != 0 {
		t.Fatalf("ListJobsTargets after a final read = %+v, %v; want none", targets, err)
	}
	setRunFlags(t, db, w.Repo, big, true, false)
	targets, err = repo.ListJobsTargets(ctx, w.Repo, 10, 10)
	if err != nil || len(targets) != 1 || targets[0].RunID != big {
		t.Fatalf("ListJobsTargets = %+v, %v; want run %d", targets, err, big)
	}
	logs, err := repo.ListLogTargets(ctx, w.Repo, 10)
	if err != nil || len(logs) != 1 || logs[0].JobID != big+2 {
		t.Fatalf("ListLogTargets = %+v, %v; want job %d", logs, err, big+2)
	}
}

func repoTargetIDs(targets []model.CIJobsTarget) []int64 {
	ids := make([]int64, len(targets))
	for i, tg := range targets {
		ids[i] = tg.RunID
	}
	return ids
}

type ciJobRow struct {
	LogState  string
	Excerpt   *string
	Truncated bool
	Attempts  int
	Steps     string
	Name      string
}

func jobRows(t *testing.T, db *sql.DB, repoID uuid.UUID) map[int64]ciJobRow {
	t.Helper()
	rows, err := db.Query(`SELECT job_id, log_state, log_excerpt, log_truncated, log_attempts, steps::text, name FROM github_ci_jobs WHERE source_repository_id = $1`, repoID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]ciJobRow{}
	for rows.Next() {
		var id int64
		var r ciJobRow
		var excerpt sql.NullString
		if err := rows.Scan(&id, &r.LogState, &excerpt, &r.Truncated, &r.Attempts, &r.Steps, &r.Name); err != nil {
			t.Fatal(err)
		}
		r.Excerpt = sourceRepoNullString(excerpt)
		out[id] = r
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDB_CIJobs_Replace(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCISyncRepository(db)
	created := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	if _, err := repo.UpsertRuns(ctx, w.Repo, []model.GitHubCIRun{ciRun(1, "completed", ciPtr("failure"), created)}); err != nil {
		t.Fatal(err)
	}
	step := model.GitHubCIStep{Number: 1, Name: "build", Status: "completed", Conclusion: ciPtr("failure"), StartedAt: &created, CompletedAt: &created}
	failed := ciJob(10, "completed", ciPtr("failure"))
	failed.Steps = []model.GitHubCIStep{step}
	timedOut := ciJob(11, "completed", ciPtr("timed_out"))
	passed := ciJob(12, "completed", ciPtr("success"))
	running := ciJob(13, "in_progress", nil)
	cancelled := ciJob(14, "completed", ciPtr("cancelled"))
	replace := func(jobs []model.GitHubCIJob, etag string, final bool) bool {
		t.Helper()
		changed, err := repo.ReplaceJobs(ctx, w.Repo, 1, jobs, etag, final)
		if err != nil {
			t.Fatalf("ReplaceJobs: %v", err)
		}
		return changed
	}

	if !replace([]model.GitHubCIJob{failed, timedOut, passed, running, cancelled}, `W/"1"`, true) {
		t.Error("the first read reported no change")
	}
	rows := jobRows(t, db, w.Repo)
	for jobID, want := range map[int64]string{10: "pending", 11: "pending", 12: "none", 13: "none", 14: "none"} {
		if rows[jobID].LogState != want {
			t.Errorf("job %d log_state = %q, want %q", jobID, rows[jobID].LogState, want)
		}
	}
	if rows[12].Steps != "[]" {
		t.Errorf("an empty step list stored as %s, want []", rows[12].Steps)
	}
	f := runFlags(t, db, w.Repo, 1)
	if !f.Final || f.ReadAt == nil || f.ETag == nil || *f.ETag != `W/"1"` {
		t.Errorf("after a final read: %+v, want final, read_at set, etag W/\"1\"", f)
	}

	// Steps round-trip through JSONB.
	var stored []model.GitHubCIStep
	var raw string
	if err := db.QueryRow(`SELECT steps::text FROM github_ci_jobs WHERE source_repository_id = $1 AND job_id = 10`, w.Repo).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	logs, err := repo.ListLogTargets(ctx, w.Repo, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range logs {
		if l.JobID == 10 {
			stored = l.Steps
		}
	}
	if len(stored) != 1 || stored[0].Name != "build" || stored[0].Conclusion == nil || *stored[0].Conclusion != "failure" ||
		stored[0].StartedAt == nil || !stored[0].StartedAt.Equal(created) {
		t.Errorf("steps round-trip = %+v (raw %s)", stored, raw)
	}

	// A job that stays keeps its log; the unchanged read reports no change.
	if err := repo.SaveLog(ctx, w.Repo, 10, model.CILogStored, ciPtr("boom"), true); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.NoteLogAttempt(ctx, w.Repo, 10); err != nil {
		t.Fatal(err)
	}
	if replace([]model.GitHubCIJob{failed, timedOut, passed, running, cancelled}, `W/"1"`, true) {
		t.Error("an identical read reported a change")
	}

	// Job 13 finishes failed, job 14 is no longer listed, job 15 is new.
	finished := ciJob(13, "completed", ciPtr("failure"))
	newJob := ciJob(15, "completed", ciPtr("failure"))
	if !replace([]model.GitHubCIJob{failed, timedOut, passed, finished, newJob}, `W/"2"`, false) {
		t.Error("a changed read reported no change")
	}
	rows = jobRows(t, db, w.Repo)
	if _, ok := rows[14]; ok {
		t.Error("job 14, which GitHub no longer lists, was not deleted")
	}
	if got := rows[10]; got.LogState != model.CILogStored || got.Excerpt == nil || *got.Excerpt != "boom" || !got.Truncated || got.Attempts != 1 {
		t.Errorf("job 10 lost its stored log: %+v", got)
	}
	if rows[13].LogState != model.CILogPending {
		t.Errorf("a running job that failed has log_state %q, want pending", rows[13].LogState)
	}
	if rows[15].LogState != model.CILogPending {
		t.Errorf("new failed job has log_state %q, want pending", rows[15].LogState)
	}
	if f := runFlags(t, db, w.Repo, 1); f.Final || f.ETag == nil || *f.ETag != `W/"2"` {
		t.Errorf("a non-final read left %+v, want final false and the new etag", f)
	}

	// A whole read of a run listing no job deletes them all and is final.
	if !replace(nil, "", true) {
		t.Error("deleting every job reported no change")
	}
	if n := ciCount(t, db, "github_ci_jobs", w.Repo); n != 0 {
		t.Errorf("%d jobs remain after an empty read", n)
	}
	if f := runFlags(t, db, w.Repo, 1); !f.Final || f.ETag != nil {
		t.Errorf("an empty final read left %+v, want final and no etag", f)
	}

	// A run that is not stored is ErrNotFound and writes nothing.
	if _, err := repo.ReplaceJobs(ctx, w.Repo, 99, []model.GitHubCIJob{passed}, "", true); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("ReplaceJobs on an unknown run = %v, want ErrNotFound", err)
	}
	if n := ciCount(t, db, "github_ci_jobs", w.Repo); n != 0 {
		t.Errorf("%d jobs written for an unknown run", n)
	}
}

func TestDB_CIJobs_UpsertAndTouch(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCISyncRepository(db)
	created := time.Now().UTC().Add(-time.Hour)
	if _, err := repo.UpsertRuns(ctx, w.Repo, []model.GitHubCIRun{ciRun(1, "completed", ciPtr("failure"), created)}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ReplaceJobs(ctx, w.Repo, 1, []model.GitHubCIJob{ciJob(10, "completed", ciPtr("failure")), ciJob(11, "completed", ciPtr("success"))}, `W/"one-page"`, false); err != nil {
		t.Fatal(err)
	}
	// Back-date the read, so the partial read's stamp shows.
	if _, err := db.Exec(`UPDATE github_ci_runs SET jobs_read_at = now() - interval '1 hour' WHERE source_repository_id = $1 AND run_id = 1`, w.Repo); err != nil {
		t.Fatal(err)
	}
	before := runFlags(t, db, w.Repo, 1)

	// A partial read deletes nothing and leaves jobs_final, but stamps
	// jobs_read_at, so an unfinished run read in part moves back in the
	// rotation of unfinished runs' reads, and clears the ETag: the saved one
	// covered a one-page read, and the run now has more pages than it did, so
	// a 304 on page 1 must not stand for pages the read never covered.
	renamed := ciJob(10, "completed", ciPtr("failure"))
	renamed.Name = "renamed"
	if err := repo.UpsertJobs(ctx, w.Repo, 1, []model.GitHubCIJob{renamed, ciJob(12, "completed", ciPtr("failure"))}); err != nil {
		t.Fatalf("UpsertJobs: %v", err)
	}
	rows := jobRows(t, db, w.Repo)
	if len(rows) != 3 || rows[10].Name != "renamed" || rows[12].LogState != model.CILogPending {
		t.Errorf("after a partial read: %+v", rows)
	}
	if before.ETag == nil || *before.ETag != `W/"one-page"` {
		t.Fatalf("before the partial read ETag = %v, want the one-page read's", before.ETag)
	}
	if after := runFlags(t, db, w.Repo, 1); after.Final != before.Final || after.ReadAt == nil || !after.ReadAt.After(*before.ReadAt) || after.ETag != nil {
		t.Errorf("a partial read: before %+v after %+v; want jobs_final kept, jobs_read_at moved and no ETag", before, after)
	}
	if err := repo.UpsertJobs(ctx, w.Repo, 99, []model.GitHubCIJob{ciJob(13, "completed", nil)}); err != nil {
		t.Errorf("UpsertJobs on an unknown run = %v, want nil", err)
	}

	// A 304 stamps the read and sets jobs_final as told.
	if err := repo.TouchJobs(ctx, w.Repo, 1, true); err != nil {
		t.Fatalf("TouchJobs: %v", err)
	}
	if f := runFlags(t, db, w.Repo, 1); !f.Final || f.ReadAt == nil {
		t.Errorf("after TouchJobs(final): %+v", f)
	}
	if err := repo.TouchJobs(ctx, w.Repo, 99, true); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("TouchJobs on an unknown run = %v, want ErrNotFound", err)
	}
}

func TestDB_CIJobsTargets_Order(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCISyncRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	at := func(minutesAgo int) time.Time { return now.Add(-time.Duration(minutesAgo) * time.Minute) }
	setReadAt := func(repoID uuid.UUID, runID int64, readAt time.Time) {
		t.Helper()
		if _, err := db.Exec(`UPDATE github_ci_runs SET jobs_read_at = $3 WHERE source_repository_id = $1 AND run_id = $2`,
			repoID, runID, readAt); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("each kind of run", func(t *testing.T) {
		runs := []model.GitHubCIRun{
			ciRun(1, "completed", ciPtr("success"), at(1)),    // not wanted
			ciRun(2, "completed", ciPtr("failure"), at(50)),   // failed, old
			ciRun(3, "in_progress", nil, at(60)),              // unfinished, read before
			ciRun(4, "completed", ciPtr("failure"), at(10)),   // failed, newest
			ciRun(5, "queued", nil, at(30)),                   // unfinished, never read
			ciRun(6, "completed", ciPtr("success"), at(5)),    // finished, wanted by an earlier run, not failed
			ciRun(7, "completed", ciPtr("failure"), at(2)),    // final: absent
			ciRun(8, "completed", ciPtr("timed_out"), at(40)), // failed, middle
			ciRun(9, "completed", nil, at(4)),                 // finished with no conclusion: not failed, newer than 6
		}
		if _, err := repo.UpsertRuns(ctx, w.Repo, runs); err != nil {
			t.Fatal(err)
		}
		setRunFlags(t, db, w.Repo, 6, true, false)
		setRunFlags(t, db, w.Repo, 7, true, true)
		setRunFlags(t, db, w.Repo, 9, true, false)
		setReadAt(w.Repo, 3, at(10))
		if _, err := db.Exec(`UPDATE github_ci_runs SET jobs_etag = 'W/"e"' WHERE source_repository_id = $1 AND run_id = 4`, w.Repo); err != nil {
			t.Fatal(err)
		}

		got, err := repo.ListJobsTargets(ctx, w.Repo, 10, 10)
		if err != nil {
			t.Fatal(err)
		}
		// Unfinished first (never read, then least recently read), then failed
		// (newest first), then the other finished (newest first).
		want := []int64{5, 3, 4, 8, 2, 9, 6}
		if ids := repoTargetIDs(got); !reflect.DeepEqual(ids, want) {
			t.Errorf("order = %v, want %v", ids, want)
		}
		for _, tg := range got {
			wantFinished := tg.RunID != 3 && tg.RunID != 5
			if tg.Finished != wantFinished {
				t.Errorf("run %d Finished = %v, want %v", tg.RunID, tg.Finished, wantFinished)
			}
			wantETag := ""
			if tg.RunID == 4 {
				wantETag = `W/"e"`
			}
			if tg.ETag != wantETag {
				t.Errorf("run %d ETag = %q, want %q", tg.RunID, tg.ETag, wantETag)
			}
		}
		if limited, err := repo.ListJobsTargets(ctx, w.Repo, 1, 2); err != nil || !reflect.DeepEqual(repoTargetIDs(limited), []int64{5, 4, 8}) {
			t.Errorf("limits (1, 2) = %v, %v; want [5 4 8]", repoTargetIDs(limited), err)
		}
		if none, err := repo.ListJobsTargets(ctx, w.Repo, 0, 0); err != nil || len(none) != 0 {
			t.Errorf("limits (0, 0) = %v, %v; want none", repoTargetIDs(none), err)
		}
	})

	t.Run("a long queue is read in turns", func(t *testing.T) {
		queue := w.newRepo(t, db, "queue", "github", true, false)
		var runs []model.GitHubCIRun
		for id := int64(101); id <= 120; id++ {
			runs = append(runs, ciRun(id, "queued", nil, at(int(200-id)))) // 120 is the newest
		}
		for id := int64(201); id <= 205; id++ {
			runs = append(runs, ciRun(id, "completed", ciPtr("failure"), at(int(300-id)))) // 205 is the newest
		}
		if _, err := repo.UpsertRuns(ctx, queue, runs); err != nil {
			t.Fatal(err)
		}
		// 101..105 never read; 106..120 read, 106 longest ago.
		for id := int64(106); id <= 120; id++ {
			setReadAt(queue, id, at(int(300-id)))
		}

		got, err := repo.ListJobsTargets(ctx, queue, 15, 30)
		if err != nil {
			t.Fatal(err)
		}
		ids := repoTargetIDs(got)
		if len(ids) != 20 {
			t.Fatalf("got %d targets %v, want 15 unfinished and 5 finished", len(ids), ids)
		}
		neverRead := append([]int64(nil), ids[:5]...)
		slices.Sort(neverRead)
		if !reflect.DeepEqual(neverRead, []int64{101, 102, 103, 104, 105}) {
			t.Errorf("first five = %v, want the never-read runs 101..105", ids[:5])
		}
		if want := []int64{106, 107, 108, 109, 110, 111, 112, 113, 114, 115}; !reflect.DeepEqual(ids[5:15], want) {
			t.Errorf("then %v, want the least recently read %v", ids[5:15], want)
		}
		if want := []int64{205, 204, 203, 202, 201}; !reflect.DeepEqual(ids[15:], want) {
			t.Errorf("finished = %v, want %v", ids[15:], want)
		}

		// Reading the first fifteen (a 304 stamps each) moves the rotation on.
		for _, id := range ids[:15] {
			if err := repo.TouchJobs(ctx, queue, id, false); err != nil {
				t.Fatal(err)
			}
		}
		got, err = repo.ListJobsTargets(ctx, queue, 15, 30)
		if err != nil {
			t.Fatal(err)
		}
		ids = repoTargetIDs(got)
		if want := []int64{116, 117, 118, 119, 120}; len(ids) != 20 || !reflect.DeepEqual(ids[:5], want) {
			t.Errorf("next call = %v, want it to start with the skipped %v", ids, want)
		}
	})
}

func TestDB_CILogs(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCISyncRepository(db)
	created := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	if _, err := repo.UpsertRuns(ctx, w.Repo, []model.GitHubCIRun{ciRun(1, "completed", ciPtr("failure"), created)}); err != nil {
		t.Fatal(err)
	}
	at := func(m int) *time.Time { v := created.Add(time.Duration(m) * time.Minute); return &v }
	older, newer, third := ciJob(10, "completed", ciPtr("failure")), ciJob(11, "completed", ciPtr("timed_out")), ciJob(12, "completed", ciPtr("failure"))
	older.StartedAt, older.CompletedAt = at(1), at(2)
	newer.StartedAt, newer.CompletedAt = at(5), at(6)
	third.StartedAt, third.CompletedAt = at(3), at(4)
	if _, err := repo.ReplaceJobs(ctx, w.Repo, 1, []model.GitHubCIJob{older, newer, third, ciJob(13, "completed", ciPtr("success"))}, "", true); err != nil {
		t.Fatal(err)
	}
	pendingIDs := func() []int64 {
		t.Helper()
		targets, err := repo.ListLogTargets(ctx, w.Repo, 10)
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]int64, len(targets))
		for i, tg := range targets {
			ids[i] = tg.JobID
		}
		return ids
	}
	if got := pendingIDs(); !reflect.DeepEqual(got, []int64{11, 12, 10}) {
		t.Errorf("pending targets = %v, want [11 12 10] (newest job first)", got)
	}
	if limited, err := repo.ListLogTargets(ctx, w.Repo, 1); err != nil || len(limited) != 1 || limited[0].JobID != 11 {
		t.Errorf("limit 1 = %+v, %v", limited, err)
	}

	// SaveLog and NoteLogAttempt.
	for want := 1; want <= 3; want++ {
		n, err := repo.NoteLogAttempt(ctx, w.Repo, 10)
		if err != nil || n != want {
			t.Fatalf("NoteLogAttempt = %d, %v; want %d", n, err, want)
		}
	}
	if targets, err := repo.ListLogTargets(ctx, w.Repo, 10); err != nil {
		t.Fatal(err)
	} else {
		for _, tg := range targets {
			if tg.JobID == 10 && tg.Attempts != 3 {
				t.Errorf("target attempts = %d, want 3", tg.Attempts)
			}
		}
	}
	if _, err := repo.NoteLogAttempt(ctx, w.Repo, 999); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("NoteLogAttempt on an unknown job = %v, want ErrNotFound", err)
	}
	if err := repo.SaveLog(ctx, w.Repo, 10, model.CILogStored, ciPtr("excerpt"), true); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveLog(ctx, w.Repo, 12, model.CILogGone, nil, false); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveLog(ctx, w.Repo, 999, model.CILogGone, nil, false); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("SaveLog on an unknown job = %v, want ErrNotFound", err)
	}
	rows := jobRows(t, db, w.Repo)
	if r := rows[10]; r.LogState != model.CILogStored || r.Excerpt == nil || *r.Excerpt != "excerpt" || !r.Truncated {
		t.Errorf("stored log = %+v", r)
	}
	if r := rows[12]; r.LogState != model.CILogGone || r.Excerpt != nil || r.Truncated {
		t.Errorf("gone log = %+v", r)
	}
	if got := pendingIDs(); !reflect.DeepEqual(got, []int64{11}) {
		t.Errorf("pending after saving two = %v, want [11]", got)
	}

	// The credential moves rows between pending and needs_credential and touches nothing else.
	if err := repo.MarkLogsNeedCredential(ctx, w.Repo); err != nil {
		t.Fatal(err)
	}
	rows = jobRows(t, db, w.Repo)
	for jobID, want := range map[int64]string{10: "stored", 11: "needs_credential", 12: "gone", 13: "none"} {
		if rows[jobID].LogState != want {
			t.Errorf("after MarkLogsNeedCredential job %d = %q, want %q", jobID, rows[jobID].LogState, want)
		}
	}
	if got := pendingIDs(); len(got) != 0 {
		t.Errorf("pending after marking = %v, want none", got)
	}
	if err := repo.ResetLogsForCredential(ctx, w.Repo); err != nil {
		t.Fatal(err)
	}
	rows = jobRows(t, db, w.Repo)
	for jobID, want := range map[int64]string{10: "stored", 11: "pending", 12: "gone", 13: "none"} {
		if rows[jobID].LogState != want {
			t.Errorf("after ResetLogsForCredential job %d = %q, want %q", jobID, rows[jobID].LogState, want)
		}
	}

	// Another repository's jobs are untouched.
	other := w.newRepo(t, db, "other", "github", true, false)
	if _, err := repo.UpsertRuns(ctx, other, []model.GitHubCIRun{ciRun(1, "completed", ciPtr("failure"), created)}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ReplaceJobs(ctx, other, 1, []model.GitHubCIJob{ciJob(10, "completed", ciPtr("failure"))}, "", true); err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkLogsNeedCredential(ctx, w.Repo); err != nil {
		t.Fatal(err)
	}
	if got := jobRows(t, db, other)[10].LogState; got != model.CILogPending {
		t.Errorf("another repository's job = %q, want pending", got)
	}
}

func TestDB_CIBacklog(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCISyncRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	activeSince := now.Add(-time.Hour)
	backlog := func() model.CIBacklog {
		t.Helper()
		b, err := repo.Backlog(ctx, w.Repo, activeSince)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if got := backlog(); got != (model.CIBacklog{}) {
		t.Errorf("empty repository backlog = %+v", got)
	}

	// A finished successful run owes nothing.
	if _, err := repo.UpsertRuns(ctx, w.Repo, []model.GitHubCIRun{ciRun(1, "completed", ciPtr("success"), now.Add(-2*time.Hour))}); err != nil {
		t.Fatal(err)
	}
	if got := backlog(); got != (model.CIBacklog{}) {
		t.Errorf("a successful finished run's backlog = %+v", got)
	}

	// An old unfinished run owes its jobs? Only finished runs owe jobs, and an old unfinished run is not active.
	old := ciRun(2, "in_progress", nil, now.Add(-3*time.Hour))
	if _, err := repo.UpsertRuns(ctx, w.Repo, []model.GitHubCIRun{old}); err != nil {
		t.Fatal(err)
	}
	if got := backlog(); got != (model.CIBacklog{}) {
		t.Errorf("an old unfinished run's backlog = %+v, want nothing", got)
	}

	// Recently updated unfinished run: Active.
	recent := ciRun(2, "in_progress", nil, now.Add(-3*time.Hour))
	recent.GitHubUpdatedAt = now.Add(-time.Minute)
	if _, err := repo.UpsertRuns(ctx, w.Repo, []model.GitHubCIRun{recent}); err != nil {
		t.Fatal(err)
	}
	if got := backlog(); got != (model.CIBacklog{Active: true}) {
		t.Errorf("a recently updated unfinished run's backlog = %+v, want Active", got)
	}
	// Recently created, long unchanged: also Active.
	fresh := ciRun(2, "queued", nil, now.Add(-time.Minute))
	fresh.GitHubUpdatedAt = now.Add(-3 * time.Hour)
	if _, err := repo.UpsertRuns(ctx, w.Repo, []model.GitHubCIRun{fresh}); err != nil {
		t.Fatal(err)
	}
	if got := backlog(); !got.Active {
		t.Errorf("a recently created unfinished run's backlog = %+v, want Active", got)
	}
	// Finishing it ends Active, and it was wanted while unfinished, so its jobs are owed until read whole.
	if _, err := repo.UpsertRuns(ctx, w.Repo, []model.GitHubCIRun{ciRun(2, "completed", ciPtr("cancelled"), now.Add(-time.Minute))}); err != nil {
		t.Fatal(err)
	}
	if got := backlog(); got != (model.CIBacklog{JobsOwed: true}) {
		t.Errorf("after the run finished = %+v, want JobsOwed", got)
	}
	setRunFlags(t, db, w.Repo, 2, true, true)
	if got := backlog(); got != (model.CIBacklog{}) {
		t.Errorf("after its jobs were read whole = %+v", got)
	}

	// A failed finished run whose jobs were never read owes its jobs.
	if _, err := repo.UpsertRuns(ctx, w.Repo, []model.GitHubCIRun{ciRun(3, "completed", ciPtr("failure"), now.Add(-2*time.Hour))}); err != nil {
		t.Fatal(err)
	}
	if got := backlog(); got != (model.CIBacklog{JobsOwed: true}) {
		t.Errorf("a failed run with no jobs read = %+v, want JobsOwed", got)
	}
	// Read whole, with a failed job: no jobs owed, a log pending.
	if _, err := repo.ReplaceJobs(ctx, w.Repo, 3, []model.GitHubCIJob{ciJob(30, "completed", ciPtr("failure"))}, "", true); err != nil {
		t.Fatal(err)
	}
	if got := backlog(); got != (model.CIBacklog{LogsPending: true}) {
		t.Errorf("a failed run read whole = %+v, want LogsPending", got)
	}
	if err := repo.SaveLog(ctx, w.Repo, 30, model.CILogStored, ciPtr("x"), false); err != nil {
		t.Fatal(err)
	}
	if got := backlog(); got != (model.CIBacklog{}) {
		t.Errorf("after the log was stored = %+v", got)
	}
	// needs_credential is not pending.
	if _, err := db.Exec(`UPDATE github_ci_jobs SET log_state = 'needs_credential' WHERE source_repository_id = $1`, w.Repo); err != nil {
		t.Fatal(err)
	}
	if got := backlog(); got.LogsPending {
		t.Errorf("a needs_credential log counted as pending: %+v", got)
	}
}

func TestDB_CIRecordResult(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCISyncRepository(db)
	claimNow := func() *model.CISyncClaim {
		t.Helper()
		now := time.Now().UTC()
		c, err := repo.ClaimDue(ctx, now.Add(time.Minute), now.Add(time.Minute), now.Add(time.Minute), true, time.Minute)
		if err != nil || c == nil {
			t.Fatalf("ClaimDue = %v, %v", c, err)
		}
		return c
	}
	type syncRow struct {
		status                              string
		errorKey, etag, branch              sql.NullString
		floor, synced, changed              sql.NullTime
		workflows                           pq.Int64Array
		caughtUp, active, anonymous, leased bool
	}
	read := func() syncRow {
		t.Helper()
		var r syncRow
		var token uuid.NullUUID
		if err := db.QueryRow(`SELECT status, error_key, runs_etag, seeded_branch, list_floor_at, last_synced_at, changed_at,
			active_workflow_ids, caught_up, active, anonymous, lease_token FROM github_ci_syncs WHERE source_repository_id = $1`, w.Repo).
			Scan(&r.status, &r.errorKey, &r.etag, &r.branch, &r.floor, &r.synced, &r.changed, &r.workflows, &r.caughtUp, &r.active, &r.anonymous, &token); err != nil {
			t.Fatal(err)
		}
		r.leased = token.Valid
		return r
	}
	floor := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Microsecond)
	workflowsRead := time.Now().UTC().Add(-3 * time.Minute).Truncate(time.Microsecond)
	progress := model.CISyncProgress{RunsETag: `W/"r"`, ListFloorAt: &floor, ActiveWorkflowIDs: []int64{5, 6}, WorkflowsReadAt: &workflowsRead,
		SeededBranch: ciPtr("main"), CaughtUp: true, Active: true, Anonymous: true}

	c := claimNow()
	// A wrong token writes nothing.
	err := repo.RecordResult(ctx, w.Repo, uuid.New(), model.CISyncResult{Status: model.CISyncOK, Progress: progress, Changed: true})
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("RecordResult with the wrong token = %v, want ErrNotFound", err)
	}
	if r := read(); !r.leased || r.status != "pending" || r.synced.Valid || r.changed.Valid || r.etag.Valid {
		t.Errorf("a wrong-token write changed the row: %+v", r)
	}

	// A right token stores every progress field and clears the lease.
	if err := repo.RecordResult(ctx, w.Repo, c.Token, model.CISyncResult{Status: model.CISyncOK, Progress: progress, Changed: true}); err != nil {
		t.Fatalf("RecordResult: %v", err)
	}
	r := read()
	if r.status != "ok" || r.errorKey.Valid || r.leased || !r.synced.Valid || !r.changed.Valid ||
		r.etag.String != `W/"r"` || r.branch.String != "main" || !r.floor.Time.Equal(floor) ||
		!reflect.DeepEqual([]int64(r.workflows), []int64{5, 6}) || !r.caughtUp || !r.active || !r.anonymous {
		t.Errorf("stored ok result = %+v", r)
	}
	if err := repo.RecordResult(ctx, w.Repo, c.Token, model.CISyncResult{Status: model.CISyncOK}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("RecordResult after the lease was released = %v, want ErrNotFound", err)
	}
	firstSynced, firstChanged := r.synced.Time, r.changed.Time

	// An error with no change keeps last_synced_at and changed_at, stores the
	// progress (nil workflow IDs as NULL, none as a nil array) and an error key.
	c = claimNow()
	// The claim carries when the workflows were last read.
	if at := c.Progress.WorkflowsReadAt; at == nil || !at.Equal(workflowsRead) {
		t.Errorf("claimed WorkflowsReadAt = %v, want the recorded %v", at, workflowsRead)
	}
	if err := repo.RecordResult(ctx, w.Repo, c.Token, model.CISyncResult{Status: model.CISyncError, ErrorKey: ciPtr("rate_limited"),
		Progress: model.CISyncProgress{CaughtUp: false}}); err != nil {
		t.Fatalf("RecordResult error: %v", err)
	}
	r = read()
	if r.status != "error" || r.errorKey.String != "rate_limited" || r.leased || !r.synced.Time.Equal(firstSynced) || !r.changed.Time.Equal(firstChanged) {
		t.Errorf("stored error result = %+v", r)
	}
	if r.workflows != nil || r.etag.Valid || r.floor.Valid || r.branch.Valid || r.caughtUp || r.active || r.anonymous {
		t.Errorf("an empty progress was not stored whole: %+v", r)
	}

	// An empty (non-nil) workflow list is {} and a nil one is NULL.
	c = claimNow()
	if err := repo.RecordResult(ctx, w.Repo, c.Token, model.CISyncResult{Status: model.CISyncOK, Progress: model.CISyncProgress{ActiveWorkflowIDs: []int64{}}}); err != nil {
		t.Fatal(err)
	}
	var isNull bool
	var length int
	if err := db.QueryRow(`SELECT active_workflow_ids IS NULL, COALESCE(cardinality(active_workflow_ids), -1) FROM github_ci_syncs WHERE source_repository_id = $1`, w.Repo).Scan(&isNull, &length); err != nil {
		t.Fatal(err)
	}
	if isNull || length != 0 {
		t.Errorf("an empty workflow list stored as null=%v length=%d, want {}", isNull, length)
	}
	c = claimNow()
	if got := c.Progress.ActiveWorkflowIDs; got == nil || len(got) != 0 {
		t.Errorf("claimed an empty list as %#v, want an empty non-nil slice", got)
	}
	if err := repo.RecordResult(ctx, w.Repo, c.Token, model.CISyncResult{Status: model.CISyncOK}); err != nil {
		t.Fatal(err)
	}
	if c = claimNow(); c.Progress.ActiveWorkflowIDs != nil {
		t.Errorf("claimed NULL workflow IDs as %#v, want nil", c.Progress.ActiveWorkflowIDs)
	}
}

func TestDB_CIPrune(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCISyncRepository(db)
	now := time.Now().UTC()
	cutoff := now.Add(-90 * 24 * time.Hour)
	day := 24 * time.Hour
	withUpdated := func(runID int64, updated time.Time) model.GitHubCIRun {
		r := ciRun(runID, "completed", ciPtr("failure"), updated.Add(-time.Hour))
		r.GitHubUpdatedAt = updated
		return r
	}
	if _, err := repo.UpsertRuns(ctx, w.Repo, []model.GitHubCIRun{withUpdated(1, now.Add(-91*day)), withUpdated(2, now.Add(-89*day))}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{1, 2} {
		if _, err := repo.ReplaceJobs(ctx, w.Repo, id, []model.GitHubCIJob{ciJob(id*10, "completed", ciPtr("failure"))}, "", true); err != nil {
			t.Fatal(err)
		}
	}

	n, err := repo.Prune(ctx, cutoff)
	if err != nil {
		t.Fatalf("Prune: %v", err)
	}
	if n != 1 {
		t.Errorf("Prune removed %d runs, want 1", n)
	}
	var runIDs []int64
	rows, err := db.Query(`SELECT run_id FROM github_ci_runs WHERE source_repository_id = $1`, w.Repo)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		runIDs = append(runIDs, id)
	}
	rows.Close()
	if !reflect.DeepEqual(runIDs, []int64{2}) {
		t.Errorf("runs left = %v, want [2]", runIDs)
	}
	if got := jobRows(t, db, w.Repo); len(got) != 1 || got[20].LogState == "" {
		t.Errorf("jobs left = %v, want only job 20", got)
	}
	if n, err := repo.Prune(ctx, cutoff); err != nil || n != 0 {
		t.Errorf("a second Prune = %d, %v; want 0", n, err)
	}

	// A soft-deleted repository's copy goes when its lease is free, and stays while it is held.
	gone := w.newRepo(t, db, "gone", "github", true, true)
	if _, err := repo.UpsertRuns(ctx, gone, []model.GitHubCIRun{withUpdated(1, now)}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ReplaceJobs(ctx, gone, 1, []model.GitHubCIJob{ciJob(10, "completed", ciPtr("failure"))}, "", true); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO github_ci_syncs (source_repository_id, lease_until, lease_token) VALUES ($1, now() + interval '1 hour', gen_random_uuid())`, gone); err != nil {
		t.Fatal(err)
	}
	if n, err := repo.Prune(ctx, cutoff); err != nil || n != 0 {
		t.Errorf("Prune with the lease held = %d, %v; want 0", n, err)
	}
	if ciCount(t, db, "github_ci_runs", gone) != 1 || ciCount(t, db, "github_ci_jobs", gone) != 1 || ciCount(t, db, "github_ci_syncs", gone) != 1 {
		t.Error("a held lease did not keep the deleted repository's copy")
	}
	if _, err := db.Exec(`UPDATE github_ci_syncs SET lease_until = now() - interval '1 minute' WHERE source_repository_id = $1`, gone); err != nil {
		t.Fatal(err)
	}
	if n, err := repo.Prune(ctx, cutoff); err != nil || n != 1 {
		t.Errorf("Prune with the lease free = %d, %v; want 1", n, err)
	}
	if ciCount(t, db, "github_ci_runs", gone) != 0 || ciCount(t, db, "github_ci_jobs", gone) != 0 || ciCount(t, db, "github_ci_syncs", gone) != 0 {
		t.Error("the deleted repository's copy was not pruned")
	}
	// The live repository's recent run is untouched.
	if ciCount(t, db, "github_ci_runs", w.Repo) != 1 {
		t.Error("the live repository lost a run")
	}

	// A repository that is merely unlinked keeps its copy.
	unlinked := w.newRepo(t, db, "unlinked", "github", false, false)
	if _, err := repo.UpsertRuns(ctx, unlinked, []model.GitHubCIRun{withUpdated(1, now)}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Prune(ctx, cutoff); err != nil {
		t.Fatal(err)
	}
	if ciCount(t, db, "github_ci_runs", unlinked) != 1 {
		t.Error("an unlinked repository lost its runs")
	}
}

func TestDB_CIStatesAndRequest(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCISyncRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	deleted := w.newRepo(t, db, "deleted", "github", true, true)
	states := func(ids ...uuid.UUID) map[uuid.UUID]model.CISyncState {
		t.Helper()
		got, err := repo.States(ctx, ids)
		if err != nil {
			t.Fatalf("States: %v", err)
		}
		return got
	}

	if got := states(); len(got) != 0 {
		t.Errorf("States(none) = %v", got)
	}
	if got := states(w.Repo, deleted); len(got) != 1 || got[w.Repo].Status != model.CISyncPending {
		t.Errorf("no row: %+v, want one entry, pending (a deleted repository is left out)", got)
	}

	set := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	synced := now.Add(-time.Minute)
	set(`INSERT INTO github_ci_syncs (source_repository_id, status, last_attempt_at, last_synced_at, changed_at, caught_up, anonymous, active)
		VALUES ($1, 'ok', $2, $2, $2, true, true, true)`, w.Repo, synced)
	got := states(w.Repo)[w.Repo]
	if got.Status != model.CISyncOK || got.LastSyncedAt == nil || !got.LastSyncedAt.Equal(synced) || got.ChangedAt == nil || !got.ChangedAt.Equal(synced) ||
		!got.CaughtUp || !got.Anonymous || !got.Active || got.ErrorKey != nil {
		t.Errorf("ok state = %+v", got)
	}
	set(`UPDATE github_ci_syncs SET status = 'error', error_key = 'github_unreachable' WHERE source_repository_id = $1`, w.Repo)
	if got := states(w.Repo)[w.Repo]; got.Status != model.CISyncError || got.ErrorKey == nil || *got.ErrorKey != "github_unreachable" {
		t.Errorf("error state = %+v", got)
	}
	set(`UPDATE github_ci_syncs SET sync_requested_at = now() WHERE source_repository_id = $1`, w.Repo)
	if got := states(w.Repo)[w.Repo]; got.Status != model.CISyncPending {
		t.Errorf("requested state = %q, want pending", got.Status)
	}
	set(`UPDATE github_ci_syncs SET lease_until = now() + interval '1 minute' WHERE source_repository_id = $1`, w.Repo)
	if got := states(w.Repo)[w.Repo]; got.Status != model.CISyncSyncing {
		t.Errorf("leased state = %q, want syncing", got.Status)
	}
	set(`UPDATE github_ci_syncs SET lease_until = NULL, sync_requested_at = NULL, last_attempt_at = NULL WHERE source_repository_id = $1`, w.Repo)
	if got := states(w.Repo)[w.Repo]; got.Status != model.CISyncPending {
		t.Errorf("never attempted state = %q, want pending", got.Status)
	}

	// RequestSync.
	set(`DELETE FROM github_ci_syncs`)
	recent := w.newRepo(t, db, "recent", "github", true, false)
	old := w.newRepo(t, db, "old", "github", true, false)
	generic := w.newRepo(t, db, "generic", "generic", true, false)
	unlinked := w.newRepo(t, db, "unlinked", "github", false, false)
	set(`INSERT INTO github_ci_syncs (source_repository_id, last_attempt_at) VALUES ($1, now() - interval '2 seconds')`, recent)
	set(`INSERT INTO github_ci_syncs (source_repository_id, last_attempt_at) VALUES ($1, now() - interval '1 minute')`, old)
	n, err := repo.RequestSync(ctx, []uuid.UUID{w.Repo, recent, old, generic, unlinked, deleted}, 10*time.Second)
	if err != nil {
		t.Fatalf("RequestSync: %v", err)
	}
	if n != 2 {
		t.Errorf("RequestSync counted %d, want 2 (the repository with no row and the one attempted a minute ago)", n)
	}
	requested := func(id uuid.UUID) bool {
		var v sql.NullTime
		err := db.QueryRow(`SELECT sync_requested_at FROM github_ci_syncs WHERE source_repository_id = $1`, id).Scan(&v)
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
	if n, err := repo.RequestSync(ctx, nil, time.Second); err != nil || n != 0 {
		t.Errorf("RequestSync(none) = %d, %v", n, err)
	}
}

func TestDB_CIRuns_BelowFloorCheckedAndDeleted(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	ctx := context.Background()
	repo := NewGitHubCISyncRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	at := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }
	if _, err := repo.UpsertRuns(ctx, w.Repo, []model.GitHubCIRun{
		ciRun(1, "in_progress", nil, at(30)),
		ciRun(2, "queued", nil, at(20)),
		ciRun(3, "in_progress", nil, at(5)),             // above the floor
		ciRun(4, "completed", ciPtr("success"), at(40)), // finished
	}); err != nil {
		t.Fatal(err)
	}
	floor := at(10)
	// A cutoff in the future keeps runs read alone just now, so the order of
	// the reads shows; the last part of the test uses a real one.
	list := func(limit int) []int64 {
		t.Helper()
		ids, err := repo.ListUnfinishedBelowFloor(ctx, w.Repo, floor, now.Add(time.Hour), limit)
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	if got := list(10); !reflect.DeepEqual(got, []int64{1, 2}) {
		t.Errorf("below the floor = %v, want [1 2] (oldest first while none is checked)", got)
	}
	if got := list(1); !reflect.DeepEqual(got, []int64{1}) {
		t.Errorf("limit 1 = %v, want [1]", got)
	}
	if got := list(10); !reflect.DeepEqual(got, []int64{1, 2}) {
		t.Errorf("listing marked something: %v", got)
	}
	if err := repo.MarkChecked(ctx, w.Repo, 1); err != nil {
		t.Fatal(err)
	}
	if got := list(10); !reflect.DeepEqual(got, []int64{2, 1}) {
		t.Errorf("after checking run 1 = %v, want [2 1] (least recently checked first)", got)
	}

	if err := repo.DeleteRun(ctx, w.Repo, 1); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteRun(ctx, w.Repo, 1); err != nil {
		t.Errorf("deleting a run twice = %v, want nil", err)
	}
	if got := list(10); !reflect.DeepEqual(got, []int64{2}) {
		t.Errorf("after deleting run 1 = %v, want [2]", got)
	}

	// A run read alone after the cutoff is left out until the cutoff passes it.
	ten := func() []int64 {
		t.Helper()
		ids, err := repo.ListUnfinishedBelowFloor(ctx, w.Repo, floor, time.Now().UTC().Add(-10*time.Minute), 10)
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	if err := repo.MarkChecked(ctx, w.Repo, 2); err != nil {
		t.Fatal(err)
	}
	if got := ten(); len(got) != 0 {
		t.Errorf("a run read alone just now is listed again: %v", got)
	}
	if _, err := db.Exec(`UPDATE github_ci_runs SET checked_at = now() - interval '11 minutes' WHERE source_repository_id = $1 AND run_id = 2`, w.Repo); err != nil {
		t.Fatal(err)
	}
	if got := ten(); !reflect.DeepEqual(got, []int64{2}) {
		t.Errorf("a run read alone 11 minutes ago = %v, want [2]", got)
	}
}
