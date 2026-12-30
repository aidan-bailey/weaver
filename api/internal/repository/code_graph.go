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

// codeGraphWantedSQL is true for a repository (alias sr) that should have a
// code graph: its switch is on and its mirror is wanted.
const codeGraphWantedSQL = `sr.code_graph AND ` + mirrorWantedSQL

// claimDueCodeGraphQuery leases one due repository, those without a graph
// first and then the one with the oldest, in one statement as claimDueQuery
// does: the ON CONFLICT ... WHERE re-checks the lease, so two workers can't both
// win. Among those without a graph the least recently touched goes first, so a
// build that never ends can't keep another from being tried. Every comparison
// with repository_code_graphs is true or false without a row and before the
// first graph, when its columns are NULL. $1 = extractor version,
// $2 = format version, $3 = lease token, $4 = lease length in seconds.
const claimDueCodeGraphQuery = `WITH candidate AS (
	SELECT sr.id, m.head_sha FROM source_repositories sr
	JOIN repository_mirrors m ON m.source_repository_id = sr.id
	LEFT JOIN repository_code_graphs g ON g.source_repository_id = sr.id
	WHERE ` + codeGraphWantedSQL + `
	  AND m.head_sha IS NOT NULL
	  AND (g.lease_until IS NULL OR g.lease_until < now())
	  AND (g.commit_sha IS DISTINCT FROM m.head_sha OR g.extractor_version IS DISTINCT FROM $1
	       OR g.format_version IS DISTINCT FROM $2::integer)
	  AND (g.error_commit IS DISTINCT FROM m.head_sha OR g.next_attempt_at IS NULL OR g.next_attempt_at <= now())
	ORDER BY g.built_at NULLS FIRST, g.updated_at NULLS FIRST
	LIMIT 1
), claimed AS (
	INSERT INTO repository_code_graphs (source_repository_id, lease_token, lease_until)
	SELECT id, $3, now() + make_interval(secs => $4) FROM candidate
	ON CONFLICT (source_repository_id) DO UPDATE
	SET lease_token = EXCLUDED.lease_token, lease_until = EXCLUDED.lease_until, updated_at = now()
	WHERE repository_code_graphs.lease_until IS NULL OR repository_code_graphs.lease_until < now()
	RETURNING source_repository_id, lease_token
)
SELECT claimed.source_repository_id, candidate.head_sha, claimed.lease_token
FROM claimed JOIN candidate ON candidate.id = claimed.source_repository_id`

// The three writes that end a build do so only while the caller still holds the
// lease ($2).
const recordCodeGraphQuery = `UPDATE repository_code_graphs
	SET graph = $3, commit_sha = $4, built_at = now(), extractor_version = $5, format_version = $6,
	    files = $7, files_read = $8,
	    error_key = NULL, error_commit = NULL, attempts = 0, next_attempt_at = NULL,
	    lease_token = NULL, lease_until = NULL, updated_at = now()
	WHERE source_repository_id = $1 AND lease_token = $2`

// recordCodeGraphFailureQuery keeps the graph that was there. attempts counts
// the failures of one commit ($4), so another commit starts again at 1. The
// wait is 5 minutes doubling to 6 hours; the exponent is bounded too, so that
// no number of failures overflows the interval.
const recordCodeGraphFailureQuery = `UPDATE repository_code_graphs
	SET error_key = $3, error_commit = $4::text,
	    attempts = CASE WHEN error_commit = $4::text THEN attempts + 1 ELSE 1 END,
	    next_attempt_at = now() + LEAST(interval '6 hours',
	        interval '5 minutes' * power(2, LEAST(CASE WHEN error_commit = $4::text THEN attempts ELSE 0 END, 7))),
	    lease_token = NULL, lease_until = NULL, updated_at = now()
	WHERE source_repository_id = $1 AND lease_token = $2`

const releaseCodeGraphQuery = `UPDATE repository_code_graphs
	SET lease_token = NULL, lease_until = NULL, updated_at = now()
	WHERE source_repository_id = $1 AND lease_token = $2`

// deleteUnwantedCodeGraphsQuery ignores the lease on purpose: a build of a
// repository that was switched off must find no row to write to.
const deleteUnwantedCodeGraphsQuery = `DELETE FROM repository_code_graphs AS g USING source_repositories sr
	WHERE sr.id = g.source_repository_id AND NOT (` + codeGraphWantedSQL + `)`

// codeGraphStateQuery starts at the repository, since the mirror's head is
// reported whether or not there is a graph row.
const codeGraphStateQuery = `SELECT COALESCE(m.head_sha, ''), COALESCE(g.commit_sha, ''), g.built_at,
	COALESCE(g.format_version, 0), COALESCE(g.lease_until > now(), false),
	COALESCE(g.error_key, ''), COALESCE(g.error_commit, '')
	FROM source_repositories sr
	LEFT JOIN repository_mirrors m ON m.source_repository_id = sr.id
	LEFT JOIN repository_code_graphs g ON g.source_repository_id = sr.id
	WHERE sr.id = $1 AND sr.deleted_at IS NULL`

