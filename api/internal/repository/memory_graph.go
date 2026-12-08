package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// MemoryGraphRepository persists the memory graph's ingestion queue
// (memory_graph_versions, memory_graph_repos) and the copy of Graphiti's
// facts (memory_facts, memory_fact_sources).
type MemoryGraphRepository struct {
	db *sql.DB
}

// NewMemoryGraphRepository creates a MemoryGraphRepository.
func NewMemoryGraphRepository(db *sql.DB) *MemoryGraphRepository {
	return &MemoryGraphRepository{db: db}
}

// The queries are package-level so the tests can pin the clauses their
// guarantees rest on; they run only against Postgres.
const (
	// mgListUndiscoveredQuery finds versions the queue has not seen, in the
	// repositories that still exist. FileDeleted and LatestTombstone let the
	// worker decide a new version's state without reading the file again.
	mgListUndiscoveredQuery = `SELECT v.id, f.source_repository_id, f.id, v.version, v.author, v.deleted,
	f.deleted_at IS NOT NULL,
	COALESCE((SELECT MAX(t.version) FROM memory_file_versions t WHERE t.memory_file_id = f.id AND t.deleted), 0)
	FROM memory_file_versions v
	JOIN memory_files f ON f.id = v.memory_file_id
	JOIN source_repositories sr ON sr.id = f.source_repository_id
	WHERE sr.deleted_at IS NULL
	AND NOT EXISTS (SELECT 1 FROM memory_graph_versions g WHERE g.version_id = v.id)
	ORDER BY v.id
	LIMIT $1`

	mgInsertRepoQuery = `INSERT INTO memory_graph_repos (source_repository_id) VALUES ($1)
	ON CONFLICT DO NOTHING`

	mgInsertStateQuery = `INSERT INTO memory_graph_versions (version_id, source_repository_id, memory_file_id, state, skip_reason)
	VALUES ($1, $2, $3, $4, NULLIF($5, ''))
	ON CONFLICT (version_id) DO NOTHING`

	mgReposWithPendingQuery = `SELECT DISTINCT g.source_repository_id
	FROM memory_graph_versions g
	JOIN source_repositories sr ON sr.id = g.source_repository_id
	WHERE g.state = 'pending' AND sr.deleted_at IS NULL
	ORDER BY g.source_repository_id`

	// mgClaimRepoQuery takes the repository's lease unless a live one holds
	// it; no returned row means someone else has it (or it is gone).
	mgClaimRepoQuery = `UPDATE memory_graph_repos SET lease_until = $2
	WHERE source_repository_id = $1
	AND (lease_until IS NULL OR lease_until < now())
	AND EXISTS (SELECT 1 FROM source_repositories sr WHERE sr.id = $1 AND sr.deleted_at IS NULL)
	RETURNING generation`

	mgReleaseRepoQuery = `UPDATE memory_graph_repos SET lease_until = NULL WHERE source_repository_id = $1`

	mgListPendingQuery = `SELECT g.version_id, g.memory_file_id, v.version, v.deleted, g.attempts, g.next_attempt_at
	FROM memory_graph_versions g
	JOIN memory_file_versions v ON v.id = g.version_id
	WHERE g.source_repository_id = $1 AND g.state = 'pending'
	ORDER BY g.version_id`

	// mgIngestInputQuery reads a version with the episode it follows: the
	// same file's highest earlier version still held by the graph. A removed
	// version has no episode_id, so it is passed over.
	mgIngestInputQuery = `SELECT v.id, f.source_repository_id, f.id, f.path, COALESCE(v.content, ''), v.author,
	v.agent, v.loom_session, v.created_at,
	(SELECT pg.episode_id FROM memory_graph_versions pg
		JOIN memory_file_versions pv ON pv.id = pg.version_id
		WHERE pv.memory_file_id = v.memory_file_id AND pv.version < v.version
		AND pg.state = 'ingested' AND pg.episode_id IS NOT NULL
		ORDER BY pv.version DESC
		LIMIT 1)
	FROM memory_file_versions v
	JOIN memory_files f ON f.id = v.memory_file_id
	WHERE v.id = $1`

	mgEpisodeVersionsQuery = `SELECT episode_id, version_id, memory_file_id FROM memory_graph_versions
	WHERE source_repository_id = $1 AND episode_id = ANY($2)`

	mgOpenProposalQuery = `SELECT EXISTS (SELECT 1 FROM memory_proposals p
	JOIN memory_proposal_files pf ON pf.proposal_id = p.id
	WHERE p.source_repository_id = $1 AND p.status = 'open' AND pf.memory_file_id = $2)`

	// mgGenerationQuery locks the repository row, so a rebuild's bump of the
	// generation waits for an apply in flight and the apply sees the bump.
	mgGenerationQuery = `SELECT generation FROM memory_graph_repos WHERE source_repository_id = $1 FOR UPDATE`

	// mgUpsertFactQuery keeps the first version that invalidated a fact: a
	// later ingest that sees the same invalidation must not move it.
	mgUpsertFactQuery = `INSERT INTO memory_facts
	(id, source_repository_id, fact, relation, source_entity_id, source_entity, target_entity_id, target_entity,
	valid_at, invalid_at, invalidated_by_version_id)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	ON CONFLICT (id) DO UPDATE SET
	fact = EXCLUDED.fact, relation = EXCLUDED.relation,
	source_entity_id = EXCLUDED.source_entity_id, source_entity = EXCLUDED.source_entity,
	target_entity_id = EXCLUDED.target_entity_id, target_entity = EXCLUDED.target_entity,
	valid_at = EXCLUDED.valid_at, invalid_at = EXCLUDED.invalid_at, updated_at = now(),
	embedding = CASE WHEN memory_facts.fact = EXCLUDED.fact THEN memory_facts.embedding END,
	embedding_model = CASE WHEN memory_facts.fact = EXCLUDED.fact THEN memory_facts.embedding_model END,
	invalidated_by_version_id = COALESCE(memory_facts.invalidated_by_version_id, EXCLUDED.invalidated_by_version_id)`

	// mgSearchFactsQuery fuses a keyword list and a meaning list of the facts
	// in the caught-up repositories the search may read, by reciprocal rank.
	// Parameters: $1 keyword query, $2-$5 the scope as in searchMemoriesQuery,
	// $6 query vector or NULL, $7 embedding model, $8 minimum cosine
	// similarity, $9 candidates per list, $10 rows to return. The meaning
	// list is an exact scan of the scope's facts: an index would cut the
	// candidates before the access filter.
	mgSearchFactsQuery = `WITH scope AS (
	SELECT sr.id, sr.name, ns.slug
	FROM source_repositories sr
	JOIN namespaces ns ON ns.id = sr.namespace_id
	JOIN memory_graph_repos g ON g.source_repository_id = sr.id AND g.caught_up_at IS NOT NULL
	WHERE sr.deleted_at IS NULL AND ` + memorySearchAccess + `
),
kw AS (
	SELECT f.id, row_number() OVER (ORDER BY ts_rank(f.search_vector, q.tsq) DESC, f.id) AS r
	FROM (SELECT websearch_to_tsquery('english', $1) AS tsq) q
	JOIN memory_facts f ON f.search_vector @@ q.tsq
	JOIN scope s ON s.id = f.source_repository_id
	ORDER BY r LIMIT $9
),
vec AS (
	SELECT f.id, row_number() OVER (ORDER BY f.embedding <=> $6::vector, f.id) AS r
	FROM memory_facts f
	JOIN scope s ON s.id = f.source_repository_id
	WHERE $6::vector IS NOT NULL AND f.embedding IS NOT NULL AND f.embedding_model = $7
	  AND 1 - (f.embedding <=> $6::vector) >= $8
	ORDER BY r LIMIT $9
),
fused AS (
	SELECT id, SUM(1.0 / (60 + r)) AS score
	FROM (SELECT id, r FROM kw UNION ALL SELECT id, r FROM vec) u
	GROUP BY id
)
SELECT f.id, f.source_repository_id, s.name, s.slug, fused.score
FROM fused
JOIN memory_facts f ON f.id = fused.id
JOIN scope s ON s.id = f.source_repository_id
ORDER BY fused.score DESC, f.updated_at DESC, f.id DESC
LIMIT $10`

	// mgFactsToEmbedQuery finds the facts with no embedding or one from
	// another model, oldest first, in the repositories that still exist.
	mgFactsToEmbedQuery = `SELECT f.id, f.fact
	FROM memory_facts f
	JOIN source_repositories sr ON sr.id = f.source_repository_id AND sr.deleted_at IS NULL
	WHERE f.embedding IS NULL OR f.embedding_model <> $1
	ORDER BY f.created_at, f.id
	LIMIT $2`

	// mgSetFactEmbeddingQuery writes an embedding only while the fact still
	// has the text that was embedded. It leaves updated_at alone: the text did
	// not change.
	mgSetFactEmbeddingQuery = `UPDATE memory_facts SET embedding = $3::vector, embedding_model = $4
	WHERE id = $1 AND fact = $2`

	mgDeleteFactSourcesQuery = `DELETE FROM memory_fact_sources WHERE fact_id = $1`

	mgInsertFactSourceQuery = `INSERT INTO memory_fact_sources (fact_id, version_id) VALUES ($1, $2)
	ON CONFLICT DO NOTHING`

	mgMarkIngestedQuery = `UPDATE memory_graph_versions
	SET state = 'ingested', skip_reason = NULL, episode_id = $2, ingested_at = now(), last_error = NULL, next_attempt_at = NULL
	WHERE version_id = $1`

	// mgSetCurationDueQuery also zeroes the failure count: an ingest or an
	// accepted proposal is new content, which deserves a prompt retry.
	mgSetCurationDueQuery = `UPDATE memory_graph_repos SET curation_due_at = $2, curation_failures = 0, updated_at = now()
	WHERE source_repository_id = $1`

	mgMarkRetryQuery = `UPDATE memory_graph_versions SET attempts = $2, next_attempt_at = $3, last_error = $4
	WHERE version_id = $1`

	mgMarkFailedQuery = `UPDATE memory_graph_versions
	SET state = 'failed', attempts = $2, last_error = $3, next_attempt_at = NULL
	WHERE version_id = $1`

	mgMarkSkippedQuery = `UPDATE memory_graph_versions SET state = 'skipped', skip_reason = $2, next_attempt_at = NULL
	WHERE version_id = $1`

	mgEpisodesBeforeQuery = `SELECT g.episode_id, g.version_id, g.memory_file_id
	FROM memory_graph_versions g
	JOIN memory_file_versions v ON v.id = g.version_id
	WHERE g.memory_file_id = $1 AND v.version < $2
	AND g.state = 'ingested' AND g.episode_id IS NOT NULL
	ORDER BY v.version`

	mgDeleteSourcesOfVersionsQuery = `DELETE FROM memory_fact_sources WHERE version_id = ANY($1)`

	// mgDeleteOrphanFactsQuery drops the facts no remaining version supports.
	mgDeleteOrphanFactsQuery = `DELETE FROM memory_facts f
	WHERE f.source_repository_id = $1
	AND NOT EXISTS (SELECT 1 FROM memory_fact_sources s WHERE s.fact_id = f.id)`

	mgClearEpisodesQuery = `UPDATE memory_graph_versions SET episode_id = NULL WHERE version_id = ANY($1)`

	mgMarkTombstoneQuery = `UPDATE memory_graph_versions
	SET state = 'ingested', skip_reason = NULL, ingested_at = now(), last_error = NULL, next_attempt_at = NULL
	WHERE version_id = $1`

	// mgMarkCaughtUpQuery stamps repositories that have drained their queue
	// and are not waiting on a rebuild.
	mgMarkCaughtUpQuery = `UPDATE memory_graph_repos r SET caught_up_at = $1, updated_at = now()
	WHERE r.caught_up_at IS NULL AND r.rebuild_requested_at IS NULL
	AND NOT EXISTS (SELECT 1 FROM memory_graph_versions g
		WHERE g.source_repository_id = r.source_repository_id AND g.state = 'pending')`

	mgRebuildRequestsQuery = `SELECT r.source_repository_id
	FROM memory_graph_repos r
	JOIN source_repositories sr ON sr.id = r.source_repository_id
	WHERE r.rebuild_requested_at IS NOT NULL AND sr.deleted_at IS NULL
	ORDER BY r.source_repository_id`

	mgDeleteFactsQuery = `DELETE FROM memory_facts WHERE source_repository_id = $1`

	mgDeleteVersionStatesQuery = `DELETE FROM memory_graph_versions WHERE source_repository_id = $1`

	mgSupersedeProposalsQuery = `UPDATE memory_proposals SET status = 'superseded'
	WHERE source_repository_id = $1 AND status = 'open'`

	// mgResetRepoQuery leaves generation alone: RequestRebuild already bumped it.
	mgResetRepoQuery = `UPDATE memory_graph_repos
	SET caught_up_at = NULL, rebuild_requested_at = NULL, curation_due_at = NULL, updated_at = now()
	WHERE source_repository_id = $1`

	mgLiveRepoIDsQuery = `SELECT id FROM source_repositories WHERE id = ANY($1) AND deleted_at IS NULL`

	mgDeleteRepoQuery = `DELETE FROM memory_graph_repos WHERE source_repository_id = $1`

	// mgRequestRebuildQuery upserts so a repository that never entered the
	// graph can still be rebuilt. The bump of generation tells work in flight
	// that its result is stale.
	mgRequestRebuildQuery = `INSERT INTO memory_graph_repos (source_repository_id, generation, rebuild_requested_at)
	VALUES ($1, 1, now())
	ON CONFLICT (source_repository_id) DO UPDATE SET
	generation = memory_graph_repos.generation + 1, rebuild_requested_at = now(), updated_at = now()`

	mgRetryFailedQuery = `UPDATE memory_graph_versions
	SET state = 'pending', attempts = 0, next_attempt_at = NULL, last_error = NULL
	WHERE source_repository_id = $1 AND state = 'failed'`

	// mgRepoStatusQuery counts every version with a state row; done is
	// everything that is no longer pending.
	mgRepoStatusQuery = `SELECT
	COALESCE((SELECT r.caught_up_at IS NOT NULL FROM memory_graph_repos r WHERE r.source_repository_id = $1), false),
	COUNT(*),
	COUNT(*) FILTER (WHERE g.state <> 'pending'),
	COUNT(*) FILTER (WHERE g.state = 'failed'),
	(SELECT COUNT(*) FROM memory_proposals p WHERE p.source_repository_id = $1 AND p.status = 'open')
	FROM memory_graph_versions g
	WHERE g.source_repository_id = $1`

	// mgFactFilesQuery reads each live file with the newest version the graph
	// holds (latest ingested: an episode, past the file's latest tombstone) and
	// the state of its newest version the queue tracks (not a curation version,
	// not a tombstone, past the latest tombstone).
	mgFactFilesQuery = `SELECT f.id, f.path, f.current_version_id,
	li.id, li.version,
	nw.id, nw.version, nw.state, nw.skip_reason, nw.last_error
	FROM memory_files f
	LEFT JOIN LATERAL (
		SELECT v.id, v.version FROM memory_file_versions v
		JOIN memory_graph_versions g ON g.version_id = v.id
		WHERE v.memory_file_id = f.id AND NOT v.deleted
		AND g.state = 'ingested' AND g.episode_id IS NOT NULL
		AND v.version > COALESCE((SELECT MAX(t.version) FROM memory_file_versions t WHERE t.memory_file_id = f.id AND t.deleted), 0)
		ORDER BY v.version DESC
		LIMIT 1) li ON true
	LEFT JOIN LATERAL (
		SELECT v.id, v.version, g.state, g.skip_reason, g.last_error FROM memory_file_versions v
		JOIN memory_graph_versions g ON g.version_id = v.id
		WHERE v.memory_file_id = f.id AND NOT v.deleted AND v.author <> 'curation'
		AND v.version > COALESCE((SELECT MAX(t.version) FROM memory_file_versions t WHERE t.memory_file_id = f.id AND t.deleted), 0)
		ORDER BY v.version DESC
		LIMIT 1) nw ON true
	WHERE f.source_repository_id = $1 AND f.deleted_at IS NULL
	ORDER BY f.path`

	mgFactRowsQuery = `SELECT f.id, f.fact, f.source_entity_id, f.target_entity_id, f.invalidated_by_version_id,
	f.relation, f.source_entity, f.target_entity, f.valid_at, f.invalid_at, f.updated_at,
	COALESCE(array_agg(s.version_id::text) FILTER (WHERE s.version_id IS NOT NULL), '{}')
	FROM memory_facts f
	LEFT JOIN memory_fact_sources s ON s.fact_id = f.id
	WHERE f.source_repository_id = $1
	GROUP BY f.id
	ORDER BY f.id`

	// mgFactVersionsQuery reads every version a fact cites, as a source or as
	// its invalidator. live is false for a version of a deleted file and for
	// one at or before the file's latest tombstone.
	mgFactVersionsQuery = `SELECT v.id, v.memory_file_id, f.path, v.version,
	(f.deleted_at IS NULL AND v.version > COALESCE((SELECT MAX(t.version) FROM memory_file_versions t WHERE t.memory_file_id = f.id AND t.deleted), 0))
	FROM memory_file_versions v
	JOIN memory_files f ON f.id = v.memory_file_id
	WHERE v.id IN (
		SELECT s.version_id FROM memory_fact_sources s JOIN memory_facts mf ON mf.id = s.fact_id
		WHERE mf.source_repository_id = $1
		UNION
		SELECT mf.invalidated_by_version_id FROM memory_facts mf
		WHERE mf.source_repository_id = $1 AND mf.invalidated_by_version_id IS NOT NULL)`

	// mgFactResolvedQuery pairs each fact of an accepted proposal with each
	// file it rewrote, and the number of the version that rewrote it.
	mgFactResolvedQuery = `SELECT fid, pf.memory_file_id, rv.version
	FROM memory_proposals p
	JOIN memory_proposal_files pf ON pf.proposal_id = p.id
	JOIN memory_file_versions rv ON rv.id = pf.result_version_id
	CROSS JOIN LATERAL unnest(p.fact_ids) AS fid
	WHERE p.source_repository_id = $1 AND p.status = 'accepted'`

	// mgDueCurationReposQuery lists the live repositories whose curation is
	// due and whose queue is empty: curation drafts from the facts of every
	// version, so it waits for pending ones.
	mgDueCurationReposQuery = `SELECT r.source_repository_id
	FROM memory_graph_repos r
	JOIN source_repositories sr ON sr.id = r.source_repository_id
	WHERE r.curation_due_at IS NOT NULL AND r.curation_due_at <= $1 AND sr.deleted_at IS NULL
	AND NOT EXISTS (SELECT 1 FROM memory_graph_versions g
		WHERE g.source_repository_id = r.source_repository_id AND g.state = 'pending')
	ORDER BY r.curation_due_at, r.source_repository_id`

	// mgClearCurationDueQuery clears only a due time the run started with: ingest
	// sets it to now plus the debounce, so one set during the run is later than
	// the run's start and survives.
	mgClearCurationDueQuery = `UPDATE memory_graph_repos SET curation_due_at = NULL, updated_at = now()
	WHERE source_repository_id = $1 AND curation_due_at <= $2`

	// mgRecordCurationFailureQuery counts a failed draft only while the due time
	// is one the run started with; an ingest's reschedule zeroed the count and
	// is left alone, so no row comes back.
	mgRecordCurationFailureQuery = `UPDATE memory_graph_repos SET curation_failures = curation_failures + 1, updated_at = now()
	WHERE source_repository_id = $1 AND curation_due_at <= $2
	RETURNING curation_failures`

	mgResetCurationFailuresQuery = `UPDATE memory_graph_repos SET curation_failures = 0, updated_at = now()
	WHERE source_repository_id = $1 AND curation_failures <> 0`

	// mgDeferCurationQuery moves a due time the run started with to a later one,
	// so a due time an ingest set during the run survives.
	mgDeferCurationQuery = `UPDATE memory_graph_repos SET curation_due_at = $3, updated_at = now()
	WHERE source_repository_id = $1 AND curation_due_at <= $2`

	mgOpenProposalsQuery = `SELECT id, status, reason, issue_keys, fact_ids::text[], created_at
	FROM memory_proposals
	WHERE source_repository_id = $1 AND status = 'open'
	ORDER BY created_at, id`

	mgProposalFilesQuery = `SELECT proposal_id, path, memory_file_id, base_version_id,
	(SELECT v.version FROM memory_file_versions v WHERE v.id = base_version_id),
	proposed_content, result_version_id
	FROM memory_proposal_files
	WHERE proposal_id = ANY($1)
	ORDER BY proposal_id, path`

	mgGetProposalQuery = `SELECT id, status, reason, issue_keys, fact_ids::text[], created_at
	FROM memory_proposals
	WHERE source_repository_id = $1 AND id = $2`

	// mgSetProposalStatusQuery moves a proposal only from the status the
	// caller read, so two people deciding at once do not both succeed.
	mgSetProposalStatusQuery = `UPDATE memory_proposals SET status = $3, decided_by = $4, decided_at = now()
	WHERE id = $1 AND status = $2`

	// mgRejectedIssueKeysQuery lists the issues a person turned down, so
	// curation does not draft them again.
	mgRejectedIssueKeysQuery = `SELECT DISTINCT unnest(issue_keys)
	FROM memory_proposals
	WHERE source_repository_id = $1 AND status = 'rejected'
	ORDER BY 1`

	mgInsertProposalQuery = `INSERT INTO memory_proposals (id, source_repository_id, status, reason, issue_keys, fact_ids, created_at)
	VALUES ($1, $2, $3, $4, $5, $6::uuid[], $7)`

	mgInsertProposalFileQuery = `INSERT INTO memory_proposal_files (proposal_id, path, memory_file_id, base_version_id, proposed_content)
	VALUES ($1, $2, $3, $4, $5)`

	// mgSupersedeProposalsByIDQuery only moves proposals still open: one a
	// person accepted or rejected meanwhile keeps its decision.
	mgSupersedeProposalsByIDQuery = `UPDATE memory_proposals SET status = 'superseded'
	WHERE id = ANY($1) AND status = 'open'`
)

