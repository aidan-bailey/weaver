package repository

import (
	"strings"
	"testing"
)

// The waiting messages' queries run only against Postgres, which no Go test
// here reaches (TestDB_AssistantWaiting does under make test-db). These pin the
// shape the callers rely on.

// wantQuery checks that q holds every one of wants.
func wantQuery(t *testing.T, name, q string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(q, want) {
			t.Errorf("%s lacks %q: %s", name, want, q)
		}
	}
}

// TestListWaitingQuery_Shape pins that a chat's list is its own, in position
// order with the id deciding between two equal positions.
func TestListWaitingQuery_Shape(t *testing.T) {
	wantQuery(t, "listWaitingQuery", listWaitingQuery, "conversation_id = $1", "ORDER BY position, id")
}

// TestAddWaitingQuery_Shape pins that the position is taken in the insert
// itself, from the same chat's rows, so no read comes between.
func TestAddWaitingQuery_Shape(t *testing.T) {
	wantQuery(t, "addWaitingQuery", addWaitingQuery,
		"INSERT INTO assistant_waiting_messages", "min(position)", "max(position)",
		"FROM assistant_waiting_messages WHERE conversation_id = $2::uuid", "RETURNING position, created_at")
}

// TestRequeueWaitingQuery_Shape pins that only the chat's own failed row goes back,
// in one statement that leaves its line id: a Retry must never lose it.
func TestRequeueWaitingQuery_Shape(t *testing.T) {
	wantQuery(t, "requeueWaitingQuery", requeueWaitingQuery, "SET state = 'held'", "min(position) - 1", "max(position) + 1",
		"conversation_id = $1 AND id = $2 AND state = 'failed'", "RETURNING position, created_at, line_id")
	if set, _, _ := strings.Cut(requeueWaitingQuery, "RETURNING"); strings.Contains(set, "line_id") {
		t.Errorf("requeueWaitingQuery changes the line id: %s", requeueWaitingQuery)
	}
}

// TestWaitingByIDQueries_ScopedToChat pins that an id from another chat does
// nothing.
func TestWaitingByIDQueries_ScopedToChat(t *testing.T) {
	for name, q := range map[string]string{
		"promoteWaitingQuery": promoteWaitingQuery,
		"cancelWaitingQuery":  cancelWaitingQuery,
		"deleteWaitingQuery":  deleteWaitingQuery,
		"deleteMessageQuery":  deleteMessageQuery,
	} {
		wantQuery(t, name, q, "conversation_id = $1", "id = $2")
	}
	wantQuery(t, "takeWaitingQuery", takeWaitingQuery, "conversation_id = $1", "line_id = $2", "RETURNING id, user_id, content")
}

// TestPromoteWaitingQuery_Shape pins that a send-now moves only a row that
// still waits, and leaves its line id.
func TestPromoteWaitingQuery_Shape(t *testing.T) {
	wantQuery(t, "promoteWaitingQuery", promoteWaitingQuery, "mode = 'now'", "min(position) - 1", "state IN ('held', 'handed')")
	if strings.Contains(promoteWaitingQuery, "line_id") {
		t.Errorf("promoteWaitingQuery touches line_id: %s", promoteWaitingQuery)
	}
}

// TestCancelWaitingQuery_Shape pins that only a message Claude Code cannot
// have is cancelled: a failed one, or a held one with no line written.
func TestCancelWaitingQuery_Shape(t *testing.T) {
	wantQuery(t, "cancelWaitingQuery", cancelWaitingQuery, "(state = 'failed' OR (state = 'held' AND line_id IS NULL))")
}

// TestFailWaitingQueries_Shape pins that a failed row keeps its line id (only the
// runner says that a line was not read) and that only a held or handed row fails.
func TestFailWaitingQueries_Shape(t *testing.T) {
	for name, q := range map[string]string{"failWaitingQuery": failWaitingQuery, "failWaitingElsewhereQuery": failWaitingElsewhereQuery} {
		wantQuery(t, name, q, "SET state = 'failed'\n", "state IN ('held', 'handed')")
		if strings.Contains(q, "line_id") {
			t.Errorf("%s changes the line id: %s", name, q)
		}
	}
	wantQuery(t, "failWaitingQuery", failWaitingQuery, "conversation_id = $1", "id <> $2")
	wantQuery(t, "failWaitingElsewhereQuery", failWaitingElsewhereQuery, "conversation_id <> ALL($1::uuid[])")
}

// TestSentWaitingQueries_Shape pins that a waiting message counts as sent only by a
// user message of its own chat that names it.
func TestSentWaitingQueries_Shape(t *testing.T) {
	for name, q := range map[string]string{"listSentWaitingQuery": listSentWaitingQuery, "deleteSentWaitingQuery": deleteSentWaitingQuery} {
		wantQuery(t, name, q, "m.conversation_id = w.conversation_id", "m.role = 'user'", "m.content->>'waiting_id' = w.id::text")
	}
	wantQuery(t, "deleteSentWaitingQuery", deleteSentWaitingQuery, "DELETE FROM assistant_waiting_messages w", "w.conversation_id = $1")
}

// TestDeleteMessageQuery_UserMessagesOnly pins that only a user's message can
// be taken out of a transcript.
func TestDeleteMessageQuery_UserMessagesOnly(t *testing.T) {
	wantQuery(t, "deleteMessageQuery", deleteMessageQuery, "DELETE FROM assistant_messages", "role = 'user'")
}