// storedCodeGraphQuery is the only query that reads the graph, which can be
// several MB.
const storedCodeGraphQuery = `SELECT g.graph, g.commit_sha, g.extractor_version, g.format_version,
	g.files, g.files_read, g.built_at
	FROM repository_code_graphs g
	JOIN source_repositories sr ON sr.id = g.source_repository_id AND sr.deleted_at IS NULL
	WHERE g.source_repository_id = $1 AND g.graph IS NOT NULL`

// CodeGraphRepository persists repositories' code graphs
// (repository_code_graphs).
type CodeGraphRepository struct {
	db *sql.DB
}

// NewCodeGraphRepository creates a CodeGraphRepository.
func NewCodeGraphRepository(db *sql.DB) *CodeGraphRepository {
	return &CodeGraphRepository{db: db}
}

// ClaimDue leases one repository that is switched on, wanted and has a head
// commit, and whose graph is missing or was built from another commit, extractor
// version or format. One that failed for this commit is due again once its wait
// is over. It returns (nil, nil) when nothing is due or another worker won.
func (r *CodeGraphRepository) ClaimDue(ctx context.Context, extractor string, format int, lease time.Duration) (*model.CodeGraphClaim, error) {
	var c model.CodeGraphClaim
	err := r.db.QueryRowContext(ctx, claimDueCodeGraphQuery, extractor, format, uuid.New(), lease.Seconds()).
		Scan(&c.RepositoryID, &c.Commit, &c.Token)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("claiming due code graph: %w", err)
	}
	return &c, nil
}

// RecordGraph replaces the repository's graph, forgets the last failure and
// releases the lease. It returns model.ErrNotFound when the row is gone or token
// no longer holds the lease.
func (r *CodeGraphRepository) RecordGraph(ctx context.Context, id, token uuid.UUID, b model.CodeGraphBuild) error {
	return r.endBuild(ctx, "recording code graph", recordCodeGraphQuery, id, token,
		b.Data, b.Commit, b.ExtractorVersion, b.FormatVersion, b.Files, b.FilesRead)
}

// RecordFailure stores why building commit failed, sets the wait before that
// commit is tried again and releases the lease; the graph stays. It returns
// model.ErrNotFound as RecordGraph does.
func (r *CodeGraphRepository) RecordFailure(ctx context.Context, id, token uuid.UUID, commit, key string) error {
	return r.endBuild(ctx, "recording code graph failure", recordCodeGraphFailureQuery, id, token, key, commit)
}

func (r *CodeGraphRepository) endBuild(ctx context.Context, what, query string, args ...any) error {
	res, err := r.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// Release gives up the lease without a result, so the repository is due again
// at once. A token that no longer holds the lease changes nothing.
func (r *CodeGraphRepository) Release(ctx context.Context, id, token uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, releaseCodeGraphQuery, id, token); err != nil {
		return fmt.Errorf("releasing code graph lease: %w", err)
	}
	return nil
}

// DeleteUnwanted removes the graphs of repositories that are switched off or
// whose mirror is no longer wanted, leased or not, and returns how many.
func (r *CodeGraphRepository) DeleteUnwanted(ctx context.Context) (int64, error) {
	res, err := r.db.ExecContext(ctx, deleteUnwantedCodeGraphsQuery)
	if err != nil {
		return 0, fmt.Errorf("deleting unwanted code graphs: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("deleting unwanted code graphs: %w", err)
	}
	return n, nil
}

// State returns what is stored about the repository's graph, without the graph.
// What is not there is left empty, and an ID that is no repository gives an
// empty state.
func (r *CodeGraphRepository) State(ctx context.Context, id uuid.UUID) (*model.CodeGraphState, error) {
	var s model.CodeGraphState
	var builtAt sql.NullTime
	err := r.db.QueryRowContext(ctx, codeGraphStateQuery, id).Scan(&s.HeadCommit, &s.Commit, &builtAt,
		&s.FormatVersion, &s.Building, &s.ErrorKey, &s.ErrorCommit)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("reading code graph state: %w", err)
	}
	if builtAt.Valid {
		s.BuiltAt = builtAt.Time.UTC()
	}
	return &s, nil
}

// Stored returns the repository's graph, or model.ErrNotFound without one.
func (r *CodeGraphRepository) Stored(ctx context.Context, id uuid.UUID) (*model.CodeGraphStored, error) {
	var s model.CodeGraphStored
	err := r.db.QueryRowContext(ctx, storedCodeGraphQuery, id).Scan(&s.Data, &s.Commit, &s.ExtractorVersion,
		&s.FormatVersion, &s.Files, &s.FilesRead, &s.BuiltAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reading stored code graph: %w", err)
	}
	s.BuiltAt = s.BuiltAt.UTC()
	return &s, nil
}
