package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// repoSendColumns is the row's own columns, in the order scanRepoSend reads them.
const repoSendColumns = `s.id, s.repository_id, s.branch, s.commit, s.expected_upstream, s.state, s.error_key,
	s.detail, s.requested_by, s.requested_at, s.started_at, s.finished_at, s.attempts, s.pull_request_id`

// createRepoSendQuery inserts a pending send. The partial unique index
// repository_sends_one_active refuses a second active send of the branch.
// $1 = repository, $2 = branch, $3 = commit, $4 = expected upstream, $5 = requester,
// $6 = the pull request the send is for (NULL on a press of the Send button).
const createRepoSendQuery = `INSERT INTO repository_sends (repository_id, branch, commit, expected_upstream, requested_by, pull_request_id)
	VALUES ($1, $2, $3, $4, $5, $6)
	RETURNING id, state, requested_at, attempts`

// latestRepoSendQuery reads a branch's newest send with its requester's name.
// $1 = repository, $2 = branch.
const latestRepoSendQuery = `SELECT ` + repoSendColumns + `, COALESCE(u.display_name, '')
	FROM repository_sends s
	LEFT JOIN users u ON u.id = s.requested_by
	WHERE s.repository_id = $1 AND s.branch = $2
	ORDER BY s.requested_at DESC, s.id DESC
	LIMIT 1`

// abandonRepoSendsQuery fails each send whose lease expired with $1 claims
// behind it: its worker died every time, so it is not claimed again.
const abandonRepoSendsQuery = `UPDATE repository_sends
	SET state = 'failed', error_key = 'send_failed', finished_at = now(), lease_until = NULL
	WHERE state = 'sending' AND lease_until < now() AND attempts >= $1`

// claimRepoSendQuery takes the oldest send that is pending, or sending with an
// expired lease and fewer than $2 claims behind it, for $1 seconds. The cap is
// here as well as in abandonRepoSendsQuery: a lease can expire between the two
// statements, and the claim alone must still keep a row to $2 attempts. SKIP
// LOCKED keeps two workers off the same row, and the locking select names
// only the row's id.
const claimRepoSendQuery = `UPDATE repository_sends s
	SET state = 'sending', started_at = now(), attempts = attempts + 1,
	    lease_until = now() + make_interval(secs => $1::float8)
	WHERE s.id = (SELECT id FROM repository_sends
		WHERE state = 'pending'
			OR (state = 'sending' AND lease_until < now() AND attempts < $2::int)
		ORDER BY requested_at, id
		LIMIT 1
		FOR UPDATE SKIP LOCKED)
	RETURNING ` + repoSendColumns

// finishRepoSendQuery records an outcome only for the claimant: the row must
// still be sending with the attempts value its claim returned. $1 = id,
// $2 = attempts, $3 = state, $4 = error key, $5 = detail.
const finishRepoSendQuery = `UPDATE repository_sends
	SET state = $3, error_key = $4, detail = $5, finished_at = now(), lease_until = NULL
	WHERE id = $1 AND state = 'sending' AND attempts = $2`

// RepoSendRepository persists the record of sends to an upstream
// (repository_sends).
type RepoSendRepository struct {
	db *sql.DB
}

// NewRepoSendRepository creates a RepoSendRepository.
func NewRepoSendRepository(db *sql.DB) *RepoSendRepository {
	return &RepoSendRepository{db: db}
}

// Create inserts a pending send and fills s's ID, State, RequestedAt and
// Attempts. A send of the same branch already pending or sending makes it
// return an error wrapping model.ErrConflict.
func (r *RepoSendRepository) Create(ctx context.Context, s *model.RepoSend) error {
	err := r.db.QueryRowContext(ctx, createRepoSendQuery,
		s.RepositoryID, s.Branch, s.Commit, s.ExpectedUpstream, s.RequestedBy, s.PullRequestID).
		Scan(&s.ID, &s.State, &s.RequestedAt, &s.Attempts)
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		return fmt.Errorf("creating send: %w", model.ErrConflict)
	}
	if err != nil {
		return fmt.Errorf("creating send: %w", err)
	}
	s.RequestedAt = s.RequestedAt.UTC()
	return nil
}

// Latest returns the branch's most recently requested send, or model.ErrNotFound.
func (r *RepoSendRepository) Latest(ctx context.Context, repoID uuid.UUID, branch string) (*model.RepoSend, error) {
	var name string
	s, err := scanRepoSend(r.db.QueryRowContext(ctx, latestRepoSendQuery, repoID, branch), &name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting latest send: %w", err)
	}
	s.RequestedByName = name
	return &s, nil
}

// Claim fails every sending row whose lease expired with RepoSendMaxAttempts
// claims behind it (send_failed), then takes the oldest row that is pending,
// or sending with an expired lease, for lease. nil, nil when there is none.
func (r *RepoSendRepository) Claim(ctx context.Context, lease time.Duration) (*model.RepoSend, error) {
	if _, err := r.db.ExecContext(ctx, abandonRepoSendsQuery, model.RepoSendMaxAttempts); err != nil {
		return nil, fmt.Errorf("abandoning sends: %w", err)
	}
	s, err := scanRepoSend(r.db.QueryRowContext(ctx, claimRepoSendQuery, lease.Seconds(), model.RepoSendMaxAttempts))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("claiming send: %w", err)
	}
	return &s, nil
}

// Finish records a claimed send's outcome, sent or failed. It returns
// model.ErrNotFound when the claim was lost (the row is no longer sending with
// these attempts).
func (r *RepoSendRepository) Finish(ctx context.Context, id uuid.UUID, attempts int, state string, errorKey *string, detail string) error {
	if state != model.RepoSendSent && state != model.RepoSendFailed {
		return fmt.Errorf("finishing send: state %q is not an outcome", state)
	}
	res, err := r.db.ExecContext(ctx, finishRepoSendQuery, id, attempts, state, errorKey, detail)
	if err != nil {
		return fmt.Errorf("finishing send: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("finishing send: %w", err)
	}
	if n == 0 {
		return fmt.Errorf("finishing send: %w", model.ErrNotFound)
	}
	return nil
}

// scanRepoSend reads repoSendColumns, then any extra destinations the query adds.
func scanRepoSend(row interface{ Scan(dest ...any) error }, extra ...any) (model.RepoSend, error) {
	var s model.RepoSend
	var expected, errorKey sql.NullString
	var requestedBy, pullRequestID uuid.NullUUID
	var started, finished sql.NullTime
	dest := append([]any{&s.ID, &s.RepositoryID, &s.Branch, &s.Commit, &expected, &s.State, &errorKey,
		&s.Detail, &requestedBy, &s.RequestedAt, &started, &finished, &s.Attempts, &pullRequestID}, extra...)
	if err := row.Scan(dest...); err != nil {
		return model.RepoSend{}, err
	}
	s.ExpectedUpstream = nullStringToPtr(expected)
	s.ErrorKey = nullStringToPtr(errorKey)
	if requestedBy.Valid {
		id := requestedBy.UUID
		s.RequestedBy = &id
	}
	s.PullRequestID = nullUUIDPtr(pullRequestID)
	s.RequestedAt = s.RequestedAt.UTC()
	s.StartedAt = nullTimeUTC(started)
	s.FinishedAt = nullTimeUTC(finished)
	return s, nil
}
