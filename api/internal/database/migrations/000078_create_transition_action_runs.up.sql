-- One reply-producing transition action run whose agent output Weaver posts
-- as a comment (ADEVT-122). Rows exist only for actions with
-- post_output_as_comment on.
CREATE TABLE transition_action_runs (
    id                   UUID PRIMARY KEY,                -- UUIDv7, set by the service
    action_id            UUID REFERENCES workflow_transition_actions(id) ON DELETE SET NULL,
    action_type          TEXT NOT NULL,                   -- snapshot, for the note
    action_position      INTEGER NOT NULL,                -- snapshot, for the note
    work_item_id         UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    loom_session_row_id  UUID NOT NULL REFERENCES loom_sessions(id) ON DELETE CASCADE,
    workflow_id          UUID REFERENCES workflows(id) ON DELETE SET NULL, -- for the statuses' display names
    outcome              TEXT NOT NULL CHECK (outcome IN ('started', 'prompted', 'close_requested')),
    from_status          TEXT NOT NULL,                   -- status names, as on the item
    to_status            TEXT NOT NULL,
    triggered_by         UUID REFERENCES users(id) ON DELETE SET NULL,
    sent_at              TIMESTAMPTZ,                     -- NULL for close_requested (read from the session row)
    since_before         TEXT,                            -- prompted only
    status_before        TEXT,                            -- prompted only
    state                TEXT NOT NULL DEFAULT 'pending'
                         CHECK (state IN ('pending', 'posted', 'empty', 'failed', 'timed_out')),
    reply_turn_id        BIGINT,                          -- loom's turn id once the reply is found
    comment_id           UUID,                            -- fixed before the insert (section 8)
    comment_body         TEXT,                            -- what is (or was) posted
    comment_posted_at    TIMESTAMPTZ,                     -- set once the comment row exists
    error                TEXT,                            -- the reason, for failed / timed_out / empty
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_transition_action_runs_pending ON transition_action_runs (created_at) WHERE state = 'pending';
CREATE INDEX idx_transition_action_runs_undelivered ON transition_action_runs (created_at)
    WHERE comment_id IS NOT NULL AND comment_posted_at IS NULL;
CREATE INDEX idx_transition_action_runs_session ON transition_action_runs (loom_session_row_id) WHERE state = 'pending';
