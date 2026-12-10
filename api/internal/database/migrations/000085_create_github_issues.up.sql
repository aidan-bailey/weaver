-- Read-only copy of GitHub issues, one set per catalog repository.
CREATE TABLE github_issues (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    github_id            BIGINT NOT NULL,
    number               INTEGER NOT NULL,
    title                TEXT NOT NULL,
    body                 TEXT NOT NULL DEFAULT '',
    state                TEXT NOT NULL CHECK (state IN ('open', 'closed')),
    state_reason         TEXT,
    author_login         TEXT NOT NULL DEFAULT '',
    author_avatar_url    TEXT NOT NULL DEFAULT '',
    labels               JSONB NOT NULL DEFAULT '[]',
    assignees            JSONB NOT NULL DEFAULT '[]',
    milestone_title      TEXT,
    comment_count        INTEGER NOT NULL DEFAULT 0,
    html_url             TEXT NOT NULL,
    github_created_at    TIMESTAMPTZ NOT NULL,
    github_updated_at    TIMESTAMPTZ NOT NULL,
    closed_at            TIMESTAMPTZ,
    thread_synced_at     TIMESTAMPTZ, -- github_updated_at when the whole thread was last fetched
    search_vector        tsvector GENERATED ALWAYS AS (
        setweight(to_tsvector('english', coalesce(title, '')), 'A') ||
        setweight(to_tsvector('english', left(coalesce(body, ''), 200000)), 'B')
    ) STORED,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_repository_id, number)
);
CREATE INDEX idx_github_issues_list ON github_issues (source_repository_id, state, github_updated_at DESC, id DESC);
CREATE INDEX idx_github_issues_search ON github_issues USING GIN(search_vector);

CREATE TABLE github_issue_comments (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    issue_id             UUID NOT NULL REFERENCES github_issues(id) ON DELETE CASCADE,
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    github_id            BIGINT NOT NULL,
    author_login         TEXT NOT NULL DEFAULT '',
    author_avatar_url    TEXT NOT NULL DEFAULT '',
    body                 TEXT NOT NULL DEFAULT '',
    html_url             TEXT NOT NULL,
    github_created_at    TIMESTAMPTZ NOT NULL,
    github_updated_at    TIMESTAMPTZ NOT NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_repository_id, github_id)
);
CREATE INDEX idx_github_issue_comments_issue ON github_issue_comments (issue_id, github_created_at, id);

-- One row per synced repository; the shape of repository_mirrors.
CREATE TABLE github_issue_syncs (
    source_repository_id UUID PRIMARY KEY REFERENCES source_repositories(id) ON DELETE CASCADE,
    status            TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'ok', 'error')),
    error_key         TEXT,
    issues_cursor     TIMESTAMPTZ,
    comments_cursor   TIMESTAMPTZ,
    issues_etag       TEXT,
    comments_etag     TEXT,
    caught_up         BOOLEAN NOT NULL DEFAULT false,
    anonymous         BOOLEAN NOT NULL DEFAULT false, -- the last sync ran without a credential
    last_synced_at    TIMESTAMPTZ,
    last_attempt_at   TIMESTAMPTZ,
    lease_until       TIMESTAMPTZ,
    lease_token       UUID,
    sync_requested_at TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
