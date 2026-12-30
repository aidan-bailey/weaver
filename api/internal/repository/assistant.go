package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

// AssistantRepository persists AI assistant conversations and transcripts
// (assistant_conversations, assistant_messages). Every method is keyed by the
// conversation id: a user has one General conversation (id = user id), one
// per work item and agent, and any number of temp chats. General and temp
// chats are always the built-in Assistant's.
type AssistantRepository struct {
	db *sql.DB
}

// NewAssistantRepository creates an AssistantRepository.
func NewAssistantRepository(db *sql.DB) *AssistantRepository {
	return &AssistantRepository{db: db}
}

const assistantConversationColumns = `id, user_id, work_item_id, agent_id, claude_session_id, api_key_id, runner_epoch, last_seq, closed_at, last_active_at, created_at, updated_at, temporary, attention_verdict, attention_gist, attention_at, attention_turn`

// qualifiedAssistantConversationColumns is assistantConversationColumns for
// queries that join the conversation to other tables as c.
const qualifiedAssistantConversationColumns = `c.id, c.user_id, c.work_item_id, c.agent_id, c.claude_session_id, c.api_key_id, c.runner_epoch, c.last_seq, c.closed_at, c.last_active_at, c.created_at, c.updated_at, c.temporary, c.attention_verdict, c.attention_gist, c.attention_at, c.attention_turn`

// listOpenItemConversationsQuery lists a user's open item conversations (never
// General, never closed) on undeleted items with undeleted agents, oldest
// first, each with the item's namespace slug, project key, number and title,
// then its agent's id, key, name and icon.
const listOpenItemConversationsQuery = `SELECT ` + qualifiedAssistantConversationColumns + `,
	wi.id, n.slug, p.key, wi.item_number, wi.title,
	a.id, a.key, a.name, a.icon
	FROM assistant_conversations c
	JOIN work_items wi ON wi.id = c.work_item_id
	JOIN projects p ON p.id = wi.project_id
	JOIN namespaces n ON n.id = p.namespace_id
	JOIN assistant_agents a ON a.id = c.agent_id AND a.deleted_at IS NULL
	WHERE c.user_id = $1 AND c.work_item_id IS NOT NULL AND c.closed_at IS NULL
	  AND wi.deleted_at IS NULL AND p.deleted_at IS NULL
	ORDER BY c.created_at`

// agentByAPIKeyQuery finds the agent a key runs as, from three arms: the chat
// that holds the key (the key a chat's Claude process runs with), a live
// loom session whose current key it is, and a live session with it among the
// keys minted for a start still in flight. A plain session has no agent to
// join, so its key yields nothing. The session arms read only a session with
// ended_at IS NULL, the predicate of the partial indexes that serve them
// (idx_loom_sessions_api_key and the GIN idx_loom_sessions_pending_keys,
// which needs @>), so an ended session's keys name no agent.
//
// No arm filters the agent's deleted_at: deleting an agent closes its chats
// and revokes their keys, so a deleted agent's keys never validate, and a
// request in the moment between is still that agent's.
const agentByAPIKeyQuery = `SELECT a.id, a.key, a.name, a.icon
	FROM assistant_conversations c
	JOIN assistant_agents a ON a.id = c.agent_id
	WHERE c.api_key_id = $1
	UNION ALL
	SELECT a.id, a.key, a.name, a.icon
	FROM loom_sessions s
	JOIN assistant_agents a ON a.id = s.agent_id
	WHERE s.ended_at IS NULL AND s.api_key_id = $1
	UNION ALL
	SELECT a.id, a.key, a.name, a.icon
	FROM loom_sessions s
	JOIN assistant_agents a ON a.id = s.agent_id
	WHERE s.ended_at IS NULL AND s.pending_key_ids @> ARRAY[$1]::uuid[]
	LIMIT 1`

