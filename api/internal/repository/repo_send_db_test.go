package repository

// The tests in this file need Postgres: they are TestDB_* tests, which `go test`
// skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs. The send
// record's guarantees (one active send per branch, a claim under a lease, a
// result recorded only by the claimant) live in SQL alone.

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

const (
	sendCommit = "0123456789abcdef0123456789abcdef01234567"
	sendOther  = "89abcdef0123456789abcdef0123456789abcdef"
)

// sendWorld seeds a repository (and the user who requests the sends).
func sendWorld(t *testing.T, db *sql.DB) (repoID, userID uuid.UUID) {
	t.Helper()
	w := seedLabelWorld(t, db)
	return loomSetupRepo(t, db, w, "sendable", false, false, nil), w.User
}

func newSend(repoID, userID uuid.UUID, branch string) *model.RepoSend {
	upstream := sendOther
	return &model.RepoSend{RepositoryID: repoID, Branch: branch, Commit: sendCommit, ExpectedUpstream: &upstream, RequestedBy: &userID}
}

func mustCreateSend(t *testing.T, r *RepoSendRepository, s *model.RepoSend) {
	t.Helper()
	if err := r.Create(context.Background(), s); err != nil {
		t.Fatalf("Create(%s): %v", s.Branch, err)
	}
}

// sendRow reads a row's columns straight from the table.
type sendRow struct {
	State      string
	ErrorKey   *string
	Attempts   int
	FinishedAt *time.Time
	LeaseUntil *time.Time
	StartedAt  *time.Time
}

func readSendRow(t *testing.T, db *sql.DB, id uuid.UUID) sendRow {
	t.Helper()
	var row sendRow
	if err := db.QueryRow(`SELECT state, error_key, attempts, finished_at, lease_until, started_at
		FROM repository_sends WHERE id = $1`, id).Scan(&row.State, &row.ErrorKey, &row.Attempts, &row.FinishedAt, &row.LeaseUntil, &row.StartedAt); err != nil {
		t.Fatal(err)
	}
	return row
}

