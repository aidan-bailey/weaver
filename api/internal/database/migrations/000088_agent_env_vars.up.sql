CREATE TABLE agent_env_vars (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    scope         TEXT NOT NULL CHECK (scope IN ('namespace', 'project', 'repository')),
    namespace_id  UUID NULL REFERENCES namespaces(id) ON DELETE CASCADE,
    project_id    UUID NULL REFERENCES projects(id) ON DELETE CASCADE,
    repository_id UUID NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    name          TEXT NOT NULL CHECK (name ~ '^[A-Za-z_][A-Za-z0-9_]*$' AND octet_length(name) <= 128),
    secret        BOOLEAN NOT NULL,
    value_enc     TEXT NOT NULL,
    created_by    UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    updated_by    UUID NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((scope = 'namespace') = (namespace_id IS NOT NULL)),
    CHECK ((scope = 'project') = (project_id IS NOT NULL)),
    CHECK ((scope = 'repository') = (repository_id IS NOT NULL))
);
CREATE UNIQUE INDEX uq_agent_env_vars_namespace_name ON agent_env_vars (namespace_id, name) WHERE scope = 'namespace';
CREATE UNIQUE INDEX uq_agent_env_vars_project_name ON agent_env_vars (project_id, name) WHERE scope = 'project';
CREATE UNIQUE INDEX uq_agent_env_vars_repository_name ON agent_env_vars (repository_id, name) WHERE scope = 'repository';

CREATE TABLE agent_env_defaults (
    repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    name          TEXT NOT NULL CHECK (name ~ '^[A-Za-z_][A-Za-z0-9_]*$' AND octet_length(name) <= 128),
    PRIMARY KEY (repository_id, name)
);

ALTER TABLE loom_sessions ADD COLUMN env_names TEXT[] NOT NULL DEFAULT '{}';
CREATE INDEX idx_loom_sessions_api_key ON loom_sessions (api_key_id) WHERE ended_at IS NULL;