// ListUndiscovered returns up to limit versions with no graph state yet, by
// version ID, from repositories that are not deleted.
func (r *MemoryGraphRepository) ListUndiscovered(ctx context.Context, limit int) ([]model.MemoryGraphCandidate, error) {
	rows, err := r.db.QueryContext(ctx, mgListUndiscoveredQuery, limit)
	if err != nil {
		return nil, fmt.Errorf("listing undiscovered memory versions: %w", err)
	}
	defer rows.Close()
	out := []model.MemoryGraphCandidate{}
	for rows.Next() {
		var c model.MemoryGraphCandidate
		if err := rows.Scan(&c.VersionID, &c.RepoID, &c.FileID, &c.Version, &c.Author,
			&c.Deleted, &c.FileDeleted, &c.LatestTombstone); err != nil {
			return nil, fmt.Errorf("scanning undiscovered memory version: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating undiscovered memory versions: %w", err)
	}
	return out, nil
}

// InsertStates records the graph state of newly discovered versions, and the
// repositories' queue rows. A version that already has a state is left alone.
func (r *MemoryGraphRepository) InsertStates(ctx context.Context, states []model.MemoryGraphStateInsert) error {
	if len(states) == 0 {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning memory graph state insert: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	seen := map[uuid.UUID]bool{}
	for _, s := range states {
		if seen[s.RepoID] {
			continue
		}
		seen[s.RepoID] = true
		if _, err := tx.ExecContext(ctx, mgInsertRepoQuery, s.RepoID); err != nil {
			return fmt.Errorf("creating memory graph repository row: %w", err)
		}
	}
	for _, s := range states {
		if _, err := tx.ExecContext(ctx, mgInsertStateQuery, s.VersionID, s.RepoID, s.FileID, s.State, s.SkipReason); err != nil {
			return fmt.Errorf("inserting memory graph version state: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing memory graph state insert: %w", err)
	}
	return nil
}

// queryUUIDs runs a query whose rows are one UUID each.
func (r *MemoryGraphRepository) queryUUIDs(ctx context.Context, what, query string, args ...any) ([]uuid.UUID, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	defer rows.Close()
	out := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning %s: %w", what, err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating %s: %w", what, err)
	}
	return out, nil
}

// ReposWithPending returns the live repositories with a pending version, by ID.
func (r *MemoryGraphRepository) ReposWithPending(ctx context.Context) ([]uuid.UUID, error) {
	return r.queryUUIDs(ctx, "listing repositories with pending memory versions", mgReposWithPendingQuery)
}

// ClaimRepo takes the repository's lease until the given time and returns its
// generation; ok is false when another worker holds an unexpired lease.
func (r *MemoryGraphRepository) ClaimRepo(ctx context.Context, repoID uuid.UUID, until time.Time) (int64, bool, error) {
	var gen int64
	err := r.db.QueryRowContext(ctx, mgClaimRepoQuery, repoID, until.UTC()).Scan(&gen)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("claiming memory graph repository: %w", err)
	}
	return gen, true, nil
}

