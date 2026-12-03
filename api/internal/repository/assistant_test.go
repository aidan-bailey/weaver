package repository

import (
	"strings"
	"testing"
)

// The assistant queries run only against Postgres, which no Go test here
// reaches. These pin the shape each caller relies on.

// TestListOpenItemConversationsQuery_Shape pins the tab list: the user's own
// open item conversations (never General, never closed), on undeleted items,
// with the namespace slug and project key joined in, in creation order.
func TestListOpenItemConversationsQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"c.user_id = $1",
		"c.work_item_id IS NOT NULL",
		"c.closed_at IS NULL",
		"wi.deleted_at IS NULL",
		"JOIN projects p ON p.id = wi.project_id",
		"JOIN namespaces n ON n.id = p.namespace_id",
		"ORDER BY c.created_at",
	} {
		if !strings.Contains(listOpenItemConversationsQuery, want) {
			t.Errorf("listOpenItemConversationsQuery lacks %q", want)
		}
	}
}

// TestGetItemRefQuery_Shape pins that an item ref is found by conversation id
// and not for a soft-deleted item (a General conversation has no item to join).
func TestGetItemRefQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"c.id = $1",
		"wi.deleted_at IS NULL",
	} {
		if !strings.Contains(getItemRefQuery, want) {
			t.Errorf("getItemRefQuery lacks %q", want)
		}
	}
}

// TestEnsureItemConversationQuery_Shape pins idempotence: a second ensure for
// the same user and item reopens the existing row instead of adding another.
func TestEnsureItemConversationQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"ON CONFLICT (user_id, work_item_id)",
		"closed_at = NULL",
	} {
		if !strings.Contains(ensureItemConversationQuery, want) {
			t.Errorf("ensureItemConversationQuery lacks %q", want)
		}
	}
}

// TestListMessagesQuery_Shape pins that the transcript is read by conversation,
// not by user: a user's item conversations must not share one transcript.
func TestListMessagesQuery_Shape(t *testing.T) {
	if !strings.Contains(listMessagesQuery, "conversation_id = $1") {
		t.Error("listMessagesQuery lacks \"conversation_id = $1\"")
	}
	if strings.Contains(listMessagesQuery, "user_id = $1") {
		t.Error("listMessagesQuery filters by user_id = $1")
	}
}
