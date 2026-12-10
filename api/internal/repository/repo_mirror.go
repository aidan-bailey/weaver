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

// mirrorWantedSQL is true for a non-deleted repository (alias sr) assigned to at
// least one non-deleted project in its own namespace.
const mirrorWantedSQL = `sr.deleted_at IS NULL AND EXISTS (
	SELECT 1 FROM project_source_repositories psr JOIN projects p ON p.id = psr.project_id
	WHERE psr.source_repository_id = sr.id AND p.deleted_at IS NULL AND p.namespace_id = sr.namespace_id)`

// claimDueQuery leases the wanted repository whose mirror is most overdue
// (a sync requested since the last attempt first, then never attempted, then
// oldest attempt), in one statement: the ON CONFLICT ... WHERE re-checks the lease, so two
// workers racing for the same row cannot both win. $1 = stale-before time,
// $2 = lease token, $3 = lease length in seconds.
const claimDueQuery = `WITH candidate AS (
	SELECT sr.id FROM source_repositories sr
	LEFT JOIN repository_mirrors m ON m.source_repository_id = sr.id
	WHERE ` + mirrorWantedSQL + `
	  AND (m.lease_until IS NULL OR m.lease_until < now())
	  AND (m.source_repository_id IS NULL OR m.last_attempt_at IS NULL
	       OR m.sync_requested_at > m.last_attempt_at OR m.last_attempt_at < $1)
	ORDER BY (m.sync_requested_at IS NOT NULL AND (m.last_attempt_at IS NULL OR m.sync_requested_at > m.last_attempt_at)) DESC, m.last_attempt_at NULLS FIRST
	LIMIT 1
), claimed AS (
	INSERT INTO repository_mirrors (source_repository_id, lease_token, lease_until, last_attempt_at)
	SELECT id, $2, now() + make_interval(secs => $3), now() FROM candidate
	ON CONFLICT (source_repository_id) DO UPDATE
	SET lease_token = EXCLUDED.lease_token, lease_until = EXCLUDED.lease_until,
	    last_attempt_at = now(), updated_at = now()
	WHERE repository_mirrors.lease_until IS NULL OR repository_mirrors.lease_until < now()
	RETURNING source_repository_id, lease_token
)
SELECT ` + sourceRepoColumns + `, claimed.lease_token
FROM claimed JOIN source_repositories sr ON sr.id = claimed.source_repository_id`

// recordOKQuery and recordErrorQuery store a result only while the caller
// still holds the lease ($2); a failure keeps the last good state.
const recordOKQuery = `UPDATE repository_mirrors
	SET status = 'ok', error_key = NULL, default_branch = NULLIF($3, ''), head_sha = NULLIF($4, ''),
	    branch_count = $5, size_bytes = $6, last_synced_at = now(),
	    lease_token = NULL, lease_until = NULL, updated_at = now()
	WHERE source_repository_id = $1 AND lease_token = $2`

const recordErrorQuery = `UPDATE repository_mirrors
	SET status = 'error', error_key = $3, lease_token = NULL, lease_until = NULL, updated_at = now()
	WHERE source_repository_id = $1 AND lease_token = $2`

const listPrunableQuery = `SELECT m.source_repository_id FROM repository_mirrors m
	JOIN source_repositories sr ON sr.id = m.source_repository_id
	WHERE NOT (` + mirrorWantedSQL + `)
	  AND (m.lease_until IS NULL OR m.lease_until < now())`

const deleteMirrorQuery = `DELETE FROM repository_mirrors AS m USING source_repositories sr
	WHERE m.source_repository_id = $1 AND sr.id = m.source_repository_id
	  AND NOT (` + mirrorWantedSQL + `)
	  AND (m.lease_until IS NULL OR m.lease_until < now())`

const listMirrorIDsQuery = `SELECT source_repository_id FROM repository_mirrors`

const mirrorStatusesQuery = `SELECT sr.id, (` + mirrorWantedSQL + `) AS wanted,
	m.source_repository_id IS NOT NULL, COALESCE(m.lease_until > now(), false), COALESCE(m.status, ''),
	m.error_key, m.default_branch, m.head_sha, m.branch_count, m.size_bytes,
	m.last_synced_at, m.last_attempt_at, m.sync_requested_at
	FROM source_repositories sr LEFT JOIN repository_mirrors m ON m.source_repository_id = sr.id
	WHERE sr.id = ANY($1)`

const requestSyncQuery = `INSERT INTO repository_mirrors (source_repository_id, sync_requested_at)
	SELECT sr.id, now() FROM source_repositories sr
	WHERE ` + mirrorWantedSQL + ` AND sr.id = $1
	ON CONFLICT (source_repository_id) DO UPDATE SET sync_requested_at = now(), updated_at = now()`

// listCodeIntelligenceQuery lists the repositories the code intelligence
// switch is on for and whose mirror is wanted, in a stable order, named as the
// provider names them when it has synced.
const listCodeIntelligenceQuery = `SELECT sr.id, COALESCE(NULLIF(sr.full_name, ''), sr.name)
	FROM source_repositories sr
	WHERE sr.code_intelligence AND (` + mirrorWantedSQL + `)
	ORDER BY sr.id`

// RepoMirrorRepository persists repository mirror state (repository_mirrors).
type RepoMirrorRepository struct {
	db *sql.DB
}

// NewRepoMirrorRepository creates a RepoMirrorRepository.
func NewRepoMirrorRepository(db *sql.DB) *RepoMirrorRepository {
	return &RepoMirrorRepository{db: db}
}