// ReleaseRepo gives up the repository's lease.
func (r *MemoryGraphRepository) ReleaseRepo(ctx context.Context, repoID uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, mgReleaseRepoQuery, repoID); err != nil {
		return fmt.Errorf("releasing memory graph repository: %w", err)
	}
	return nil
}

// ListPending returns the repository's pending versions, by version ID.
func (r *MemoryGraphRepository) ListPending(ctx context.Context, repoID uuid.UUID) ([]model.MemoryGraphPending, error) {
	rows, err := r.db.QueryContext(ctx, mgListPendingQuery, repoID)
	if err != nil {
		return nil, fmt.Errorf("listing pending memory versions: %w", err)
	}
	defer rows.Close()
	out := []model.MemoryGraphPending{}
	for rows.Next() {
		var p model.MemoryGraphPending
		var next sql.NullTime
		if err := rows.Scan(&p.VersionID, &p.FileID, &p.Version, &p.Deleted, &p.Attempts, &next); err != nil {
			return nil, fmt.Errorf("scanning pending memory version: %w", err)
		}
		if next.Valid {
			t := next.Time.UTC()
			p.NextAttemptAt = &t
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating pending memory versions: %w", err)
	}
	return out, nil
}

// IngestInput returns what the worker sends to Graphiti for a version;
// model.ErrNotFound when the version does not exist.
func (r *MemoryGraphRepository) IngestInput(ctx context.Context, versionID uuid.UUID) (*model.MemoryGraphIngestInput, error) {
	var in model.MemoryGraphIngestInput
	var agent, session, prev sql.NullString
	err := r.db.QueryRowContext(ctx, mgIngestInputQuery, versionID).Scan(&in.VersionID, &in.RepoID, &in.FileID,
		&in.Path, &in.Content, &in.Author, &agent, &session, &in.CreatedAt, &prev)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("reading memory version for ingest: %w", err)
	}
	in.Agent = sourceRepoNullString(agent)
	in.LoomSession = sourceRepoNullString(session)
	in.PreviousEpisodeID = sourceRepoNullString(prev)
	in.CreatedAt = in.CreatedAt.UTC()
	return &in, nil
}

