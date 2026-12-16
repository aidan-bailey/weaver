package repository

import (
	"strings"
	"testing"
)

// The CI sync queries run only against Postgres, which no Go test here
// reaches, so these pin the clauses the guarantees rest on; TestDB_CI* (make
// test-db) runs the queries themselves.

func TestCIQueries_UseWantedPredicate(t *testing.T) {
	for name, q := range map[string]string{
		"ciClaimDueQuery":    ciClaimDueQuery,
		"ciRequestSyncQuery": ciRequestSyncQuery,
	} {
		for _, want := range []string{wantedJoin, "sr.deleted_at IS NULL", "sr.provider = 'github'"} {
			if !strings.Contains(q, want) {
				t.Errorf("%s lacks %q", name, want)
			}
		}
	}
}

func TestCIClaimDueQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"github_ci_syncs.lease_until IS NULL OR github_ci_syncs.lease_until < now()",
		"s.lease_until IS NULL OR s.lease_until < now()",
		"s.sync_requested_at > s.last_attempt_at",
		"NOT s.anonymous AND NOT s.caught_up AND s.status <> 'error'",
		"NOT s.anonymous AND s.active AND s.last_attempt_at < $2::timestamptz",
		"CASE WHEN s.anonymous THEN $3::timestamptz ELSE $1::timestamptz END",
		"$4::bool OR NOT COALESCE(s.anonymous, false)",
		"NULLS FIRST",
		"LIMIT 1\n\tFOR NO KEY UPDATE OF sr SKIP LOCKED",
		"ORDER BY (s.sync_requested_at IS NOT NULL AND (s.last_attempt_at IS NULL OR s.sync_requested_at > s.last_attempt_at)) DESC",
	} {
		if !strings.Contains(ciClaimDueQuery, want) {
			t.Errorf("ciClaimDueQuery lacks %q", want)
		}
	}
}

func TestCIRecordResultQuery_ChecksTokenAndReleasesLease(t *testing.T) {
	for _, want := range []string{"lease_token = $2", "lease_token = NULL", "lease_until = NULL", "$7::bigint[]"} {
		if !strings.Contains(ciRecordResultQuery, want) {
			t.Errorf("ciRecordResultQuery lacks %q", want)
		}
	}
}

func TestCIUpsertQueries_WriteOnlyWhatChanged(t *testing.T) {
	for name, q := range map[string]string{"ciUpsertRunQuery": ciUpsertRunQuery, "ciUpsertJobQuery": ciUpsertJobQuery} {
		if !strings.Contains(q, "IS DISTINCT FROM") {
			t.Errorf("%s writes an unchanged row", name)
		}
	}
	if !strings.Contains(ciUpsertRunQuery, "jobs_wanted = github_ci_runs.jobs_wanted OR EXCLUDED.jobs_wanted") {
		t.Error("ciUpsertRunQuery can clear jobs_wanted")
	}
	// A run with no conclusion must not make jobs_wanted NULL.
	if !strings.Contains(ciUpsertRunQuery, "COALESCE($12::text IN (") {
		t.Error("ciUpsertRunQuery's jobs_wanted is NULL for a completed run with no conclusion")
	}
	// A stored job keeps its log.
	for _, kept := range []string{"log_excerpt", "log_truncated", "log_attempts"} {
		if strings.Contains(ciUpsertJobQuery[strings.Index(ciUpsertJobQuery, "DO UPDATE"):], kept) {
			t.Errorf("ciUpsertJobQuery rewrites %s of a stored job", kept)
		}
	}
}

func TestCIPruneQuery_OnlyDeletedRepositoriesWithAFreeLease(t *testing.T) {
	for _, want := range []string{"sr.deleted_at IS NOT NULL", "s.lease_until IS NULL OR s.lease_until < now()", "github_updated_at < $1::timestamptz"} {
		if !strings.Contains(ciPruneQuery, want) {
			t.Errorf("ciPruneQuery lacks %q", want)
		}
	}
}

func TestCISyncStatesQuery_FiltersDeleted(t *testing.T) {
	if !strings.Contains(ciSyncStatesQuery, "sr.deleted_at IS NULL") {
		t.Error("ciSyncStatesQuery shows deleted repositories")
	}
}

func TestCIGateQuery_LeavesOutForks(t *testing.T) {
	if !strings.Contains(ciGateQuery, "WHERE NOT r.from_fork") {
		t.Error("ciGateQuery lets a fork's run set the gate")
	}
	if !strings.Contains(ciUpsertRunQuery, "from_fork = EXCLUDED.from_fork") {
		t.Error("ciUpsertRunQuery never updates from_fork")
	}
}

func TestCIUnfinishedBelowFloorQuery_SkipsRecentlyChecked(t *testing.T) {
	if !strings.Contains(ciUnfinishedBelowFloorQuery, "checked_at IS NULL OR checked_at < $4::timestamptz") {
		t.Error("ciUnfinishedBelowFloorQuery reads a stuck run on every sync")
	}
}
