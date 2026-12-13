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

const loomWorkspaceForProjectsQuery = `SELECT sr.loom_workspace FROM project_source_repositories psr
	JOIN source_repositories sr ON sr.id = psr.source_repository_id
	JOIN projects p ON p.id = psr.project_id
	WHERE psr.project_id = ANY($1::uuid[])
	  AND sr.deleted_at IS NULL
	  AND p.deleted_at IS NULL AND p.namespace_id = sr.namespace_id
	  AND sr.loom_workspace IS NOT NULL AND sr.loom_workspace <> ''
	ORDER BY lower(sr.name), sr.id
	LIMIT 1`

// LoomWorkspaceForProjects returns a loom workspace of a non-deleted repository
// assigned to one of the non-deleted projects (in the project's namespace), the
// first by name; "" when none has one.
func (r *ProjectSourceRepoRepository) LoomWorkspaceForProjects(ctx context.Context, projectIDs []uuid.UUID) (string, error) {
	var workspace string
	err := r.db.QueryRowContext(ctx, loomWorkspaceForProjectsQuery, pq.Array(projectIDs)).Scan(&workspace)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("finding a loom workspace for projects: %w", err)
	}
	return workspace, nil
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

const setHomeRepoQuery = `UPDATE projects SET home_source_repository_id = $2, updated_at = now()
	WHERE id = $1 AND deleted_at IS NULL`

// SetHome sets the project's home repository, or clears it when repoID is
// nil. The foreign key to the project's assignments refuses a repository the
// project does not use: that returns an error wrapping model.ErrUnprocessable.
// It returns model.ErrNotFound when no live project has the ID.
func (r *ProjectSourceRepoRepository) SetHome(ctx context.Context, projectID uuid.UUID, repoID *uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, setHomeRepoQuery, projectID, repoID)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23503" {
			return fmt.Errorf("repository is not assigned to the project: %w", model.ErrUnprocessable)
		}
		return fmt.Errorf("setting project home repository: %w", err)
	}
	return requireOneRow(res)
}

const homeRepoQuery = `SELECT ` + sourceRepoColumns + ` FROM projects p
	JOIN source_repositories sr ON sr.id = p.home_source_repository_id
	  AND sr.deleted_at IS NULL AND sr.namespace_id = p.namespace_id
	WHERE p.id = $1 AND p.deleted_at IS NULL`

// HomeRepo returns the project's home repository. It returns model.ErrNotFound
// when none is set, or when it is soft-deleted or outside the project's
// namespace.
func (r *ProjectSourceRepoRepository) HomeRepo(ctx context.Context, projectID uuid.UUID) (*model.SourceRepo, error) {
	var repo model.SourceRepo
	if err := scanSourceRepo(r.db.QueryRowContext(ctx, homeRepoQuery, projectID), &repo); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("getting project home repository: %w", err)
	}
	return &repo, nil
}
