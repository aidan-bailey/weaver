package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// githubInstallationColumns lists github_installations columns, aliased gi,
// in the order scanGitHubInstallation reads them.
const githubInstallationColumns = `gi.id, gi.installation_id, gi.account_login, gi.account_type,
	gi.repository_selection, gi.status, gi.last_reconciled_at, gi.created_at, gi.updated_at`

func scanGitHubInstallation(s sourceRepoScanner, gi *model.GitHubInstallation) error {
	if err := s.Scan(&gi.ID, &gi.InstallationID, &gi.AccountLogin, &gi.AccountType,
		&gi.RepositorySelection, &gi.Status, &gi.LastReconciledAt, &gi.CreatedAt, &gi.UpdatedAt); err != nil {
		return err
	}
	gi.LastReconciledAt = gi.LastReconciledAt.UTC()
	gi.CreatedAt = gi.CreatedAt.UTC()
	gi.UpdatedAt = gi.UpdatedAt.UTC()
	return nil
}

func scanGitHubInstallationRows(rows *sql.Rows) ([]model.GitHubInstallation, error) {
	defer rows.Close()
	out := []model.GitHubInstallation{}
	for rows.Next() {
		var gi model.GitHubInstallation
		if err := scanGitHubInstallation(rows, &gi); err != nil {
			return nil, fmt.Errorf("scanning github installation row: %w", err)
		}
		out = append(out, gi)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating github installation rows: %w", err)
	}
	return out, nil
}

// GitHubInstallationRepository persists GitHub App installations and their
// namespace grants.
type GitHubInstallationRepository struct {
	db *sql.DB
}

// NewGitHubInstallationRepository creates a GitHubInstallationRepository.
func NewGitHubInstallationRepository(db *sql.DB) *GitHubInstallationRepository {
	return &GitHubInstallationRepository{db: db}
}

// Upsert inserts inst, or updates the row with its installation_id. inst.ID,
// CreatedAt and UpdatedAt are set from the stored row, so an existing row
// keeps its ID and grants.
func (r *GitHubInstallationRepository) Upsert(ctx context.Context, inst *model.GitHubInstallation) error {
	err := r.db.QueryRowContext(ctx,
		`INSERT INTO github_installations
		   (id, installation_id, account_login, account_type, repository_selection, status, last_reconciled_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7)
		 ON CONFLICT (installation_id) DO UPDATE SET
		   account_login = EXCLUDED.account_login,
		   account_type = EXCLUDED.account_type,
		   repository_selection = EXCLUDED.repository_selection,
		   status = EXCLUDED.status,
		   last_reconciled_at = EXCLUDED.last_reconciled_at,
		   updated_at = now()
		 RETURNING id, created_at, updated_at`,
		inst.ID, inst.InstallationID, inst.AccountLogin, inst.AccountType,
		inst.RepositorySelection, inst.Status, inst.LastReconciledAt.UTC(),
	).Scan(&inst.ID, &inst.CreatedAt, &inst.UpdatedAt)
	if err != nil {
		return fmt.Errorf("upserting github installation: %w", err)
	}
	return nil
}

// MarkRemovedExcept sets status 'removed' on every installation whose GitHub
// ID is not in keep.
func (r *GitHubInstallationRepository) MarkRemovedExcept(ctx context.Context, keep []int64, at time.Time) error {
	if keep == nil {
		keep = []int64{}
	}
	_, err := r.db.ExecContext(ctx,
		`UPDATE github_installations
		 SET status = $1, last_reconciled_at = $2, updated_at = now()
		 WHERE status <> $1 AND NOT (installation_id = ANY($3))`,
		model.GitHubInstallationRemoved, at.UTC(), pq.Array(keep))
	if err != nil {
		return fmt.Errorf("marking github installations removed: %w", err)
	}
	return nil
}

// GetByID returns one installation by Weaver's ID.
func (r *GitHubInstallationRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.GitHubInstallation, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+githubInstallationColumns+` FROM github_installations gi WHERE gi.id = $1`, id)
	var gi model.GitHubInstallation
	if err := scanGitHubInstallation(row, &gi); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("getting github installation: %w", err)
	}
	return &gi, nil
}

// List returns every installation by account login.
func (r *GitHubInstallationRepository) List(ctx context.Context) ([]model.GitHubInstallation, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+githubInstallationColumns+` FROM github_installations gi ORDER BY lower(gi.account_login)`)
	if err != nil {
		return nil, fmt.Errorf("listing github installations: %w", err)
	}
	return scanGitHubInstallationRows(rows)
}

