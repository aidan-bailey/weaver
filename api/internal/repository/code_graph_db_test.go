package repository

// TestDB_* tests: they need Postgres, so `go test` skips them without
// WEAVER_TEST_DATABASE_URL and `make test-db` runs them. The code graph store is
// all SQL, so make test-db is what covers it.

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	cgExtractor = "0.9.138"
	cgFormat    = 2
	cgLease     = 10 * time.Minute
)

// cgSeed is a migrated database holding seedCIWorld, whose repository has the
// code graph switched on and a mirror at head commit "head".
func cgSeed(t *testing.T) (*sql.DB, ciWorld, *CodeGraphRepository) {
	t.Helper()
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db)
	cgSwitch(t, db, w.Repo, true)
	cgHead(t, db, w.Repo, "head")
	return db, w, NewCodeGraphRepository(db)
}

// newGraphRepo adds a linked repository with the code graph switched on and a
// mirror at head commit "head".
func (w ciWorld) newGraphRepo(t *testing.T, db *sql.DB, name string) uuid.UUID {
	t.Helper()
	id := w.newRepo(t, db, name, "github", true, false)
	cgSwitch(t, db, id, true)
	cgHead(t, db, id, "head")
	return id
}

func cgRun(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("running %s: %v", query, err)
	}
}

func cgSwitch(t *testing.T, db *sql.DB, id uuid.UUID, on bool) {
	t.Helper()
	cgRun(t, db, `UPDATE source_repositories SET code_graph = $2 WHERE id = $1`, id, on)
}

// cgHead sets the head commit of the repository's mirror; "" is NULL, as for an
// empty repository.
func cgHead(t *testing.T, db *sql.DB, id uuid.UUID, sha string) {
	t.Helper()
	cgRun(t, db, `INSERT INTO repository_mirrors (source_repository_id, head_sha) VALUES ($1, NULLIF($2, ''))
		ON CONFLICT (source_repository_id) DO UPDATE SET head_sha = EXCLUDED.head_sha`, id, sha)
}

// cgGraph stores a row with a graph of commit, built ago before now.
func cgGraph(t *testing.T, db *sql.DB, id uuid.UUID, commit, extractor string, format int, ago time.Duration) {
	t.Helper()
	cgRun(t, db, `INSERT INTO repository_code_graphs
		(source_repository_id, graph, commit_sha, built_at, extractor_version, format_version)
		VALUES ($1, 'old graph', $2, now() - make_interval(secs => $5), $3, $4)`,
		id, commit, extractor, format, ago.Seconds())
}

// cgLeased stores a row with nothing but a lease, ending after in (negative: it
// has ended). No claim leaves such a row, since a claim books a failure too: it
// is for testing the lease's condition alone.
func cgLeased(t *testing.T, db *sql.DB, id uuid.UUID, in time.Duration) {
	t.Helper()
	cgRun(t, db, `INSERT INTO repository_code_graphs (source_repository_id, lease_token, lease_until)
		VALUES ($1, gen_random_uuid(), now() + make_interval(secs => $2))`, id, in.Seconds())
}

// cgLost stores a row as ClaimDue leaves it when the build of "head" never
// reports: its lease ends after leaseIn and its wait after waitIn (negative:
// over).
func cgLost(t *testing.T, db *sql.DB, id uuid.UUID, leaseIn, waitIn time.Duration) {
	t.Helper()
	cgRun(t, db, `INSERT INTO repository_code_graphs
		(source_repository_id, lease_token, lease_until, error_key, error_commit, attempts, next_attempt_at)
		VALUES ($1, gen_random_uuid(), now() + make_interval(secs => $2), 'code_graph_extract_failed', 'head', 1,
		        now() + make_interval(secs => $3))`, id, leaseIn.Seconds(), waitIn.Seconds())
}

// cgElapse lets d pass for the row's lease and wait, by moving both back.
func cgElapse(t *testing.T, db *sql.DB, id uuid.UUID, d time.Duration) {
	t.Helper()
	cgRun(t, db, `UPDATE repository_code_graphs SET lease_until = lease_until - make_interval(secs => $2),
		next_attempt_at = next_attempt_at - make_interval(secs => $2) WHERE source_repository_id = $1`, id, d.Seconds())
}

// cgFailed stores a row whose only build failed for commit, the next try being
// after in (negative: the wait is over).
func cgFailed(t *testing.T, db *sql.DB, id uuid.UUID, commit string, in time.Duration) {
	t.Helper()
	cgRun(t, db, `INSERT INTO repository_code_graphs
		(source_repository_id, error_key, error_commit, attempts, next_attempt_at)
		VALUES ($1, 'code_graph_timeout', $2, 1, now() + make_interval(secs => $3))`, id, commit, in.Seconds())
}

// cgEndWait makes a failed build due again.
func cgEndWait(t *testing.T, db *sql.DB, id uuid.UUID) {
	t.Helper()
	cgRun(t, db, `UPDATE repository_code_graphs SET next_attempt_at = now() - interval '1 second'
		WHERE source_repository_id = $1`, id)
}

// cgTouched makes ago the time since the row was last written.
func cgTouched(t *testing.T, db *sql.DB, id uuid.UUID, ago time.Duration) {
	t.Helper()
	cgRun(t, db, `UPDATE repository_code_graphs SET updated_at = now() - make_interval(secs => $2)
		WHERE source_repository_id = $1`, id, ago.Seconds())
}

