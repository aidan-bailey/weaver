package repository

import (
	"strings"
	"testing"
)

// The memory graph queries run only against Postgres, which no Go test here
// reaches (see repo_mirror_test.go); these pin the clauses their guarantees
// rest on.

func requireContains(t *testing.T, name, q string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(q, want) {
			t.Errorf("%s lacks %q:\n%s", name, want, q)
		}
	}
}

func TestMemoryGraphQueries_DiscoveryFiltersDeletedRepos(t *testing.T) {
	requireContains(t, "mgListUndiscoveredQuery", mgListUndiscoveredQuery,
		"JOIN source_repositories sr", "sr.deleted_at IS NULL",
		"NOT EXISTS (SELECT 1 FROM memory_graph_versions", "ORDER BY v.id")
	for name, q := range map[string]string{
		"mgReposWithPendingQuery": mgReposWithPendingQuery,
		"mgRebuildRequestsQuery":  mgRebuildRequestsQuery,
		"mgLiveRepoIDsQuery":      mgLiveRepoIDsQuery,
	} {
		requireContains(t, name, q, "deleted_at IS NULL")
	}
}

func TestMemoryGraphQueries_ClaimHonoursExpiredLease(t *testing.T) {
	requireContains(t, "mgClaimRepoQuery", mgClaimRepoQuery,
		"lease_until IS NULL OR lease_until < now()", "RETURNING generation", "deleted_at IS NULL")
}

func TestMemoryGraphQueries_ApplyChecksGenerationForUpdate(t *testing.T) {
	if !strings.HasSuffix(strings.TrimSpace(mgGenerationQuery), "FOR UPDATE") {
		t.Errorf("mgGenerationQuery does not lock the repository row: %s", mgGenerationQuery)
	}
}

func TestMemoryGraphQueries_UpsertKeepsFirstInvalidator(t *testing.T) {
	requireContains(t, "mgUpsertFactQuery", mgUpsertFactQuery,
		"ON CONFLICT (id) DO UPDATE",
		"COALESCE(memory_facts.invalidated_by_version_id, EXCLUDED.invalidated_by_version_id)")
}

func TestMemoryGraphQueries_PreviousEpisodeSkipsRemoved(t *testing.T) {
	requireContains(t, "mgIngestInputQuery", mgIngestInputQuery,
		"episode_id IS NOT NULL", "state = 'ingested'", "pv.version < v.version", "ORDER BY pv.version DESC")
	requireContains(t, "mgEpisodesBeforeQuery", mgEpisodesBeforeQuery,
		"episode_id IS NOT NULL", "state = 'ingested'", "v.version < $2")
}

func TestMemoryGraphQueries_RemovalDeletesOrphanFacts(t *testing.T) {
	requireContains(t, "mgDeleteOrphanFactsQuery", mgDeleteOrphanFactsQuery,
		"NOT EXISTS (SELECT 1 FROM memory_fact_sources", "source_repository_id = $1")
	requireContains(t, "mgDeleteSourcesOfVersionsQuery", mgDeleteSourcesOfVersionsQuery, "version_id = ANY($1)")
	requireContains(t, "mgClearEpisodesQuery", mgClearEpisodesQuery, "episode_id = NULL")
}

func TestMemoryGraphQueries_CaughtUpNeedsNoPending(t *testing.T) {
	requireContains(t, "mgMarkCaughtUpQuery", mgMarkCaughtUpQuery,
		"caught_up_at IS NULL", "rebuild_requested_at IS NULL",
		"NOT EXISTS (SELECT 1 FROM memory_graph_versions", "state = 'pending'")
}

func TestMemoryGraphQueries_InsertsAreIdempotent(t *testing.T) {
	requireContains(t, "mgInsertStateQuery", mgInsertStateQuery, "ON CONFLICT (version_id) DO NOTHING")
	requireContains(t, "mgInsertRepoQuery", mgInsertRepoQuery, "ON CONFLICT DO NOTHING")
}

func TestMemoryGraphQueries_ResetKeepsGenerationAndSupersedesOpenProposals(t *testing.T) {
	requireContains(t, "mgSupersedeProposalsQuery", mgSupersedeProposalsQuery, "status = 'superseded'", "status = 'open'")
	if strings.Contains(mgResetRepoQuery, "generation") {
		t.Errorf("mgResetRepoQuery touches generation: %s", mgResetRepoQuery)
	}
	requireContains(t, "mgResetRepoQuery", mgResetRepoQuery,
		"caught_up_at = NULL", "rebuild_requested_at = NULL", "curation_due_at = NULL")
}

