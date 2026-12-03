package repository

import (
	"strings"
	"testing"
)

// The mirror queries run only against Postgres, which no Go test here
// reaches (see loom_session_test.go); these pin the clauses their guarantees
// rest on. The E2E spec repo-mirror.spec.ts exercises them for real.

const wantedJoin = "p.deleted_at IS NULL AND p.namespace_id = sr.namespace_id"

func TestMirrorQueries_UseWantedPredicate(t *testing.T) {
	for name, q := range map[string]string{
		"claimDueQuery":       claimDueQuery,
		"listPrunableQuery":   listPrunableQuery,
		"deleteMirrorQuery":   deleteMirrorQuery,
		"mirrorStatusesQuery": mirrorStatusesQuery,
		"requestSyncQuery":    requestSyncQuery,
	} {
		if !strings.Contains(q, wantedJoin) {
			t.Errorf("%s lacks the wanted predicate", name)
		}
		if !strings.Contains(q, "sr.deleted_at IS NULL") {
			t.Errorf("%s does not filter deleted repositories", name)
		}
	}
}

func TestClaimDueQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"repository_mirrors.lease_until IS NULL OR repository_mirrors.lease_until < now()",
		"m.lease_until IS NULL OR m.lease_until < now()",
		"m.sync_requested_at > m.last_attempt_at",
		"m.last_attempt_at < $1",
		"NULLS FIRST",
		"LIMIT 1",
		"last_attempt_at = now()",
	} {
		if !strings.Contains(claimDueQuery, want) {
			t.Errorf("claimDueQuery lacks %q", want)
		}
	}
}

func TestRecordQueries_CheckToken(t *testing.T) {
	for name, q := range map[string]string{"recordOKQuery": recordOKQuery, "recordErrorQuery": recordErrorQuery} {
		if !strings.Contains(q, "lease_token = $2") {
			t.Errorf("%s does not check the lease token", name)
		}
		if !strings.Contains(q, "lease_token = NULL") || !strings.Contains(q, "lease_until = NULL") {
			t.Errorf("%s does not clear the lease", name)
		}
	}
	for _, kept := range []string{"last_synced_at", "head_sha", "default_branch", "branch_count", "size_bytes"} {
		if strings.Contains(recordErrorQuery, kept) {
			t.Errorf("recordErrorQuery overwrites %s; a failure must keep the last good state", kept)
		}
	}
	if !strings.Contains(recordOKQuery, "last_synced_at = now()") || !strings.Contains(recordOKQuery, "error_key = NULL") {
		t.Error("recordOKQuery must stamp last_synced_at and clear error_key")
	}
}

func TestPruneQueries_SkipLeased(t *testing.T) {
	for name, q := range map[string]string{"listPrunableQuery": listPrunableQuery, "deleteMirrorQuery": deleteMirrorQuery} {
		if !strings.Contains(q, "NOT ("+mirrorWantedSQL+")") {
			t.Errorf("%s does not require the repository to be unwanted", name)
		}
		if !strings.Contains(q, "m.lease_until IS NULL OR m.lease_until < now()") {
			t.Errorf("%s does not skip leased mirrors", name)
		}
	}
}

func TestRequestSyncQuery_OnlyWhenWanted(t *testing.T) {
	for _, want := range []string{"WHERE " + mirrorWantedSQL, "ON CONFLICT (source_repository_id)", "sync_requested_at = now()"} {
		if !strings.Contains(requestSyncQuery, want) {
			t.Errorf("requestSyncQuery lacks %q", want)
		}
	}
}