func cgRows(t *testing.T, db *sql.DB, id uuid.UUID) int {
	t.Helper()
	return ciCount(t, db, "repository_code_graphs", id)
}

// cgRow is a row without its graph's bytes, which are in Graph.
type cgRow struct {
	Graph, Commit, Extractor, ErrorKey, ErrorCommit string
	Format, Files, FilesRead, Attempts              int
	Leased, Waiting, Built                          bool
}

func cgRead(t *testing.T, db *sql.DB, id uuid.UUID) cgRow {
	t.Helper()
	var r cgRow
	if err := db.QueryRow(`SELECT COALESCE(convert_from(graph, 'UTF8'), ''), COALESCE(commit_sha, ''),
		COALESCE(extractor_version, ''), COALESCE(error_key, ''), COALESCE(error_commit, ''),
		COALESCE(format_version, 0), files, files_read, attempts,
		lease_token IS NOT NULL OR lease_until IS NOT NULL, next_attempt_at IS NOT NULL, built_at IS NOT NULL
		FROM repository_code_graphs WHERE source_repository_id = $1`, id).
		Scan(&r.Graph, &r.Commit, &r.Extractor, &r.ErrorKey, &r.ErrorCommit,
			&r.Format, &r.Files, &r.FilesRead, &r.Attempts, &r.Leased, &r.Waiting, &r.Built); err != nil {
		t.Fatalf("reading code graph row: %v", err)
	}
	return r
}

func cgClaim(t *testing.T, repo *CodeGraphRepository) *model.CodeGraphClaim {
	t.Helper()
	c, err := repo.ClaimDue(context.Background(), cgExtractor, cgFormat, cgLease)
	if err != nil {
		t.Fatalf("ClaimDue: %v", err)
	}
	return c
}

// cgClaimOf claims and requires the claim to be of id.
func cgClaimOf(t *testing.T, repo *CodeGraphRepository, id uuid.UUID) *model.CodeGraphClaim {
	t.Helper()
	c := cgClaim(t, repo)
	if c == nil || c.RepositoryID != id {
		t.Fatalf("claim = %+v, want repository %v", c, id)
	}
	return c
}

func cgBuild(commit string) model.CodeGraphBuild {
	return model.CodeGraphBuild{
		Commit: commit, ExtractorVersion: cgExtractor, FormatVersion: cgFormat,
		Files: 7, FilesRead: 5, Data: []byte("new graph"),
	}
}

func TestDB_CodeGraph_Due(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedCIWorld(t, db) // its repository stays switched off
	repo := NewCodeGraphRepository(db)

	graph := func(commit, extractor string, format int) func(*testing.T, uuid.UUID) {
		return func(t *testing.T, id uuid.UUID) { cgGraph(t, db, id, commit, extractor, format, time.Hour) }
	}
	failed := func(commit string, in time.Duration) func(*testing.T, uuid.UUID) {
		return func(t *testing.T, id uuid.UUID) { cgFailed(t, db, id, commit, in) }
	}

	tests := []struct {
		name     string
		unlinked bool
		deleted  bool
		setup    func(t *testing.T, id uuid.UUID)
		due      bool
	}{
		{name: "no row", due: true},
		{name: "a new head commit", setup: graph("old", cgExtractor, cgFormat), due: true},
		{name: "another extractor version", setup: graph("head", "0.9.1", cgFormat), due: true},
		{name: "another format", setup: graph("head", cgExtractor, cgFormat-1), due: true},
		{name: "a lease that ended before any graph was stored, its wait over", setup: func(t *testing.T, id uuid.UUID) {
			cgLost(t, db, id, -time.Second, -time.Second)
		}, due: true},
		{name: "a failure for this commit whose wait is over", setup: failed("head", -time.Second), due: true},
		{name: "a failure for an older commit", setup: failed("old", time.Hour), due: true},

		{name: "the switch off", setup: func(t *testing.T, id uuid.UUID) { cgSwitch(t, db, id, false) }},
		{name: "in no project", unlinked: true},
		{name: "the repository deleted", deleted: true},
		{name: "its project deleted", unlinked: true, setup: func(t *testing.T, id uuid.UUID) {
			var project uuid.UUID
			if err := db.QueryRow(`INSERT INTO projects (name, key, namespace_id, deleted_at)
				VALUES ('Gone', 'GONE', $1, now()) RETURNING id`, w.NS).Scan(&project); err != nil {
				t.Fatalf("seeding a deleted project: %v", err)
			}
			cgRun(t, db, `INSERT INTO project_source_repositories (project_id, source_repository_id) VALUES ($1, $2)`, project, id)
		}},
		{name: "never synced", setup: func(t *testing.T, id uuid.UUID) {
			cgRun(t, db, `DELETE FROM repository_mirrors WHERE source_repository_id = $1`, id)
		}},
		{name: "no head commit", setup: func(t *testing.T, id uuid.UUID) { cgHead(t, db, id, "") }},
		{name: "a graph of this commit, extractor and format", setup: graph("head", cgExtractor, cgFormat)},
		{name: "a live lease", setup: func(t *testing.T, id uuid.UUID) { cgLeased(t, db, id, time.Hour) }},
		{name: "a lease that ended, its wait still running", setup: func(t *testing.T, id uuid.UUID) {
			cgLost(t, db, id, -time.Second, time.Hour)
		}},
		{name: "a failure for this commit that still waits", setup: failed("head", time.Hour)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			id := w.newRepo(t, db, tc.name, "github", !tc.unlinked, tc.deleted)
			cgSwitch(t, db, id, true)
			cgHead(t, db, id, "head")
			// Out of the way of the cases that follow.
			defer cgSwitch(t, db, id, false)
			if tc.setup != nil {
				tc.setup(t, id)
			}

			c := cgClaim(t, repo)
			if !tc.due {
				if c != nil {
					t.Fatalf("claim = %+v, want nil", c)
				}
				return
			}
			if c == nil || c.RepositoryID != id || c.Commit != "head" || c.Token == uuid.Nil {
				t.Fatalf("claim = %+v, want repository %v at head", c, id)
			}
			var left float64
			if err := db.QueryRow(`SELECT extract(epoch FROM lease_until - now()) FROM repository_code_graphs
				WHERE source_repository_id = $1 AND lease_token = $2`, id, c.Token).Scan(&left); err != nil {
				t.Fatalf("reading the lease: %v", err)
			}
			if left < (cgLease-time.Minute).Seconds() || left > cgLease.Seconds() {
				t.Errorf("the lease ends in %vs, want about %v", left, cgLease)
			}
			if again := cgClaim(t, repo); again != nil {
				t.Errorf("a second claim while the lease holds = %+v, want nil", again)
			}
		})
	}
}

