ALTER TABLE source_repositories ADD COLUMN pull_request_counter INTEGER NOT NULL DEFAULT 0;

CREATE TABLE pull_requests (
    id                   UUID PRIMARY KEY,
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    number               INTEGER NOT NULL,
    project_id           UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    session_id           UUID REFERENCES loom_sessions(id) ON DELETE SET NULL,
    head_branch          TEXT NOT NULL,
    base_branch          TEXT NOT NULL,
    title                TEXT NOT NULL,
    description          TEXT NOT NULL DEFAULT '',
    author_id            UUID REFERENCES users(id) ON DELETE SET NULL,
    state                TEXT NOT NULL CHECK (state IN ('open', 'closed', 'merged')),
    opened_commit        TEXT,        -- the head when opened
    head_commit          TEXT,        -- the branch's tip as the mirror last showed it
    merge_base           TEXT,        -- the merge base with the base branch at head_commit
    landed_commit        TEXT,        -- ADEVT-1141 fills it
    branch_deleted_at    TIMESTAMPTZ, -- when the worker first found the branch gone from the mirror
    closed_at            TIMESTAMPTZ,
    closed_by            UUID REFERENCES users(id) ON DELETE SET NULL,
    merged_at            TIMESTAMPTZ, -- ADEVT-1141 fills it
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_repository_id, number)
);
CREATE UNIQUE INDEX pull_requests_one_open_per_session ON pull_requests (session_id)
    WHERE state = 'open';
CREATE INDEX idx_pull_requests_project ON pull_requests (project_id, id DESC);
CREATE INDEX idx_pull_requests_open ON pull_requests (source_repository_id) WHERE state = 'open';

CREATE TABLE pull_request_work_items (
    pull_request_id UUID NOT NULL REFERENCES pull_requests(id) ON DELETE CASCADE,
    work_item_id    UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    created_by      UUID REFERENCES users(id) ON DELETE SET NULL,
    -- The item the opening session belongs to: it cannot be unlinked, even after the session row is gone.
    session_item    BOOLEAN NOT NULL DEFAULT false,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (pull_request_id, work_item_id)
);
CREATE INDEX idx_pull_request_work_items_item ON pull_request_work_items (work_item_id);

CREATE TABLE pull_request_comments (
    id              UUID PRIMARY KEY,
    pull_request_id UUID NOT NULL REFERENCES pull_requests(id) ON DELETE CASCADE,
    author_id       UUID REFERENCES users(id) ON DELETE SET NULL,
    body            TEXT NOT NULL,
    edit_count      INTEGER NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at      TIMESTAMPTZ
);
CREATE INDEX idx_pull_request_comments_pr ON pull_request_comments (pull_request_id, id);

CREATE TABLE pull_request_events (
    id              UUID PRIMARY KEY,
    pull_request_id UUID NOT NULL REFERENCES pull_requests(id) ON DELETE CASCADE,
    actor_id        UUID REFERENCES users(id) ON DELETE SET NULL, -- NULL for the worker
    event_type      TEXT NOT NULL,
    metadata        JSONB NOT NULL DEFAULT '{}',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_pull_request_events_pr ON pull_request_events (pull_request_id, id);
