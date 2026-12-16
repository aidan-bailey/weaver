package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

const loomSetupColumns = `s.source_repository_id, s.state, s.error_key, s.detail, s.retry,
	s.attempts, s.next_attempt_at, s.attempted_at`

// requestLoomSetupQuery asks for a set-up: pending, due now, no error and no
// failures counted. $1 = repository, $2 = whether the call to loom retries.
const requestLoomSetupQuery = `INSERT INTO repository_loom_setups (source_repository_id, state, retry)
	VALUES ($1, 'pending', $2)
	ON CONFLICT (source_repository_id) DO UPDATE
	SET state = 'pending', retry = EXCLUDED.retry, attempts = 0, error_key = NULL, detail = NULL,
	    next_attempt_at = now(), updated_at = now()`

const getLoomSetupQuery = `SELECT ` + loomSetupColumns + `
	FROM repository_loom_setups s WHERE s.source_repository_id = $1`

const clearLoomSetupQuery = `DELETE FROM repository_loom_setups WHERE source_repository_id = $1`

// listDueLoomSetupsQuery lists the set-ups to call loom for: due, for a
// wanted repository with no workspace whose mirror has synced once (loom
// clones from it). $1 = now, $2 = limit.
const listDueLoomSetupsQuery = `SELECT ` + loomSetupColumns + `
	FROM repository_loom_setups s
	JOIN source_repositories sr ON sr.id = s.source_repository_id
	JOIN repository_mirrors m ON m.source_repository_id = sr.id
	WHERE s.next_attempt_at <= $1
	  AND sr.deleted_at IS NULL
	  AND sr.loom_workspace IS NULL
	  AND ` + mirrorWantedSQL + `
	  AND m.last_synced_at IS NOT NULL
	ORDER BY s.next_attempt_at, s.source_repository_id
	LIMIT $2`

// recordLoomSetupCloningQuery: loom accepted the clone and is working; ask
// again at $2 without retry.
const recordLoomSetupCloningQuery = `UPDATE repository_loom_setups
	SET state = 'cloning', retry = false, error_key = NULL, detail = NULL,
	    next_attempt_at = $2, attempted_at = now(), updated_at = now()
	WHERE source_repository_id = $1`

// recordLoomSetupFailedQuery: $2 = error key, $3 = detail, $4 = whether the
// failure counts toward the backoff, $5 = next attempt.
const recordLoomSetupFailedQuery = `UPDATE repository_loom_setups
	SET state = 'failed', error_key = $2, detail = $3,
	    attempts = CASE WHEN $4::bool THEN attempts + 1 ELSE attempts END,
	    next_attempt_at = $5, attempted_at = now(), updated_at = now()
	WHERE source_repository_id = $1`

// postponeLoomSetupQuery moves the next call to $2 and leaves the state, the
// error and the failure count as they are.
const postponeLoomSetupQuery = `UPDATE repository_loom_setups
	SET next_attempt_at = $2, updated_at = now()
	WHERE source_repository_id = $1`

// completeLoomSetupQuery is one statement: it sets the workspace only where
// none is set (a workspace set by hand is never overwritten) and the
// repository is live, drops the set-up row either way, and returns a row only
// when the workspace was set. $1 = repository, $2 = workspace.
const completeLoomSetupQuery = `WITH set_workspace AS (
	UPDATE source_repositories SET loom_workspace = $2, updated_at = now()
	WHERE id = $1 AND loom_workspace IS NULL AND deleted_at IS NULL
	RETURNING id
), cleared AS (
	DELETE FROM repository_loom_setups WHERE source_repository_id = $1
)
SELECT id FROM set_workspace`

// LoomSetupRepository persists each repository's loom set-up state
// (repository_loom_setups).
type LoomSetupRepository struct {
	db *sql.DB
}

// NewLoomSetupRepository creates a LoomSetupRepository.
func NewLoomSetupRepository(db *sql.DB) *LoomSetupRepository {
	return &LoomSetupRepository{db: db}
}