func scanMemoryEpisodeRefs(rows *sql.Rows) ([]model.MemoryEpisodeRef, error) {
	defer rows.Close()
	out := []model.MemoryEpisodeRef{}
	for rows.Next() {
		var e model.MemoryEpisodeRef
		if err := rows.Scan(&e.EpisodeID, &e.VersionID, &e.FileID); err != nil {
			return nil, fmt.Errorf("scanning memory episode: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating memory episodes: %w", err)
	}
	return out, nil
}

// EpisodeVersions maps Graphiti episode IDs of a repository to their versions.
// An unknown episode ID is left out.
func (r *MemoryGraphRepository) EpisodeVersions(ctx context.Context, repoID uuid.UUID, episodeIDs []string) ([]model.MemoryEpisodeRef, error) {
	rows, err := r.db.QueryContext(ctx, mgEpisodeVersionsQuery, repoID, pq.Array(episodeIDs))
	if err != nil {
		return nil, fmt.Errorf("mapping memory episodes to versions: %w", err)
	}
	return scanMemoryEpisodeRefs(rows)
}

// FileHasOpenProposal reports whether an open curation proposal rewrites the file.
func (r *MemoryGraphRepository) FileHasOpenProposal(ctx context.Context, repoID, fileID uuid.UUID) (bool, error) {
	var open bool
	if err := r.db.QueryRowContext(ctx, mgOpenProposalQuery, repoID, fileID).Scan(&open); err != nil {
		return false, fmt.Errorf("checking for an open memory proposal: %w", err)
	}
	return open, nil
}

// lockGeneration locks the repository's queue row and checks the generation
// the caller's work started under; model.ErrMemoryGraphGenerationChanged when
// a rebuild has bumped it, or the row is gone.
func lockGeneration(ctx context.Context, tx *sql.Tx, repoID uuid.UUID, generation int64) error {
	var current int64
	err := tx.QueryRowContext(ctx, mgGenerationQuery, repoID).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ErrMemoryGraphGenerationChanged
	}
	if err != nil {
		return fmt.Errorf("locking memory graph repository: %w", err)
	}
	if current != generation {
		return model.ErrMemoryGraphGenerationChanged
	}
	return nil
}

