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

// The waiting messages (assistant_waiting_messages): what a person sent to a
// chat while it replied, until Claude Code has read it. A method that takes a
// chat and a message id matches both, so an id from another chat does nothing.

// listWaitingQuery lists a chat's waiting messages in order. Two adds at once
// can take one position, so the id (a UUIDv7) decides between them.
const listWaitingQuery = `SELECT id, conversation_id, user_id, position, mode, state, line_id, content, line, request, created_at
	FROM assistant_waiting_messages WHERE conversation_id = $1 ORDER BY position, id`

// addWaitingQuery inserts a waiting message one past the chat's last position,
// or, when $4, one before its first; the insert reads the position itself.
const addWaitingQuery = `INSERT INTO assistant_waiting_messages (id, conversation_id, user_id, position, mode, state, line_id, content, line, request)
	SELECT $1::uuid, $2::uuid, $3::uuid,
	  CASE WHEN $4::boolean THEN COALESCE(min(position), 0) - 1 ELSE COALESCE(max(position), 0) + 1 END,
	  $5::text, $6::text, $7::uuid, $8::jsonb, $9::text, $10::jsonb
	FROM assistant_waiting_messages WHERE conversation_id = $2::uuid
	RETURNING position, created_at`

// requeueWaitingQuery puts a failed message back among the held ones, placed as
// addWaitingQuery places one. It leaves the line id: that line may have been read.
const requeueWaitingQuery = `UPDATE assistant_waiting_messages SET state = 'held', user_id = $3,
	  position = (SELECT CASE WHEN $4::boolean THEN min(position) - 1 ELSE max(position) + 1 END
	    FROM assistant_waiting_messages WHERE conversation_id = $1),
	  mode = $5, content = $6, line = $7, request = $8
	WHERE conversation_id = $1 AND id = $2 AND state = 'failed'
	RETURNING position, created_at, line_id`

const setWaitingStateQuery = `UPDATE assistant_waiting_messages SET state = $2, line_id = $3 WHERE id = $1`

// promoteWaitingQuery puts a message that still waits at the front, to be
// read now. A handed one keeps its line id: that line may have arrived.
const promoteWaitingQuery = `UPDATE assistant_waiting_messages SET mode = 'now',
	  position = (SELECT min(position) - 1 FROM assistant_waiting_messages WHERE conversation_id = $1)
	WHERE conversation_id = $1 AND id = $2 AND state IN ('held', 'handed')`

// cancelWaitingQuery deletes a message only when Claude Code cannot have it:
// a failed one, or a held one with no line written.
const cancelWaitingQuery = `DELETE FROM assistant_waiting_messages
	WHERE conversation_id = $1 AND id = $2 AND (state = 'failed' OR (state = 'held' AND line_id IS NULL))`

const deleteWaitingQuery = `DELETE FROM assistant_waiting_messages WHERE conversation_id = $1 AND id = $2`

// takeWaitingQuery removes the message written as a line and returns its id and
// what its transcript row holds.
const takeWaitingQuery = `DELETE FROM assistant_waiting_messages WHERE conversation_id = $1 AND line_id = $2
	RETURNING id, user_id, content`

// failWaitingQuery fails a chat's held and handed messages but one. Each keeps
// its line id: only the runner knows whether that line was read, and a Retry asks.
const failWaitingQuery = `UPDATE assistant_waiting_messages SET state = 'failed'
	WHERE conversation_id = $1 AND state IN ('held', 'handed') AND id <> $2`

// failWaitingElsewhereQuery is failWaitingQuery for every chat not in $1,
// which must be an array, empty or not: against NULL it would match no row.
const failWaitingElsewhereQuery = `UPDATE assistant_waiting_messages SET state = 'failed'
	WHERE state IN ('held', 'handed') AND conversation_id <> ALL($1::uuid[])`

// A message that is sent as a turn of its own is stored in the transcript, with the
// id it waits under as its waiting_id, before its waiting row is deleted. What an
// API that stopped in between left behind is found by that id.

// listSentWaitingQuery lists the chats with such a row.
const listSentWaitingQuery = `SELECT DISTINCT w.conversation_id FROM assistant_waiting_messages w
	JOIN assistant_messages m ON m.conversation_id = w.conversation_id AND m.role = 'user' AND m.content->>'waiting_id' = w.id::text`

