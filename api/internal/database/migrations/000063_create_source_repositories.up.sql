-- Source repositories registered in a namespace's catalog.
CREATE TABLE source_repositories (
    id             UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    namespace_id   UUID NOT NULL REFERENCES namespaces(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    url            TEXT NOT NULL,
    provider       TEXT NOT NULL CHECK (provider IN ('github', 'generic')),
    token_enc      TEXT,
    full_name      TEXT,
    description    TEXT,
    default_branch TEXT,
    visibility     TEXT CHECK (visibility IN ('public', 'private', 'internal')),
    archived       BOOLEAN,
    stars          INTEGER,
    sync_status    TEXT NOT NULL DEFAULT 'pending'
                   CHECK (sync_status IN ('pending', 'ok', 'error', 'unsupported')),
    sync_error     TEXT,
    last_synced_at TIMESTAMPTZ,
    created_by     UUID NOT NULL REFERENCES users(id),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at     TIMESTAMPTZ
);

CREATE UNIQUE INDEX idx_source_repositories_ns_url
    ON source_repositories (namespace_id, lower(url)) WHERE deleted_at IS NULL;
CREATE INDEX idx_source_repositories_namespace
    ON source_repositories (namespace_id) WHERE deleted_at IS NULL;

-- Catalog repositories a project may link its items to.
CREATE TABLE project_source_repositories (
    project_id           UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, source_repository_id)
);

-- Work item <-> repository links (0..* per item).
CREATE TABLE work_item_source_repositories (
    work_item_id         UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    created_by           UUID NOT NULL REFERENCES users(id),
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (work_item_id, source_repository_id)
);

CREATE INDEX idx_work_item_source_repositories_repo
    ON work_item_source_repositories (source_repository_id);
