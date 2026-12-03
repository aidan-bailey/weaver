-- Repository memories (ADEVT-85): Claude Code memory topic files, one shared
-- set per source repository, every version kept. MEMORY.md is never stored.
CREATE TABLE memory_files (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    path                 TEXT NOT NULL,
    current_version_id   UUID,              -- set in the same transaction as the first version
    deleted_at           TIMESTAMPTZ,       -- set while the latest version is a tombstone
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_repository_id, path)
);

-- Append-only: no row is ever updated or deleted by the application.
CREATE TABLE memory_file_versions (
    id             UUID PRIMARY KEY,        -- UUIDv7, generated after the file row lock
    memory_file_id UUID NOT NULL REFERENCES memory_files(id) ON DELETE CASCADE,
    version        INTEGER NOT NULL,        -- 1, 2, 3 ... per file, never reused
    content        TEXT,                    -- NULL on a tombstone
    content_hash   TEXT,                    -- hex sha256 of content; NULL on a tombstone
    deleted        BOOLEAN NOT NULL DEFAULT false,
    author         TEXT NOT NULL CHECK (author IN ('claude', 'human', 'curation')),
    user_id        UUID REFERENCES users(id) ON DELETE SET NULL,
    loom_workspace TEXT,
    loom_session   TEXT,
    agent          TEXT,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (memory_file_id, version),
    CHECK (deleted = (content IS NULL))
);

ALTER TABLE memory_files ADD CONSTRAINT memory_files_current_version_fk
    FOREIGN KEY (current_version_id) REFERENCES memory_file_versions(id);

CREATE INDEX idx_memory_files_repo_live ON memory_files (source_repository_id)
    WHERE deleted_at IS NULL;
