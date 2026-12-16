-- One row per repository whose loom workspace Weaver is setting up; the row
-- exists exactly while a set-up is wanted.
CREATE TABLE repository_loom_setups (
    source_repository_id UUID PRIMARY KEY REFERENCES source_repositories(id) ON DELETE CASCADE,
    state           TEXT NOT NULL CHECK (state IN ('pending', 'cloning', 'failed')),
    error_key       TEXT,
    detail          TEXT,
    retry           BOOLEAN NOT NULL DEFAULT false,
    attempts        INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    attempted_at    TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
