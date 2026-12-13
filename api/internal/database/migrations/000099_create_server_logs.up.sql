-- The server activity log. It has no foreign keys, so an entry outlives the
-- user, key, namespace, project, item, session or conversation it names.
CREATE TABLE server_logs (
    id               UUID PRIMARY KEY,
    logged_at        TIMESTAMPTZ NOT NULL,
    kind             TEXT NOT NULL CHECK (kind IN ('api', 'action', 'task')),
    source           TEXT NOT NULL,
    name             TEXT NOT NULL,
    trigger          TEXT NOT NULL DEFAULT '',
    outcome          TEXT NOT NULL,
    error_key        TEXT NOT NULL DEFAULT '',
    duration_ms      BIGINT NOT NULL DEFAULT 0,
    request_id       TEXT NOT NULL DEFAULT '',
    method           TEXT NOT NULL DEFAULT '',
    path             TEXT NOT NULL DEFAULT '',
    status           INTEGER NOT NULL DEFAULT 0,
    remote_addr      TEXT NOT NULL DEFAULT '',
    user_agent       TEXT NOT NULL DEFAULT '',
    attempt          INTEGER NOT NULL DEFAULT 0,
    actor_type       TEXT NOT NULL DEFAULT '',
    user_id          UUID,
    user_email       TEXT NOT NULL DEFAULT '',
    key_type         TEXT NOT NULL DEFAULT '',
    key_id           UUID,
    key_name         TEXT NOT NULL DEFAULT '',
    namespace_id     UUID,
    namespace_slug   TEXT NOT NULL DEFAULT '',
    project_id       UUID,
    work_item_id     UUID,
    item_display_id  TEXT NOT NULL DEFAULT '',
    session_id       UUID,
    conversation_id  UUID,
    metadata         JSONB,
    size_bytes       INTEGER NOT NULL
);

CREATE INDEX idx_server_logs_namespace ON server_logs (namespace_id, id);
CREATE INDEX idx_server_logs_request_id ON server_logs (request_id) WHERE request_id <> '';
CREATE INDEX idx_server_logs_item ON server_logs (item_display_id, id) WHERE item_display_id <> '';
CREATE INDEX idx_server_logs_session ON server_logs (session_id, id) WHERE session_id IS NOT NULL;
CREATE INDEX idx_server_logs_conversation ON server_logs (conversation_id, id) WHERE conversation_id IS NOT NULL;
CREATE INDEX idx_server_logs_key ON server_logs (key_id, id) WHERE key_id IS NOT NULL;
