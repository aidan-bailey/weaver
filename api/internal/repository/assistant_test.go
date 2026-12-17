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

// TestListOpenItemConversationsQuery_JoinsLiveAgent pins that each tab carries
// its agent, and that a deleted agent's chat is left out of the tab list.
func TestListOpenItemConversationsQuery_JoinsLiveAgent(t *testing.T) {
	for _, want := range []string{
		"JOIN assistant_agents a ON a.id = c.agent_id AND a.deleted_at IS NULL",
		"a.id, a.key, a.name, a.icon",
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
		"attention_notified_at = NULL",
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
		"attention_notified_at = NULL",
		"id = $1 AND attention_turn = $2 AND closed_at IS NULL",
	} {
		if !strings.Contains(setAttentionQuery, want) {
			t.Errorf("setAttentionQuery lacks %q", want)
		}
	}
}

// TestClaimDueAttentionQuery_Shape pins the check's claim of a chat verdict: it is the
// Feed's rule for the chat's owner (an admin, active, an open chat of a live item and
// agent), a verdict that asks for the user, and one not yet told.
func TestClaimDueAttentionQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"SET attention_notified_at = $2",
		"c.closed_at IS NULL",
		"wi.deleted_at IS NULL",
		"p.deleted_at IS NULL",
		"a.deleted_at IS NULL",
		"u.global_role = 'admin'",
		"u.is_active",
		"c.attention_verdict = 'needs_you'",
		"c.attention_at <= $1",
		"c.attention_notified_at IS NULL",
		"RETURNING c.id, c.user_id, n.slug, p.key, wi.item_number, wi.title, a.key, a.name, COALESCE(c.attention_gist, ''), c.attention_at",
	} {
		if !strings.Contains(claimDueAttentionQuery, want) {
			t.Errorf("claimDueAttentionQuery lacks %q", want)
		}
	}
}