// execOne runs a statement that must change exactly one row.
func execOne(ctx context.Context, tx *sql.Tx, what, query string, args ...any) error {
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	} else if n != 1 {
		return fmt.Errorf("%s: %d rows changed, want 1", what, n)
	}
	return nil
}

// ApplyIngest records an ingested version, with the facts Graphiti returned
// for it, in one transaction. model.ErrMemoryGraphGenerationChanged when a
// rebuild started since the work began; nothing is written then.
func (r *MemoryGraphRepository) ApplyIngest(ctx context.Context, a model.MemoryGraphIngestApply) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning memory graph ingest: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	if err := lockGeneration(ctx, tx, a.RepoID, a.Generation); err != nil {
		return err
	}
	for _, f := range a.Facts {
		if _, err := tx.ExecContext(ctx, mgUpsertFactQuery, f.ID, a.RepoID, f.Fact, f.Relation,
			f.SourceEntityID, f.SourceEntity, f.TargetEntityID, f.TargetEntity,
			memoryGraphNullTime(f.ValidAt), memoryGraphNullTime(f.InvalidAt), f.InvalidatedBy); err != nil {
			return fmt.Errorf("upserting memory fact: %w", err)
		}
		if _, err := tx.ExecContext(ctx, mgDeleteFactSourcesQuery, f.ID); err != nil {
			return fmt.Errorf("clearing memory fact sources: %w", err)
		}
		for _, src := range f.Sources {
			if _, err := tx.ExecContext(ctx, mgInsertFactSourceQuery, f.ID, src); err != nil {
				return fmt.Errorf("inserting memory fact source: %w", err)
			}
		}
	}
	if err := execOne(ctx, tx, "marking memory version ingested", mgMarkIngestedQuery, a.VersionID, a.EpisodeID); err != nil {
		return err
	}
	if a.CurationDueAt != nil {
		if _, err := tx.ExecContext(ctx, mgSetCurationDueQuery, a.RepoID, a.CurationDueAt.UTC()); err != nil {
			return fmt.Errorf("scheduling memory curation: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing memory graph ingest: %w", err)
	}
	return nil
}

// memoryGraphNullTime passes a nullable time to the driver in UTC.
func memoryGraphNullTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC()
}

// MarkRetry keeps a version pending for another attempt after next.
func (r *MemoryGraphRepository) MarkRetry(ctx context.Context, versionID uuid.UUID, attempts int, next time.Time, lastErr string) error {
	if _, err := r.db.ExecContext(ctx, mgMarkRetryQuery, versionID, attempts, next.UTC(), lastErr); err != nil {
		return fmt.Errorf("marking memory version for retry: %w", err)
	}
	return nil
}

// MarkFailed gives up on a version.
func (r *MemoryGraphRepository) MarkFailed(ctx context.Context, versionID uuid.UUID, attempts int, lastErr string) error {
	if _, err := r.db.ExecContext(ctx, mgMarkFailedQuery, versionID, attempts, lastErr); err != nil {
		return fmt.Errorf("marking memory version failed: %w", err)
	}
	return nil
}

// MarkSkipped leaves a version out of the graph, for one of the model.MemorySkip* reasons.
func (r *MemoryGraphRepository) MarkSkipped(ctx context.Context, versionID uuid.UUID, reason string) error {
	if _, err := r.db.ExecContext(ctx, mgMarkSkippedQuery, versionID, reason); err != nil {
		return fmt.Errorf("marking memory version skipped: %w", err)
	}
	return nil
}

// IngestedEpisodesBefore returns the file's episodes still held by the graph
// for versions below the given one, oldest first.
func (r *MemoryGraphRepository) IngestedEpisodesBefore(ctx context.Context, fileID uuid.UUID, version int) ([]model.MemoryEpisodeRef, error) {
	rows, err := r.db.QueryContext(ctx, mgEpisodesBeforeQuery, fileID, version)
	if err != nil {
		return nil, fmt.Errorf("listing ingested memory episodes: %w", err)
	}
	return scanMemoryEpisodeRefs(rows)
}

// ApplyRemoval records a tombstone's removal of earlier versions from the
// graph in one transaction: their fact sources go, facts left with no source
// go, and the versions lose their episode. model.ErrMemoryGraphGenerationChanged
// when a rebuild started since the work began; nothing is written then.
func (r *MemoryGraphRepository) ApplyRemoval(ctx context.Context, a model.MemoryGraphRemovalApply) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning memory graph removal: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	if err := lockGeneration(ctx, tx, a.RepoID, a.Generation); err != nil {
		return err
	}
	removed := pq.Array(a.RemovedVersionIDs)
	if _, err := tx.ExecContext(ctx, mgDeleteSourcesOfVersionsQuery, removed); err != nil {
		return fmt.Errorf("deleting memory fact sources: %w", err)
	}
	if _, err := tx.ExecContext(ctx, mgDeleteOrphanFactsQuery, a.RepoID); err != nil {
		return fmt.Errorf("deleting orphaned memory facts: %w", err)
	}
	if _, err := tx.ExecContext(ctx, mgClearEpisodesQuery, removed); err != nil {
		return fmt.Errorf("clearing removed memory episodes: %w", err)
	}
	if err := execOne(ctx, tx, "marking memory tombstone ingested", mgMarkTombstoneQuery, a.TombstoneID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing memory graph removal: %w", err)
	}
	return nil
}

// MarkCaughtUp stamps the repositories whose queue has drained, that are not
// waiting on a rebuild and have not been stamped yet.
func (r *MemoryGraphRepository) MarkCaughtUp(ctx context.Context, now time.Time) error {
	if _, err := r.db.ExecContext(ctx, mgMarkCaughtUpQuery, now.UTC()); err != nil {
		return fmt.Errorf("marking memory graph repositories caught up: %w", err)
	}
	return nil
}

// RebuildRequests returns the live repositories waiting on a rebuild, by ID.
func (r *MemoryGraphRepository) RebuildRequests(ctx context.Context) ([]uuid.UUID, error) {
	return r.queryUUIDs(ctx, "listing memory graph rebuild requests", mgRebuildRequestsQuery)
}

