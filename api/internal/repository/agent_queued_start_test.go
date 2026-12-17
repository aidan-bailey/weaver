package repository

import (
	"strings"
	"testing"
)

// The queued start queries run only against Postgres (the TestDB_* tests in
// agent_queued_start_db_test.go). This pins the clauses the poller depends on:
// a replace that never touches a starting row, a list that is bounded and
// oldest first, a claim that only one caller wins, and a failed close that
// fails the start waiting on its session (a start that waits only for loom to
// be ready stays). The upsert replaces the
// home-repository switch with the rest of the snapshot.
func TestQueuedStartQueries_Shape(t *testing.T) {
	for q, wants := range map[string][]string{
		upsertQueuedStartQuery: {"ON CONFLICT (work_item_id)", "state <> 'starting'", "allow_home_repo = EXCLUDED.allow_home_repo",
			"continue_branch = EXCLUDED.continue_branch",
			"wait_for = EXCLUDED.wait_for", "attempts = EXCLUDED.attempts", "next_attempt_at = EXCLUDED.next_attempt_at",
			"retry_until = EXCLUDED.retry_until", "retry_error = EXCLUDED.retry_error",
			"continue_branch, agent_id)", "$22, $22, $23, $24)", "agent_id = EXCLUDED.agent_id",
			"error = NULL, error_params = NULL"},
		listDueQueuedStartsQuery: {"state = 'queued'", "next_attempt_at IS NULL OR next_attempt_at <= $1", "updated_at < $2",
			"ORDER BY created_at, id", "LIMIT $3"},
		retryQueuedStartQuery: {"WHERE id = $1 AND state <> 'failed'", "state = 'queued'", "attempts = attempts + 1",
			"retry_until = COALESCE(retry_until, $4)", "retry_error = $2"},
		releaseQueuedStartQuery: {"WHERE id = $1 AND state = 'starting'", "state = 'queued'"},
		releaseReadQueuedStartQuery: {"WHERE id = $1 AND state = 'starting'", "state = 'queued'",
			"retry_error = CASE WHEN retry_error IS NULL THEN NULL ELSE '' END", "updated_at = $2"},
		claimQueuedStartQuery:  {"WHERE id = $1 AND state = 'queued'"},
		failQueuedStartQuery:   {"WHERE id = $1 AND state <> 'failed'", "error_params = $4::jsonb"},
		cancelQueuedStartQuery: {"work_item_id = $1", "state = 'queued'"},
		failCloseQuery:         {"after_session_id", "queued_start_close_failed", "state = 'queued'", "wait_for = 'closed'"},
	} {
		for _, w := range wants {
			if !strings.Contains(q, w) {
				t.Errorf("query lacks %q:\n%s", w, q)
			}
		}
	}
}

// TestQueuedStartColumns_ReadTheAgent pins that every queued-start read carries
// the agent the start will run as, after the retry columns and before the
// timestamps, and the error's params after the error (scanAgentQueuedStart
// reads them in that order).
func TestQueuedStartColumns_ReadTheAgent(t *testing.T) {
	if !strings.Contains(agentQueuedStartColumns, "retry_error, agent_id, created_at, updated_at") {
		t.Errorf("agentQueuedStartColumns lacks agent_id between retry_error and created_at: %s", agentQueuedStartColumns)
	}
	if !strings.Contains(agentQueuedStartColumns, "error, error_params, failed_at") {
		t.Errorf("agentQueuedStartColumns lacks error_params between error and failed_at: %s", agentQueuedStartColumns)
	}
}