// TestPushChatTargetQuery_Shape pins the approval notification's lookup: the same rule as the
// claim of a verdict for who is shown the chat (an admin, active, an open chat of a live item,
// project and agent), without the verdict's and the mark's conditions, and no UPDATE: an
// approval is told by the API process's own timer, so nothing is marked.
func TestPushChatTargetQuery_Shape(t *testing.T) {
	for _, want := range []string{
		"c.id = $1",
		"JOIN work_items wi ON wi.id = c.work_item_id",
		"c.closed_at IS NULL",
		"wi.deleted_at IS NULL",
		"p.deleted_at IS NULL",
		"a.deleted_at IS NULL",
		"u.global_role = 'admin'",
		"u.is_active",
		"SELECT c.user_id, n.slug, p.key, wi.item_number, wi.title, a.key, a.name",
	} {
		if !strings.Contains(pushChatTargetQuery, want) {
			t.Errorf("pushChatTargetQuery lacks %q", want)
		}
	}
	for _, not := range []string{"UPDATE", "attention_"} {
		if strings.Contains(pushChatTargetQuery, not) {
			t.Errorf("pushChatTargetQuery has %q: it must neither mark nor read a verdict", not)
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

// TestAgentByAPIKeyQuery_Shape pins the lookup from a key to its holder's
// agent: the agent's id, key, name and icon, from three arms (the chat that
// holds the key, a live session whose current key it is, a live session with
// it pending). A session arm reads only a live session (ended_at IS NULL, the
// predicate of the partial indexes that serve it), and the pending arm matches
// with @> so the GIN index applies. No arm filters the agent's deleted_at: a
// deleted agent's chats are closed and their keys revoked, so its keys never
// validate, and a request in the moment between is still that agent's.
func TestAgentByAPIKeyQuery_Shape(t *testing.T) {
	if n := strings.Count(agentByAPIKeyQuery, "SELECT a.id, a.key, a.name, a.icon"); n != 3 {
		t.Errorf("agentByAPIKeyQuery has %d arms selecting the agent's columns, want 3", n)
	}
	if n := strings.Count(agentByAPIKeyQuery, "UNION ALL"); n != 2 {
		t.Errorf("agentByAPIKeyQuery has %d UNION ALLs, want 2", n)
	}
	arms := strings.Split(agentByAPIKeyQuery, "UNION ALL")
	if len(arms) != 3 {
		t.Fatalf("agentByAPIKeyQuery splits into %d arms, want 3", len(arms))
	}
	for i, want := range [][]string{
		{"FROM assistant_conversations c", "JOIN assistant_agents a ON a.id = c.agent_id", "c.api_key_id = $1"},
		{"FROM loom_sessions s", "JOIN assistant_agents a ON a.id = s.agent_id", "s.ended_at IS NULL", "s.api_key_id = $1"},
		{"FROM loom_sessions s", "JOIN assistant_agents a ON a.id = s.agent_id", "s.ended_at IS NULL", "s.pending_key_ids @> ARRAY[$1]::uuid[]"},
	} {
		for _, w := range want {
			if !strings.Contains(arms[i], w) {
				t.Errorf("agentByAPIKeyQuery arm %d lacks %q", i+1, w)
			}
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(agentByAPIKeyQuery), "LIMIT 1") {
		t.Errorf("agentByAPIKeyQuery does not end in LIMIT 1")
	}
	if strings.Contains(agentByAPIKeyQuery, "deleted_at") {
		t.Errorf("agentByAPIKeyQuery filters deleted_at; a deleted agent's in-flight request is still its own")
	}
}

// TestEnsureItemConversationQuery_Shape pins idempotence: a second ensure for
// the same user, item and agent reopens the existing row instead of adding
// another.
func TestEnsureItemConversationQuery_Shape(t *testing.T) {
	for _, want := range []string{
		// The uniqueness rule is a partial index (temp rows are exempt), which
		// Postgres infers for ON CONFLICT only when the predicate is repeated.
		"ON CONFLICT (user_id, work_item_id, agent_id) WHERE NOT temporary",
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
		"VALUES ($1, $2, NULL, true, ",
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

// TestBuiltinAssistantChats_Shape pins that General and temp chats are always
// the built-in Assistant's, found by key among live built-in rows, so a missing
// row fails the insert on agent_id's NOT NULL instead of filing the chat under
// another agent.
func TestBuiltinAssistantChats_Shape(t *testing.T) {
	const sub = "(SELECT id FROM assistant_agents WHERE key = $"
	for name, q := range map[string]string{
		"ensureGeneralQuery":          ensureGeneralQuery,
		"createTempConversationQuery": createTempConversationQuery,
	} {
		if !strings.Contains(q, "agent_id") || !strings.Contains(q, sub) ||
			!strings.Contains(q, "AND builtin AND deleted_at IS NULL)") {
			t.Errorf("%s does not insert the built-in Assistant's id: %s", name, q)
		}
	}
	if !strings.Contains(ensureGeneralQuery, "VALUES ($1, $1, NULL, ") {
		t.Errorf("ensureGeneralQuery does not give General the user's id: %s", ensureGeneralQuery)
	}
}

// TestAgentConversationQueries_Shape pins the per-agent lookups: an item chat
// is found by user, item and agent (never a temp row), and ListOpenByAgent
// lists only an agent's open, non-temp chats.
func TestAgentConversationQueries_Shape(t *testing.T) {
	for _, want := range []string{"user_id = $1", "work_item_id = $2", "agent_id = $3", "NOT temporary"} {
		if !strings.Contains(getItemConversationWhere, want) {
			t.Errorf("getItemConversationWhere lacks %q", want)
		}
	}
	for _, want := range []string{"agent_id = $1", "closed_at IS NULL", "NOT temporary"} {
		if !strings.Contains(listOpenByAgentQuery, want) {
			t.Errorf("listOpenByAgentQuery lacks %q", want)
		}
	}
	if !strings.Contains(assistantConversationColumns, "agent_id") || !strings.Contains(qualifiedAssistantConversationColumns, "c.agent_id") {
		t.Error("the conversation column lists lack agent_id")
	}
}
