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