func TestDB_CodeGraph_Order(t *testing.T) {
	t.Run("by the last touch, one never tried first", func(t *testing.T) {
		db, w, repo := cgSeed(t)
		cgSwitch(t, db, w.Repo, false)

		// Seeded in the reverse of the order they are claimed in. Neither having
		// a graph nor its age counts: the last one's is the oldest.
		last := w.newGraphRepo(t, db, "last")
		cgGraph(t, db, last, "old", cgExtractor, cgFormat, 9*time.Hour)
		cgTouched(t, db, last, time.Hour)
		crashed := w.newGraphRepo(t, db, "crashed")
		cgLost(t, db, crashed, -time.Second, -time.Second)
		cgTouched(t, db, crashed, 2*time.Hour)
		behind := w.newGraphRepo(t, db, "behind")
		cgGraph(t, db, behind, "old", cgExtractor, cgFormat, 3*time.Hour)
		cgTouched(t, db, behind, 3*time.Hour)
		untried := w.newGraphRepo(t, db, "untried")

		for _, want := range []uuid.UUID{untried, behind, crashed, last} {
			cgClaimOf(t, repo, want)
		}
	})

	t.Run("one that always fails holds up no other", func(t *testing.T) {
		db, w, repo := cgSeed(t)
		cgSwitch(t, db, w.Repo, false)
		slow := w.newGraphRepo(t, db, "slow")
		var behind []uuid.UUID
		for _, name := range []string{"behind one", "behind two"} {
			id := w.newGraphRepo(t, db, name)
			cgGraph(t, db, id, "old", cgExtractor, cgFormat, time.Hour)
			cgTouched(t, db, id, time.Hour-time.Duration(len(behind))*time.Minute)
			behind = append(behind, id)
		}

		claim := cgClaimOf(t, repo, slow)
		if err := repo.RecordFailure(context.Background(), slow, claim.Token, claim.Commit, model.CodeGraphErrTimeout); err != nil {
			t.Fatalf("RecordFailure: %v", err)
		}
		cgHead(t, db, slow, "newer") // due again at once, still without a graph

		for _, want := range []uuid.UUID{behind[0], behind[1], slow} {
			cgClaimOf(t, repo, want)
		}
	})
}

func TestDB_CodeGraph_TwoWorkersClaimOnce(t *testing.T) {
	_, _, repo := cgSeed(t)

	var wg sync.WaitGroup
	start := make(chan struct{})
	claims := make([]*model.CodeGraphClaim, 8)
	errs := make([]error, len(claims))
	for i := range claims {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			claims[i], errs[i] = repo.ClaimDue(context.Background(), cgExtractor, cgFormat, cgLease)
		}()
	}
	close(start)
	wg.Wait()

	won := 0
	for i := range claims {
		if errs[i] != nil {
			t.Fatalf("ClaimDue: %v", errs[i])
		}
		if claims[i] != nil {
			won++
		}
	}
	if won != 1 {
		t.Errorf("%d workers claimed the one due repository, want 1", won)
	}
}

// cgOverlap runs write in a transaction that stays open, starts a claim that
// has to wait for the row write holds, and commits once it does wait. It
// returns what that claim got.
func cgOverlap(t *testing.T, db *sql.DB, repo *CodeGraphRepository, write func(tx *sql.Tx)) *model.CodeGraphClaim {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("beginning: %v", err)
	}
	defer func() { _ = tx.Rollback() }() // lets the claim go if the test fails first
	write(tx)

	type result struct {
		claim *model.CodeGraphClaim
		err   error
	}
	done := make(chan result, 1)
	go func() {
		c, err := repo.ClaimDue(ctx, cgExtractor, cgFormat, cgLease)
		done <- result{c, err}
	}()
	for {
		var waiting bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting); err != nil {
			t.Fatalf("waiting for the claim to block: %v", err)
		}
		if waiting {
			break
		}
		select {
		case r := <-done:
			t.Fatalf("the claim ended without waiting: %+v, %v", r.claim, r.err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("committing: %v", err)
	}
	r := <-done
	if r.err != nil {
		t.Fatalf("ClaimDue: %v", r.err)
	}
	return r.claim
}

