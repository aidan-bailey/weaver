package repository

import (
	"strings"
	"testing"
)

// The run queries run only against Postgres, which no Go test here reaches.
// This pins the clauses the poller and the poster depend on: oldest first and
// bounded, a decision that applies only to a still-pending run, and the
// undelivered and cleared states that keep a comment from posting twice.
func TestTransitionRunQueries_Shape(t *testing.T) {
	for q, wants := range map[string][]string{
		listPendingRunsQuery:      {"WHERE state = 'pending'", "ORDER BY created_at, id", "LIMIT $1"},
		listUndeliveredRunsQuery:  {"comment_id IS NOT NULL AND comment_posted_at IS NULL", "ORDER BY created_at, id", "LIMIT $1"},
		decideRunQuery:            {"WHERE id = $1 AND state = 'pending'", "state = $2", "reply_turn_id = $3", "comment_id = $4", "comment_body = $5", "error = $6"},
		replyTurnTakenQuery:       {"loom_session_row_id = $1", "reply_turn_id = $2", "id <> $3"},
		hasPendingForSessionQuery: {"loom_session_row_id = $1", "state = 'pending'"},
		clearUndeliverableQuery:   {"comment_id = NULL", "comment_posted_at IS NULL"},
		markRunDeliveredQuery:     {"comment_posted_at = $2", "WHERE id = $1"},
	} {
		for _, w := range wants {
			if !strings.Contains(q, w) {
				t.Errorf("query lacks %q:\n%s", w, q)
			}
		}
	}
}
