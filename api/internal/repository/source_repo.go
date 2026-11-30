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

// sourceRepoColumns lists source_repositories columns, aliased sr, in the
// order scanSourceRepo reads them.
const sourceRepoColumns = `sr.id, sr.namespace_id, sr.name, sr.url, sr.provider, sr.token_enc,
	sr.full_name, sr.description, sr.default_branch, sr.visibility, sr.archived, sr.stars,
	sr.sync_status, sr.sync_error, sr.last_synced_at, sr.loom_workspace, sr.created_by, sr.created_at, sr.updated_at`

// sourceRepoScanner is satisfied by *sql.Row and *sql.Rows.
type sourceRepoScanner interface {
	Scan(dest ...any) error
}

// scanSourceRepo reads sourceRepoColumns into r, followed by any extra
// destinations for columns selected after them.
func scanSourceRepo(s sourceRepoScanner, r *model.SourceRepo, extra ...any) error {
	var tokenEnc, fullName, description, defaultBranch, visibility, syncError, loomWorkspace sql.NullString
	var archived sql.NullBool
	var stars sql.NullInt64
	var lastSynced sql.NullTime

	dest := []any{&r.ID, &r.NamespaceID, &r.Name, &r.URL, &r.Provider, &tokenEnc,
		&fullName, &description, &defaultBranch, &visibility, &archived, &stars,
		&r.SyncStatus, &syncError, &lastSynced, &loomWorkspace, &r.CreatedBy, &r.CreatedAt, &r.UpdatedAt}
	if err := s.Scan(append(dest, extra...)...); err != nil {
		return err
	}

	r.TokenEnc = sourceRepoNullString(tokenEnc)
	r.FullName = sourceRepoNullString(fullName)
	r.Description = sourceRepoNullString(description)
	r.DefaultBranch = sourceRepoNullString(defaultBranch)
	r.Visibility = sourceRepoNullString(visibility)
	r.SyncError = sourceRepoNullString(syncError)
	r.LoomWorkspace = sourceRepoNullString(loomWorkspace)
	if archived.Valid {
		v := archived.Bool
		r.Archived = &v
	}
	if stars.Valid {
		v := int(stars.Int64)
		r.Stars = &v
	}
	if lastSynced.Valid {
		v := lastSynced.Time.UTC()
		r.LastSyncedAt = &v
	}
	return nil
}

func sourceRepoNullString(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	s := ns.String
	return &s
}

func scanSourceRepoRows(rows *sql.Rows) ([]model.SourceRepo, error) {
	defer rows.Close()
	var repos []model.SourceRepo
	for rows.Next() {
		var r model.SourceRepo
		if err := scanSourceRepo(rows, &r); err != nil {
			return nil, fmt.Errorf("scanning source repository row: %w", err)
		}
		repos = append(repos, r)
	}
	return repos, rows.Err()
}

// SourceRepoRepository handles source repository catalog persistence.
type SourceRepoRepository struct {
	db *sql.DB
}

// NewSourceRepoRepository creates a new SourceRepoRepository.
func NewSourceRepoRepository(db *sql.DB) *SourceRepoRepository {
	return &SourceRepoRepository{db: db}
}

// Create inserts repo and fills its timestamps. A URL already registered in
// the namespace returns model.ErrAlreadyExists.
func (r *SourceRepoRepository) Create(ctx context.Context, repo *model.SourceRepo) error {
	err := r.db.QueryRowContext(ctx,
		`INSERT INTO source_repositories (id, namespace_id, name, url, provider, token_enc, sync_status, created_by)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		 RETURNING created_at, updated_at`,
		repo.ID, repo.NamespaceID, repo.Name, repo.URL, repo.Provider, repo.TokenEnc, repo.SyncStatus, repo.CreatedBy,
	).Scan(&repo.CreatedAt, &repo.UpdatedAt)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return model.ErrAlreadyExists
		}
		return fmt.Errorf("inserting source repository: %w", err)
	}
	return nil
}

// GetByID returns a non-deleted repository.
func (r *SourceRepoRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+sourceRepoColumns+` FROM source_repositories sr
		 WHERE sr.id = $1 AND sr.deleted_at IS NULL`, id)
	var repo model.SourceRepo
	if err := scanSourceRepo(row, &repo); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("getting source repository: %w", err)
	}
	return &repo, nil
}

// GetByNamespaceAndURL returns the non-deleted repository with url (compared
// case-insensitively, like the unique index) in a namespace.
func (r *SourceRepoRepository) GetByNamespaceAndURL(ctx context.Context, namespaceID uuid.UUID, url string) (*model.SourceRepo, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+sourceRepoColumns+` FROM source_repositories sr
		 WHERE sr.namespace_id = $1 AND lower(sr.url) = lower($2) AND sr.deleted_at IS NULL`, namespaceID, url)
	var repo model.SourceRepo
	if err := scanSourceRepo(row, &repo); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("getting source repository by url: %w", err)
	}
	return &repo, nil
}