// Two claims that overlap for certain: the second starts while the first is not
// yet committed. The mirror's head moves in between, so that the wait the first
// booked is for another commit and only its lease holds the second back.
func TestDB_CodeGraph_OverlappingClaims(t *testing.T) {
	for name, setup := range map[string]func(*testing.T, *sql.DB, uuid.UUID){
		"without a row": func(*testing.T, *sql.DB, uuid.UUID) {},
		"over a lease that ended": func(t *testing.T, db *sql.DB, id uuid.UUID) {
			cgLost(t, db, id, -time.Second, -time.Second)
		},
	} {
		t.Run(name, func(t *testing.T) {
			db, w, repo := cgSeed(t)
			setup(t, db, w.Repo)
			var first model.CodeGraphClaim
			second := cgOverlap(t, db, repo, func(tx *sql.Tx) {
				if err := tx.QueryRow(claimDueCodeGraphQuery, cgExtractor, cgFormat, uuid.New(), cgLease.Seconds(),
					model.CodeGraphErrExtractFailed).Scan(&first.RepositoryID, &first.Commit, &first.Token); err != nil {
					t.Fatalf("the first claim: %v", err)
				}
				cgHead(t, db, w.Repo, "newer")
			})
			if second != nil {
				t.Errorf("the second claim = %+v, want nil while the first holds the lease", second)
			}
			var token uuid.UUID
			if err := db.QueryRow(`SELECT lease_token FROM repository_code_graphs WHERE source_repository_id = $1`,
				w.Repo).Scan(&token); err != nil {
				t.Fatalf("reading the lease: %v", err)
			}
			if token != first.Token {
				t.Errorf("the lease is held with %v, want the first claim's %v", token, first.Token)
			}
		})
	}
}

// A claim that waited for a worker's late result asks again whether the
// repository is still due, not only whether its lease is free.
func TestDB_CodeGraph_ClaimAfterALateResult(t *testing.T) {
	const lease = 8 * time.Minute
	// lateWorker claims the repository and lets its lease end, which leaves the
	// repository due while the result is still to come.
	lateWorker := func(t *testing.T) (*sql.DB, ciWorld, *CodeGraphRepository, *model.CodeGraphClaim) {
		t.Helper()
		db, w, repo := cgSeed(t)
		c, err := repo.ClaimDue(context.Background(), cgExtractor, cgFormat, lease)
		if err != nil || c == nil {
			t.Fatalf("the first claim = %+v, %v", c, err)
		}
		cgElapse(t, db, w.Repo, lease)
		return db, w, repo, c
	}
	recordGraph := func(t *testing.T, id uuid.UUID, c *model.CodeGraphClaim) func(*sql.Tx) {
		return func(tx *sql.Tx) {
			b := cgBuild(c.Commit)
			if _, err := tx.Exec(recordCodeGraphQuery, id, c.Token, b.Data, b.Commit, b.ExtractorVersion,
				b.FormatVersion, b.Files, b.FilesRead); err != nil {
				t.Fatalf("the late RecordGraph: %v", err)
			}
		}
	}
	graph := cgRow{Graph: "new graph", Commit: "head", Extractor: cgExtractor, Format: cgFormat,
		Files: 7, FilesRead: 5, Built: true}

	t.Run("a graph of the head commit", func(t *testing.T) {
		db, w, repo, c := lateWorker(t)
		if got := cgOverlap(t, db, repo, recordGraph(t, w.Repo, c)); got != nil {
			t.Errorf("claim = %+v, want nil: that commit was just built", got)
		}
		if got := cgRead(t, db, w.Repo); got != graph {
			t.Errorf("row = %+v, want %+v", got, graph)
		}
	})

	t.Run("a failure of the head commit", func(t *testing.T) {
		db, w, repo, c := lateWorker(t)
		got := cgOverlap(t, db, repo, func(tx *sql.Tx) {
			if _, err := tx.Exec(recordCodeGraphFailureQuery, w.Repo, c.Token, model.CodeGraphErrTimeout, c.Commit); err != nil {
				t.Fatalf("the late RecordFailure: %v", err)
			}
		})
		if got != nil {
			t.Errorf("claim = %+v, want nil: that failure's wait just started", got)
		}
		want := cgRow{ErrorKey: model.CodeGraphErrTimeout, ErrorCommit: "head", Attempts: 1, Waiting: true}
		if row := cgRead(t, db, w.Repo); row != want {
			t.Errorf("row = %+v, want %+v", row, want)
		}
		if wait, _ := cgWait(t, db, w.Repo); wait != 5*time.Minute {
			t.Errorf("wait = %v, want 5m0s", wait)
		}
	})

	t.Run("a graph of an older commit", func(t *testing.T) {
		db, w, repo, c := lateWorker(t)
		cgHead(t, db, w.Repo, "newer")
		got := cgOverlap(t, db, repo, recordGraph(t, w.Repo, c))
		if got == nil || got.RepositoryID != w.Repo || got.Commit != "newer" {
			t.Fatalf("claim = %+v, want the newer head", got)
		}
		want := graph
		want.ErrorKey, want.ErrorCommit = model.CodeGraphErrExtractFailed, "newer"
		want.Attempts, want.Leased, want.Waiting = 1, true, true
		if row := cgRead(t, db, w.Repo); row != want {
			t.Errorf("row = %+v, want %+v", row, want)
		}
	})
}

