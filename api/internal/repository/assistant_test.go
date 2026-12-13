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
		"c.attention_verdict, c.attention_gist, c.attention_at, c.attention_turn",
	} {
		if !strings.Contains(listOpenItemConversationsQuery, want) {
			t.Errorf("listOpenItemConversationsQuery lacks %q", want)
		}
	}
}

// TestClearAttentionQuery_Shape pins that a reply drops the stored verdict and
// bumps the turn counter in one statement, returning the new turn.
func TestClearAttentionQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"attention_verdict = NULL",
		"attention_gist = NULL",
		"attention_at = NULL",
		"attention_turn = attention_turn + 1",
		"WHERE id = $1",
		"RETURNING attention_turn",
	} {
		if !strings.Contains(clearAttentionQuery, want) {
			t.Errorf("clearAttentionQuery lacks %q", want)
		}
	}
}

// TestSetAttentionQuery_Shape pins the guard on a stored verdict: only for the
// turn it judged and only while the chat is open.
func TestSetAttentionQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"attention_verdict = $3, attention_gist = $4, attention_at = $5",
		"id = $1 AND attention_turn = $2 AND closed_at IS NULL",
	} {
		if !strings.Contains(setAttentionQuery, want) {
			t.Errorf("setAttentionQuery lacks %q", want)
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
		// The uniqueness rule is a partial index (temp rows are exempt), which
		// Postgres infers for ON CONFLICT only when the predicate is repeated.
		"ON CONFLICT (user_id, work_item_id) WHERE NOT temporary",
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

// TestCreateTempConversationQuery_Shape pins a temp chat's row: no item, the
// temporary flag set, and the row returned for the caller.
func TestCreateTempConversationQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"temporary",
		"VALUES ($1, $2, NULL, true)",
		"RETURNING ",
	} {
		if !strings.Contains(createTempConversationQuery, want) {
			t.Errorf("createTempConversationQuery lacks %q", want)
		}
	}
}

// TestDeleteTempQuery_Shape pins that closing deletes only a temp row: a
// General or item conversation can never be deleted through it.
func TestDeleteTempQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"id = $1",
		"AND temporary",
	} {
		if !strings.Contains(deleteTempQuery, want) {
			t.Errorf("deleteTempQuery lacks %q", want)
		}
	}
}

// TestDeleteStaleTempQuery_Shape pins the sweep's delete: temp rows idle past
// the cutoff whose process is not live, checked and deleted in one statement,
// returning the rows so their keys can be revoked.
func TestDeleteStaleTempQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"temporary",
		"last_active_at < $1",
		"id <> ALL($2::uuid[])",
		"RETURNING ",
	} {
		if !strings.Contains(deleteStaleTempQuery, want) {
			t.Errorf("deleteStaleTempQuery lacks %q", want)
		}
	}
}

// TestAssistantConversationColumns_Temporary pins that every conversation read
// carries the temporary flag, which resolve relies on to tell a temp chat apart.
func TestAssistantConversationColumns_Temporary(t *testing.T) {
	if !strings.Contains(assistantConversationColumns, ", temporary,") {
		t.Errorf("assistantConversationColumns lacks temporary: %s", assistantConversationColumns)
	}
	if !strings.Contains(qualifiedAssistantConversationColumns, ", c.temporary,") {
		t.Errorf("qualifiedAssistantConversationColumns lacks c.temporary: %s", qualifiedAssistantConversationColumns)
	}
}

// TestAssistantConversationColumns_Attention pins that every conversation read
// ends with the stored verdict and the turn counter, in the order
// scanAssistantConversation reads them.
func TestAssistantConversationColumns_Attention(t *testing.T) {
	if !strings.HasSuffix(assistantConversationColumns, ", attention_verdict, attention_gist, attention_at, attention_turn") {
		t.Errorf("assistantConversationColumns does not end with the attention columns: %s", assistantConversationColumns)
	}
	if !strings.HasSuffix(qualifiedAssistantConversationColumns, ", c.attention_verdict, c.attention_gist, c.attention_at, c.attention_turn") {
		t.Errorf("qualifiedAssistantConversationColumns does not end with the attention columns: %s", qualifiedAssistantConversationColumns)
	}
}