// Request wants a set-up for the repository: pending, due now, with its error
// and failure count cleared. retry is carried on the next call to loom.
func (r *LoomSetupRepository) Request(ctx context.Context, repoID uuid.UUID, retry bool) error {
	if _, err := r.db.ExecContext(ctx, requestLoomSetupQuery, repoID, retry); err != nil {
		return fmt.Errorf("requesting loom set-up: %w", err)
	}
	return nil
}

// Get returns the repository's set-up state, or model.ErrNotFound when none is wanted.
func (r *LoomSetupRepository) Get(ctx context.Context, repoID uuid.UUID) (*model.LoomSetup, error) {
	setup, err := scanLoomSetup(r.db.QueryRowContext(ctx, getLoomSetupQuery, repoID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("getting loom set-up: %w", err)
	}
	return &setup, nil
}

// Clear drops the repository's set-up state; it does nothing when there is none.
func (r *LoomSetupRepository) Clear(ctx context.Context, repoID uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, clearLoomSetupQuery, repoID); err != nil {
		return fmt.Errorf("clearing loom set-up: %w", err)
	}
	return nil
}

// ListDue returns up to limit set-ups due at now, oldest first.
func (r *LoomSetupRepository) ListDue(ctx context.Context, now time.Time, limit int) ([]model.LoomSetup, error) {
	rows, err := r.db.QueryContext(ctx, listDueLoomSetupsQuery, now.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("listing due loom set-ups: %w", err)
	}
	defer rows.Close()
	var out []model.LoomSetup
	for rows.Next() {
		setup, err := scanLoomSetup(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning loom set-up: %w", err)
		}
		out = append(out, setup)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating loom set-ups: %w", err)
	}
	return out, nil
}

// RecordCloning notes that loom is cloning and the next call is due at next.
func (r *LoomSetupRepository) RecordCloning(ctx context.Context, repoID uuid.UUID, next time.Time) error {
	if _, err := r.db.ExecContext(ctx, recordLoomSetupCloningQuery, repoID, next.UTC()); err != nil {
		return fmt.Errorf("recording loom set-up cloning: %w", err)
	}
	return nil
}

// RecordFailed notes a failure with its error key and detail. It adds one to
// the failure count only when countAttempt, and the next call is due at next.
func (r *LoomSetupRepository) RecordFailed(ctx context.Context, repoID uuid.UUID, key, detail string, countAttempt bool, next time.Time) error {
	if _, err := r.db.ExecContext(ctx, recordLoomSetupFailedQuery, repoID, key, detail, countAttempt, next.UTC()); err != nil {
		return fmt.Errorf("recording loom set-up failure: %w", err)
	}
	return nil
}

// Postpone moves the next call to next without touching the state, the error
// or the failure count, for an answer that records nothing.
func (r *LoomSetupRepository) Postpone(ctx context.Context, repoID uuid.UUID, next time.Time) error {
	if _, err := r.db.ExecContext(ctx, postponeLoomSetupQuery, repoID, next.UTC()); err != nil {
		return fmt.Errorf("postponing loom set-up: %w", err)
	}
	return nil
}

// Complete sets the repository's loom workspace where none is set and the
// repository is live, and drops its set-up row either way. It reports
// whether the workspace was set.
func (r *LoomSetupRepository) Complete(ctx context.Context, repoID uuid.UUID, workspace string) (bool, error) {
	var id uuid.UUID
	err := r.db.QueryRowContext(ctx, completeLoomSetupQuery, repoID, workspace).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("completing loom set-up: %w", err)
	}
	return true, nil
}

type loomSetupScanner interface{ Scan(dest ...any) error }

func scanLoomSetup(s loomSetupScanner) (model.LoomSetup, error) {
	var setup model.LoomSetup
	var errorKey, detail sql.NullString
	var next time.Time
	var attempted sql.NullTime
	if err := s.Scan(&setup.RepoID, &setup.State, &errorKey, &detail, &setup.Retry,
		&setup.Attempts, &next, &attempted); err != nil {
		return model.LoomSetup{}, err
	}
	setup.ErrorKey = sourceRepoNullString(errorKey)
	setup.Detail = sourceRepoNullString(detail)
	setup.NextAttemptAt = next.UTC()
	setup.AttemptedAt = nullTimeUTC(attempted)
	return setup, nil
}