// A leased repository is passed over, not merely refused: its booked wait ends
// before its lease, and in between it must not hide another that is due.
func TestDB_CodeGraph_LeasedHidesNoOther(t *testing.T) {
	db, w, repo := cgSeed(t)
	cgClaimOf(t, repo, w.Repo)
	cgEndWait(t, db, w.Repo)
	other := w.newGraphRepo(t, db, "other")
	cgGraph(t, db, other, "old", cgExtractor, cgFormat, time.Hour)

	cgClaimOf(t, repo, other)
}

func TestDB_CodeGraph_RecordGraph(t *testing.T) {
	db, w, repo := cgSeed(t)
	ctx := context.Background()
	cgGraph(t, db, w.Repo, "old", "0.9.1", cgFormat-1, time.Hour)
	cgRun(t, db, `UPDATE repository_code_graphs SET files = 1, files_read = 1, error_key = 'code_graph_timeout',
		error_commit = 'head', attempts = 3, next_attempt_at = now() - interval '1 second'
		WHERE source_repository_id = $1`, w.Repo)
	c := cgClaimOf(t, repo, w.Repo)
	before := cgRead(t, db, w.Repo)

	if err := repo.RecordGraph(ctx, w.Repo, uuid.New(), cgBuild("head")); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("RecordGraph with another token = %v, want ErrNotFound", err)
	}
	if got := cgRead(t, db, w.Repo); got != before {
		t.Fatalf("another token changed the row: %+v, was %+v", got, before)
	}

	if err := repo.RecordGraph(ctx, w.Repo, c.Token, cgBuild("head")); err != nil {
		t.Fatalf("RecordGraph: %v", err)
	}
	want := cgRow{Graph: "new graph", Commit: "head", Extractor: cgExtractor, Format: cgFormat,
		Files: 7, FilesRead: 5, Built: true}
	if got := cgRead(t, db, w.Repo); got != want {
		t.Errorf("row = %+v, want %+v", got, want)
	}

	stored, err := repo.Stored(ctx, w.Repo)
	if err != nil {
		t.Fatalf("Stored: %v", err)
	}
	wantBuild := cgBuild("head")
	if stored.Commit != wantBuild.Commit || stored.ExtractorVersion != wantBuild.ExtractorVersion ||
		stored.FormatVersion != wantBuild.FormatVersion || stored.Files != wantBuild.Files ||
		stored.FilesRead != wantBuild.FilesRead || string(stored.Data) != string(wantBuild.Data) {
		t.Errorf("stored = %+v, want %+v", stored.CodeGraphBuild, wantBuild)
	}
	if age := time.Since(stored.BuiltAt); age < -time.Minute || age > time.Minute {
		t.Errorf("built_at = %v, want about now", stored.BuiltAt)
	}
	if stored.BuiltAt.Location() != time.UTC {
		t.Errorf("built_at is in %v, want UTC", stored.BuiltAt.Location())
	}

	// The lease is gone with the result: the same token can't write twice.
	if err := repo.RecordGraph(ctx, w.Repo, c.Token, cgBuild("other")); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("a second RecordGraph = %v, want ErrNotFound", err)
	}
}

// cgWait is how long after its failure a repository waits, and the failures
// counted for the commit.
func cgWait(t *testing.T, db *sql.DB, id uuid.UUID) (time.Duration, int) {
	t.Helper()
	var seconds float64
	var attempts int
	if err := db.QueryRow(`SELECT extract(epoch FROM next_attempt_at - updated_at)::float8, attempts
		FROM repository_code_graphs WHERE source_repository_id = $1`, id).Scan(&seconds, &attempts); err != nil {
		t.Fatalf("reading the wait: %v", err)
	}
	return time.Duration(seconds * float64(time.Second)), attempts
}

