package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// lockScreenChatQuery locks the chat's row, selecting only its own id: under
// read committed a statement that waited on the lock re-checks only the locked
// row, so the screens are counted in the next statement. ResetConversation and
// TakeWaiting take the same lock, so a New chat waits for a screen being
// created or a waiting message being taken.
const lockScreenChatQuery = `SELECT id FROM assistant_conversations WHERE id = $1 FOR UPDATE`

// screenCountQuery reads how many screens the chat holds and its highest
// number, after the lock.
const screenCountQuery = `SELECT count(*), COALESCE(MAX(number), 0) FROM assistant_screens WHERE conversation_id = $1`

const insertScreenQuery = `INSERT INTO assistant_screens (id, conversation_id, number, title, html)
	VALUES ($1, $2, $3, $4, $5) RETURNING created_at`

// listScreensQuery lists a chat's screens without their html.
const listScreensQuery = `SELECT id, number, title, octet_length(html), created_at
	FROM assistant_screens WHERE conversation_id = $1 ORDER BY number`

const getScreenQuery = `SELECT id, number, title, html, octet_length(html), created_at
	FROM assistant_screens WHERE conversation_id = $1 AND id = $2`

// screensByIDQuery reads the screens of one chat among ids, without html.
const screensByIDQuery = `SELECT id, number, title, octet_length(html), created_at
	FROM assistant_screens WHERE conversation_id = $1 AND id = ANY($2::uuid[])`

const deleteScreensQuery = `DELETE FROM assistant_screens WHERE conversation_id = $1`

// ConversationByAPIKey returns the chat whose api_key_id is keyID (the key its
// Claude process runs with), or model.ErrNotFound.
func (r *AssistantRepository) ConversationByAPIKey(ctx context.Context, keyID uuid.UUID) (*model.AssistantConversation, error) {
	return r.getConversationWhere(ctx, "assistant conversation by key", `api_key_id = $1`, keyID)
}

// CreateScreen stores a screen on the chat, numbered one past the chat's
// highest, in one transaction that holds the chat's row locked so two calls at
// once never share a number. It returns an error wrapping model.ErrConflict
// when the chat already holds limit screens, and model.ErrNotFound when the
// chat does not exist.
func (r *AssistantRepository) CreateScreen(ctx context.Context, conv uuid.UUID, title, html string, limit int) (*model.AssistantScreen, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("starting assistant screen insert: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var locked uuid.UUID
	if err := tx.QueryRowContext(ctx, lockScreenChatQuery, conv).Scan(&locked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("locking assistant conversation: %w", err)
	}
	var count, highest int
	if err := tx.QueryRowContext(ctx, screenCountQuery, conv).Scan(&count, &highest); err != nil {
		return nil, fmt.Errorf("counting assistant screens: %w", err)
	}
	if count >= limit {
		return nil, fmt.Errorf("the chat holds %d screens: %w", count, model.ErrConflict)
	}
	id, err := uuid.NewV7()
	if err != nil {
		return nil, fmt.Errorf("generating assistant screen id: %w", err)
	}
	s := &model.AssistantScreen{ID: id, ConversationID: conv, Number: highest + 1, Title: title, Bytes: len(html)}
	if err := tx.QueryRowContext(ctx, insertScreenQuery, id, conv, s.Number, title, html).Scan(&s.CreatedAt); err != nil {
		return nil, fmt.Errorf("inserting assistant screen: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing assistant screen: %w", err)
	}
	s.CreatedAt = s.CreatedAt.UTC()
	return s, nil
}

// ListScreens returns the chat's screens, oldest first, without their html.
func (r *AssistantRepository) ListScreens(ctx context.Context, conv uuid.UUID) ([]model.AssistantScreen, error) {
	rows, err := r.db.QueryContext(ctx, listScreensQuery, conv)
	if err != nil {
		return nil, fmt.Errorf("listing assistant screens: %w", err)
	}
	defer rows.Close()
	out := []model.AssistantScreen{}
	for rows.Next() {
		s := model.AssistantScreen{ConversationID: conv}
		if err := rows.Scan(&s.ID, &s.Number, &s.Title, &s.Bytes, &s.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning assistant screen: %w", err)
		}
		s.CreatedAt = s.CreatedAt.UTC()
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing assistant screens: %w", err)
	}
	return out, nil
}

// GetScreen returns one screen of the chat with its html, or model.ErrNotFound
// when the chat has no such screen.
func (r *AssistantRepository) GetScreen(ctx context.Context, conv, id uuid.UUID) (*model.AssistantScreen, error) {
	s := model.AssistantScreen{ConversationID: conv}
	err := r.db.QueryRowContext(ctx, getScreenQuery, conv, id).
		Scan(&s.ID, &s.Number, &s.Title, &s.HTML, &s.Bytes, &s.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting assistant screen: %w", err)
	}
	s.CreatedAt = s.CreatedAt.UTC()
	return &s, nil
}

// ScreensByID returns the chat's screens among ids, keyed by id, without html.
// An id the chat lacks is absent from the map.
func (r *AssistantRepository) ScreensByID(ctx context.Context, conv uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]model.AssistantScreen, error) {
	out := map[uuid.UUID]model.AssistantScreen{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx, screensByIDQuery, conv, pq.Array(ids))
	if err != nil {
		return nil, fmt.Errorf("reading assistant screens by id: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		s := model.AssistantScreen{ConversationID: conv}
		if err := rows.Scan(&s.ID, &s.Number, &s.Title, &s.Bytes, &s.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning assistant screen: %w", err)
		}
		s.CreatedAt = s.CreatedAt.UTC()
		out[s.ID] = s
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading assistant screens by id: %w", err)
	}
	return out, nil
}
