package repository

import "testing"

// The pull request sync queries run only against Postgres, which no Go test
// here reaches, so these pin the clauses the guarantees rest on;
// TestDB_PullSync* (make test-db) runs the queries themselves.

func TestPullSyncClaimQuery_Shape(t *testing.T) {
	requireAll(t, "pullClaimDueQuery", pullClaimDueQuery,
		mirrorWantedSQL,
		"sr.provider = 'github'",
		"(s.lease_until IS NULL OR s.lease_until < now())",
		"github_pull_syncs.lease_until IS NULL OR github_pull_syncs.lease_until < now()",
		"FOR NO KEY UPDATE OF sr SKIP LOCKED",
		"EXISTS (SELECT 1 FROM pull_requests pr",
		"pr.state = 'open'",
		"pr.state = 'closed' AND pr.github_number IS NOT NULL AND pr.closed_at >= $2::timestamptz",
		"s.sync_requested_at > s.last_attempt_at",
		"s.last_attempt_at < $1::timestamptz",
		"ORDER BY (s.sync_requested_at IS NOT NULL AND (s.last_attempt_at IS NULL OR s.sync_requested_at > s.last_attempt_at)) DESC, s.last_attempt_at NULLS FIRST",
	)
}

func TestPullSyncRecordResultQuery_ChecksTokenAndReleasesLease(t *testing.T) {
	requireAll(t, "pullRecordResultQuery", pullRecordResultQuery,
		"lease_token = $2", "lease_token = NULL", "lease_until = NULL",
		"last_synced_at = CASE WHEN $3::text = 'ok' THEN now() ELSE last_synced_at END",
		"list_etag = NULLIF($5, '')",
	)
}

func TestPullSyncRequestSyncQuery_Shape(t *testing.T) {
	requireAll(t, "pullRequestSyncQuery", pullRequestSyncQuery,
		mirrorWantedSQL,
		"sr.provider = 'github'",
		"ON CONFLICT (source_repository_id) DO UPDATE SET sync_requested_at = now()",
		"github_pull_syncs.last_attempt_at < now() - make_interval(secs => $2)",
	)
}