func expireLease(t *testing.T, db *sql.DB, id uuid.UUID) {
	t.Helper()
	if _, err := db.Exec(`UPDATE repository_sends SET lease_until = now() - interval '1 minute' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
}

func TestDB_RepoSend_OneActivePerBranch(t *testing.T) {
	db := dbtest.Migrated(t)
	repoID, userID := sendWorld(t, db)
	r := NewRepoSendRepository(db)
	ctx := context.Background()

	main1 := newSend(repoID, userID, "main")
	mustCreateSend(t, r, main1)
	if main1.ID == uuid.Nil || main1.State != model.RepoSendPending || main1.RequestedAt.IsZero() || main1.Attempts != 0 {
		t.Errorf("Create must fill the row's own values: %+v", main1)
	}

	if err := r.Create(ctx, newSend(repoID, userID, "main")); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("a second pending send of main: err = %v, want model.ErrConflict", err)
	}
	mustCreateSend(t, r, newSend(repoID, userID, "topic"))

	// A sending one is active too.
	claimed, err := r.Claim(ctx, time.Minute)
	if err != nil || claimed == nil {
		t.Fatalf("Claim = %v, %v", claimed, err)
	}
	if err := r.Create(ctx, newSend(repoID, userID, claimed.Branch)); !errors.Is(err, model.ErrConflict) {
		t.Fatalf("a send of a sending branch: err = %v, want model.ErrConflict", err)
	}

	// Once it is finished, the branch can be sent again.
	if err := r.Finish(ctx, claimed.ID, claimed.Attempts, model.RepoSendSent, nil, ""); err != nil {
		t.Fatal(err)
	}
	mustCreateSend(t, r, newSend(repoID, userID, claimed.Branch))
}

func TestDB_RepoSend_Claim(t *testing.T) {
	db := dbtest.Migrated(t)
	repoID, userID := sendWorld(t, db)
	r := NewRepoSendRepository(db)
	ctx := context.Background()

	if got, err := r.Claim(ctx, time.Minute); err != nil || got != nil {
		t.Fatalf("Claim with nothing queued = %v, %v; want nil, nil", got, err)
	}

	t.Run("a pending row is claimed, once, under a lease", func(t *testing.T) {
		s := newSend(repoID, userID, "one")
		mustCreateSend(t, r, s)
		got, err := r.Claim(ctx, time.Minute)
		if err != nil || got == nil {
			t.Fatalf("Claim = %v, %v", got, err)
		}
		if got.ID != s.ID || got.State != model.RepoSendSending || got.Attempts != 1 || got.StartedAt == nil {
			t.Errorf("claimed row = %+v", got)
		}
		if got.Commit != sendCommit || got.ExpectedUpstream == nil || *got.ExpectedUpstream != sendOther || got.RequestedBy == nil || *got.RequestedBy != userID {
			t.Errorf("claimed row lost its request: %+v", got)
		}
		row := readSendRow(t, db, s.ID)
		if row.LeaseUntil == nil || !row.LeaseUntil.After(time.Now().Add(30*time.Second)) {
			t.Errorf("lease_until = %v, want about a minute ahead", row.LeaseUntil)
		}
		if again, err := r.Claim(ctx, time.Minute); err != nil || again != nil {
			t.Fatalf("a second Claim at once = %v, %v; want nil, nil (the lease holds)", again, err)
		}
	})

	t.Run("an expired lease is claimed again with one more attempt", func(t *testing.T) {
		s := newSend(repoID, userID, "two")
		mustCreateSend(t, r, s)
		if _, err := r.Claim(ctx, time.Minute); err != nil {
			t.Fatal(err)
		}
		expireLease(t, db, s.ID)
		got, err := r.Claim(ctx, time.Minute)
		if err != nil || got == nil || got.ID != s.ID || got.Attempts != 2 || got.State != model.RepoSendSending {
			t.Fatalf("Claim after the lease expired = %+v, %v; want the row with Attempts 2", got, err)
		}
	})

	t.Run("a row abandoned after the last attempt fails with send_failed", func(t *testing.T) {
		s := newSend(repoID, userID, "three")
		mustCreateSend(t, r, s)
		if _, err := db.Exec(`UPDATE repository_sends SET state = 'sending', attempts = $2, started_at = now(),
			lease_until = now() - interval '1 minute' WHERE id = $1`, s.ID, model.RepoSendMaxAttempts); err != nil {
			t.Fatal(err)
		}
		got, err := r.Claim(ctx, time.Minute)
		if err != nil || got != nil {
			t.Fatalf("Claim = %+v, %v; want nil, nil", got, err)
		}
		row := readSendRow(t, db, s.ID)
		if row.State != model.RepoSendFailed || row.ErrorKey == nil || *row.ErrorKey != model.SendErrFailed || row.FinishedAt == nil || row.LeaseUntil != nil {
			t.Errorf("abandoned row = %+v, want failed with send_failed, finished and no lease", row)
		}
		// The branch is free again.
		mustCreateSend(t, r, newSend(repoID, userID, "three"))
	})

	t.Run("the claim alone never takes a row past the last attempt", func(t *testing.T) {
		// The abandon statement and the claim are two statements: a lease can
		// expire between them. Run the claim by itself on a row at the cap,
		// with no other row to claim.
		if _, err := db.Exec(`UPDATE repository_sends SET state = 'failed', finished_at = now(), lease_until = NULL
			WHERE state IN ('pending', 'sending')`); err != nil {
			t.Fatal(err)
		}
		s := newSend(repoID, userID, "capped")
		mustCreateSend(t, r, s)
		if _, err := db.Exec(`UPDATE repository_sends SET state = 'sending', attempts = $2, started_at = now(),
			lease_until = now() - interval '1 minute' WHERE id = $1`, s.ID, model.RepoSendMaxAttempts); err != nil {
			t.Fatal(err)
		}
		var id uuid.UUID
		err := db.QueryRowContext(ctx, `WITH c AS (`+claimRepoSendQuery+`) SELECT c.id FROM c`, 60.0, model.RepoSendMaxAttempts).Scan(&id)
		if !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("claim of a row at %d attempts with an expired lease: id = %s, err = %v; want no row", model.RepoSendMaxAttempts, id, err)
		}
		if row := readSendRow(t, db, s.ID); row.Attempts != model.RepoSendMaxAttempts {
			t.Errorf("attempts = %d, want it untouched at %d", row.Attempts, model.RepoSendMaxAttempts)
		}
	})

	t.Run("the oldest pending row is claimed first", func(t *testing.T) {
		if _, err := db.Exec(`UPDATE repository_sends SET state = 'failed', finished_at = now(), lease_until = NULL
			WHERE state IN ('pending', 'sending')`); err != nil {
			t.Fatal(err)
		}
		first := newSend(repoID, userID, "first")
		mustCreateSend(t, r, first)
		second := newSend(repoID, userID, "second")
		mustCreateSend(t, r, second)
		for i, want := range []uuid.UUID{first.ID, second.ID} {
			got, err := r.Claim(ctx, time.Minute)
			if err != nil || got == nil || got.ID != want {
				t.Fatalf("claim %d = %+v, %v; want %s", i+1, got, err, want)
			}
		}
	})
}

func TestDB_RepoSend_FinishNeedsTheClaim(t *testing.T) {
	db := dbtest.Migrated(t)
	repoID, userID := sendWorld(t, db)
	r := NewRepoSendRepository(db)
	ctx := context.Background()

	s := newSend(repoID, userID, "main")
	mustCreateSend(t, r, s)
	if _, err := r.Claim(ctx, time.Minute); err != nil {
		t.Fatal(err)
	}
	expireLease(t, db, s.ID)
	claimed, err := r.Claim(ctx, time.Minute) // the second claim: attempts 2
	if err != nil || claimed == nil || claimed.Attempts != 2 {
		t.Fatalf("second claim = %+v, %v", claimed, err)
	}

	// The first claimant's result arrives late: its claim was lost.
	key := model.SendErrTimeout
	if err := r.Finish(ctx, s.ID, claimed.Attempts-1, model.RepoSendFailed, &key, "late"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("Finish with a lost claim: err = %v, want model.ErrNotFound", err)
	}
	if row := readSendRow(t, db, s.ID); row.State != model.RepoSendSending || row.ErrorKey != nil || row.FinishedAt != nil || row.LeaseUntil == nil {
		t.Errorf("a refused Finish changed the row: %+v", row)
	}

	detail := "remote: protected branch"
	refused := model.SendErrRefused
	if err := r.Finish(ctx, s.ID, claimed.Attempts, model.RepoSendFailed, &refused, detail); err != nil {
		t.Fatal(err)
	}
	row := readSendRow(t, db, s.ID)
	if row.State != model.RepoSendFailed || row.ErrorKey == nil || *row.ErrorKey != refused || row.FinishedAt == nil || row.LeaseUntil != nil {
		t.Errorf("finished row = %+v", row)
	}
	got, err := r.Latest(ctx, repoID, "main")
	if err != nil || got.Detail != detail {
		t.Errorf("Latest = %+v, %v; want detail %q", got, err, detail)
	}

	// A row that is finished cannot be finished again, nor one never claimed.
	if err := r.Finish(ctx, s.ID, claimed.Attempts, model.RepoSendSent, nil, ""); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Finish of a finished row: err = %v, want model.ErrNotFound", err)
	}
	unclaimed := newSend(repoID, userID, "other")
	mustCreateSend(t, r, unclaimed)
	if err := r.Finish(ctx, unclaimed.ID, 0, model.RepoSendSent, nil, ""); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Finish of a pending row: err = %v, want model.ErrNotFound", err)
	}
	if err := r.Finish(ctx, uuid.New(), 1, model.RepoSendPending, nil, ""); err == nil || errors.Is(err, model.ErrNotFound) {
		t.Errorf("Finish to a state that is not an outcome: err = %v, want a plain error", err)
	}
}

func TestDB_RepoSend_LatestCarriesTheRequester(t *testing.T) {
	db := dbtest.Migrated(t)
	repoID, userID := sendWorld(t, db)
	r := NewRepoSendRepository(db)
	ctx := context.Background()

	if _, err := r.Latest(ctx, repoID, "main"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("Latest with no send: err = %v, want model.ErrNotFound", err)
	}

	var requester uuid.UUID
	if err := db.QueryRow(`INSERT INTO users (email, display_name) VALUES ('requester@example.com', 'Requester') RETURNING id`).Scan(&requester); err != nil {
		t.Fatal(err)
	}
	older := newSend(repoID, userID, "main")
	mustCreateSend(t, r, older)
	claimed, err := r.Claim(ctx, time.Minute)
	if err != nil || claimed == nil {
		t.Fatalf("Claim = %v, %v", claimed, err)
	}
	if err := r.Finish(ctx, older.ID, claimed.Attempts, model.RepoSendSent, nil, ""); err != nil {
		t.Fatal(err)
	}
	newer := newSend(repoID, requester, "main")
	mustCreateSend(t, r, newer)
	mustCreateSend(t, r, newSend(repoID, userID, "topic")) // another branch's send is not main's latest

	got, err := r.Latest(ctx, repoID, "main")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != newer.ID || got.RequestedByName != "Requester" || got.RequestedBy == nil || *got.RequestedBy != requester {
		t.Errorf("Latest = %+v, want the newer send by Requester", got)
	}

	if _, err := db.Exec(`DELETE FROM users WHERE id = $1`, requester); err != nil {
		t.Fatal(err)
	}
	got, err = r.Latest(ctx, repoID, "main")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != newer.ID || got.RequestedBy != nil || got.RequestedByName != "" {
		t.Errorf("Latest after the user is gone = %+v, want no requester", got)
	}
}

func TestDB_RepoSend_CarriesThePullRequest(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	repoID := loomSetupRepo(t, db, w, "sendable", false, false, nil)
	prs := NewPullRequestRepository(db)
	r := NewRepoSendRepository(db)
	ctx := context.Background()

	pr := createPR(t, ctx, db, prs, w, repoID)
	s := newSend(repoID, w.User, "feature")
	s.PullRequestID = &pr.ID
	mustCreateSend(t, r, s)

	got, err := r.Latest(ctx, repoID, "feature")
	if err != nil || got.PullRequestID == nil || *got.PullRequestID != pr.ID {
		t.Fatalf("Latest = %+v, %v; want PullRequestID %s", got, err, pr.ID)
	}
	claimed, err := r.Claim(ctx, time.Minute)
	if err != nil || claimed == nil || claimed.PullRequestID == nil || *claimed.PullRequestID != pr.ID {
		t.Fatalf("Claim = %+v, %v; want PullRequestID %s", claimed, err, pr.ID)
	}

	// A press of the Send button has none.
	plain := newSend(repoID, w.User, "pressed")
	mustCreateSend(t, r, plain)
	if got, err := r.Latest(ctx, repoID, "pressed"); err != nil || got.PullRequestID != nil {
		t.Errorf("Latest of a pressed send = %+v, %v; want no PullRequestID", got, err)
	}

	// Deleting the pull request leaves the send, with no pull request. No code
	// path deletes a pull request row, so SQL does.
	if _, err := db.Exec(`DELETE FROM pull_requests WHERE id = $1`, pr.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := r.Latest(ctx, repoID, "feature"); err != nil || got.ID != s.ID || got.PullRequestID != nil {
		t.Errorf("Latest after deleting the pull request = %+v, %v; want the send with no PullRequestID", got, err)
	}
}
