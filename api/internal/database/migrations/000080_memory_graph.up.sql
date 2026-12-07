-- Memory graph (ADEVT-88): what the Graphiti service holds for each source
-- repository's memory files. Postgres is the source of truth for which
-- versions are ingested and which facts cite them; the graph is rebuildable.

-- One row per repository that has entered the memory graph. generation is
-- bumped by a rebuild so work started before it can be told apart and dropped.
CREATE TABLE memory_graph_repos (
    source_repository_id UUID PRIMARY KEY REFERENCES source_repositories(id) ON DELETE CASCADE,
    generation           BIGINT NOT NULL DEFAULT 0,
    rebuild_requested_at TIMESTAMPTZ,
    caught_up_at         TIMESTAMPTZ,
    curation_due_at      TIMESTAMPTZ,
    lease_until          TIMESTAMPTZ,
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Ingest state of one memory file version.
CREATE TABLE memory_graph_versions (
    version_id           UUID PRIMARY KEY REFERENCES memory_file_versions(id) ON DELETE CASCADE,
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    memory_file_id       UUID NOT NULL REFERENCES memory_files(id) ON DELETE CASCADE,
    state                TEXT NOT NULL CHECK (state IN ('pending', 'ingested', 'failed', 'skipped')),
    skip_reason          TEXT CHECK (skip_reason IN ('superseded_by_delete', 'too_large', 'curation')),
    episode_id           TEXT,
    attempts             INT NOT NULL DEFAULT 0,
    next_attempt_at      TIMESTAMPTZ,
    last_error           TEXT,
    ingested_at          TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_repository_id, episode_id)
);

CREATE INDEX idx_memory_graph_versions_repo_state ON memory_graph_versions (source_repository_id, state);

-- A fact Graphiti extracted; id is Graphiti's edge UUID.
CREATE TABLE memory_facts (
    id                        UUID PRIMARY KEY,
    source_repository_id      UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    fact                      TEXT NOT NULL,
    relation                  TEXT NOT NULL,
    source_entity_id          UUID NOT NULL,
    source_entity             TEXT NOT NULL,
    target_entity_id          UUID NOT NULL,
    target_entity             TEXT NOT NULL,
    valid_at                  TIMESTAMPTZ,
    invalid_at                TIMESTAMPTZ,
    invalidated_by_version_id UUID REFERENCES memory_file_versions(id) ON DELETE SET NULL,
    created_at                TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at                TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_memory_facts_repo ON memory_facts (source_repository_id);

-- The versions a fact was extracted from.
CREATE TABLE memory_fact_sources (
    fact_id    UUID REFERENCES memory_facts(id) ON DELETE CASCADE,
    version_id UUID REFERENCES memory_file_versions(id) ON DELETE CASCADE,
    PRIMARY KEY (fact_id, version_id)
);

CREATE INDEX idx_memory_fact_sources_version ON memory_fact_sources (version_id);

-- A curation proposal: rewrites of memory files for a human to accept or reject.
CREATE TABLE memory_proposals (
    id                   UUID PRIMARY KEY,   -- UUIDv7, set by Go
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    status               TEXT NOT NULL CHECK (status IN ('open', 'accepted', 'rejected', 'superseded')),
    reason               TEXT NOT NULL,
    issue_keys           TEXT[] NOT NULL,
    fact_ids             UUID[] NOT NULL,
    decided_by           UUID REFERENCES users(id) ON DELETE SET NULL,
    decided_at           TIMESTAMPTZ,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_memory_proposals_repo_status ON memory_proposals (source_repository_id, status);

CREATE TABLE memory_proposal_files (
    proposal_id       UUID REFERENCES memory_proposals(id) ON DELETE CASCADE,
    path              TEXT NOT NULL,
    memory_file_id    UUID NOT NULL REFERENCES memory_files(id) ON DELETE CASCADE,
    base_version_id   UUID NOT NULL REFERENCES memory_file_versions(id),
    proposed_content  TEXT NOT NULL,
    result_version_id UUID REFERENCES memory_file_versions(id),
    PRIMARY KEY (proposal_id, path)
);
