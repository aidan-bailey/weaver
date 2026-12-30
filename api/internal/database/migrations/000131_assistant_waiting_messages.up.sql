-- assistant_waiting_messages (ADEVT-613): a message sent to an assistant chat
-- while it replies, kept until Claude Code has read it, when it becomes a user
-- row of assistant_messages. New chat deletes them and deleting the chat
-- cascades.
CREATE TABLE assistant_waiting_messages (
    id              UUID PRIMARY KEY,           -- UUIDv7
    conversation_id UUID NOT NULL REFERENCES assistant_conversations(id) ON DELETE CASCADE,
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    position        BIGINT NOT NULL,            -- the chat's order; goes below 1 for a message put first
    mode            TEXT NOT NULL CHECK (mode IN ('next_step', 'now', 'when_finished')),
    state           TEXT NOT NULL CHECK (state IN ('held', 'handed', 'failed')),
    line_id         UUID,                       -- the line it was last written as; NULL: not written, or taken back
    content         JSONB NOT NULL,             -- as its transcript row's
    line            TEXT NOT NULL,              -- the text for Claude Code, rendered when accepted
    request         JSONB NOT NULL,             -- as sent, for Retry
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_assistant_waiting_messages_conversation ON assistant_waiting_messages (conversation_id, position);
CREATE UNIQUE INDEX uq_assistant_waiting_messages_line ON assistant_waiting_messages (line_id);
