package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// AssistantRepository persists AI assistant conversations and transcripts
// (assistant_conversations, assistant_messages). Every method is keyed by the
// conversation id: a user has one General conversation (id = user id) and one
// per work item.
type AssistantRepository struct {
	db *sql.DB
}

// NewAssistantRepository creates an AssistantRepository.
func NewAssistantRepository(db *sql.DB) *AssistantRepository {
	return &AssistantRepository{db: db}
}

const assistantConversationColumns = `id, user_id, work_item_id, claude_session_id, api_key_id, runner_epoch, last_seq, closed_at, last_active_at, created_at, updated_at`

// qualifiedAssistantConversationColumns is assistantConversationColumns for
// queries that join the conversation to other tables as c.
const qualifiedAssistantConversationColumns = `c.id, c.user_id, c.work_item_id, c.claude_session_id, c.api_key_id, c.runner_epoch, c.last_seq, c.closed_at, c.last_active_at, c.created_at, c.updated_at`

// listOpenItemConversationsQuery lists a user's open item conversations (never
// General, never closed) on undeleted items, oldest first, each with the item's
// namespace slug, project key, number and title.
const listOpenItemConversationsQuery = `SELECT ` + qualifiedAssistantConversationColumns + `,
	wi.id, n.slug, p.key, wi.item_number, wi.title
	FROM assistant_conversations c
	JOIN work_items wi ON wi.id = c.work_item_id
	JOIN projects p ON p.id = wi.project_id
	JOIN namespaces n ON n.id = p.namespace_id
	WHERE c.user_id = $1 AND c.work_item_id IS NOT NULL AND c.closed_at IS NULL
	  AND wi.deleted_at IS NULL AND p.deleted_at IS NULL
	ORDER BY c.created_at`

// getItemRefQuery finds the item a conversation is bound to. A General
// conversation has no item, and a soft-deleted item is left out, so both
// yield no row.
const getItemRefQuery = `SELECT wi.id, n.slug, p.key, wi.item_number, wi.title
	FROM assistant_conversations c
	JOIN work_items wi ON wi.id = c.work_item_id
	JOIN projects p ON p.id = wi.project_id
	JOIN namespaces n ON n.id = p.namespace_id
	WHERE c.id = $1 AND wi.deleted_at IS NULL AND p.deleted_at IS NULL`

// ensureItemConversationQuery creates the user's conversation on an item, or
// reopens the existing one. The no-op DO UPDATE makes RETURNING yield the
// existing row on conflict.
const ensureItemConversationQuery = `INSERT INTO assistant_conversations (id, user_id, work_item_id)
	VALUES ($1, $2, $3)
	ON CONFLICT (user_id, work_item_id) DO UPDATE SET closed_at = NULL, updated_at = now()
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
	var closedAt sql.NullTime
	if err := s.Scan(&c.ID, &c.UserID, &itemID, &session, &keyID, &epoch, &c.LastSeq, &closedAt,
		&c.LastActiveAt, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return err
	}
	c.ClaudeSessionID = sourceRepoNullString(session)
	c.RunnerEpoch = sourceRepoNullString(epoch)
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

// EnsureGeneral returns the user's General conversation (id = user id),
// creating it if missing.
func (r *AssistantRepository) EnsureGeneral(ctx context.Context, userID uuid.UUID) (*model.AssistantConversation, error) {
	if err := r.update(ctx, "ensuring general assistant conversation",
		`INSERT INTO assistant_conversations (id, user_id, work_item_id) VALUES ($1, $1, NULL) ON CONFLICT DO NOTHING`, userID); err != nil {
		return nil, err
	}
	return r.GetConversation(ctx, userID)
}

// GetItemConversation returns the user's conversation on the item, open or
// closed, or model.ErrNotFound.
func (r *AssistantRepository) GetItemConversation(ctx context.Context, userID, workItemID uuid.UUID) (*model.AssistantConversation, error) {
	return r.getConversationWhere(ctx, "assistant item conversation", `user_id = $1 AND work_item_id = $2`, userID, workItemID)
}

// EnsureItemConversation returns the user's conversation on the item, creating
// it if missing and reopening it if closed.
func (r *AssistantRepository) EnsureItemConversation(ctx context.Context, userID, workItemID uuid.UUID) (*model.AssistantConversation, error) {
	var c model.AssistantConversation
	if err := scanAssistantConversation(r.db.QueryRowContext(ctx, ensureItemConversationQuery,
		uuid.New(), userID, workItemID), &c); err != nil {
		return nil, fmt.Errorf("ensuring assistant item conversation: %w", err)
	}
	return &c, nil
}

// ListOpenItemConversations returns the user's open item conversations with
// their items, oldest first.
func (r *AssistantRepository) ListOpenItemConversations(ctx context.Context, userID uuid.UUID) ([]model.AssistantItemConversation, error) {
	rows, err := r.db.QueryContext(ctx, listOpenItemConversationsQuery, userID)
	if err != nil {
		return nil, fmt.Errorf("listing open assistant item conversations: %w", err)
	}
	defer rows.Close()
	out := []model.AssistantItemConversation{}
	for rows.Next() {
		var ic model.AssistantItemConversation
		if err := scanAssistantConversation(assistantItemScanner{rows: rows, ref: &ic.Item}, &ic.Conversation); err != nil {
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
// columns and keeps the item columns that follow them.
type assistantItemScanner struct {
	rows *sql.Rows
	ref  *model.AssistantItemRef
}

func (a assistantItemScanner) Scan(dest ...any) error {
	return a.rows.Scan(append(dest, &a.ref.WorkItemID, &a.ref.Namespace, &a.ref.ProjectKey, &a.ref.Number, &a.ref.Title)...)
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

// ListUserConversationIDs returns the ids of all the user's conversations,
// General and item, open and closed.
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
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+assistantConversationColumns+` FROM assistant_conversations WHERE api_key_id IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("listing assistant conversations with keys: %w", err)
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
		return nil, fmt.Errorf("listing assistant conversations with keys: %w", err)
	}
	return out, nil
}

// ResetConversation clears the session and progress and deletes the
// transcript, in one transaction (New chat).
func (r *AssistantRepository) ResetConversation(ctx context.Context, id uuid.UUID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting assistant reset: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM assistant_messages WHERE conversation_id = $1`, id); err != nil {
		return fmt.Errorf("deleting assistant messages: %w", err)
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
	if m.ID == uuid.Nil {
		id, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("generating assistant message id: %w", err)
		}
		m.ID = id
	}
	if err := r.db.QueryRowContext(ctx,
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