func TestMemoryGraphQueries_RebuildBumpsGeneration(t *testing.T) {
	requireContains(t, "mgRequestRebuildQuery", mgRequestRebuildQuery,
		"INSERT INTO memory_graph_repos", "ON CONFLICT (source_repository_id) DO UPDATE",
		"generation = memory_graph_repos.generation + 1", "rebuild_requested_at = now()")
}

func TestMemoryGraphQueries_RetryResetsFailedOnly(t *testing.T) {
	requireContains(t, "mgRetryFailedQuery", mgRetryFailedQuery,
		"state = 'pending'", "attempts = 0", "next_attempt_at = NULL", "state = 'failed'", "source_repository_id = $1")
}

func TestMemoryGraphQueries_StatusCountsPendingInTotalNotDone(t *testing.T) {
	requireContains(t, "mgRepoStatusQuery", mgRepoStatusQuery,
		"COUNT(*),", "FILTER (WHERE g.state <> 'pending')", "FILTER (WHERE g.state = 'failed')",
		"caught_up_at IS NOT NULL", "p.status = 'open'")
}

func TestMemoryGraphQueries_FactFilesSelectCurrentAndNewest(t *testing.T) {
	requireContains(t, "mgFactFilesQuery", mgFactFilesQuery,
		"f.deleted_at IS NULL", "g.state = 'ingested' AND g.episode_id IS NOT NULL", "NOT v.deleted",
		"v.author <> 'curation'", "MAX(t.version)", "t.deleted", "ORDER BY v.version DESC")
}

func TestMemoryGraphQueries_FactVersionsAreLiveOnlyPastTombstone(t *testing.T) {
	requireContains(t, "mgFactVersionsQuery", mgFactVersionsQuery,
		"f.deleted_at IS NULL AND v.version > COALESCE", "MAX(t.version)", "t.deleted",
		"memory_fact_sources", "invalidated_by_version_id")
}

func TestMemoryGraphQueries_ResolvedOnlyFromAcceptedProposals(t *testing.T) {
	requireContains(t, "mgFactResolvedQuery", mgFactResolvedQuery,
		"p.status = 'accepted'", "unnest(p.fact_ids)", "pf.result_version_id", "rv.version")
}

func TestMemoryGraphQueries_DueCurationNeedsLiveRepoAndNoPending(t *testing.T) {
	requireContains(t, "mgDueCurationReposQuery", mgDueCurationReposQuery,
		"curation_due_at <= $1", "sr.deleted_at IS NULL",
		"NOT EXISTS (SELECT 1 FROM memory_graph_versions g", "g.state = 'pending'")
	// Clearing is compare-and-clear: a due time set after the run started survives.
	requireContains(t, "mgClearCurationDueQuery", mgClearCurationDueQuery,
		"curation_due_at = NULL", "source_repository_id = $1", "curation_due_at <= $2")
}

func TestMemoryGraphQueries_CurationBackoff(t *testing.T) {
	// An ingest's or an acceptance's reschedule zeroes the failure count.
	requireContains(t, "mgSetCurationDueQuery", mgSetCurationDueQuery, "curation_due_at = $2", "curation_failures = 0")
	// Counting and deferring are compare-and-set on the due time the run
	// started with, so a due time set during the run survives.
	requireContains(t, "mgRecordCurationFailureQuery", mgRecordCurationFailureQuery,
		"curation_failures = curation_failures + 1", "source_repository_id = $1", "curation_due_at <= $2",
		"RETURNING curation_failures")
	requireContains(t, "mgDeferCurationQuery", mgDeferCurationQuery,
		"curation_due_at = $3", "source_repository_id = $1", "curation_due_at <= $2")
	requireContains(t, "mgResetCurationFailuresQuery", mgResetCurationFailuresQuery,
		"curation_failures = 0", "source_repository_id = $1", "curation_failures <> 0")
}

