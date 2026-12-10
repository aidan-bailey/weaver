package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ProjectSourceRepoRepository handles which catalog repositories a project uses.
type ProjectSourceRepoRepository struct {
	db *sql.DB
}

// NewProjectSourceRepoRepository creates a new ProjectSourceRepoRepository.
func NewProjectSourceRepoRepository(db *sql.DB) *ProjectSourceRepoRepository {
	return &ProjectSourceRepoRepository{db: db}
}

// IsAssigned reports whether a non-deleted repository is assigned to a project.
func (r *ProjectSourceRepoRepository) IsAssigned(ctx context.Context, projectID, repoID uuid.UUID) (bool, error) {
	var ok bool
	err := r.db.QueryRowContext(ctx,
		`SELECT EXISTS (
		   SELECT 1 FROM project_source_repositories psr
		   JOIN source_repositories sr ON sr.id = psr.source_repository_id AND sr.deleted_at IS NULL
		   WHERE psr.project_id = $1 AND psr.source_repository_id = $2)`,
		projectID, repoID).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("checking source repository assignment: %w", err)
	}
	return ok, nil
}

// userProjectAccessQuery asks whether a user belongs, in any role but
// customer, to a non-deleted project in the repository's namespace that the
// repository is assigned to.
const userProjectAccessQuery = `SELECT EXISTS (
	SELECT 1 FROM project_source_repositories psr
	JOIN source_repositories sr ON sr.id = psr.source_repository_id
	JOIN projects p ON p.id = psr.project_id
	JOIN project_members pm ON pm.project_id = p.id
	WHERE pm.user_id = $1 AND psr.source_repository_id = $2
	  AND sr.deleted_at IS NULL
	  AND p.deleted_at IS NULL AND p.namespace_id = sr.namespace_id
	  AND pm.role <> 'customer')`

// UserHasProjectAccess reports whether the user may read a repository through
// a project: a member in any role but customer of a non-deleted project in
// the repository's namespace that the repository is assigned to.
func (r *ProjectSourceRepoRepository) UserHasProjectAccess(ctx context.Context, userID, repoID uuid.UUID) (bool, error) {
	var ok bool
	if err := r.db.QueryRowContext(ctx, userProjectAccessQuery, userID, repoID).Scan(&ok); err != nil {
		return false, fmt.Errorf("checking project access to source repository: %w", err)
	}
	return ok, nil
}

const userProjectWriteAccessQuery = `SELECT EXISTS (
	SELECT 1 FROM project_source_repositories psr
	JOIN source_repositories sr ON sr.id = psr.source_repository_id
	JOIN projects p ON p.id = psr.project_id
	JOIN project_members pm ON pm.project_id = p.id
	WHERE pm.user_id = $1 AND psr.source_repository_id = $2
	  AND sr.deleted_at IS NULL
	  AND p.deleted_at IS NULL AND p.namespace_id = sr.namespace_id
	  AND pm.role NOT IN ('customer', 'viewer'))`

// UserHasProjectWriteAccess reports whether the user may change what is kept
// for a repository (its memories) through a project: an owner, admin or
// member of a non-deleted project in the repository's namespace that the
// repository is assigned to. Viewers and customers may not.
func (r *ProjectSourceRepoRepository) UserHasProjectWriteAccess(ctx context.Context, userID, repoID uuid.UUID) (bool, error) {
	var ok bool
	if err := r.db.QueryRowContext(ctx, userProjectWriteAccessQuery, userID, repoID).Scan(&ok); err != nil {
		return false, fmt.Errorf("checking project write access to source repository: %w", err)
	}
	return ok, nil
}

// ListByProject returns the non-deleted repositories assigned to a project
// that belong to the project's current namespace, by name.
func (r *ProjectSourceRepoRepository) ListByProject(ctx context.Context, projectID uuid.UUID) ([]model.SourceRepo, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+sourceRepoColumns+` FROM source_repositories sr
		 JOIN project_source_repositories psr ON psr.source_repository_id = sr.id
		 JOIN projects p ON p.id = psr.project_id
		 WHERE psr.project_id = $1 AND sr.deleted_at IS NULL AND sr.namespace_id = p.namespace_id
		 ORDER BY lower(sr.name)`, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing project source repositories: %w", err)
	}
	return scanSourceRepoRows(rows)
}