func TestDB_CodeGraph_RecordFailure(t *testing.T) {
	db, w, repo := cgSeed(t)
	ctx := context.Background()
	cgGraph(t, db, w.Repo, "old", cgExtractor, cgFormat, time.Hour)

	// fail claims the repository and records a failure for the claimed commit.
	fail := func() {
		t.Helper()
		c := cgClaimOf(t, repo, w.Repo)
		if err := repo.RecordFailure(ctx, w.Repo, c.Token, c.Commit, model.CodeGraphErrTimeout); err != nil {
			t.Fatalf("RecordFailure: %v", err)
		}
	}
	check := func(wantWait time.Duration, wantAttempts int) {
		t.Helper()
		if wait, attempts := cgWait(t, db, w.Repo); wait != wantWait || attempts != wantAttempts {
			t.Errorf("wait, attempts = %v, %d, want %v, %d", wait, attempts, wantWait, wantAttempts)
		}
	}

	c := cgClaimOf(t, repo, w.Repo)
	before := cgRead(t, db, w.Repo)
	if err := repo.RecordFailure(ctx, w.Repo, uuid.New(), c.Commit, model.CodeGraphErrTimeout); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("RecordFailure with another token = %v, want ErrNotFound", err)
	}
	if got := cgRead(t, db, w.Repo); got != before {
		t.Fatalf("another token changed the row: %+v, was %+v", got, before)
	}
	if err := repo.Release(ctx, w.Repo, c.Token); err != nil {
		t.Fatalf("Release: %v", err)
	}

	fail()
	check(5*time.Minute, 1)
	want := cgRow{Graph: "old graph", Commit: "old", Extractor: cgExtractor, Format: cgFormat,
		ErrorKey: model.CodeGraphErrTimeout, ErrorCommit: "head", Attempts: 1, Waiting: true, Built: true}
	if got := cgRead(t, db, w.Repo); got != want {
		t.Errorf("row = %+v, want %+v: the graph that was there stays", got, want)
	}
	if again := cgClaim(t, repo); again != nil {
		t.Fatalf("claim during the wait = %+v, want nil", again)
	}
	cgEndWait(t, db, w.Repo)
	fail()
	check(10*time.Minute, 2)
	cgEndWait(t, db, w.Repo)
	fail()
	check(20*time.Minute, 3)

	for range 17 {
		cgEndWait(t, db, w.Repo)
		fail()
	}
	check(6*time.Hour, 20)

	// Hundreds of failures don't overflow the interval.
	cgRun(t, db, `UPDATE repository_code_graphs SET attempts = 100000 WHERE source_repository_id = $1`, w.Repo)
	cgEndWait(t, db, w.Repo)
	fail()
	check(6*time.Hour, 100001)

	// Another commit is due at once and starts its own count.
	cgHead(t, db, w.Repo, "newer")
	fail()
	check(5*time.Minute, 1)
	if got := cgRead(t, db, w.Repo); got.ErrorCommit != "newer" || got.Graph != "old graph" {
		t.Errorf("row = %+v, want the failure of newer beside the old graph", got)
	}
}

// A build that ends the worker records nothing: the claim has already counted
// it as failed.
func TestDB_CodeGraph_LostBuild(t *testing.T) {
	db, w, repo := cgSeed(t)
	ctx := context.Background()
	const lease = 8 * time.Minute
	claim := func() *model.CodeGraphClaim {
		t.Helper()
		c, err := repo.ClaimDue(ctx, cgExtractor, cgFormat, lease)
		if err != nil {
			t.Fatalf("ClaimDue: %v", err)
		}
		return c
	}
	claimed := func() *model.CodeGraphClaim {
		t.Helper()
		c := claim()
		if c == nil {
			t.Fatal("claim = nil, want the repository due")
		}
		return c
	}
	notDue := func() {
		t.Helper()
		if c := claim(); c != nil {
			t.Fatalf("claim = %+v, want nil", c)
		}
	}
	state := func() model.CodeGraphState {
		t.Helper()
		s, err := repo.State(ctx, w.Repo)
		if err != nil {
			t.Fatalf("State: %v", err)
		}
		return *s
	}
	booked := func(wantWait time.Duration, wantAttempts int) {
		t.Helper()
		if wait, attempts := cgWait(t, db, w.Repo); wait != wantWait || attempts != wantAttempts {
			t.Errorf("wait, attempts = %v, %d, want %v, %d", wait, attempts, wantWait, wantAttempts)
		}
	}
	building := model.CodeGraphState{HeadCommit: "head", Building: true}
	lost := model.CodeGraphState{HeadCommit: "head", ErrorKey: model.CodeGraphErrExtractFailed, ErrorCommit: "head"}

	claimed()
	booked(5*time.Minute, 1)
	if got := state(); got != building {
		t.Errorf("state while the lease runs = %+v, want %+v", got, building)
	}

	cgElapse(t, db, w.Repo, lease)
	if got := state(); got != lost {
		t.Errorf("state after a lost build = %+v, want %+v", got, lost)
	}
	claimed()
	booked(10*time.Minute, 2)
	if got := state(); got != building {
		t.Errorf("state while building again = %+v, want %+v", got, building)
	}

	cgElapse(t, db, w.Repo, 8*time.Minute)
	if got := state(); got != lost {
		t.Errorf("state after a second lost build = %+v, want %+v", got, lost)
	}
	notDue()
	cgElapse(t, db, w.Repo, 2*time.Minute)
	claimed()
	booked(20*time.Minute, 3)

	cgElapse(t, db, w.Repo, 10*time.Minute)
	notDue()
	cgElapse(t, db, w.Repo, 10*time.Minute)
	c := claimed()

	if err := repo.RecordGraph(ctx, w.Repo, c.Token, cgBuild(c.Commit)); err != nil {
		t.Fatalf("RecordGraph: %v", err)
	}
	want := cgRow{Graph: "new graph", Commit: "head", Extractor: cgExtractor, Format: cgFormat,
		Files: 7, FilesRead: 5, Built: true}
	if got := cgRead(t, db, w.Repo); got != want {
		t.Errorf("row after a graph = %+v, want %+v", got, want)
	}

	cgHead(t, db, w.Repo, "second")
	c = claimed()
	if err := repo.RecordFailure(ctx, w.Repo, c.Token, c.Commit, model.CodeGraphErrTimeout); err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	booked(5*time.Minute, 1)

	// A new head commit doesn't serve the wait of the lost build before it.
	cgEndWait(t, db, w.Repo)
	claimed()
	booked(10*time.Minute, 2)
	cgHead(t, db, w.Repo, "third")
	notDue()
	cgElapse(t, db, w.Repo, lease)
	if c = claimed(); c.Commit != "third" {
		t.Errorf("claim = %+v, want the new head", c)
	}
	booked(5*time.Minute, 1)
}

