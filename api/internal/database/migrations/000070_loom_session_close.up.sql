-- Closing a loom agent session: the step machine's state and the archive's result.
ALTER TABLE loom_sessions
    ADD COLUMN close_requested_at TIMESTAMPTZ,
    ADD COLUMN close_requested_by UUID REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN close_step         TEXT,
    ADD COLUMN close_error        TEXT,
    ADD COLUMN close_skip_jobs    BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN archive_zip_key    TEXT,
    ADD COLUMN archive_zip_bytes  BIGINT,
    ADD COLUMN archived_at        TIMESTAMPTZ;

-- One row per archived conversation or subagent of a closed session.
CREATE TABLE loom_session_chats (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    loom_session_row_id UUID NOT NULL REFERENCES loom_sessions(id) ON DELETE CASCADE,
    kind                TEXT NOT NULL CHECK (kind IN ('conversation', 'agent')),
    loom_chat_id        TEXT NOT NULL,
    conversation_id     TEXT NOT NULL,
    entrypoint          TEXT,
    agent_type          TEXT,
    description         TEXT,
    is_current          BOOLEAN NOT NULL DEFAULT false,
    started_at          TIMESTAMPTZ,
    updated_at_loom     TIMESTAMPTZ,
    loom_bytes          BIGINT NOT NULL DEFAULT 0,
    turn_count          INT NOT NULL,
    storage_key         TEXT NOT NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (loom_session_row_id, kind, loom_chat_id)
);