// getItemRefQuery finds the item a conversation is bound to. A General
// conversation has no item, and a soft-deleted item is left out, so both
// yield no row.
const getItemRefQuery = `SELECT wi.id, n.slug, p.key, wi.item_number, wi.title
	FROM assistant_conversations c
	JOIN work_items wi ON wi.id = c.work_item_id
	JOIN projects p ON p.id = wi.project_id
	JOIN namespaces n ON n.id = p.namespace_id
	WHERE c.id = $1 AND wi.deleted_at IS NULL AND p.deleted_at IS NULL`

// getItemRefByWorkItemQuery finds an item's ref by its id, for a run that has
// no conversation yet. A soft-deleted item or project yields no row.
const getItemRefByWorkItemQuery = `SELECT wi.id, n.slug, p.key, wi.item_number, wi.title
	FROM work_items wi
	JOIN projects p ON p.id = wi.project_id
	JOIN namespaces n ON n.id = p.namespace_id
	WHERE wi.id = $1 AND wi.deleted_at IS NULL AND p.deleted_at IS NULL`

// ensureItemConversationQuery creates the user's conversation with an agent on
// an item, or reopens the existing one. The no-op DO UPDATE makes RETURNING
// yield the existing row on conflict. The uniqueness rule is a partial index
// that exempts temp rows, and Postgres infers a partial index only when the
// conflict target repeats its predicate: without WHERE NOT temporary the
// insert fails.
const ensureItemConversationQuery = `INSERT INTO assistant_conversations (id, user_id, work_item_id, agent_id)
	VALUES ($1, $2, $3, $4)
	ON CONFLICT (user_id, work_item_id, agent_id) WHERE NOT temporary DO UPDATE SET closed_at = NULL, updated_at = now()
	RETURNING ` + assistantConversationColumns

// builtinAgentID selects the id of the live built-in agent whose key is the
// parameter param ("$2"). When the row is missing it yields NULL, which
// agent_id's NOT NULL refuses: a General or temp chat never lands under
// another agent.
func builtinAgentID(param string) string {
	return `(SELECT id FROM assistant_agents WHERE key = ` + param + ` AND builtin AND deleted_at IS NULL)`
}

// ensureGeneralQuery creates the user's General conversation (id = user id,
// the built-in Assistant's) if missing; $2 is the Assistant's key.
var ensureGeneralQuery = `INSERT INTO assistant_conversations (id, user_id, work_item_id, agent_id)
	VALUES ($1, $1, NULL, ` + builtinAgentID("$2") + `) ON CONFLICT DO NOTHING`

// createTempConversationQuery creates a temp chat, the built-in Assistant's:
// no item, never a tab. $3 is the Assistant's key.
var createTempConversationQuery = `INSERT INTO assistant_conversations (id, user_id, work_item_id, temporary, agent_id)
	VALUES ($1, $2, NULL, true, ` + builtinAgentID("$3") + `)
	RETURNING ` + assistantConversationColumns

// getItemConversationWhere finds a user's chat with an agent on an item; a
// temp row never matches.
const getItemConversationWhere = `user_id = $1 AND work_item_id = $2 AND agent_id = $3 AND NOT temporary`

// listOpenByAgentQuery lists an agent's open chats, every user's, never a
// temp one.
const listOpenByAgentQuery = `SELECT ` + assistantConversationColumns + ` FROM assistant_conversations
	WHERE agent_id = $1 AND closed_at IS NULL AND NOT temporary
	ORDER BY created_at`

// deleteTempQuery deletes a temp chat (its messages cascade); a General or
// item conversation never matches.
const deleteTempQuery = `DELETE FROM assistant_conversations WHERE id = $1 AND temporary`

// deleteStaleTempQuery deletes the temp chats idle since before $1 whose
// process is not live ($2), checking and deleting in one statement so a Send
// that touches a row in between keeps it, and returns them for their keys.
const deleteStaleTempQuery = `DELETE FROM assistant_conversations
	WHERE temporary AND last_active_at < $1 AND id <> ALL($2::uuid[])
	RETURNING ` + assistantConversationColumns