// deleteSentWaitingQuery deletes a chat's such rows.
const deleteSentWaitingQuery = `DELETE FROM assistant_waiting_messages w USING assistant_messages m
	WHERE w.conversation_id = $1 AND m.conversation_id = w.conversation_id AND m.role = 'user' AND m.content->>'waiting_id' = w.id::text`

const clearWaitingQuery = `DELETE FROM assistant_waiting_messages WHERE conversation_id = $1`

const deleteMessageQuery = `DELETE FROM assistant_messages WHERE conversation_id = $1 AND id = $2 AND role = 'user'`

// ListWaiting returns the chat's waiting messages in the order they go.
func (r *AssistantRepository) ListWaiting(ctx context.Context, conv uuid.UUID) ([]model.AssistantWaitingMessage, error) {
	rows, err := r.db.QueryContext(ctx, listWaitingQuery, conv)
	if err != nil {
		return nil, fmt.Errorf("listing waiting assistant messages: %w", err)
	}
	defer rows.Close()
	out := []model.AssistantWaitingMessage{}
	for rows.Next() {
		var m model.AssistantWaitingMessage
		var line uuid.NullUUID
		var content, request []byte
		if err := rows.Scan(&m.ID, &m.ConversationID, &m.UserID, &m.Position, &m.Mode, &m.State, &line,
			&content, &m.Line, &request, &m.CreatedAt); err != nil {
			return nil, fmt.Errorf("scanning waiting assistant message: %w", err)
		}
		if line.Valid {
			id := line.UUID
			m.LineID = &id
		}
		m.Content, m.Request = content, request
		m.CreatedAt = m.CreatedAt.UTC()
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing waiting assistant messages: %w", err)
	}
	return out, nil
}

// AddWaiting stores m as the chat's last waiting message, or its first when
// first is set, giving it its ID (a UUIDv7), Position and CreatedAt.
func (r *AssistantRepository) AddWaiting(ctx context.Context, m *model.AssistantWaitingMessage, first bool) error {
	id, err := uuid.NewV7()
	if err != nil {
		return fmt.Errorf("generating waiting assistant message id: %w", err)
	}
	m.ID = id
	if err := r.db.QueryRowContext(ctx, addWaitingQuery,
		m.ID, m.ConversationID, m.UserID, first, m.Mode, m.State, m.LineID, []byte(m.Content), m.Line, []byte(m.Request),
	).Scan(&m.Position, &m.CreatedAt); err != nil {
		return fmt.Errorf("inserting waiting assistant message: %w", err)
	}
	m.CreatedAt = m.CreatedAt.UTC()
	return nil
}

// RequeueWaiting puts the chat's failed message m.ID back as a held one, with m's
// user, mode, content, line and request: last, or first when first is set. It
// gives m the Position, CreatedAt and LineID the row has, and reports false, with
// nothing changed, when the chat has no such failed message.
func (r *AssistantRepository) RequeueWaiting(ctx context.Context, m *model.AssistantWaitingMessage, first bool) (bool, error) {
	var line uuid.NullUUID
	err := r.db.QueryRowContext(ctx, requeueWaitingQuery,
		m.ConversationID, m.ID, m.UserID, first, m.Mode, []byte(m.Content), m.Line, []byte(m.Request),
	).Scan(&m.Position, &m.CreatedAt, &line)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("requeueing waiting assistant message: %w", err)
	}
	m.State, m.CreatedAt, m.LineID = model.AssistantWaitingHeld, m.CreatedAt.UTC(), nil
	if line.Valid {
		m.LineID = &line.UUID
	}
	return true, nil
}

// SetWaitingState sets a waiting message's state and the line it was last
// written as (nil: not written, or known to be unread).
func (r *AssistantRepository) SetWaitingState(ctx context.Context, id uuid.UUID, state string, line *uuid.UUID) error {
	return r.update(ctx, "setting waiting assistant message state", setWaitingStateQuery, id, state, line)
}

// PromoteWaiting puts a held or handed message at the front of the chat's
// list with mode now, and reports whether it did.
func (r *AssistantRepository) PromoteWaiting(ctx context.Context, conv, id uuid.UUID) (bool, error) {
	return r.changed(ctx, "promoting waiting assistant message", promoteWaitingQuery, conv, id)
}

// CancelWaiting deletes a message that has failed, or is held and was never
// written, and reports whether it did.
func (r *AssistantRepository) CancelWaiting(ctx context.Context, conv, id uuid.UUID) (bool, error) {
	return r.changed(ctx, "cancelling waiting assistant message", cancelWaitingQuery, conv, id)
}

