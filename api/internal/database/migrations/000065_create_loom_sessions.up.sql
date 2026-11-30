-- The loom workspace (by name) that agent sessions for this repository run in.
ALTER TABLE source_repositories ADD COLUMN loom_workspace TEXT;

-- Loom agent sessions Weaver started for work items (AgentSessionService).
CREATE TABLE loom_sessions (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    work_item_id         UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    source_repository_id UUID REFERENCES source_repositories(id) ON DELETE SET NULL,
    loom_workspace       TEXT NOT NULL,
    loom_session_id      BIGINT,
    title                TEXT NOT NULL,
    started_by           UUID REFERENCES users(id) ON DELETE SET NULL,
    api_key_id           UUID REFERENCES api_keys(id) ON DELETE SET NULL,
    status               TEXT NOT NULL,
    session_group        TEXT,
    verdict              TEXT,
    wait_reason          TEXT,
    synced_at            TIMESTAMPTZ,
    sync_error           TEXT,
    ended_at             TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- At most one active session per work item.
CREATE UNIQUE INDEX loom_sessions_active ON loom_sessions (work_item_id) WHERE ended_at IS NULL;
CREATE INDEX idx_loom_sessions_work_item ON loom_sessions (work_item_id, created_at DESC);
