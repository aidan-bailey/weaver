CREATE TABLE github_ci_syncs (
    source_repository_id UUID PRIMARY KEY REFERENCES source_repositories(id) ON DELETE CASCADE,
    status               TEXT NOT NULL DEFAULT 'pending',   -- pending | ok | error
    error_key            TEXT,
    runs_etag            TEXT,
    list_floor_at        TIMESTAMPTZ,                       -- creation time of the oldest run the list page covers
    active_workflow_ids  BIGINT[],                          -- NULL until the workflows were read
    workflows_read_at    TIMESTAMPTZ,                       -- when they were last read (read at most every 10 minutes)
    seeded_branch        TEXT,                              -- the default branch the seed last read
    caught_up            BOOLEAN NOT NULL DEFAULT false,
    active               BOOLEAN NOT NULL DEFAULT false,    -- has an unfinished run
    anonymous            BOOLEAN NOT NULL DEFAULT false,    -- the last sync had no credential
    last_synced_at       TIMESTAMPTZ,
    last_attempt_at      TIMESTAMPTZ,
    changed_at           TIMESTAMPTZ,                       -- last sync that changed a row
    sync_requested_at    TIMESTAMPTZ,
    lease_until          TIMESTAMPTZ,
    lease_token          UUID,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE github_ci_runs (
    id                   UUID PRIMARY KEY,
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    run_id               BIGINT NOT NULL,        -- GitHub's run ID
    workflow_id          BIGINT NOT NULL,
    name                 TEXT NOT NULL,          -- the GitHub workflow's name
    title                TEXT NOT NULL,          -- display_title
    path                 TEXT NOT NULL,
    run_number           INTEGER NOT NULL,
    run_attempt          INTEGER NOT NULL DEFAULT 1,
    event                TEXT NOT NULL,
    status               TEXT NOT NULL,          -- GitHub's, as sent
    conclusion           TEXT,
    head_branch          TEXT,
    head_sha             TEXT NOT NULL,
    from_fork            BOOLEAN NOT NULL DEFAULT false, -- head_repository is another repository: never in the gate
    actor_login          TEXT,
    actor_avatar_url     TEXT,
    html_url             TEXT NOT NULL,
    github_created_at    TIMESTAMPTZ NOT NULL,
    github_updated_at    TIMESTAMPTZ NOT NULL,
    run_started_at       TIMESTAMPTZ,
    checked_at           TIMESTAMPTZ,            -- last read alone (step 4)
    jobs_wanted          BOOLEAN NOT NULL DEFAULT false, -- seen unfinished, or failed
    jobs_etag            TEXT,
    jobs_read_at         TIMESTAMPTZ,            -- last read of its jobs; NULL = none copied
    jobs_final           BOOLEAN NOT NULL DEFAULT false, -- read whole since the run finished
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_repository_id, run_id)
);
CREATE INDEX idx_github_ci_runs_recent ON github_ci_runs (github_created_at DESC, id DESC);
CREATE INDEX idx_github_ci_runs_gate ON github_ci_runs (source_repository_id, head_branch, workflow_id, github_created_at DESC);
CREATE INDEX idx_github_ci_runs_unfinished ON github_ci_runs (source_repository_id) WHERE status <> 'completed';

CREATE TABLE github_ci_jobs (
    id                   UUID PRIMARY KEY,
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    ci_run_id            UUID NOT NULL REFERENCES github_ci_runs(id) ON DELETE CASCADE,
    job_id               BIGINT NOT NULL,        -- GitHub's job ID
    run_attempt          INTEGER NOT NULL DEFAULT 1,
    name                 TEXT NOT NULL,
    status               TEXT NOT NULL,
    conclusion           TEXT,
    started_at           TIMESTAMPTZ,
    completed_at         TIMESTAMPTZ,
    html_url             TEXT,
    steps                JSONB NOT NULL DEFAULT '[]', -- [{number,name,status,conclusion,started_at,completed_at}]
    log_state            TEXT NOT NULL DEFAULT 'none', -- none | pending | stored | gone | too_large | needs_credential
    log_attempts         INTEGER NOT NULL DEFAULT 0,
    log_excerpt          TEXT,
    log_truncated        BOOLEAN NOT NULL DEFAULT false,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_repository_id, job_id)
);
CREATE INDEX idx_github_ci_jobs_run ON github_ci_jobs (ci_run_id, started_at, id);
