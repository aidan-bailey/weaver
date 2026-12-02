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
// (assistant_conversations, assistant_messages).
type AssistantRepository struct {
	db *sql.DB
}

// NewAssistantRepository creates an AssistantRepository.
func NewAssistantRepository(db *sql.DB) *AssistantRepository {
	return &AssistantRepository{db: db}
}

const assistantConversationColumns = `user_id, claude_session_id, api_key_id, runner_epoch, last_seq, created_at, updated_at`

func scanAssistantConversation(s interface{ Scan(dest ...any) error }, c *model.AssistantConversation) error {
	var session, epoch sql.NullString
	var keyID uuid.NullUUID
	if err := s.Scan(&c.UserID, &session, &keyID, &epoch, &c.LastSeq, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return err
	}
	c.ClaudeSessionID = sourceRepoNullString(session)
	c.RunnerEpoch = sourceRepoNullString(epoch)
	c.APIKeyID = nil
	if keyID.Valid {
		id := keyID.UUID
		c.APIKeyID = &id
	}
	c.CreatedAt = c.CreatedAt.UTC()
	c.UpdatedAt = c.UpdatedAt.UTC()
	return nil
}

// GetConversation returns the user's conversation, or model.ErrNotFound.
func (r *AssistantRepository) GetConversation(ctx context.Context, userID uuid.UUID) (*model.AssistantConversation, error) {
	var c model.AssistantConversation
	err := scanAssistantConversation(r.db.QueryRowContext(ctx,
		`SELECT `+assistantConversationColumns+` FROM assistant_conversations WHERE user_id = $1`, userID), &c)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting assistant conversation: %w", err)
	}
	return &c, nil
}

// EnsureConversation returns the user's conversation, creating it if missing.
func (r *AssistantRepository) EnsureConversation(ctx context.Context, userID uuid.UUID) (*model.AssistantConversation, error) {
	if err := r.update(ctx, "ensuring assistant conversation",
		`INSERT INTO assistant_conversations (user_id) VALUES ($1) ON CONFLICT (user_id) DO NOTHING`, userID); err != nil {
		return nil, err
	}
	return r.GetConversation(ctx, userID)
}

// update runs one statement, wrapping its error with what.
func (r *AssistantRepository) update(ctx context.Context, what, query string, args ...any) error {
	if _, err := r.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

// SetAPIKey records (or, with nil, clears) the live process's Weaver key.
func (r *AssistantRepository) SetAPIKey(ctx context.Context, userID uuid.UUID, keyID *uuid.UUID) error {
	return r.update(ctx, "recording assistant key",
		`UPDATE assistant_conversations SET api_key_id = $2, updated_at = now() WHERE user_id = $1`, userID, keyID)
}

// ClearAPIKey clears the recorded key only while it is still keyID, so a
// revocation based on an older read cannot drop a newer key.
func (r *AssistantRepository) ClearAPIKey(ctx context.Context, userID, keyID uuid.UUID) error {
	return r.update(ctx, "clearing assistant key",
		`UPDATE assistant_conversations SET api_key_id = NULL, updated_at = now() WHERE user_id = $1 AND api_key_id = $2`,
		userID, keyID)
}

// SetSession records the Claude session to resume.
func (r *AssistantRepository) SetSession(ctx context.Context, userID uuid.UUID, sessionID string) error {
	return r.update(ctx, "recording assistant session",
		`UPDATE assistant_conversations SET claude_session_id = $2, updated_at = now() WHERE user_id = $1`, userID, sessionID)
}

// SetProgress records how far the API has consumed the runner's events.
func (r *AssistantRepository) SetProgress(ctx context.Context, userID uuid.UUID, epoch string, lastSeq int64) error {
	return r.update(ctx, "recording assistant progress",
		`UPDATE assistant_conversations SET runner_epoch = $2, last_seq = $3, updated_at = now() WHERE user_id = $1`,
		userID, epoch, lastSeq)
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
func (r *AssistantRepository) ResetConversation(ctx context.Context, userID uuid.UUID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting assistant reset: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM assistant_messages WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("deleting assistant messages: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE assistant_conversations SET claude_session_id = NULL, runner_epoch = NULL, last_seq = 0, updated_at = now()
		 WHERE user_id = $1`, userID); err != nil {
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
		`INSERT INTO assistant_messages (id, user_id, role, content) VALUES ($1, $2, $3, $4) RETURNING created_at`,
		m.ID, m.UserID, m.Role, []byte(m.Content)).Scan(&m.CreatedAt); err != nil {
		return fmt.Errorf("inserting assistant message: %w", err)
	}
	m.CreatedAt = m.CreatedAt.UTC()
	return nil
}

// SetApprovalOutcome records the outcome on the approval message for approvalID.
func (r *AssistantRepository) SetApprovalOutcome(ctx context.Context, userID uuid.UUID, approvalID, outcome string) error {
	return r.update(ctx, "recording approval outcome",
		`UPDATE assistant_messages SET content = jsonb_set(content, '{outcome}', to_jsonb($3::text))
		 WHERE user_id = $1 AND role = 'approval' AND content->>'approval_id' = $2`, userID, approvalID, outcome)
}

// ListMessages returns up to limit messages older than before (all when
// before is nil), oldest first.
func (r *AssistantRepository) ListMessages(ctx context.Context, userID uuid.UUID, before *uuid.UUID, limit int) ([]model.AssistantMessage, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, user_id, role, content, created_at FROM (
		   SELECT id, user_id, role, content, created_at FROM assistant_messages
		   WHERE user_id = $1 AND ($2::uuid IS NULL OR id < $2)
		   ORDER BY id DESC LIMIT $3
		 ) newest ORDER BY id ASC`, userID, before, limit)
	if err != nil {
		return nil, fmt.Errorf("listing assistant messages: %w", err)
	}
	defer rows.Close()
	out := []model.AssistantMessage{}
	for rows.Next() {
		var m model.AssistantMessage
		var content []byte
		if err := rows.Scan(&m.ID, &m.UserID, &m.Role, &content, &m.CreatedAt); err != nil {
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
