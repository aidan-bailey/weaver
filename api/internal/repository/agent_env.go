package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// AgentEnvRepository persists the environment variables agent sessions can be
// given (agent_env_vars), a repository's default names (agent_env_defaults) and
// reads the names a session was given back through its API key.
type AgentEnvRepository struct {
	db *sql.DB
}

// NewAgentEnvRepository creates an AgentEnvRepository.
func NewAgentEnvRepository(db *sql.DB) *AgentEnvRepository {
	return &AgentEnvRepository{db: db}
}

// agentEnvOwnerColumn returns the owner column of a scope. It is a switch over
// the scope constants, so a column name is never built from input.
func agentEnvOwnerColumn(scope string) (string, error) {
	switch scope {
	case model.AgentEnvScopeNamespace:
		return "namespace_id", nil
	case model.AgentEnvScopeProject:
		return "project_id", nil
	case model.AgentEnvScopeRepository:
		return "repository_id", nil
	}
	return "", fmt.Errorf("unknown agent env scope %q", scope)
}

// agentEnvColumns are the columns scanAgentEnvVar reads, from alias v.
const agentEnvColumns = `v.id, v.scope, v.namespace_id, v.project_id, v.repository_id, v.name, v.secret, v.value_enc,
	v.created_by, v.updated_by, v.created_at, v.updated_at`

func scanAgentEnvVar(rows *sql.Rows, v *model.AgentEnvVar, extra ...any) error {
	dest := []any{
		&v.ID, &v.Scope, &v.NamespaceID, &v.ProjectID, &v.RepositoryID, &v.Name, &v.Secret, &v.ValueEnc,
		&v.CreatedBy, &v.UpdatedBy, &v.CreatedAt, &v.UpdatedAt,
	}
	if err := rows.Scan(append(dest, extra...)...); err != nil {
		return err
	}
	v.CreatedAt = v.CreatedAt.UTC()
	v.UpdatedAt = v.UpdatedAt.UTC()
	return nil
}

