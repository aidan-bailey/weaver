-- Installations of this instance's GitHub App, kept in step with
-- GET /app/installations by GitHubAppService.Reconcile.
CREATE TABLE github_installations (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    installation_id      BIGINT NOT NULL UNIQUE,
    account_login        TEXT NOT NULL,
    account_type         TEXT NOT NULL CHECK (account_type IN ('User', 'Organization')),
    repository_selection TEXT NOT NULL CHECK (repository_selection IN ('all', 'selected')),
    status               TEXT NOT NULL CHECK (status IN ('active', 'suspended', 'removed')),
    last_reconciled_at   TIMESTAMPTZ NOT NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_github_installations_login ON github_installations (lower(account_login));

-- Namespaces a system admin has granted an installation to.
CREATE TABLE namespace_github_installations (
    namespace_id    UUID NOT NULL REFERENCES namespaces(id) ON DELETE CASCADE,
    installation_id UUID NOT NULL REFERENCES github_installations(id) ON DELETE CASCADE,
    granted_by      UUID NOT NULL REFERENCES users(id),
    granted_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (namespace_id, installation_id)
);

CREATE INDEX idx_namespace_github_installations_installation
    ON namespace_github_installations (installation_id);
