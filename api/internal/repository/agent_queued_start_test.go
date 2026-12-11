package repository

import (
	"strings"
	"testing"
)

// The queued start queries run only against Postgres (the TestDB_* tests in
// agent_queued_start_db_test.go). This pins the clauses the poller depends on:
// a replace that never touches a starting row, a list that is bounded and
// oldest first, a claim that only one caller wins, and a failed close that
// fails the start waiting on its session. The upsert replaces the
// home-repository switch with the rest of the snapshot.
func TestQueuedStartQueries_Shape(t *testing.T) {
	for q, wants := range map[string][]string{
		upsertQueuedStartQuery:   {"ON CONFLICT (work_item_id)", "state <> 'starting'", "allow_home_repo = EXCLUDED.allow_home_repo"},
		listDueQueuedStartsQuery: {"state = 'queued'", "updated_at < $1", "ORDER BY created_at, id", "LIMIT $2"},
		claimQueuedStartQuery:    {"WHERE id = $1 AND state = 'queued'"},
		failQueuedStartQuery:     {"WHERE id = $1 AND state <> 'failed'"},
		cancelQueuedStartQuery:   {"work_item_id = $1", "state = 'queued'"},
		failCloseQuery:           {"after_session_id", "queued_start_close_failed", "state = 'queued'"},
	} {
		for _, w := range wants {
			if !strings.Contains(q, w) {
				t.Errorf("query lacks %q:\n%s", w, q)
			}
		}
	}
}