// clearMemoryGraph drops what the graph holds for a repository: its facts
// (their sources cascade), its version states, and its open proposals, which
// are superseded and kept as history.
func clearMemoryGraph(ctx context.Context, tx *sql.Tx, repoID uuid.UUID) error {
	for _, step := range []struct{ what, query string }{
		{"deleting memory facts", mgDeleteFactsQuery},
		{"deleting memory version states", mgDeleteVersionStatesQuery},
		{"superseding open memory proposals", mgSupersedeProposalsQuery},
	} {
		if _, err := tx.ExecContext(ctx, step.query, repoID); err != nil {
			return fmt.Errorf("%s: %w", step.what, err)
		}
	}
	return nil
}

// ResetRepo empties the repository's graph state so discovery starts over,
// and clears its rebuild request. The generation stays as RequestRebuild left it.
func (r *MemoryGraphRepository) ResetRepo(ctx context.Context, repoID uuid.UUID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning memory graph reset: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	if err := clearMemoryGraph(ctx, tx, repoID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, mgResetRepoQuery, repoID); err != nil {
		return fmt.Errorf("resetting memory graph repository: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing memory graph reset: %w", err)
	}
	return nil
}

// LiveRepoIDs returns which of the given repositories exist and are not deleted.
func (r *MemoryGraphRepository) LiveRepoIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	live, err := r.queryUUIDs(ctx, "checking live repositories", mgLiveRepoIDsQuery, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]bool, len(live))
	for _, id := range live {
		out[id] = true
	}
	return out, nil
}

// ForgetRepo drops everything the graph holds for a repository, its queue row
// included. Proposals stay as history; open ones become superseded.
func (r *MemoryGraphRepository) ForgetRepo(ctx context.Context, repoID uuid.UUID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning memory graph forget: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	if err := clearMemoryGraph(ctx, tx, repoID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, mgDeleteRepoQuery, repoID); err != nil {
		return fmt.Errorf("deleting memory graph repository row: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing memory graph forget: %w", err)
	}
	return nil
}

// RequestRebuild asks for the repository's graph to be rebuilt from its
// memory versions: the queue row is created if needed, its generation is
// bumped, and the worker's next tick clears and re-ingests.
func (r *MemoryGraphRepository) RequestRebuild(ctx context.Context, repoID uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, mgRequestRebuildQuery, repoID); err != nil {
		return fmt.Errorf("requesting a memory graph rebuild: %w", err)
	}
	return nil
}