// SetStatus sets one installation's status.
func (r *GitHubInstallationRepository) SetStatus(ctx context.Context, id uuid.UUID, status string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE github_installations SET status = $2, updated_at = now() WHERE id = $1`, id, status)
	if err != nil {
		return fmt.Errorf("setting github installation status: %w", err)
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

// Grant grants an installation to a namespace. It reports false when the
// grant already existed.
func (r *GitHubInstallationRepository) Grant(ctx context.Context, namespaceID, installationID, grantedBy uuid.UUID) (bool, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO namespace_github_installations (namespace_id, installation_id, granted_by)
		 VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, namespaceID, installationID, grantedBy)
	if err != nil {
		return false, fmt.Errorf("granting github installation: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("checking rows affected: %w", err)
	}
	return n == 1, nil
}

// Revoke removes a grant. It reports false when there was none.
func (r *GitHubInstallationRepository) Revoke(ctx context.Context, namespaceID, installationID uuid.UUID) (bool, error) {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM namespace_github_installations WHERE namespace_id = $1 AND installation_id = $2`,
		namespaceID, installationID)
	if err != nil {
		return false, fmt.Errorf("revoking github installation: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("checking rows affected: %w", err)
	}
	return n == 1, nil
}

// ListGrants returns every grant with its namespace's slug and name.
func (r *GitHubInstallationRepository) ListGrants(ctx context.Context) ([]model.GitHubInstallationGrant, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT g.installation_id, g.namespace_id, n.slug, n.display_name
		 FROM namespace_github_installations g
		 JOIN namespaces n ON n.id = g.namespace_id
		 ORDER BY lower(n.display_name)`)
	if err != nil {
		return nil, fmt.Errorf("listing github installation grants: %w", err)
	}
	defer rows.Close()
	out := []model.GitHubInstallationGrant{}
	for rows.Next() {
		var g model.GitHubInstallationGrant
		if err := rows.Scan(&g.InstallationID, &g.NamespaceID, &g.Slug, &g.DisplayName); err != nil {
			return nil, fmt.Errorf("scanning github installation grant: %w", err)
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating github installation grants: %w", err)
	}
	return out, nil
}

// ListActiveForNamespace returns the active installations granted to a namespace.
func (r *GitHubInstallationRepository) ListActiveForNamespace(ctx context.Context, namespaceID uuid.UUID) ([]model.GitHubInstallation, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+githubInstallationColumns+`
		 FROM github_installations gi
		 JOIN namespace_github_installations g ON g.installation_id = gi.id
		 WHERE g.namespace_id = $1 AND gi.status = $2
		 ORDER BY lower(gi.account_login)`, namespaceID, model.GitHubInstallationActive)
	if err != nil {
		return nil, fmt.Errorf("listing namespace github installations: %w", err)
	}
	return scanGitHubInstallationRows(rows)
}

// ListActiveLoginsForNamespaces returns, for each of the given namespaces, the
// account logins of its active granted installations, in one query.
// Namespaces without one are absent from the map.
func (r *GitHubInstallationRepository) ListActiveLoginsForNamespaces(ctx context.Context, namespaceIDs []uuid.UUID) (map[uuid.UUID][]string, error) {
	out := map[uuid.UUID][]string{}
	if len(namespaceIDs) == 0 {
		return out, nil
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT g.namespace_id, gi.account_login
		 FROM github_installations gi
		 JOIN namespace_github_installations g ON g.installation_id = gi.id
		 WHERE g.namespace_id = ANY($1) AND gi.status = $2
		 ORDER BY g.namespace_id, lower(gi.account_login)`, pq.Array(namespaceIDs), model.GitHubInstallationActive)
	if err != nil {
		return nil, fmt.Errorf("listing github installation logins for namespaces: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var nsID uuid.UUID
		var login string
		if err := rows.Scan(&nsID, &login); err != nil {
			return nil, fmt.Errorf("scanning github installation login: %w", err)
		}
		out[nsID] = append(out[nsID], login)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating github installation logins: %w", err)
	}
	return out, nil
}

// FindActiveGrantedInstallation returns the active installation granted to a
// namespace whose account login is owner (case-insensitive).
func (r *GitHubInstallationRepository) FindActiveGrantedInstallation(ctx context.Context, namespaceID uuid.UUID, owner string) (*model.GitHubInstallation, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+githubInstallationColumns+`
		 FROM github_installations gi
		 JOIN namespace_github_installations g ON g.installation_id = gi.id
		 WHERE g.namespace_id = $1 AND gi.status = $2 AND lower(gi.account_login) = lower($3)
		 LIMIT 1`, namespaceID, model.GitHubInstallationActive, owner)
	var gi model.GitHubInstallation
	if err := scanGitHubInstallation(row, &gi); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("finding github installation: %w", err)
	}
	return &gi, nil
}
