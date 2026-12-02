-- The AI assistant's one running conversation per user (AssistantService):
-- its Claude session to resume, the live process's Weaver key, and how far
-- the API has consumed the runner's events (runner_epoch, last_seq).
CREATE TABLE assistant_conversations (
    user_id           UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    claude_session_id TEXT,
    api_key_id        UUID REFERENCES api_keys(id) ON DELETE SET NULL,
    runner_epoch      TEXT,
    last_seq          BIGINT NOT NULL DEFAULT 0,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- The conversation's display transcript, in Weaver's own format.
CREATE TABLE assistant_messages (
    id         UUID PRIMARY KEY,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role       TEXT NOT NULL CHECK (role IN ('user', 'assistant', 'tool', 'approval', 'error')),
    content    JSONB NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_assistant_messages_user ON assistant_messages (user_id, id);
