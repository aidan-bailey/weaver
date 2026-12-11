-- An agent session start queued until the item's closing session has closed
-- (ADEVT-746). One row per work item: a later move replaces it. The row is a
-- snapshot of every start input, taken at the move. A successful start deletes
-- it; a failed one stays, with its error key, until the item's next upsert.
CREATE TABLE agent_session_queued_starts (
    id               UUID PRIMARY KEY,                -- UUIDv7, set by the service
    work_item_id     UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    after_session_id UUID NOT NULL REFERENCES loom_sessions(id) ON DELETE CASCADE, -- the closing session it waits for
    prompt           TEXT NOT NULL,
    post_output      BOOLEAN NOT NULL DEFAULT false,
    action_id        UUID REFERENCES workflow_transition_actions(id) ON DELETE SET NULL,
    action_type      TEXT NOT NULL,                   -- snapshot, for the output run and the events
    action_position  INTEGER NOT NULL,
    action_number    INTEGER NOT NULL,
    workflow_id      UUID REFERENCES workflows(id) ON DELETE SET NULL,
    from_status      TEXT NOT NULL,
    to_status        TEXT NOT NULL,
    from_name        TEXT NOT NULL,                   -- the statuses' display names
    to_name          TEXT NOT NULL,
    requested_by     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    state            TEXT NOT NULL CHECK (state IN ('queued', 'starting', 'failed')),
    error            TEXT,                            -- an error key, for failed
    failed_at        TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (work_item_id)
);

CREATE INDEX idx_agent_session_queued_starts_due ON agent_session_queued_starts (created_at) WHERE state <> 'failed';