func TestDB_CodeGraph_Release(t *testing.T) {
	db, w, repo := cgSeed(t)
	ctx := context.Background()
	c := cgClaimOf(t, repo, w.Repo)

	if err := repo.Release(ctx, w.Repo, uuid.New()); err != nil {
		t.Fatalf("Release with another token = %v, want no error", err)
	}
	if again := cgClaim(t, repo); again != nil {
		t.Fatalf("claim = %+v: another token released the lease", again)
	}

	if err := repo.Release(ctx, w.Repo, c.Token); err != nil {
		t.Fatalf("Release: %v", err)
	}
	c = cgClaimOf(t, repo, w.Repo)

	// After an earlier failure too, a release leaves nothing to wait for, and
	// the next failure is the first again.
	if err := repo.RecordFailure(ctx, w.Repo, c.Token, c.Commit, model.CodeGraphErrTimeout); err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	cgEndWait(t, db, w.Repo)
	c = cgClaimOf(t, repo, w.Repo)
	if err := repo.Release(ctx, w.Repo, c.Token); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if got := cgRead(t, db, w.Repo); got != (cgRow{}) {
		t.Errorf("row after a release = %+v, want nothing left", got)
	}
	c = cgClaimOf(t, repo, w.Repo)
	if err := repo.RecordFailure(ctx, w.Repo, c.Token, c.Commit, model.CodeGraphErrTimeout); err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	if wait, attempts := cgWait(t, db, w.Repo); wait != 5*time.Minute || attempts != 1 {
		t.Errorf("wait, attempts after a release = %v, %d, want 5m0s, 1", wait, attempts)
	}

	if err := repo.Release(ctx, uuid.New(), c.Token); err != nil {
		t.Errorf("Release without a row = %v, want no error", err)
	}
	if n := cgRows(t, db, w.Repo); n != 1 {
		t.Errorf("rows = %d, want 1", n)
	}
}

func TestDB_CodeGraph_SwitchedOffDuringABuild(t *testing.T) {
	db, w, repo := cgSeed(t)
	ctx := context.Background()
	c := cgClaimOf(t, repo, w.Repo)

	cgSwitch(t, db, w.Repo, false)
	n, err := repo.DeleteUnwanted(ctx)
	if err != nil || n != 1 {
		t.Fatalf("DeleteUnwanted = %d, %v, want 1 row although its lease is live", n, err)
	}

	if err := repo.RecordGraph(ctx, w.Repo, c.Token, cgBuild(c.Commit)); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("RecordGraph = %v, want ErrNotFound", err)
	}
	if err := repo.RecordFailure(ctx, w.Repo, c.Token, c.Commit, model.CodeGraphErrTimeout); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("RecordFailure = %v, want ErrNotFound", err)
	}
	if n := cgRows(t, db, w.Repo); n != 0 {
		t.Errorf("rows = %d, want none: the finished build must not bring the graph back", n)
	}
}

func TestDB_CodeGraph_DeleteUnwanted(t *testing.T) {
	db, w, repo := cgSeed(t)
	ctx := context.Background()
	unlinked := w.newGraphRepo(t, db, "unlinked")
	deleted := w.newGraphRepo(t, db, "deleted")
	// A wanted mirror without a head commit keeps its graph.
	emptied := w.newGraphRepo(t, db, "emptied")
	for _, id := range []uuid.UUID{w.Repo, unlinked, deleted, emptied} {
		cgGraph(t, db, id, "head", cgExtractor, cgFormat, time.Hour)
	}
	cgRun(t, db, `DELETE FROM project_source_repositories WHERE source_repository_id = $1`, unlinked)
	cgRun(t, db, `UPDATE source_repositories SET deleted_at = now() WHERE id = $1`, deleted)
	cgHead(t, db, emptied, "")

	n, err := repo.DeleteUnwanted(ctx)
	if err != nil || n != 2 {
		t.Fatalf("DeleteUnwanted = %d, %v, want 2", n, err)
	}
	for id, want := range map[uuid.UUID]int{w.Repo: 1, unlinked: 0, deleted: 0, emptied: 1} {
		if got := cgRows(t, db, id); got != want {
			t.Errorf("rows of %v = %d, want %d", id, got, want)
		}
	}

	// A repository that is deleted for good takes its row with it.
	cgRun(t, db, `DELETE FROM source_repositories WHERE id = $1`, w.Repo)
	if got := cgRows(t, db, w.Repo); got != 0 {
		t.Errorf("rows after the repository is gone = %d, want 0", got)
	}
}

