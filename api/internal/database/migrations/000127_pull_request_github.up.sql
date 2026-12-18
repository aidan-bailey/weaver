ALTER TABLE pull_requests
    ADD COLUMN github_number          INTEGER,                          -- the GitHub pull request's number, set once
    ADD COLUMN github_url             TEXT,
    ADD COLUMN github_head            TEXT,                             -- GitHub's head commit as last read
    ADD COLUMN github_mergeable       BOOLEAN,                          -- NULL while GitHub has not computed it
    ADD COLUMN github_mergeable_state TEXT,
    ADD COLUMN github_checked_base    TEXT,                             -- the base tip when the two above were read
    ADD COLUMN github_updated_at      TIMESTAMPTZ,                      -- GitHub's updated_at of the state last applied
    ADD COLUMN github_synced_at       TIMESTAMPTZ,                      -- the last successful read
    ADD COLUMN github_error_key       TEXT,                             -- why the last step toward GitHub failed
    ADD COLUMN github_error_detail    TEXT NOT NULL DEFAULT '',
    ADD COLUMN github_error_head      TEXT,                             -- the stored head when it failed
    ADD COLUMN github_attempts        INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN github_next_attempt_at TIMESTAMPTZ;

CREATE UNIQUE INDEX pull_requests_github_number ON pull_requests (source_repository_id, github_number)
    WHERE github_number IS NOT NULL;

CREATE TABLE github_pull_syncs (
    source_repository_id UUID PRIMARY KEY REFERENCES source_repositories(id) ON DELETE CASCADE,
    status               TEXT NOT NULL DEFAULT 'pending',   -- pending | ok | error
    error_key            TEXT,
    list_etag            TEXT,
    last_synced_at       TIMESTAMPTZ,
    last_attempt_at      TIMESTAMPTZ,
    sync_requested_at    TIMESTAMPTZ,
    lease_until          TIMESTAMPTZ,
    lease_token          UUID,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- The pull request a send was requested for; NULL on a press of the Send button.
ALTER TABLE repository_sends
    ADD COLUMN pull_request_id UUID REFERENCES pull_requests(id) ON DELETE SET NULL;
