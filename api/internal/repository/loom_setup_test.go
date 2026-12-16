package repository

import (
	"strings"
	"testing"
)

// TestLoomSetupQueries_Shape pins the clauses the set-up state's guarantees
// rest on. The queries are checked against Postgres with scripts/pg-scratch.sh
// (docs/claude/checking-sql-against-postgres.md).
func TestLoomSetupQueries_Shape(t *testing.T) {
	requireAll(t, "listDueLoomSetupsQuery", listDueLoomSetupsQuery,
		"sr.deleted_at IS NULL",
		"sr.loom_workspace IS NULL",
		"m.last_synced_at IS NOT NULL",
		mirrorWantedSQL,
		"s.next_attempt_at <= $1",
		"ORDER BY s.next_attempt_at, s.source_repository_id",
	)
	requireAll(t, "completeLoomSetupQuery", completeLoomSetupQuery,
		"loom_workspace IS NULL",
		"deleted_at IS NULL",
		"DELETE FROM repository_loom_setups",
	)
	requireAll(t, "requestLoomSetupQuery", requestLoomSetupQuery,
		"ON CONFLICT (source_repository_id) DO UPDATE",
	)
	requireAll(t, "postponeLoomSetupQuery", postponeLoomSetupQuery,
		"SET next_attempt_at = $2",
		"WHERE source_repository_id = $1",
	)
	if strings.Contains(postponeLoomSetupQuery, "state") || strings.Contains(postponeLoomSetupQuery, "attempts") ||
		strings.Contains(postponeLoomSetupQuery, "error_key") {
		t.Errorf("postponeLoomSetupQuery must leave the state, the error and the attempts alone: %s", postponeLoomSetupQuery)
	}
	requireAll(t, "recordLoomSetupFailedQuery", recordLoomSetupFailedQuery,
		"CASE WHEN $4::bool THEN attempts + 1 ELSE attempts END",
	)
}