// ClaimDue leases the most overdue wanted mirror: never attempted, requested
// since its last attempt, or last attempted before staleBefore. It returns
// (nil, nil) when nothing is due or another worker won the race.
func (r *RepoMirrorRepository) ClaimDue(ctx context.Context, staleBefore time.Time, lease time.Duration) (*model.MirrorClaim, error) {
	var claim model.MirrorClaim
	row := r.db.QueryRowContext(ctx, claimDueQuery, staleBefore.UTC(), uuid.New(), lease.Seconds())
	if err := scanSourceRepo(row, &claim.Repo, &claim.Token); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("claiming due mirror: %w", err)
	}
	return &claim, nil
}

// RecordResult stores a sync outcome and releases the lease. It returns
// model.ErrNotFound when the row is gone or token no longer holds the lease.
func (r *RepoMirrorRepository) RecordResult(ctx context.Context, id, token uuid.UUID, res model.MirrorSyncResult) error {
	var result sql.Result
	var err error
	if res.Status == model.MirrorStatusOK {
		info := res.Info
		if info == nil {
			info = &model.MirrorInfo{}
		}
		result, err = r.db.ExecContext(ctx, recordOKQuery, id, token,
			info.DefaultBranch, info.HeadSHA, info.BranchCount, info.SizeBytes)
	} else {
		result, err = r.db.ExecContext(ctx, recordErrorQuery, id, token, res.ErrorKey)
	}
	if err != nil {
		return fmt.Errorf("recording mirror result: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// ListPrunable returns the mirrors whose repository is no longer wanted and
// whose lease is free.
func (r *RepoMirrorRepository) ListPrunable(ctx context.Context) ([]uuid.UUID, error) {
	return r.queryIDs(ctx, listPrunableQuery, "listing prunable mirrors")
}

// ListCodeIntelligence returns the wanted repositories with code intelligence
// switched on, ordered by ID.
func (r *RepoMirrorRepository) ListCodeIntelligence(ctx context.Context) ([]model.CodeIntelligenceRepo, error) {
	rows, err := r.db.QueryContext(ctx, listCodeIntelligenceQuery)
	if err != nil {
		return nil, fmt.Errorf("listing code intelligence repositories: %w", err)
	}
	defer rows.Close()
	var repos []model.CodeIntelligenceRepo
	for rows.Next() {
		var repo model.CodeIntelligenceRepo
		if err := rows.Scan(&repo.ID, &repo.Name); err != nil {
			return nil, fmt.Errorf("scanning code intelligence repository: %w", err)
		}
		repos = append(repos, repo)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating code intelligence repositories: %w", err)
	}
	return repos, nil
}

// Delete removes a mirror's row, but only while it is still unwanted and
// unleased; otherwise it does nothing.
func (r *RepoMirrorRepository) Delete(ctx context.Context, id uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, deleteMirrorQuery, id); err != nil {
		return fmt.Errorf("deleting mirror: %w", err)
	}
	return nil
}

// ListIDs returns the repository IDs that have a mirror row.
func (r *RepoMirrorRepository) ListIDs(ctx context.Context) (map[uuid.UUID]bool, error) {
	ids, err := r.queryIDs(ctx, listMirrorIDsQuery, "listing mirrors")
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

func (r *RepoMirrorRepository) queryIDs(ctx context.Context, query, what string) ([]uuid.UUID, error) {
	rows, err := r.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return ids, nil
}

// Statuses returns the mirror status of each existing repository in ids.
func (r *RepoMirrorRepository) Statuses(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]model.SourceRepoMirror, error) {
	out := make(map[uuid.UUID]model.SourceRepoMirror, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, mirrorStatusesQuery, pq.Array(ids))
	if err != nil {
		return nil, fmt.Errorf("listing mirror statuses: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var st model.MirrorState
		var errorKey, defaultBranch, headSHA sql.NullString
		var branchCount, sizeBytes sql.NullInt64
		var lastSynced, lastAttempt, requested sql.NullTime
		if err := rows.Scan(&id, &st.Wanted, &st.HasRow, &st.LeaseActive, &st.RowStatus,
			&errorKey, &defaultBranch, &headSHA, &branchCount, &sizeBytes,
			&lastSynced, &lastAttempt, &requested); err != nil {
			return nil, fmt.Errorf("scanning mirror status: %w", err)
		}
		st.LastAttemptAt = nullTimeUTC(lastAttempt)
		st.SyncRequestedAt = nullTimeUTC(requested)
		m := model.SourceRepoMirror{Status: model.DeriveMirrorStatus(st)}
		if st.Wanted && st.HasRow {
			m.ErrorKey = sourceRepoNullString(errorKey)
			m.DefaultBranch = sourceRepoNullString(defaultBranch)
			m.HeadSHA = sourceRepoNullString(headSHA)
			if branchCount.Valid {
				v := int(branchCount.Int64)
				m.BranchCount = &v
			}
			if sizeBytes.Valid {
				v := sizeBytes.Int64
				m.SizeBytes = &v
			}
			m.LastSyncedAt = nullTimeUTC(lastSynced)
			m.LastAttemptAt = st.LastAttemptAt
		}
		out[id] = m
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing mirror statuses: %w", err)
	}
	return out, nil
}

// RequestSync asks for the repository's mirror to be fetched on the next
// run. It writes only when the repository is wanted, and reports whether it did.
func (r *RepoMirrorRepository) RequestSync(ctx context.Context, id uuid.UUID) (bool, error) {
	res, err := r.db.ExecContext(ctx, requestSyncQuery, id)
	if err != nil {
		return false, fmt.Errorf("requesting mirror sync: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("checking rows affected: %w", err)
	}
	return n > 0, nil
}

func nullTimeUTC(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time.UTC()
	return &v
}
