-- One code graph per repository: the graph as internal/codegraph stores it, the
-- commit and versions it was built from, the last build's failure and the wait
-- after it, and the lease of the worker that is building it. A build counts as
-- failed from its claim until its result is recorded, so that one that ends the
-- worker leaves its failure behind.
CREATE TABLE repository_code_graphs (
    source_repository_id UUID PRIMARY KEY REFERENCES source_repositories(id) ON DELETE CASCADE,
    graph             BYTEA,        -- NULL until the first build succeeds
    commit_sha        TEXT,
    built_at          TIMESTAMPTZ,
    extractor_version TEXT,
    format_version    INTEGER,
    files             INTEGER NOT NULL DEFAULT 0,  -- source files given to the extractor
    files_read        INTEGER NOT NULL DEFAULT 0,  -- those the graph has
    error_key         TEXT,         -- the last build's failure, or the running one's in advance
    error_commit      TEXT,         -- the commit that failed, or is being built
    attempts          INTEGER NOT NULL DEFAULT 0,  -- attempts at error_commit that failed or still run
    next_attempt_at   TIMESTAMPTZ,  -- error_commit is not tried again before this; set at the claim
    lease_token       UUID,
    lease_until       TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
