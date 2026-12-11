-- Assistant skill runs queued by a move (ADEVT-774). A run_assistant_skill
-- transition action inserts one row per move; a dispatcher drains them one per
-- item at a time, so a run behind a running one waits as queued.
-- action_id goes NULL when its action is deleted: the run keeps its own copy of
-- everything it needs (names, skill, message).
CREATE TABLE assistant_runs (
    id              UUID PRIMARY KEY,
    action_id       UUID REFERENCES workflow_transition_actions(id) ON DELETE SET NULL,
    action_number   INTEGER NOT NULL,
    work_item_id    UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    conversation_id UUID REFERENCES assistant_conversations(id) ON DELETE SET NULL,
    from_status     TEXT NOT NULL,
    to_status       TEXT NOT NULL,
    from_name       TEXT NOT NULL,
    to_name         TEXT NOT NULL,
    skill_name      TEXT NOT NULL,
    message         TEXT NOT NULL,
    state           TEXT NOT NULL DEFAULT 'queued'
                    CHECK (state IN ('queued', 'running', 'done', 'failed', 'cancelled')),
    reason          TEXT,
    reason_params   JSONB,
    refused         JSONB NOT NULL DEFAULT '[]',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at      TIMESTAMPTZ,
    finished_at     TIMESTAMPTZ
);

-- One queued run per (item, action): a second move that queues the same action
-- for the item while the first still waits adds nothing. A running run does not
-- count, so a new move queues behind it.
CREATE UNIQUE INDEX idx_assistant_runs_queued_item_action
    ON assistant_runs (work_item_id, action_id) WHERE state = 'queued';
CREATE INDEX idx_assistant_runs_queued ON assistant_runs (created_at) WHERE state = 'queued';
CREATE INDEX idx_assistant_runs_running ON assistant_runs (started_at) WHERE state = 'running';