func TestDB_CodeGraph_OffAndOnStartsAfresh(t *testing.T) {
	db, w, repo := cgSeed(t)
	ctx := context.Background()
	catalog := NewSourceRepoRepository(db)
	update := func(codeGraph bool) {
		t.Helper()
		r, err := catalog.GetByID(ctx, w.Repo)
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		r.CodeGraph = codeGraph
		if err := catalog.Update(ctx, r); err != nil {
			t.Fatalf("Update: %v", err)
		}
		if r.UpdatedAt.IsZero() {
			t.Error("Update left updated_at unset")
		}
	}
	other := w.newGraphRepo(t, db, "other")
	cgGraph(t, db, other, "head", cgExtractor, cgFormat, time.Hour)
	cgFailed(t, db, w.Repo, "head", time.Hour)

	update(true)
	if n := cgRows(t, db, w.Repo); n != 1 {
		t.Fatalf("rows after an update that left the switch on = %d, want 1", n)
	}
	if c := cgClaim(t, repo); c != nil {
		t.Fatalf("claim = %+v, want nil while the failure waits", c)
	}

	update(false)
	if n := cgRows(t, db, w.Repo); n != 0 {
		t.Fatalf("rows after switching off = %d, want 0", n)
	}
	if n := cgRows(t, db, other); n != 1 {
		t.Errorf("another repository's rows = %d, want 1", n)
	}
	update(true)
	c := cgClaimOf(t, repo, w.Repo)

	// A row with a live lease goes too, and the build's result with it.
	update(false)
	if err := repo.RecordGraph(ctx, w.Repo, c.Token, cgBuild(c.Commit)); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("RecordGraph = %v, want ErrNotFound", err)
	}
	if n := cgRows(t, db, w.Repo); n != 0 {
		t.Errorf("rows = %d, want 0", n)
	}

	// An update of a repository that is gone is still not found.
	cgRun(t, db, `UPDATE source_repositories SET deleted_at = now() WHERE id = $1`, other)
	gone := &model.SourceRepo{ID: other, Name: "other", SyncStatus: "ok"}
	if err := catalog.Update(ctx, gone); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Update of a deleted repository = %v, want ErrNotFound", err)
	}
	if n := cgRows(t, db, other); n != 1 {
		t.Errorf("rows of the deleted repository = %d: an update that found nothing deleted its graph", n)
	}
}

func TestDB_CodeGraph_State(t *testing.T) {
	db, w, repo := cgSeed(t)
	ctx := context.Background()
	state := func(id uuid.UUID) model.CodeGraphState {
		t.Helper()
		s, err := repo.State(ctx, id)
		if err != nil {
			t.Fatalf("State: %v", err)
		}
		return *s
	}
	noGraph := func(id uuid.UUID) {
		t.Helper()
		if _, err := repo.Stored(ctx, id); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("Stored = %v, want ErrNotFound", err)
		}
	}

	// No row, no mirror, no repository.
	if got, want := state(w.Repo), (model.CodeGraphState{HeadCommit: "head"}); got != want {
		t.Errorf("state without a row = %+v, want %+v", got, want)
	}
	noGraph(w.Repo)
	unsynced := w.newRepo(t, db, "unsynced", "github", true, false)
	if got := state(unsynced); got != (model.CodeGraphState{}) {
		t.Errorf("state without a mirror = %+v, want empty", got)
	}
	unknown := uuid.New()
	if got := state(unknown); got != (model.CodeGraphState{}) {
		t.Errorf("state of no repository = %+v, want empty", got)
	}
	noGraph(unknown)

	c := cgClaimOf(t, repo, w.Repo)
	if got, want := state(w.Repo), (model.CodeGraphState{HeadCommit: "head", Building: true}); got != want {
		t.Errorf("state while building = %+v, want %+v", got, want)
	}
	noGraph(w.Repo) // a row without a graph

	if err := repo.RecordFailure(ctx, w.Repo, c.Token, c.Commit, model.CodeGraphErrTooLarge); err != nil {
		t.Fatalf("RecordFailure: %v", err)
	}
	want := model.CodeGraphState{HeadCommit: "head", ErrorKey: model.CodeGraphErrTooLarge, ErrorCommit: "head"}
	if got := state(w.Repo); got != want {
		t.Errorf("state after a failure = %+v, want %+v", got, want)
	}

	cgEndWait(t, db, w.Repo)
	c = cgClaimOf(t, repo, w.Repo)
	if err := repo.RecordGraph(ctx, w.Repo, c.Token, cgBuild(c.Commit)); err != nil {
		t.Fatalf("RecordGraph: %v", err)
	}
	cgHead(t, db, w.Repo, "newer")
	got := state(w.Repo)
	if got.BuiltAt.IsZero() || got.BuiltAt.Location() != time.UTC {
		t.Errorf("built_at = %v, want a UTC time", got.BuiltAt)
	}
	got.BuiltAt = time.Time{}
	want = model.CodeGraphState{HeadCommit: "newer", Commit: "head", FormatVersion: cgFormat}
	if got != want {
		t.Errorf("state behind the head = %+v, want %+v", got, want)
	}

	// A lease that ended is no longer a build, and a deleted repository has
	// nothing to show.
	cgRun(t, db, `UPDATE repository_code_graphs SET lease_token = gen_random_uuid(),
		lease_until = now() - interval '1 second' WHERE source_repository_id = $1`, w.Repo)
	if state(w.Repo).Building {
		t.Error("an ended lease reads as building")
	}
	cgRun(t, db, `UPDATE source_repositories SET deleted_at = now() WHERE id = $1`, w.Repo)
	if got := state(w.Repo); got != (model.CodeGraphState{}) {
		t.Errorf("state of a deleted repository = %+v, want empty", got)
	}
	noGraph(w.Repo)
}