func TestMemoryGraphQueries_ProposalReads(t *testing.T) {
	requireContains(t, "mgOpenProposalsQuery", mgOpenProposalsQuery, "status = 'open'", "source_repository_id = $1")
	requireContains(t, "mgProposalFilesQuery", mgProposalFilesQuery, "proposal_id = ANY($1)", "memory_file_versions")
	requireContains(t, "mgRejectedIssueKeysQuery", mgRejectedIssueKeysQuery,
		"unnest(issue_keys)", "status = 'rejected'", "source_repository_id = $1")
}

func TestMemoryGraphQueries_SupersedeByIDOnlyOpen(t *testing.T) {
	requireContains(t, "mgSupersedeProposalsByIDQuery", mgSupersedeProposalsByIDQuery,
		"status = 'superseded'", "id = ANY($1)", "status = 'open'")
}

func TestMemoryGraphQueries_ProposalLookupScopedToRepo(t *testing.T) {
	requireContains(t, "mgGetProposalQuery", mgGetProposalQuery, "source_repository_id = $1", "id = $2")
}

func TestMemoryGraphQueries_SetProposalStatusGuardsFrom(t *testing.T) {
	requireContains(t, "mgSetProposalStatusQuery", mgSetProposalStatusQuery,
		"status = $3", "decided_by = $4", "decided_at = now()", "WHERE id = $1 AND status = $2")
}

func TestMemorySearchAccess_SharedByBothSearches(t *testing.T) {
	requireContains(t, "searchMemoriesQuery", searchMemoriesQuery, memorySearchAccess)
	requireContains(t, "mgSearchFactsQuery", mgSearchFactsQuery, memorySearchAccess)
	requireContains(t, "memorySearchAccess", memorySearchAccess,
		"sr.id = $2::uuid",
		"sr.namespace_id = ANY($4)",
		"psr.project_id = ANY($5)",
		"p.deleted_at IS NULL",
		"p.namespace_id = sr.namespace_id",
		"($2::uuid IS NULL AND ($3",
	)
}

func TestSearchFactsQuery_Gates(t *testing.T) {
	requireContains(t, "mgSearchFactsQuery", mgSearchFactsQuery,
		// Only a caught-up repository's facts are searchable, and not a
		// deleted repository's.
		"caught_up_at IS NOT NULL",
		"sr.deleted_at IS NULL",
		"websearch_to_tsquery('english', $1)",
		// A vector from another model is not comparable.
		"f.embedding_model = $7",
		"1 - (f.embedding <=> $6::vector) >= $8",
		"LIMIT $9",
		"1.0 / (60 + ",
		"LIMIT $10",
	)
}

func TestUpsertFactQuery_ClearsEmbeddingOnNewText(t *testing.T) {
	requireContains(t, "mgUpsertFactQuery", mgUpsertFactQuery,
		"embedding = CASE WHEN memory_facts.fact = EXCLUDED.fact THEN memory_facts.embedding END",
		"embedding_model = CASE WHEN memory_facts.fact = EXCLUDED.fact THEN memory_facts.embedding_model END",
	)
}

func TestFactsToEmbedQuery_PicksMissingAndStale(t *testing.T) {
	requireContains(t, "mgFactsToEmbedQuery", mgFactsToEmbedQuery,
		"f.embedding IS NULL OR f.embedding_model <> $1",
		"sr.deleted_at IS NULL",
		"ORDER BY f.created_at, f.id",
		"LIMIT $2",
	)
}

func TestSetFactEmbeddingQuery_OnlyUnchangedText(t *testing.T) {
	requireContains(t, "mgSetFactEmbeddingQuery", mgSetFactEmbeddingQuery,
		"WHERE id = $1 AND fact = $2")
}

func TestMemoryFactKeywordQuery(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"how do we run E2E?", "how or do or we or run or E2E?"},
		{`"dev db" -docker`, "dev or db or docker"},
		{"postgres or mysql", "postgres or mysql"},
		{`OR or -- ""`, ""},
		{"", ""},
	} {
		if got := memoryFactKeywordQuery(tc.in); got != tc.want {
			t.Errorf("memoryFactKeywordQuery(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMemoryGraphQueries_FactRowsCarryGraphColumns(t *testing.T) {
	requireContains(t, "mgFactRowsQuery", mgFactRowsQuery,
		"f.relation", "f.source_entity,", "f.target_entity,", "f.valid_at", "f.invalid_at", "f.updated_at",
		"GROUP BY f.id")
}