// listMessagesQuery reads one conversation's transcript: the newest $3 older
// than $2 (all when $2 is NULL), oldest first.
const listMessagesQuery = `SELECT id, conversation_id, user_id, role, content, created_at FROM (
	  SELECT id, conversation_id, user_id, role, content, created_at FROM assistant_messages
	  WHERE conversation_id = $1 AND ($2::uuid IS NULL OR id < $2)
	  ORDER BY id DESC LIMIT $3
	) newest ORDER BY id ASC`

func scanAssistantConversation(s interface{ Scan(dest ...any) error }, c *model.AssistantConversation) error {
	var session, epoch sql.NullString
	var keyID, itemID uuid.NullUUID
	var closedAt, attentionAt sql.NullTime
	var verdict, gist sql.NullString
	if err := s.Scan(&c.ID, &c.UserID, &itemID, &c.AgentID, &session, &keyID, &epoch, &c.LastSeq, &closedAt,
		&c.LastActiveAt, &c.CreatedAt, &c.UpdatedAt, &c.Temporary,
		&verdict, &gist, &attentionAt, &c.AttentionTurn); err != nil {
		return err
	}
	c.Attention = nil
	if verdict.Valid {
		c.Attention = &model.AssistantAttention{Verdict: verdict.String, Gist: gist.String, At: attentionAt.Time.UTC()}
	}
	c.ClaudeSessionID = nullStringToPtr(session)
	c.RunnerEpoch = nullStringToPtr(epoch)
	c.WorkItemID = nil
	if itemID.Valid {
		id := itemID.UUID
		c.WorkItemID = &id
	}
	c.APIKeyID = nil
	if keyID.Valid {
		id := keyID.UUID
		c.APIKeyID = &id
	}
	c.ClosedAt = nil
	if closedAt.Valid {
		t := closedAt.Time.UTC()
		c.ClosedAt = &t
	}
	c.LastActiveAt = c.LastActiveAt.UTC()
	c.CreatedAt = c.CreatedAt.UTC()
	c.UpdatedAt = c.UpdatedAt.UTC()
	return nil
}

// getConversationWhere returns the one conversation matching where, or
// model.ErrNotFound; what names the lookup in the error.
func (r *AssistantRepository) getConversationWhere(ctx context.Context, what, where string, args ...any) (*model.AssistantConversation, error) {
	var c model.AssistantConversation
	err := scanAssistantConversation(r.db.QueryRowContext(ctx,
		`SELECT `+assistantConversationColumns+` FROM assistant_conversations WHERE `+where, args...), &c)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting %s: %w", what, err)
	}
	return &c, nil
}

// GetConversation returns the conversation with this id, or model.ErrNotFound.
func (r *AssistantRepository) GetConversation(ctx context.Context, id uuid.UUID) (*model.AssistantConversation, error) {
	return r.getConversationWhere(ctx, "assistant conversation", `id = $1`, id)
}

// EnsureGeneral returns the user's General conversation (id = user id, the
// built-in Assistant's), creating it if missing.
func (r *AssistantRepository) EnsureGeneral(ctx context.Context, userID uuid.UUID) (*model.AssistantConversation, error) {
	if err := r.update(ctx, "ensuring general assistant conversation",
		ensureGeneralQuery, userID, assistant.AgentKeyAssistant); err != nil {
		return nil, err
	}
	return r.GetConversation(ctx, userID)
}

// GetItemConversation returns the user's conversation with the agent on the
// item, open or closed, or model.ErrNotFound.
func (r *AssistantRepository) GetItemConversation(ctx context.Context, userID, workItemID, agentID uuid.UUID) (*model.AssistantConversation, error) {
	return r.getConversationWhere(ctx, "assistant item conversation", getItemConversationWhere, userID, workItemID, agentID)
}

