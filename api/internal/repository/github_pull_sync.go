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

// pullClaimDueQuery leases the wanted GitHub repository whose pull request
// sync is most overdue, in one statement shaped like ciClaimDueQuery: the
// ON CONFLICT ... WHERE re-checks the lease, so two workers racing for the same
// row cannot both win, and FOR NO KEY UPDATE OF sr SKIP LOCKED makes the second
// worker take the next due repository (sr, because the outer join's side cannot
// be locked; NO KEY UPDATE so the claim does not conflict with the key-share
// lock an insert of a child row takes).
//
// A repository is a candidate only while it has a pull request to watch: one
// that is open, or one that closed with a GitHub number at or after $2 (so a
// reopen on GitHub is seen). It is due when it has no sync row, was never
// attempted, had a sync requested since its last attempt, or was last attempted
// before $1. $1 = stale-before time, $2 = closed-since time, $3 = lease token,
// $4 = lease length in seconds. A new row takes the table defaults; a
// conflicting row keeps its progress.
const pullClaimDueQuery = `WITH candidate AS (
	SELECT sr.id FROM source_repositories sr
	LEFT JOIN github_pull_syncs s ON s.source_repository_id = sr.id
	WHERE ` + mirrorWantedSQL + `
	  AND sr.provider = 'github'
	  AND (s.lease_until IS NULL OR s.lease_until < now())
	  AND EXISTS (SELECT 1 FROM pull_requests pr WHERE pr.source_repository_id = sr.id
	              AND (pr.state = 'open'
	                   OR (pr.state = 'closed' AND pr.github_number IS NOT NULL AND pr.closed_at >= $2::timestamptz)))
	  AND (s.source_repository_id IS NULL OR s.last_attempt_at IS NULL
	       OR s.sync_requested_at > s.last_attempt_at
	       OR s.last_attempt_at < $1::timestamptz)
	ORDER BY (s.sync_requested_at IS NOT NULL AND (s.last_attempt_at IS NULL OR s.sync_requested_at > s.last_attempt_at)) DESC, s.last_attempt_at NULLS FIRST
	LIMIT 1
	FOR NO KEY UPDATE OF sr SKIP LOCKED
), claimed AS (
	INSERT INTO github_pull_syncs (source_repository_id, lease_token, lease_until, last_attempt_at)
	SELECT id, $3, now() + make_interval(secs => $4), now() FROM candidate
	ON CONFLICT (source_repository_id) DO UPDATE
	SET lease_token = EXCLUDED.lease_token, lease_until = EXCLUDED.lease_until,
	    last_attempt_at = now(), updated_at = now()
	WHERE github_pull_syncs.lease_until IS NULL OR github_pull_syncs.lease_until < now()
	RETURNING source_repository_id, lease_token, list_etag
)
SELECT ` + sourceRepoColumns + `, claimed.lease_token, claimed.list_etag
FROM claimed JOIN source_repositories sr ON sr.id = claimed.source_repository_id AND sr.deleted_at IS NULL`

// pullRecordResultQuery stores a sync outcome and releases the lease, only
// while the caller holds it ($2). last_synced_at moves only for status ok ($3);
// an empty ETag ($5) is stored as NULL. $4 = error key.
const pullRecordResultQuery = `UPDATE github_pull_syncs
	SET status = $3::text, error_key = $4, list_etag = NULLIF($5, ''),
	    last_synced_at = CASE WHEN $3::text = 'ok' THEN now() ELSE last_synced_at END,
	    lease_token = NULL, lease_until = NULL, updated_at = now()
	WHERE source_repository_id = $1 AND lease_token = $2`

// pullRequestSyncQuery marks the wanted GitHub repositories in $1 for the next
// run, unless one was attempted within $2 seconds, and creates the sync row of
// a repository that has none.
const pullRequestSyncQuery = `INSERT INTO github_pull_syncs (source_repository_id, sync_requested_at)
	SELECT sr.id, now() FROM source_repositories sr
	WHERE ` + mirrorWantedSQL + ` AND sr.provider = 'github' AND sr.id = ANY($1)
	ON CONFLICT (source_repository_id) DO UPDATE SET sync_requested_at = now(), updated_at = now()
	WHERE github_pull_syncs.last_attempt_at IS NULL
	   OR github_pull_syncs.last_attempt_at < now() - make_interval(secs => $2)`

// GitHubPullSyncRepository persists the claim, lease and result of each
// repository's pull request sync (github_pull_syncs).
type GitHubPullSyncRepository struct {
	db *sql.DB
}

// NewGitHubPullSyncRepository creates a GitHubPullSyncRepository.
func NewGitHubPullSyncRepository(db *sql.DB) *GitHubPullSyncRepository {
	return &GitHubPullSyncRepository{db: db}
}

// ClaimDue leases the most overdue wanted GitHub repository that has a pull
// request to watch, or returns (nil, nil) when nothing is due or another worker
// won the race. staleBefore is the cutoff for the last attempt; closedSince is
// the earliest close time at which a closed pull request with a GitHub number
// still keeps its repository due.
func (r *GitHubPullSyncRepository) ClaimDue(ctx context.Context, staleBefore, closedSince time.Time, lease time.Duration) (*model.PullSyncClaim, error) {
	var claim model.PullSyncClaim
	var etag sql.NullString
	row := r.db.QueryRowContext(ctx, pullClaimDueQuery, staleBefore.UTC(), closedSince.UTC(), uuid.New(), lease.Seconds())
	if err := scanSourceRepo(row, &claim.Repo, &claim.Token, &etag); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("claiming due pull request sync: %w", err)
	}
	claim.ETag = etag.String
	return &claim, nil
}

// RecordResult stores the outcome of a sync and releases the lease. It answers
// model.ErrNotFound, and changes nothing, when token no longer holds the lease.
func (r *GitHubPullSyncRepository) RecordResult(ctx context.Context, repoID, token uuid.UUID, res model.PullSyncResult) error {
	result, err := r.db.ExecContext(ctx, pullRecordResultQuery, repoID, token, res.Status, res.ErrorKey, res.ETag)
	if err != nil {
		return fmt.Errorf("recording pull request sync result: %w", err)
	}
	return requireRowAffected(result)
}

// RequestSync marks the wanted GitHub repositories in repoIDs for the next
// run, except those attempted within minAge (0 means now), and returns how many
// it marked.
func (r *GitHubPullSyncRepository) RequestSync(ctx context.Context, repoIDs []uuid.UUID, minAge time.Duration) (int64, error) {
	if len(repoIDs) == 0 {
		return 0, nil
	}
	res, err := r.db.ExecContext(ctx, pullRequestSyncQuery, pq.Array(repoIDs), minAge.Seconds())
	if err != nil {
		return 0, fmt.Errorf("requesting pull request sync: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("checking rows affected: %w", err)
	}
	return n, nil
}