// RetryFailed puts the repository's failed versions back in the queue and
// returns how many.
func (r *MemoryGraphRepository) RetryFailed(ctx context.Context, repoID uuid.UUID) (int, error) {
	res, err := r.db.ExecContext(ctx, mgRetryFailedQuery, repoID)
	if err != nil {
		return 0, fmt.Errorf("retrying failed memory versions: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("counting retried memory versions: %w", err)
	}
	return int(n), nil
}

// RepoStatus returns the repository's ingest progress. A repository that never
// entered the graph has the zero status.
func (r *MemoryGraphRepository) RepoStatus(ctx context.Context, repoID uuid.UUID) (*model.MemoryGraphRepoStatus, error) {
	var st model.MemoryGraphRepoStatus
	err := r.db.QueryRowContext(ctx, mgRepoStatusQuery, repoID).Scan(
		&st.CaughtUp, &st.Total, &st.Done, &st.Failed, &st.OpenProposals)
	if err != nil {
		return nil, fmt.Errorf("reading memory graph status: %w", err)
	}
	return &st, nil
}

// FactGraph reads the repository's live files, facts, the versions they cite
// and the pairs curation settled, in one snapshot.
func (r *MemoryGraphRepository) FactGraph(ctx context.Context, repoID uuid.UUID) (*model.MemoryFactGraph, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("beginning memory fact graph read: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a read-only transaction

	g := &model.MemoryFactGraph{
		Files:    []model.MemoryFactFile{},
		Facts:    []model.MemoryFactRow{},
		Versions: map[uuid.UUID]model.MemoryFactVersion{},
		Resolved: []model.MemoryResolvedPair{},
	}
	if g.Files, err = readMemoryFactFiles(ctx, tx, repoID); err != nil {
		return nil, err
	}
	if g.Facts, err = readMemoryFactRows(ctx, tx, repoID); err != nil {
		return nil, err
	}
	if err := readMemoryFactVersions(ctx, tx, repoID, g.Versions); err != nil {
		return nil, err
	}
	if g.Resolved, err = readMemoryResolvedPairs(ctx, tx, repoID); err != nil {
		return nil, err
	}
	return g, nil
}

func readMemoryFactFiles(ctx context.Context, tx *sql.Tx, repoID uuid.UUID) ([]model.MemoryFactFile, error) {
	rows, err := tx.QueryContext(ctx, mgFactFilesQuery, repoID)
	if err != nil {
		return nil, fmt.Errorf("reading memory fact files: %w", err)
	}
	defer rows.Close()
	out := []model.MemoryFactFile{}
	for rows.Next() {
		var f model.MemoryFactFile
		var curr, liID, nwID uuid.NullUUID
		var liVersion, nwVersion sql.NullInt64
		var nwState, nwSkip, nwErr sql.NullString
		if err := rows.Scan(&f.FileID, &f.Path, &curr, &liID, &liVersion,
			&nwID, &nwVersion, &nwState, &nwSkip, &nwErr); err != nil {
			return nil, fmt.Errorf("scanning memory fact file: %w", err)
		}
		f.CurrentVersionID = curr.UUID
		if liID.Valid {
			// A latest ingested version is live: the query keeps only versions
			// past the file's latest tombstone, of a file that is not deleted.
			f.LatestIngested = &model.MemoryFactVersion{
				ID: liID.UUID, FileID: f.FileID, Path: f.Path, Version: int(liVersion.Int64), Live: true,
			}
		}
		if nwID.Valid {
			f.Newest = &model.MemoryFactFileState{
				VersionID: nwID.UUID, Version: int(nwVersion.Int64), State: nwState.String, SkipReason: nwSkip.String,
				LastError: sourceRepoNullString(nwErr),
			}
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating memory fact files: %w", err)
	}
	return out, nil
}

func readMemoryFactRows(ctx context.Context, tx *sql.Tx, repoID uuid.UUID) ([]model.MemoryFactRow, error) {
	rows, err := tx.QueryContext(ctx, mgFactRowsQuery, repoID)
	if err != nil {
		return nil, fmt.Errorf("reading memory facts: %w", err)
	}
	defer rows.Close()
	out := []model.MemoryFactRow{}
	for rows.Next() {
		var f model.MemoryFactRow
		var inv uuid.NullUUID
		var validAt, invalidAt sql.NullTime
		var sources pq.StringArray
		if err := rows.Scan(&f.ID, &f.Fact, &f.SourceEntityID, &f.TargetEntityID, &inv,
			&f.Relation, &f.SourceEntity, &f.TargetEntity, &validAt, &invalidAt, &f.UpdatedAt, &sources); err != nil {
			return nil, fmt.Errorf("scanning memory fact: %w", err)
		}
		f.UpdatedAt = f.UpdatedAt.UTC()
		if validAt.Valid {
			t := validAt.Time.UTC()
			f.ValidAt = &t
		}
		if invalidAt.Valid {
			t := invalidAt.Time.UTC()
			f.InvalidAt = &t
		}
		if inv.Valid {
			id := inv.UUID
			f.InvalidatedBy = &id
		}
		f.Sources = make([]uuid.UUID, 0, len(sources))
		for _, s := range sources {
			id, err := uuid.Parse(s)
			if err != nil {
				return nil, fmt.Errorf("parsing memory fact source %q: %w", s, err)
			}
			f.Sources = append(f.Sources, id)
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating memory facts: %w", err)
	}
	return out, nil
}

func readMemoryFactVersions(ctx context.Context, tx *sql.Tx, repoID uuid.UUID, into map[uuid.UUID]model.MemoryFactVersion) error {
	rows, err := tx.QueryContext(ctx, mgFactVersionsQuery, repoID)
	if err != nil {
		return fmt.Errorf("reading memory fact versions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var v model.MemoryFactVersion
		if err := rows.Scan(&v.ID, &v.FileID, &v.Path, &v.Version, &v.Live); err != nil {
			return fmt.Errorf("scanning memory fact version: %w", err)
		}
		into[v.ID] = v
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterating memory fact versions: %w", err)
	}
	return nil
}

func readMemoryResolvedPairs(ctx context.Context, tx *sql.Tx, repoID uuid.UUID) ([]model.MemoryResolvedPair, error) {
	rows, err := tx.QueryContext(ctx, mgFactResolvedQuery, repoID)
	if err != nil {
		return nil, fmt.Errorf("reading resolved memory facts: %w", err)
	}
	defer rows.Close()
	out := []model.MemoryResolvedPair{}
	for rows.Next() {
		var p model.MemoryResolvedPair
		if err := rows.Scan(&p.FactID, &p.FileID, &p.CurationVersion); err != nil {
			return nil, fmt.Errorf("scanning resolved memory fact: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating resolved memory facts: %w", err)
	}
	return out, nil
}

// DueCurationRepos returns the live repositories whose curation is due at
// now and that have no version still pending, oldest due first.
func (r *MemoryGraphRepository) DueCurationRepos(ctx context.Context, now time.Time) ([]uuid.UUID, error) {
	return r.queryUUIDs(ctx, "listing repositories due for memory curation", mgDueCurationReposQuery, now.UTC())
}

// SetCurationDue schedules the repository's curation for at.
func (r *MemoryGraphRepository) SetCurationDue(ctx context.Context, repoID uuid.UUID, at time.Time) error {
	if _, err := r.db.ExecContext(ctx, mgSetCurationDueQuery, repoID, at.UTC()); err != nil {
		return fmt.Errorf("scheduling memory curation: %w", err)
	}
	return nil
}

// ClearCurationDue marks the repository's curation done until the next ingest
// schedules it again, unless it was scheduled after startedAt, when the run
// that is finishing began.
func (r *MemoryGraphRepository) ClearCurationDue(ctx context.Context, repoID uuid.UUID, startedAt time.Time) error {
	if _, err := r.db.ExecContext(ctx, mgClearCurationDueQuery, repoID, startedAt.UTC()); err != nil {
		return fmt.Errorf("clearing memory curation due: %w", err)
	}
	return nil
}

// RecordCurationFailure counts one more failed draft for the repository and
// returns the consecutive count, or 0 when its due time is later than startedAt
// (an ingest rescheduled curation during the run, which zeroed the count).
func (r *MemoryGraphRepository) RecordCurationFailure(ctx context.Context, repoID uuid.UUID, startedAt time.Time) (int, error) {
	var n int
	err := r.db.QueryRowContext(ctx, mgRecordCurationFailureQuery, repoID, startedAt.UTC()).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("recording memory curation failure: %w", err)
	}
	return n, nil
}

// ResetCurationFailures zeroes the repository's consecutive draft failures
// after a draft came back.
func (r *MemoryGraphRepository) ResetCurationFailures(ctx context.Context, repoID uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, mgResetCurationFailuresQuery, repoID); err != nil {
		return fmt.Errorf("resetting memory curation failures: %w", err)
	}
	return nil
}

// DeferCuration moves the repository's curation due time to at, unless it was
// scheduled after startedAt, when the run that is deferring it began.
func (r *MemoryGraphRepository) DeferCuration(ctx context.Context, repoID uuid.UUID, startedAt, at time.Time) error {
	if _, err := r.db.ExecContext(ctx, mgDeferCurationQuery, repoID, startedAt.UTC(), at.UTC()); err != nil {
		return fmt.Errorf("deferring memory curation: %w", err)
	}
	return nil
}

// OpenProposals returns the repository's open curation proposals with their
// files, oldest first.
func (r *MemoryGraphRepository) OpenProposals(ctx context.Context, repoID uuid.UUID) ([]model.MemoryProposal, error) {
	rows, err := r.db.QueryContext(ctx, mgOpenProposalsQuery, repoID)
	if err != nil {
		return nil, fmt.Errorf("listing open memory proposals: %w", err)
	}
	defer rows.Close()
	out := []model.MemoryProposal{}
	for rows.Next() {
		p, err := scanMemoryProposal(rows, repoID)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating open memory proposals: %w", err)
	}
	if err := r.attachProposalFiles(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetProposal returns one of the repository's proposals, whatever its status,
// with its files; model.ErrNotFound when the repository has no such proposal.
func (r *MemoryGraphRepository) GetProposal(ctx context.Context, repoID, id uuid.UUID) (*model.MemoryProposal, error) {
	p, err := scanMemoryProposal(r.db.QueryRowContext(ctx, mgGetProposalQuery, repoID, id), repoID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	one := []model.MemoryProposal{*p}
	if err := r.attachProposalFiles(ctx, one); err != nil {
		return nil, err
	}
	return &one[0], nil
}

// SetProposalStatus moves a proposal from one status to another, recording
// who decided it; model.ErrConflict when it is not in the from status.
func (r *MemoryGraphRepository) SetProposalStatus(ctx context.Context, id uuid.UUID, from, to string, userID uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, mgSetProposalStatusQuery, id, from, to, userID)
	if err != nil {
		return fmt.Errorf("setting memory proposal status: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("setting memory proposal status: %w", err)
	}
	if n == 0 {
		return model.ErrConflict
	}
	return nil
}

// scanMemoryProposal reads a proposal's own columns; its Files are empty.
func scanMemoryProposal(s interface{ Scan(dest ...any) error }, repoID uuid.UUID) (*model.MemoryProposal, error) {
	p := model.MemoryProposal{RepoID: repoID, Files: []model.MemoryProposalFile{}}
	var keys, factIDs pq.StringArray
	if err := s.Scan(&p.ID, &p.Status, &p.Reason, &keys, &factIDs, &p.CreatedAt); err != nil {
		return nil, fmt.Errorf("scanning memory proposal: %w", err)
	}
	p.IssueKeys = []string(keys)
	p.FactIDs = make([]uuid.UUID, 0, len(factIDs))
	for _, str := range factIDs {
		id, err := uuid.Parse(str)
		if err != nil {
			return nil, fmt.Errorf("parsing memory proposal fact %q: %w", str, err)
		}
		p.FactIDs = append(p.FactIDs, id)
	}
	return &p, nil
}

// attachProposalFiles reads the files of the proposals into their Files.
func (r *MemoryGraphRepository) attachProposalFiles(ctx context.Context, proposals []model.MemoryProposal) error {
	if len(proposals) == 0 {
		return nil
	}
	byID := make(map[uuid.UUID]int, len(proposals))
	ids := make([]string, 0, len(proposals))
	for i, p := range proposals {
		byID[p.ID] = i
		ids = append(ids, p.ID.String())
	}
	frows, err := r.db.QueryContext(ctx, mgProposalFilesQuery, pq.Array(ids))
	if err != nil {
		return fmt.Errorf("listing memory proposal files: %w", err)
	}
	defer frows.Close()
	for frows.Next() {
		var pid uuid.UUID
		var f model.MemoryProposalFile
		var baseVersion sql.NullInt64
		var result uuid.NullUUID
		if err := frows.Scan(&pid, &f.Path, &f.FileID, &f.BaseVersionID, &baseVersion, &f.ProposedContent, &result); err != nil {
			return fmt.Errorf("scanning memory proposal file: %w", err)
		}
		f.BaseVersion = int(baseVersion.Int64)
		if result.Valid {
			id := result.UUID
			f.ResultVersionID = &id
		}
		i := byID[pid]
		proposals[i].Files = append(proposals[i].Files, f)
	}
	if err := frows.Err(); err != nil {
		return fmt.Errorf("iterating memory proposal files: %w", err)
	}
	return nil
}

// RejectedIssueKeys returns the issue keys of the repository's rejected
// proposals, sorted.
func (r *MemoryGraphRepository) RejectedIssueKeys(ctx context.Context, repoID uuid.UUID) ([]string, error) {
	rows, err := r.db.QueryContext(ctx, mgRejectedIssueKeysQuery, repoID)
	if err != nil {
		return nil, fmt.Errorf("listing rejected memory issue keys: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, fmt.Errorf("scanning rejected memory issue key: %w", err)
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating rejected memory issue keys: %w", err)
	}
	return out, nil
}

// CreateProposal stores a proposal and its files in one transaction. The
// caller sets the ID and the status.
func (r *MemoryGraphRepository) CreateProposal(ctx context.Context, p model.MemoryProposal) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning memory proposal create: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	keys := p.IssueKeys
	if keys == nil {
		keys = []string{}
	}
	factIDs := make([]string, 0, len(p.FactIDs))
	for _, id := range p.FactIDs {
		factIDs = append(factIDs, id.String())
	}
	if _, err := tx.ExecContext(ctx, mgInsertProposalQuery, p.ID, p.RepoID, p.Status, p.Reason,
		pq.Array(keys), pq.Array(factIDs), p.CreatedAt.UTC()); err != nil {
		return fmt.Errorf("inserting memory proposal: %w", err)
	}
	for _, f := range p.Files {
		if _, err := tx.ExecContext(ctx, mgInsertProposalFileQuery, p.ID, f.Path, f.FileID,
			f.BaseVersionID, f.ProposedContent); err != nil {
			return fmt.Errorf("inserting memory proposal file: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing memory proposal create: %w", err)
	}
	return nil
}

// SupersedeProposals marks the given proposals superseded, those still open
// only.
func (r *MemoryGraphRepository) SupersedeProposals(ctx context.Context, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	strs := make([]string, len(ids))
	for i, id := range ids {
		strs[i] = id.String()
	}
	if _, err := r.db.ExecContext(ctx, mgSupersedeProposalsByIDQuery, pq.Array(strs)); err != nil {
		return fmt.Errorf("superseding memory proposals: %w", err)
	}
	return nil
}

// memoryFactKeywordQuery turns free text into a websearch_to_tsquery input
// that matches a fact holding any of the words: the words are joined with
// `or`, and quotes, leading `-` and a bare `or` are dropped so none of them
// changes the meaning of the join. websearch_to_tsquery never raises on its
// input, so the result is safe to pass as a parameter.
func memoryFactKeywordQuery(q string) string {
	words := []string{}
	for _, w := range strings.Fields(q) {
		w = strings.TrimLeft(strings.ReplaceAll(w, `"`, ""), "-")
		if w == "" || strings.EqualFold(w, "or") {
			continue
		}
		words = append(words, w)
	}
	return strings.Join(words, " or ")
}

// memorySearchScopeArgs builds $2-$5 of a memory search, empty arrays where
// the scope has none: a nil slice would reach Postgres as NULL.
func memorySearchScopeArgs(s model.MemorySearch) []any {
	var repoArg any
	if s.RepoID != nil {
		repoArg = *s.RepoID
	}
	namespaceIDs, projectIDs := s.NamespaceIDs, s.ProjectIDs
	if namespaceIDs == nil {
		namespaceIDs = []uuid.UUID{}
	}
	if projectIDs == nil {
		projectIDs = []uuid.UUID{}
	}
	return []any{repoArg, s.All, pq.Array(namespaceIDs), pq.Array(projectIDs)}
}

// SearchFacts ranks the facts the search may read, by keyword and, when
// s.Vector is set, by meaning. It returns a non-nil slice.
func (r *MemoryGraphRepository) SearchFacts(ctx context.Context, s model.MemoryFactSearch) ([]model.MemoryFactSearchHit, error) {
	var vecArg any
	if s.Vector != nil {
		vecArg = vectorToString(s.Vector)
	}
	args := []any{memoryFactKeywordQuery(s.Query)}
	args = append(args, memorySearchScopeArgs(s.MemorySearch)...)
	args = append(args, vecArg, s.Model, s.MinSimilarity, s.Pool, s.Limit)
	rows, err := r.db.QueryContext(ctx, mgSearchFactsQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("searching memory facts: %w", err)
	}
	defer rows.Close()

	hits := []model.MemoryFactSearchHit{}
	for rows.Next() {
		var h model.MemoryFactSearchHit
		if err := rows.Scan(&h.FactID, &h.RepoID, &h.RepoName, &h.NamespaceSlug, &h.Score); err != nil {
			return nil, fmt.Errorf("searching memory facts: scanning row: %w", err)
		}
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("searching memory facts: %w", err)
	}
	return hits, nil
}

// FactsToEmbed returns up to limit facts that have no embedding from
// embedModel, oldest first.
func (r *MemoryGraphRepository) FactsToEmbed(ctx context.Context, embedModel string, limit int) ([]model.MemoryFactText, error) {
	rows, err := r.db.QueryContext(ctx, mgFactsToEmbedQuery, embedModel, limit)
	if err != nil {
		return nil, fmt.Errorf("listing memory facts to embed: %w", err)
	}
	defer rows.Close()

	facts := []model.MemoryFactText{}
	for rows.Next() {
		var f model.MemoryFactText
		if err := rows.Scan(&f.ID, &f.Fact); err != nil {
			return nil, fmt.Errorf("listing memory facts to embed: scanning row: %w", err)
		}
		facts = append(facts, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing memory facts to embed: %w", err)
	}
	return facts, nil
}

// SetFactEmbedding writes the vector only while the fact's text is still
// fact; false when it changed or the fact is gone.
func (r *MemoryGraphRepository) SetFactEmbedding(ctx context.Context, id uuid.UUID, fact string, vec []float32, embedModel string) (bool, error) {
	res, err := r.db.ExecContext(ctx, mgSetFactEmbeddingQuery, id, fact, vectorToString(vec), embedModel)
	if err != nil {
		return false, fmt.Errorf("setting memory fact embedding: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("setting memory fact embedding: %w", err)
	}
	return n == 1, nil
}