func (r *AgentEnvRepository) queryVars(ctx context.Context, what, query string, args ...any) ([]model.AgentEnvVar, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	defer rows.Close()
	out := []model.AgentEnvVar{}
	for rows.Next() {
		var v model.AgentEnvVar
		if err := scanAgentEnvVar(rows, &v); err != nil {
			return nil, fmt.Errorf("scanning agent env variable: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return out, nil
}

// isAgentEnvConflict reports whether err is a unique-constraint violation.
func isAgentEnvConflict(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == "23505"
}

// ListByOwner returns the variables one owner holds, by name.
func (r *AgentEnvRepository) ListByOwner(ctx context.Context, scope string, ownerID uuid.UUID) ([]model.AgentEnvVar, error) {
	col, err := agentEnvOwnerColumn(scope)
	if err != nil {
		return nil, err
	}
	return r.queryVars(ctx, "listing agent env variables",
		`SELECT `+agentEnvColumns+` FROM agent_env_vars v WHERE v.scope = $1 AND v.`+col+` = $2 ORDER BY v.name`,
		scope, ownerID)
}

// Create inserts v and sets its ID and times. It returns model.ErrConflict when
// the owner already holds a variable of that name.
func (r *AgentEnvRepository) Create(ctx context.Context, v *model.AgentEnvVar) error {
	if _, err := agentEnvOwnerColumn(v.Scope); err != nil {
		return err
	}
	err := r.db.QueryRowContext(ctx,
		`INSERT INTO agent_env_vars (scope, namespace_id, project_id, repository_id, name, secret, value_enc, created_by, updated_by)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		 RETURNING id, created_at, updated_at`,
		v.Scope, v.NamespaceID, v.ProjectID, v.RepositoryID, v.Name, v.Secret, v.ValueEnc, v.CreatedBy, v.UpdatedBy,
	).Scan(&v.ID, &v.CreatedAt, &v.UpdatedAt)
	if err != nil {
		if isAgentEnvConflict(err) {
			return model.ErrConflict
		}
		return fmt.Errorf("inserting agent env variable: %w", err)
	}
	v.CreatedAt = v.CreatedAt.UTC()
	v.UpdatedAt = v.UpdatedAt.UTC()
	return nil
}

// Update rewrites the variable named name of the owner with v's name, secret
// flag, value and updater, and sets v.UpdatedAt. It returns model.ErrNotFound
// when the owner holds no such variable and model.ErrConflict when v.Name is
// taken by another.
func (r *AgentEnvRepository) Update(ctx context.Context, scope string, ownerID uuid.UUID, name string, v *model.AgentEnvVar) error {
	col, err := agentEnvOwnerColumn(scope)
	if err != nil {
		return err
	}
	err = r.db.QueryRowContext(ctx,
		`UPDATE agent_env_vars SET name = $1, secret = $2, value_enc = $3, updated_by = $4, updated_at = now()
		 WHERE scope = $5 AND `+col+` = $6 AND name = $7
		 RETURNING updated_at`,
		v.Name, v.Secret, v.ValueEnc, v.UpdatedBy, scope, ownerID, name,
	).Scan(&v.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ErrNotFound
	}
	if err != nil {
		if isAgentEnvConflict(err) {
			return model.ErrConflict
		}
		return fmt.Errorf("updating agent env variable: %w", err)
	}
	v.UpdatedAt = v.UpdatedAt.UTC()
	return nil
}

// Delete removes the owner's variable of that name, or returns
// model.ErrNotFound.
func (r *AgentEnvRepository) Delete(ctx context.Context, scope string, ownerID uuid.UUID, name string) error {
	col, err := agentEnvOwnerColumn(scope)
	if err != nil {
		return err
	}
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM agent_env_vars WHERE scope = $1 AND `+col+` = $2 AND name = $3`, scope, ownerID, name)
	if err != nil {
		return fmt.Errorf("deleting agent env variable: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// listInReachQuery takes each owner's variables only while the owner is live;
// a NULL $1 or $3 matches nothing.
const listInReachQuery = `SELECT ` + agentEnvColumns + ` FROM agent_env_vars v
	WHERE (v.scope = 'namespace' AND v.namespace_id = $1)
	   OR (v.scope = 'project' AND v.project_id = $2
	       AND EXISTS (SELECT 1 FROM projects p WHERE p.id = v.project_id AND p.deleted_at IS NULL))
	   OR (v.scope = 'repository' AND v.repository_id = $3
	       AND EXISTS (SELECT 1 FROM source_repositories sr WHERE sr.id = v.repository_id AND sr.deleted_at IS NULL))
	ORDER BY v.name, v.scope`

// ListInReach returns the variables of the namespace, the project and the
// repository, those of an owner that is deleted left out. A nil namespace or
// repository contributes nothing.
func (r *AgentEnvRepository) ListInReach(ctx context.Context, namespaceID *uuid.UUID, projectID uuid.UUID, repositoryID *uuid.UUID) ([]model.AgentEnvVar, error) {
	return r.queryVars(ctx, "listing agent env variables in reach", listInReachQuery, namespaceID, projectID, repositoryID)
}

// candidatesQuery takes a project's variables only through the projects the
// repository is assigned to, and only while the project is live.
const candidatesQuery = `SELECT ` + agentEnvColumns + `, COALESCE(p.key, '')
	FROM agent_env_vars v
	LEFT JOIN projects p ON p.id = v.project_id AND p.deleted_at IS NULL
	WHERE (v.scope = 'namespace' AND v.namespace_id = $2)
	   OR (v.scope = 'project' AND p.id IS NOT NULL
	       AND EXISTS (SELECT 1 FROM project_source_repositories psr
	                   WHERE psr.project_id = v.project_id AND psr.source_repository_id = $1))
	ORDER BY v.name, v.scope, COALESCE(p.key, '')`

// Candidates returns what a launch picker offers for a repository: the
// namespace's variables and those of the live projects the repository is
// assigned to, with ProjectKey filled for the latter.
func (r *AgentEnvRepository) Candidates(ctx context.Context, repositoryID, namespaceID uuid.UUID) ([]model.AgentEnvVar, error) {
	rows, err := r.db.QueryContext(ctx, candidatesQuery, repositoryID, namespaceID)
	if err != nil {
		return nil, fmt.Errorf("listing agent env candidates: %w", err)
	}
	defer rows.Close()
	out := []model.AgentEnvVar{}
	for rows.Next() {
		var v model.AgentEnvVar
		if err := scanAgentEnvVar(rows, &v, &v.ProjectKey); err != nil {
			return nil, fmt.Errorf("scanning agent env candidate: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing agent env candidates: %w", err)
	}
	return out, nil
}

// DefaultNames returns the names a repository preselects in the launch picker.
func (r *AgentEnvRepository) DefaultNames(ctx context.Context, repositoryID uuid.UUID) ([]string, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT name FROM agent_env_defaults WHERE repository_id = $1 ORDER BY name`, repositoryID)
	if err != nil {
		return nil, fmt.Errorf("listing agent env default names: %w", err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("scanning agent env default name: %w", err)
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing agent env default names: %w", err)
	}
	return out, nil
}

// ReplaceDefaultNames sets a repository's default names to names, in one
// transaction.
func (r *AgentEnvRepository) ReplaceDefaultNames(ctx context.Context, repositoryID uuid.UUID, names []string) error {
	if names == nil {
		names = []string{}
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning agent env defaults replace: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	if _, err := tx.ExecContext(ctx, `DELETE FROM agent_env_defaults WHERE repository_id = $1`, repositoryID); err != nil {
		return fmt.Errorf("clearing agent env default names: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO agent_env_defaults (repository_id, name) SELECT $1, unnest($2::text[])`,
		repositoryID, pq.Array(names)); err != nil {
		return fmt.Errorf("inserting agent env default names: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing agent env defaults replace: %w", err)
	}
	return nil
}

// SessionByAPIKey returns the active loom session that holds the API key, with
// its work item's project and that project's namespace. It returns
// model.ErrNotFound when no active session in a live project holds the key.
func (r *AgentEnvRepository) SessionByAPIKey(ctx context.Context, keyID uuid.UUID) (*model.AgentEnvSession, error) {
	var s model.AgentEnvSession
	err := r.db.QueryRowContext(ctx,
		`SELECT ls.id, w.project_id, p.namespace_id, ls.source_repository_id, ls.env_names
		 FROM loom_sessions ls
		 JOIN work_items w ON w.id = ls.work_item_id
		 JOIN projects p ON p.id = w.project_id AND p.deleted_at IS NULL
		 WHERE ls.api_key_id = $1 AND ls.ended_at IS NULL`, keyID,
	).Scan(&s.RowID, &s.ProjectID, &s.NamespaceID, &s.RepositoryID, pq.Array(&s.EnvNames))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("finding loom session by api key: %w", err)
	}
	if s.EnvNames == nil {
		s.EnvNames = []string{}
	}
	return &s, nil
}