// EnsureItemConversation returns the user's conversation with the agent on the
// item, creating it if missing and reopening it if closed.
func (r *AssistantRepository) EnsureItemConversation(ctx context.Context, userID, workItemID, agentID uuid.UUID) (*model.AssistantConversation, error) {
	var c model.AssistantConversation
	if err := scanAssistantConversation(r.db.QueryRowContext(ctx, ensureItemConversationQuery,
		uuid.New(), userID, workItemID, agentID), &c); err != nil {
		return nil, fmt.Errorf("ensuring assistant item conversation: %w", err)
	}
	return &c, nil
}

// ListOpenItemConversations returns the user's open item conversations with
// their items and agents, oldest first. A deleted agent's chats are left out.
func (r *AssistantRepository) ListOpenItemConversations(ctx context.Context, userID uuid.UUID) ([]model.AssistantItemConversation, error) {
	rows, err := r.db.QueryContext(ctx, listOpenItemConversationsQuery, userID)
	if err != nil {
		return nil, fmt.Errorf("listing open assistant item conversations: %w", err)
	}
	defer rows.Close()
	out := []model.AssistantItemConversation{}
	for rows.Next() {
		var ic model.AssistantItemConversation
		if err := scanAssistantConversation(assistantItemScanner{rows: rows, ref: &ic.Item, agent: &ic.Agent}, &ic.Conversation); err != nil {
			return nil, fmt.Errorf("scanning assistant item conversation: %w", err)
		}
		out = append(out, ic)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing open assistant item conversations: %w", err)
	}
	return out, nil
}

// assistantItemScanner feeds scanAssistantConversation the conversation's
// columns and keeps the item and agent columns that follow them.
type assistantItemScanner struct {
	rows  *sql.Rows
	ref   *model.AssistantItemRef
	agent *model.AssistantAgentRef
}

func (a assistantItemScanner) Scan(dest ...any) error {
	return a.rows.Scan(append(dest, &a.ref.WorkItemID, &a.ref.Namespace, &a.ref.ProjectKey, &a.ref.Number, &a.ref.Title,
		&a.agent.ID, &a.agent.Key, &a.agent.Name, &a.agent.Icon)...)
}

// AgentByAPIKey returns the agent whose chat or live session holds the API
// key, or nil, nil when none does (a person's key, or a plain session's).
func (r *AssistantRepository) AgentByAPIKey(ctx context.Context, keyID uuid.UUID) (*model.AssistantAgentRef, error) {
	var a model.AssistantAgentRef
	err := r.db.QueryRowContext(ctx, agentByAPIKeyQuery, keyID).Scan(&a.ID, &a.Key, &a.Name, &a.Icon)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("finding the agent holding an API key: %w", err)
	}
	return &a, nil
}

// GetItemRef returns the item a conversation is bound to, or model.ErrNotFound
// when the conversation is General (or missing) or its item is soft-deleted.
func (r *AssistantRepository) GetItemRef(ctx context.Context, conversationID uuid.UUID) (*model.AssistantItemRef, error) {
	var ref model.AssistantItemRef
	err := r.db.QueryRowContext(ctx, getItemRefQuery, conversationID).
		Scan(&ref.WorkItemID, &ref.Namespace, &ref.ProjectKey, &ref.Number, &ref.Title)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting assistant item ref: %w", err)
	}
	return &ref, nil
}

// GetItemRefByWorkItem returns the item's ref, or model.ErrNotFound when the
// item or its project is missing or soft-deleted.
func (r *AssistantRepository) GetItemRefByWorkItem(ctx context.Context, workItemID uuid.UUID) (*model.AssistantItemRef, error) {
	var ref model.AssistantItemRef
	err := r.db.QueryRowContext(ctx, getItemRefByWorkItemQuery, workItemID).
		Scan(&ref.WorkItemID, &ref.Namespace, &ref.ProjectKey, &ref.Number, &ref.Title)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting assistant item ref by work item: %w", err)
	}
	return &ref, nil
}

