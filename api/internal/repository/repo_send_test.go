package repository

import (
	"strings"
	"testing"
)

// TestRepoSendQueries_Shape pins the clauses the send record's guarantees rest
// on. The queries are checked against Postgres with scripts/pg-scratch.sh
// (docs/claude/checking-sql-against-postgres.md), and the TestDB_RepoSend_*
// tests run them against the real table.
func TestRepoSendQueries_Shape(t *testing.T) {
	requireAll(t, "claimRepoSendQuery", claimRepoSendQuery,
		"FOR UPDATE SKIP LOCKED",
		"state = 'pending'",
		"state = 'sending' AND lease_until < now() AND attempts < $2::int",
		"ORDER BY requested_at",
		"attempts = attempts + 1",
		"state = 'sending'",
	)
	// The lock names only the row's id: a joined column would be stale after a wait.
	sub := claimRepoSendQuery[strings.Index(claimRepoSendQuery, "(SELECT"):]
	if !strings.HasPrefix(sub, "(SELECT id FROM repository_sends") || strings.Contains(sub, "JOIN") {
		t.Errorf("claimRepoSendQuery's locking select must name only id: %s", sub)
	}
	requireAll(t, "abandonRepoSendsQuery", abandonRepoSendsQuery,
		"state = 'sending'",
		"lease_until < now()",
		"attempts >= $1",
		"error_key = 'send_failed'",
		"finished_at = now()",
	)
	requireAll(t, "finishRepoSendQuery", finishRepoSendQuery,
		"state = 'sending' AND attempts = $2",
		"finished_at = now()",
		"lease_until = NULL",
	)
	requireAll(t, "latestRepoSendQuery", latestRepoSendQuery,
		"LEFT JOIN users u ON u.id = s.requested_by",
		"ORDER BY s.requested_at DESC",
		"LIMIT 1",
	)
	requireAll(t, "createRepoSendQuery", createRepoSendQuery, "pull_request_id", "$6")
	requireAll(t, "repoSendColumns", repoSendColumns, "s.pull_request_id")
}
