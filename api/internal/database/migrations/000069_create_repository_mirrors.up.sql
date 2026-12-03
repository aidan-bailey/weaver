-- Read-only git mirrors of catalog repositories linked to a project, kept by
-- the worker's repository.mirror task. A row exists once a mirror has been
-- claimed or a sync requested; "wanted" is computed, never stored.
CREATE TABLE repository_mirrors (
    source_repository_id UUID PRIMARY KEY REFERENCES source_repositories(id) ON DELETE CASCADE,
    status            TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'ok', 'error')),
    error_key         TEXT,
    default_branch    TEXT,
    head_sha          TEXT,
    branch_count      INTEGER,
    size_bytes        BIGINT,
    last_synced_at    TIMESTAMPTZ,  -- last success
    last_attempt_at   TIMESTAMPTZ,  -- last try, successful or not (set at claim time)
    lease_until       TIMESTAMPTZ,
    lease_token       UUID,
    sync_requested_at TIMESTAMPTZ,  -- set by the Sync action
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_repository_mirrors_attempt ON repository_mirrors (last_attempt_at NULLS FIRST);