// ListUserConversationIDs returns the ids of all the user's conversations:
// General, item and temp chats, open and closed.
func (r *AssistantRepository) ListUserConversationIDs(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id FROM assistant_conversations WHERE user_id = $1`, userID)
	if err != nil {
		return nil, fmt.Errorf("listing assistant conversation ids: %w", err)
	}
	defer rows.Close()
	out := []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning assistant conversation id: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing assistant conversation ids: %w", err)
	}
	return out, nil
}

// update runs one statement, wrapping its error with what.
func (r *AssistantRepository) update(ctx context.Context, what, query string, args ...any) error {
	if _, err := r.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

// SetClosed closes the conversation (its tab) or reopens it.
func (r *AssistantRepository) SetClosed(ctx context.Context, id uuid.UUID, closed bool) error {
	return r.update(ctx, "setting assistant conversation closed",
		`UPDATE assistant_conversations
		 SET closed_at = CASE WHEN $2 THEN now() ELSE NULL END, updated_at = now() WHERE id = $1`, id, closed)
}

// clearAttentionQuery drops the stored verdict and starts the next turn: the
// bumped counter makes a judgement still in flight for the old turn stale.
const clearAttentionQuery = `UPDATE assistant_conversations
	SET attention_verdict = NULL, attention_gist = NULL, attention_at = NULL,
	    attention_turn = attention_turn + 1, attention_notified_at = NULL
	WHERE id = $1
	RETURNING attention_turn`

// setAttentionQuery stores a verdict only while the turn it judged is still
// the current one and the chat is open.
const setAttentionQuery = `UPDATE assistant_conversations
	SET attention_verdict = $3, attention_gist = $4, attention_at = $5, attention_notified_at = NULL
	WHERE id = $1 AND attention_turn = $2 AND closed_at IS NULL`

// claimDueAttentionQuery marks every chat verdict that the Feed shows its owner and that is
// due as told, and returns it: `$1` is the latest time a verdict can have been stored at to be
// due, `$2` is now. The Feed shows a needs_you verdict of an open item chat to its owner when
// the owner is an active admin and the item, project and agent are live. The mark is what makes the check
// send each verdict at most once; a reply (clearAttentionQuery) or a new verdict
// (setAttentionQuery) clears it.
const claimDueAttentionQuery = `UPDATE assistant_conversations c
	SET attention_notified_at = $2
	FROM work_items wi, projects p, namespaces n, assistant_agents a, users u
	WHERE wi.id = c.work_item_id AND p.id = wi.project_id AND n.id = p.namespace_id
	  AND a.id = c.agent_id AND a.deleted_at IS NULL
	  AND u.id = c.user_id AND u.is_active AND u.global_role = 'admin'
	  AND c.closed_at IS NULL AND wi.deleted_at IS NULL AND p.deleted_at IS NULL
	  AND c.attention_verdict = 'needs_you' AND c.attention_at <= $1 AND c.attention_notified_at IS NULL
	RETURNING c.id, c.user_id, n.slug, p.key, wi.item_number, wi.title, a.key, a.name, COALESCE(c.attention_gist, ''), c.attention_at`

// ClaimDueAttention marks every chat verdict stored at or before startedBy, and that the Feed
// shows its owner, as told at now, and returns them. Each verdict is returned by one call only,
// even across processes: the one UPDATE decides, under the rows' locks.
func (r *AssistantRepository) ClaimDueAttention(ctx context.Context, startedBy, now time.Time) ([]model.DueChatWait, error) {
	rows, err := r.db.QueryContext(ctx, claimDueAttentionQuery, startedBy.UTC(), now.UTC())
	if err != nil {
		return nil, fmt.Errorf("claiming due chat verdicts: %w", err)
	}
	defer rows.Close()
	var out []model.DueChatWait
	for rows.Next() {
		var w model.DueChatWait
		if err := rows.Scan(&w.ConversationID, &w.UserID, &w.Namespace, &w.ProjectKey, &w.ItemNumber, &w.ItemTitle,
			&w.AgentKey, &w.AgentName, &w.Gist, &w.AttentionAt); err != nil {
			return nil, fmt.Errorf("scanning a due chat verdict: %w", err)
		}
		w.AttentionAt = w.AttentionAt.UTC()
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("claiming due chat verdicts: %w", err)
	}
	return out, nil
}

// pushChatTargetQuery finds who an item chat's approval notification goes to and what it links
// to: the owner, item and agent of an open chat of a live item, project and agent, when the
// owner is an active admin, which is who the Feed shows the chat to (the conditions of
// claimDueAttentionQuery, less the verdict's and the mark's). A General or temporary chat has no
// item and so no row: that is how only item chats notify.
const pushChatTargetQuery = `SELECT c.user_id, n.slug, p.key, wi.item_number, wi.title, a.key, a.name
	FROM assistant_conversations c
	JOIN work_items wi ON wi.id = c.work_item_id
	JOIN projects p ON p.id = wi.project_id
	JOIN namespaces n ON n.id = p.namespace_id
	JOIN assistant_agents a ON a.id = c.agent_id AND a.deleted_at IS NULL
	JOIN users u ON u.id = c.user_id AND u.is_active AND u.global_role = 'admin'
	WHERE c.id = $1 AND c.closed_at IS NULL AND wi.deleted_at IS NULL AND p.deleted_at IS NULL`

// PushTarget returns who an approval notification for the conversation goes to, and where it
// links. model.ErrNotFound when the Feed would not show the chat to anyone: it is not an item
// chat, or it is closed, or its item, project or agent is deleted, or its owner is not an
// active admin.
func (r *AssistantRepository) PushTarget(ctx context.Context, conversationID uuid.UUID) (*model.PushChatTarget, error) {
	var t model.PushChatTarget
	err := r.db.QueryRowContext(ctx, pushChatTargetQuery, conversationID).Scan(
		&t.UserID, &t.Namespace, &t.ProjectKey, &t.ItemNumber, &t.ItemTitle, &t.AgentKey, &t.AgentName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("assistant push target: %w", model.ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("finding the push target of an assistant conversation: %w", err)
	}
	return &t, nil
}

// ClearAttention drops the conversation's stored verdict and returns the new
// turn number, which a judgement of that turn passes back to SetAttention.
// model.ErrNotFound when there is no such conversation.
func (r *AssistantRepository) ClearAttention(ctx context.Context, id uuid.UUID) (int64, error) {
	var turn int64
	err := r.db.QueryRowContext(ctx, clearAttentionQuery, id).Scan(&turn)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("assistant conversation: %w", model.ErrNotFound)
	}
	if err != nil {
		return 0, fmt.Errorf("clearing assistant attention: %w", err)
	}
	return turn, nil
}

// SetAttention stores a's verdict for turn and reports whether it landed: false
// when the user has replied since (the turn moved on) or the chat is closed.
func (r *AssistantRepository) SetAttention(ctx context.Context, id uuid.UUID, turn int64, a model.AssistantAttention) (bool, error) {
	res, err := r.db.ExecContext(ctx, setAttentionQuery, id, turn, a.Verdict, a.Gist, a.At.UTC())
	if err != nil {
		return false, fmt.Errorf("setting assistant attention: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("setting assistant attention: %w", err)
	}
	return n == 1, nil
}

// Touch marks the conversation as just used.
func (r *AssistantRepository) Touch(ctx context.Context, id uuid.UUID) error {
	return r.update(ctx, "touching assistant conversation",
		`UPDATE assistant_conversations SET last_active_at = now() WHERE id = $1`, id)
}

// SetAPIKey records (or, with nil, clears) the live process's Weaver key.
func (r *AssistantRepository) SetAPIKey(ctx context.Context, id uuid.UUID, keyID *uuid.UUID) error {
	return r.update(ctx, "recording assistant key",
		`UPDATE assistant_conversations SET api_key_id = $2, updated_at = now() WHERE id = $1`, id, keyID)
}

// ClearAPIKey clears the recorded key only while it is still keyID, so a
// revocation based on an older read cannot drop a newer key.
func (r *AssistantRepository) ClearAPIKey(ctx context.Context, id, keyID uuid.UUID) error {
	return r.update(ctx, "clearing assistant key",
		`UPDATE assistant_conversations SET api_key_id = NULL, updated_at = now() WHERE id = $1 AND api_key_id = $2`,
		id, keyID)
}

// SetSession records the Claude session to resume.
func (r *AssistantRepository) SetSession(ctx context.Context, id uuid.UUID, sessionID string) error {
	return r.update(ctx, "recording assistant session",
		`UPDATE assistant_conversations SET claude_session_id = $2, updated_at = now() WHERE id = $1`, id, sessionID)
}

// SetProgress records how far the API has consumed the runner's events.
func (r *AssistantRepository) SetProgress(ctx context.Context, id uuid.UUID, epoch string, lastSeq int64) error {
	return r.update(ctx, "recording assistant progress",
		`UPDATE assistant_conversations SET runner_epoch = $2, last_seq = $3, updated_at = now() WHERE id = $1`,
		id, epoch, lastSeq)
}

// ListWithKeys returns the conversations that hold a Weaver key.
func (r *AssistantRepository) ListWithKeys(ctx context.Context) ([]model.AssistantConversation, error) {
	return r.queryConversations(ctx, "listing assistant conversations with keys",
		`SELECT `+assistantConversationColumns+` FROM assistant_conversations WHERE api_key_id IS NOT NULL`)
}

// ListOpenByAgent returns the agent's open chats, every user's, never a temp
// one.
func (r *AssistantRepository) ListOpenByAgent(ctx context.Context, agentID uuid.UUID) ([]model.AssistantConversation, error) {
	return r.queryConversations(ctx, "listing an assistant agent's open conversations", listOpenByAgentQuery, agentID)
}

// queryConversations runs a statement that yields conversation rows; what
// names it in errors.
func (r *AssistantRepository) queryConversations(ctx context.Context, what, query string, args ...any) ([]model.AssistantConversation, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	defer rows.Close()
	var out []model.AssistantConversation
	for rows.Next() {
		var c model.AssistantConversation
		if err := scanAssistantConversation(rows, &c); err != nil {
			return nil, fmt.Errorf("scanning assistant conversation: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return out, nil
}

// CreateTemp creates a temp chat for the user, the built-in Assistant's
// (closing its modal deletes it).
func (r *AssistantRepository) CreateTemp(ctx context.Context, userID uuid.UUID) (*model.AssistantConversation, error) {
	var c model.AssistantConversation
	if err := scanAssistantConversation(r.db.QueryRowContext(ctx, createTempConversationQuery,
		uuid.New(), userID, assistant.AgentKeyAssistant), &c); err != nil {
		return nil, fmt.Errorf("creating temp assistant conversation: %w", err)
	}
	return &c, nil
}

// DeleteTemp deletes a temp chat and, through the foreign key, its transcript
// (Close). A General or item conversation is left alone.
func (r *AssistantRepository) DeleteTemp(ctx context.Context, id uuid.UUID) error {
	return r.update(ctx, "deleting temp assistant conversation", deleteTempQuery, id)
}

// DeleteStaleTemp deletes the temp chats last active before idleBefore whose
// ID is not in keep (the runner's live conversations), and returns them so the
// caller can revoke their keys (the worker's sweep).
func (r *AssistantRepository) DeleteStaleTemp(ctx context.Context, idleBefore time.Time, keep []uuid.UUID) ([]model.AssistantConversation, error) {
	ids := make([]string, 0, len(keep))
	for _, id := range keep {
		ids = append(ids, id.String())
	}
	return r.queryConversations(ctx, "deleting stale temp assistant conversations",
		deleteStaleTempQuery, idleBefore.UTC(), pq.Array(ids))
}

// ResetConversation clears the session and progress and deletes the
// transcript, the chat's screens and its waiting messages, in one transaction
// (New chat). It locks the chat's row first, as CreateScreen and TakeWaiting
// do, so a screen being created or a message being taken waits for the reset
// or is deleted by it, never left behind. AddWaiting takes no such lock: the
// caller must keep an add and a reset apart (AssistantService's view lock), or
// a message added during the reset lands in the new chat.
func (r *AssistantRepository) ResetConversation(ctx context.Context, id uuid.UUID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting assistant reset: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, lockScreenChatQuery, id); err != nil {
		return fmt.Errorf("locking the assistant conversation: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM assistant_messages WHERE conversation_id = $1`, id); err != nil {
		return fmt.Errorf("deleting assistant messages: %w", err)
	}
	if _, err := tx.ExecContext(ctx, deleteScreensQuery, id); err != nil {
		return fmt.Errorf("deleting assistant screens: %w", err)
	}
	if _, err := tx.ExecContext(ctx, clearWaitingQuery, id); err != nil {
		return fmt.Errorf("deleting waiting assistant messages: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE assistant_conversations SET claude_session_id = NULL, runner_epoch = NULL, last_seq = 0, updated_at = now()
		 WHERE id = $1`, id); err != nil {
		return fmt.Errorf("resetting assistant conversation: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing assistant reset: %w", err)
	}
	return nil
}

// AppendMessage inserts m, giving it a UUIDv7 ID when it has none.
func (r *AssistantRepository) AppendMessage(ctx context.Context, m *model.AssistantMessage) error {
	return insertAssistantMessage(ctx, r.db, m)
}

// assistantMessageQueryer is the database or a transaction on it.
type assistantMessageQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// insertAssistantMessage is AppendMessage on the database or a transaction.
func insertAssistantMessage(ctx context.Context, q assistantMessageQueryer, m *model.AssistantMessage) error {
	if m.ID == uuid.Nil {
		id, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("generating assistant message id: %w", err)
		}
		m.ID = id
	}
	if err := q.QueryRowContext(ctx,
		`INSERT INTO assistant_messages (id, conversation_id, user_id, role, content) VALUES ($1, $2, $3, $4, $5) RETURNING created_at`,
		m.ID, m.ConversationID, m.UserID, m.Role, []byte(m.Content)).Scan(&m.CreatedAt); err != nil {
		return fmt.Errorf("inserting assistant message: %w", err)
	}
	m.CreatedAt = m.CreatedAt.UTC()
	return nil
}

// SetApprovalOutcome records the outcome on the approval message for approvalID.
func (r *AssistantRepository) SetApprovalOutcome(ctx context.Context, conversationID uuid.UUID, approvalID, outcome string) error {
	return r.update(ctx, "recording approval outcome",
		`UPDATE assistant_messages SET content = jsonb_set(content, '{outcome}', to_jsonb($3::text))
		 WHERE conversation_id = $1 AND role = 'approval' AND content->>'approval_id' = $2`, conversationID, approvalID, outcome)
}

// ListMessages returns up to limit of the conversation's messages older than
// before (all when before is nil), oldest first.
func (r *AssistantRepository) ListMessages(ctx context.Context, conversationID uuid.UUID, before *uuid.UUID, limit int) ([]model.AssistantMessage, error) {
	rows, err := r.db.QueryContext(ctx, listMessagesQuery, conversationID, before, limit)
	if err != nil {
		return nil, fmt.Errorf("listing assistant messages: %w", err)
	}
	defer rows.Close()
	out := []model.AssistantMessage{}
	for rows.Next() {
		var m model.AssistantMessage
		var content []byte
		if err := rows.Scan(&m.ID, &m.ConversationID, &m.UserID, &m.Role, &content, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning assistant message: %w", err)
		}
		m.Content = content
		m.CreatedAt = m.CreatedAt.UTC()
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing assistant messages: %w", err)
	}
	return out, nil
}