// ListByNamespace returns a namespace's repositories by name. Archived ones
// are left out unless includeArchived is set.
func (r *SourceRepoRepository) ListByNamespace(ctx context.Context, namespaceID uuid.UUID, includeArchived bool) ([]model.SourceRepo, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+sourceRepoColumns+` FROM source_repositories sr
		 WHERE sr.namespace_id = $1 AND sr.deleted_at IS NULL AND ($2 OR sr.archived IS NOT TRUE)
		 ORDER BY lower(sr.name)`, namespaceID, includeArchived)
	if err != nil {
		return nil, fmt.Errorf("listing source repositories: %w", err)
	}
	return scanSourceRepoRows(rows)
}

// Update writes the fields a client can change (name, token) and the sync
// status the service resets alongside a token change.
func (r *SourceRepoRepository) Update(ctx context.Context, repo *model.SourceRepo) error {
	err := r.db.QueryRowContext(ctx,
		`UPDATE source_repositories
		 SET name = $2, token_enc = $3, sync_status = $4, sync_error = $5, loom_workspace = $6, updated_at = now()
		 WHERE id = $1 AND deleted_at IS NULL
		 RETURNING updated_at`,
		repo.ID, repo.Name, repo.TokenEnc, repo.SyncStatus, repo.SyncError, repo.LoomWorkspace,
	).Scan(&repo.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.ErrNotFound
		}
		return fmt.Errorf("updating source repository: %w", err)
	}
	return nil
}

// SoftDelete sets deleted_at; the repository's links stop showing everywhere.
func (r *SourceRepoRepository) SoftDelete(ctx context.Context, id uuid.UUID) error {
	result, err := r.db.ExecContext(ctx,
		`UPDATE source_repositories SET deleted_at = now(), updated_at = now()
		 WHERE id = $1 AND deleted_at IS NULL`, id)
	if err != nil {
		return fmt.Errorf("deleting source repository: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking rows affected: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// RecordSync stores one sync attempt. Metadata is overwritten only when the
// attempt succeeded; a failure keeps the last good metadata.
func (r *SourceRepoRepository) RecordSync(ctx context.Context, id uuid.UUID, result model.SourceRepoSyncResult) error {
	var res sql.Result
	var err error
	syncedAt := result.SyncedAt.UTC()
	if m := result.Metadata; m != nil {
		res, err = r.db.ExecContext(ctx,
			`UPDATE source_repositories
			 SET full_name = NULLIF($2, ''), description = NULLIF($3, ''), default_branch = NULLIF($4, ''),
			     visibility = NULLIF($5, ''), archived = $6, stars = $7,
			     sync_status = $8, sync_error = $9, last_synced_at = $10, updated_at = now()
			 WHERE id = $1 AND deleted_at IS NULL`,
			id, m.FullName, m.Description, m.DefaultBranch, m.Visibility, m.Archived, m.Stars,
			result.Status, result.ErrorKey, syncedAt)
	} else {
		res, err = r.db.ExecContext(ctx,
			`UPDATE source_repositories
			 SET sync_status = $2, sync_error = $3, last_synced_at = $4, updated_at = now()
			 WHERE id = $1 AND deleted_at IS NULL`,
			id, result.Status, result.ErrorKey, syncedAt)
	}
	if err != nil {
		return fmt.Errorf("recording source repository sync: %w", err)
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

// ListStale returns up to limit GitHub repositories, oldest first, last
// synced before staleBefore, or never synced and created before pendingBefore.
func (r *SourceRepoRepository) ListStale(ctx context.Context, staleBefore, pendingBefore time.Time, limit int) ([]model.SourceRepo, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+sourceRepoColumns+` FROM source_repositories sr
		 WHERE sr.deleted_at IS NULL AND sr.provider = $1
		   AND ((sr.last_synced_at IS NOT NULL AND sr.last_synced_at < $2)
		     OR (sr.last_synced_at IS NULL AND sr.created_at < $3))
		 ORDER BY COALESCE(sr.last_synced_at, sr.created_at)
		 LIMIT $4`,
		model.SourceRepoProviderGitHub, staleBefore.UTC(), pendingBefore.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("listing stale source repositories: %w", err)
	}
	return scanSourceRepoRows(rows)
}

// ListGitHubWithoutTokenByOwner returns a namespace's non-deleted GitHub
// repositories with no token whose URL owner is owner (case-insensitive).
// Normalized GitHub URLs are "https://github.com/owner/repo", so the owner
// is the fourth "/"-separated part.
func (r *SourceRepoRepository) ListGitHubWithoutTokenByOwner(ctx context.Context, namespaceID uuid.UUID, owner string) ([]model.SourceRepo, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+sourceRepoColumns+` FROM source_repositories sr
		 WHERE sr.namespace_id = $1 AND sr.provider = $2 AND sr.token_enc IS NULL AND sr.deleted_at IS NULL
		   AND lower(split_part(sr.url, '/', 4)) = lower($3)
		 ORDER BY lower(sr.name)`,
		namespaceID, model.SourceRepoProviderGitHub, owner)
	if err != nil {
		return nil, fmt.Errorf("listing source repositories by owner: %w", err)
	}
	return scanSourceRepoRows(rows)
}