// DeleteWaiting deletes a waiting message, whatever its state.
func (r *AssistantRepository) DeleteWaiting(ctx context.Context, conv, id uuid.UUID) error {
	return r.update(ctx, "deleting waiting assistant message", deleteWaitingQuery, conv, id)
}

// TakeWaiting moves the message written as line into the transcript: in one
// transaction it deletes the waiting row and inserts its user message, which
// sorts as one sent now. It returns that message and the id the waiting one had,
// or a nil message when the chat has no row with that line, so a second report
// of a line adds nothing. It locks the chat's row first, as ResetConversation
// does, so neither finds the other half done.
func (r *AssistantRepository) TakeWaiting(ctx context.Context, conv, line uuid.UUID) (*model.AssistantMessage, uuid.UUID, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, uuid.Nil, fmt.Errorf("starting the take of a waiting assistant message: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	var locked uuid.UUID
	if err := tx.QueryRowContext(ctx, lockScreenChatQuery, conv).Scan(&locked); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, uuid.Nil, nil
		}
		return nil, uuid.Nil, fmt.Errorf("locking the assistant conversation: %w", err)
	}
	m := &model.AssistantMessage{ConversationID: conv, Role: model.AssistantRoleUser}
	var id uuid.UUID
	var content []byte
	if err := tx.QueryRowContext(ctx, takeWaitingQuery, conv, line).Scan(&id, &m.UserID, &content); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, uuid.Nil, nil
		}
		return nil, uuid.Nil, fmt.Errorf("deleting the taken waiting assistant message: %w", err)
	}
	m.Content = content
	if err := insertAssistantMessage(ctx, tx, m); err != nil {
		return nil, uuid.Nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, uuid.Nil, fmt.Errorf("committing the take of a waiting assistant message: %w", err)
	}
	return m, id, nil
}

// FailWaiting fails every held or handed message of the chat but except
// (uuid.Nil: all of them), and reports whether any did.
func (r *AssistantRepository) FailWaiting(ctx context.Context, conv, except uuid.UUID) (bool, error) {
	return r.changed(ctx, "failing waiting assistant messages", failWaitingQuery, conv, except)
}

// FailWaitingElsewhere fails every held or handed message of the chats not in
// keep; with keep empty, of every chat.
func (r *AssistantRepository) FailWaitingElsewhere(ctx context.Context, keep []uuid.UUID) error {
	ids := make([]string, 0, len(keep))
	for _, id := range keep {
		ids = append(ids, id.String())
	}
	return r.update(ctx, "failing waiting assistant messages elsewhere", failWaitingElsewhereQuery, pq.Array(ids))
}

// ListSentWaiting returns the chats that have a waiting message which is in their
// transcript already.
func (r *AssistantRepository) ListSentWaiting(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := r.db.QueryContext(ctx, listSentWaitingQuery)
	if err != nil {
		return nil, fmt.Errorf("listing chats with sent waiting assistant messages: %w", err)
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning a chat with sent waiting assistant messages: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing chats with sent waiting assistant messages: %w", err)
	}
	return out, nil
}

// DeleteSentWaiting deletes the chat's waiting messages that are in its transcript
// already. A send under way has such a row too: the caller must keep the two apart.
func (r *AssistantRepository) DeleteSentWaiting(ctx context.Context, conv uuid.UUID) error {
	return r.update(ctx, "deleting sent waiting assistant messages", deleteSentWaitingQuery, conv)
}

// ClearWaiting deletes all of the chat's waiting messages.
func (r *AssistantRepository) ClearWaiting(ctx context.Context, conv uuid.UUID) error {
	return r.update(ctx, "clearing waiting assistant messages", clearWaitingQuery, conv)
}

// DeleteMessage takes a user message out of the chat's transcript: one stored
// for a turn that never started. No other role's row is deleted.
func (r *AssistantRepository) DeleteMessage(ctx context.Context, conv, id uuid.UUID) error {
	return r.update(ctx, "deleting assistant message", deleteMessageQuery, conv, id)
}

// changed runs one statement and reports whether it changed any row, wrapping
// its error with what.
func (r *AssistantRepository) changed(ctx context.Context, what, query string, args ...any) (bool, error) {
	res, err := r.db.ExecContext(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("%s: %w", what, err)
	}
	return n > 0, nil
}
