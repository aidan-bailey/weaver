-- One row per request to send a branch to its upstream, and its outcome. Rows
-- are the record of what Weaver sent, and go only with their repository.
CREATE TABLE repository_sends (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    repository_id     UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    branch            TEXT NOT NULL,
    commit            TEXT NOT NULL,
    expected_upstream TEXT,
    state             TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'sending', 'sent', 'failed')),
    error_key         TEXT,
    detail            TEXT NOT NULL DEFAULT '',
    requested_by      UUID REFERENCES users(id) ON DELETE SET NULL,
    requested_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at        TIMESTAMPTZ,
    finished_at       TIMESTAMPTZ,
    attempts          INTEGER NOT NULL DEFAULT 0,
    lease_until       TIMESTAMPTZ
);

-- One send of a branch at a time is a database fact: of two presses that
-- race, one inserts and the other is refused.
CREATE UNIQUE INDEX repository_sends_one_active
    ON repository_sends (repository_id, branch)
    WHERE state IN ('pending', 'sending');

-- The branch's latest send.
CREATE INDEX repository_sends_latest
    ON repository_sends (repository_id, branch, requested_at DESC);
