package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// LoomSessionChatRepository persists the chats copied out of closed loom
// sessions (loom_session_chats).
type LoomSessionChatRepository struct {
	db *sql.DB
}

// NewLoomSessionChatRepository creates a LoomSessionChatRepository.
func NewLoomSessionChatRepository(db *sql.DB) *LoomSessionChatRepository {
	return &LoomSessionChatRepository{db: db}
}

const loomSessionChatColumns = `id, loom_session_row_id, kind, loom_chat_id, conversation_id, entrypoint,
	agent_type, description, is_current, started_at, updated_at_loom, loom_bytes, turn_count, storage_key,
	created_at`

func scanLoomSessionChat(s loomSessionScanner, c *model.LoomSessionChat) error {
	var entrypoint, agentType, description sql.NullString
	var started, updated sql.NullTime
	if err := s.Scan(&c.ID, &c.LoomSessionRowID, &c.Kind, &c.LoomChatID, &c.ConversationID, &entrypoint,
		&agentType, &description, &c.IsCurrent, &started, &updated, &c.LoomBytes, &c.TurnCount, &c.StorageKey,
		&c.CreatedAt); err != nil {
		return err
	}
	c.Entrypoint = sourceRepoNullString(entrypoint)
	c.AgentType = sourceRepoNullString(agentType)
	c.Description = sourceRepoNullString(description)
	if started.Valid {
		t := started.Time.UTC()
		c.StartedAt = &t
	}
	if updated.Valid {
		t := updated.Time.UTC()
		c.UpdatedAtLoom = &t
	}
	c.CreatedAt = c.CreatedAt.UTC()
	return nil
}

// upsertChatQuery inserts a chat, or on a re-copy of the same chat overwrites
// every column but its key and ID.
const upsertChatQuery = `INSERT INTO loom_session_chats (loom_session_row_id, kind, loom_chat_id, conversation_id,
		entrypoint, agent_type, description, is_current, started_at, updated_at_loom, loom_bytes, turn_count,
		storage_key)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
	ON CONFLICT (loom_session_row_id, kind, loom_chat_id) DO UPDATE SET
		conversation_id = EXCLUDED.conversation_id, entrypoint = EXCLUDED.entrypoint,
		agent_type = EXCLUDED.agent_type, description = EXCLUDED.description,
		is_current = EXCLUDED.is_current, started_at = EXCLUDED.started_at,
		updated_at_loom = EXCLUDED.updated_at_loom, loom_bytes = EXCLUDED.loom_bytes,
		turn_count = EXCLUDED.turn_count, storage_key = EXCLUDED.storage_key
	RETURNING id, created_at`

// Upsert stores c, keyed by (LoomSessionRowID, Kind, LoomChatID), and sets
// c.ID and c.CreatedAt from the stored row.
func (r *LoomSessionChatRepository) Upsert(ctx context.Context, c *model.LoomSessionChat) error {
	err := r.db.QueryRowContext(ctx, upsertChatQuery,
		c.LoomSessionRowID, c.Kind, c.LoomChatID, c.ConversationID, c.Entrypoint, c.AgentType, c.Description,
		c.IsCurrent, c.StartedAt, c.UpdatedAtLoom, c.LoomBytes, c.TurnCount, c.StorageKey,
	).Scan(&c.ID, &c.CreatedAt)
	if err != nil {
		return fmt.Errorf("upserting loom session chat: %w", err)
	}
	c.CreatedAt = c.CreatedAt.UTC()
	return nil
}

// listChatsBySessionQuery lists a session's chats: the current conversation
// first, then by start time (unknown last), then by ID.
const listChatsBySessionQuery = `SELECT ` + loomSessionChatColumns + `
	FROM loom_session_chats
	WHERE loom_session_row_id = $1
	ORDER BY is_current DESC, started_at NULLS LAST, loom_chat_id`

// ListBySession returns the session's archived chats (see
// listChatsBySessionQuery).
func (r *LoomSessionChatRepository) ListBySession(ctx context.Context, rowID uuid.UUID) ([]model.LoomSessionChat, error) {
	rows, err := r.db.QueryContext(ctx, listChatsBySessionQuery, rowID)
	if err != nil {
		return nil, fmt.Errorf("listing loom session chats: %w", err)
	}
	defer rows.Close()
	var out []model.LoomSessionChat
	for rows.Next() {
		var c model.LoomSessionChat
		if err := scanLoomSessionChat(rows, &c); err != nil {
			return nil, fmt.Errorf("scanning loom session chat: %w", err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing loom session chats: %w", err)
	}
	return out, nil
}

// Get returns the chat with the given ID in the session; model.ErrNotFound
// when it is absent or belongs to another session.
func (r *LoomSessionChatRepository) Get(ctx context.Context, rowID, chatID uuid.UUID) (*model.LoomSessionChat, error) {
	var c model.LoomSessionChat
	err := scanLoomSessionChat(r.db.QueryRowContext(ctx,
		`SELECT `+loomSessionChatColumns+` FROM loom_session_chats WHERE id = $2 AND loom_session_row_id = $1`,
		rowID, chatID), &c)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("loading loom session chat: %w", err)
	}
	return &c, nil
}
