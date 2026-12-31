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

// codeGraphWaitSQL is when a commit whose builds have failed attempts times in a
// row is tried again: 5 minutes after the first, doubling to 6 hours. The
// exponent is bounded too, so that no number of failures overflows the
// interval. attempts is the column of the row being written, or of candidate.
const codeGraphWaitSQL = `now() + LEAST(interval '6 hours', interval '5 minutes' * power(2, LEAST(attempts - 1, 7)))`

// codeGraphDueSQL is true when the repository whose row of
// repository_code_graphs is g is due for a build of the commit head names: no
// lease is running, the graph is missing or was built from something else, and
// no wait for that commit is running. Every comparison is true or false without
// a row and before the first graph, when the columns are NULL. It takes the
// extractor version as $1 and the format version as $2.
func codeGraphDueSQL(head string) string {
	return `(g.lease_until IS NULL OR g.lease_until < now())
	  AND (g.commit_sha IS DISTINCT FROM ` + head + ` OR g.extractor_version IS DISTINCT FROM $1
	       OR g.format_version IS DISTINCT FROM $2::integer)
	  AND (g.error_commit IS DISTINCT FROM ` + head + ` OR g.next_attempt_at IS NULL OR g.next_attempt_at <= now())`
}

// claimDueCodeGraphQuery leases one due repository, one never tried first and
// then the one whose row was touched longest ago, in one statement as
// claimDueQuery does. It asks twice whether the repository is due: of the snapshot, to choose
// it, and in ON CONFLICT ... WHERE of the row as it is once the statement holds
// it, which may be after waiting for another claim or for a late result. So two
// workers can't both win, and what was just built or just failed isn't claimed
// again. Every claim and every result touches the row, so each due repository
// gets its turn. Neither a missing graph nor its age counts: a repository whose
// builds always fail never has a graph and is due at once with each new commit,
// and would go before every rebuild.
//
// The claim books the build as failed before it runs, and whoever ends it
// corrects the books: a build that ends the worker itself records nothing, and
// would otherwise be claimed again as soon as its lease is over, without end.
// attempts counts the failures of one commit, this one included, so another
// commit starts at 1.
//
// $1 = extractor version, $2 = format version, $3 = lease token,
// $4 = lease length in seconds, $5 = the key of a build that never reports.
var claimDueCodeGraphQuery = `WITH candidate AS (
	SELECT sr.id, m.head_sha,
	  CASE WHEN g.error_commit = m.head_sha THEN g.attempts + 1 ELSE 1 END AS attempts
	FROM source_repositories sr
	JOIN repository_mirrors m ON m.source_repository_id = sr.id
	LEFT JOIN repository_code_graphs g ON g.source_repository_id = sr.id
	WHERE ` + codeGraphWantedSQL + `
	  AND m.head_sha IS NOT NULL
	  AND ` + codeGraphDueSQL("m.head_sha") + `
	ORDER BY g.updated_at NULLS FIRST
	LIMIT 1
), claimed AS (
	INSERT INTO repository_code_graphs AS g
	  (source_repository_id, lease_token, lease_until, error_key, error_commit, attempts, next_attempt_at)
	SELECT id, $3, now() + make_interval(secs => $4), $5, head_sha, attempts, ` + codeGraphWaitSQL + `
	FROM candidate
	ON CONFLICT (source_repository_id) DO UPDATE
	SET lease_token = EXCLUDED.lease_token, lease_until = EXCLUDED.lease_until,
	    error_key = EXCLUDED.error_key, error_commit = EXCLUDED.error_commit,
	    attempts = EXCLUDED.attempts, next_attempt_at = EXCLUDED.next_attempt_at, updated_at = now()
	WHERE ` + codeGraphDueSQL("EXCLUDED.error_commit") + `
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

// recordCodeGraphFailureQuery keeps the graph that was there. The claim has
// already counted this attempt, so only the wait starts anew, from now.
const recordCodeGraphFailureQuery = `UPDATE repository_code_graphs
	SET error_key = $3, error_commit = $4, next_attempt_at = ` + codeGraphWaitSQL + `,
	    lease_token = NULL, lease_until = NULL, updated_at = now()
	WHERE source_repository_id = $1 AND lease_token = $2`

// releaseCodeGraphQuery takes back the failure the claim booked, and any before
// it, so nothing is left to wait for.
const releaseCodeGraphQuery = `UPDATE repository_code_graphs
	SET error_key = NULL, error_commit = NULL, attempts = 0, next_attempt_at = NULL,
	    lease_token = NULL, lease_until = NULL, updated_at = now()
	WHERE source_repository_id = $1 AND lease_token = $2`

// deleteUnwantedCodeGraphsQuery ignores the lease on purpose: a build of a
// repository that was switched off must find no row to write to.
const deleteUnwantedCodeGraphsQuery = `DELETE FROM repository_code_graphs AS g USING source_repositories sr
	WHERE sr.id = g.source_repository_id AND NOT (` + codeGraphWantedSQL + `)`

// codeGraphStateQuery starts at the repository, since the mirror's head is
// reported whether or not there is a graph row. While the lease runs, the
// failure the claim booked isn't one yet, so none is reported.
const codeGraphStateQuery = `SELECT COALESCE(m.head_sha, ''), COALESCE(g.commit_sha, ''), g.built_at,
	COALESCE(g.format_version, 0), COALESCE(g.lease_until > now(), false),
	CASE WHEN g.lease_until > now() THEN '' ELSE COALESCE(g.error_key, '') END,
	CASE WHEN g.lease_until > now() THEN '' ELSE COALESCE(g.error_commit, '') END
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
// is over. The attempt counts as failed until its result is recorded, so the
// caller ends it with RecordGraph, RecordFailure or Release. It returns
// (nil, nil) when nothing is due or another worker won.
func (r *CodeGraphRepository) ClaimDue(ctx context.Context, extractor string, format int, lease time.Duration) (*model.CodeGraphClaim, error) {
	var c model.CodeGraphClaim
	err := r.db.QueryRowContext(ctx, claimDueCodeGraphQuery, extractor, format, uuid.New(), lease.Seconds(),
		model.CodeGraphErrExtractFailed).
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

// RecordFailure stores why building commit failed, starts the wait before that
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

// Release gives up the lease without a result and forgets the failure, so the
// repository is due again at once. A token that no longer holds the lease
// changes nothing.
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
// empty state. A build that never reported shows as failed once its lease is
// over.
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
