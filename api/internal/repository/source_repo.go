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
	sr.sync_status, sr.sync_error, sr.last_synced_at, sr.loom_workspace, sr.code_intelligence, sr.code_graph, sr.created_by, sr.created_at, sr.updated_at`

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
		&r.SyncStatus, &syncError, &lastSynced, &loomWorkspace, &r.CodeIntelligence, &r.CodeGraph, &r.CreatedBy, &r.CreatedAt, &r.UpdatedAt}
	if err := s.Scan(append(dest, extra...)...); err != nil {
		return err
	}

	r.TokenEnc = nullStringToPtr(tokenEnc)
	r.FullName = nullStringToPtr(fullName)
	r.Description = nullStringToPtr(description)
	r.DefaultBranch = nullStringToPtr(defaultBranch)
	r.Visibility = nullStringToPtr(visibility)
	r.SyncError = nullStringToPtr(syncError)
	r.LoomWorkspace = nullStringToPtr(loomWorkspace)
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

func nullStringToPtr(ns sql.NullString) *string {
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

// sourceReposAcrossQuery lists non-deleted repositories that are in a catalog
// namespace ($1) or linked to a project in scope ($2), one row per repository
// with the in-scope linking projects aggregated. A deleted project's links do
// not count (filtered in the ON clause so the left join keeps its rows).
// Order and cursor share the key (ns.slug, sr.name, sr.id); the cursor
// repository's own key is read by subquery, whether or not it was deleted
// since, and an unknown cursor matches no rows.
const sourceReposAcrossQuery = `SELECT ` + sourceRepoColumns + `,
		ns.slug, ns.display_name, COALESCE(ns.icon, 'building2'), COALESCE(ns.color, 'slate'),
		COALESCE(array_agg(p.id::text ORDER BY p.id) FILTER (WHERE p.id IS NOT NULL), '{}')
	 FROM source_repositories sr
	 JOIN namespaces ns ON ns.id = sr.namespace_id
	 LEFT JOIN project_source_repositories psr
		ON psr.source_repository_id = sr.id AND psr.project_id = ANY($2)
	 LEFT JOIN projects p ON p.id = psr.project_id AND p.deleted_at IS NULL
	 WHERE sr.deleted_at IS NULL
	   AND (sr.namespace_id = ANY($1) OR p.id IS NOT NULL)
	   AND ($3::uuid IS NULL OR (ns.slug, sr.name, sr.id) > (
			SELECT cns.slug, c.name, c.id
			FROM source_repositories c JOIN namespaces cns ON cns.id = c.namespace_id
			WHERE c.id = $3::uuid))
	 GROUP BY sr.id, ns.id
	 ORDER BY ns.slug, sr.name, sr.id
	 LIMIT $4`

// ListAcross returns one keyset page of repositories that belong to a catalog
// namespace in catalogNamespaceIDs or are linked to a project in projectIDs,
// and whether more rows follow. LinkedProjectIDs holds only the linking
// projects from projectIDs.
func (r *SourceRepoRepository) ListAcross(ctx context.Context, catalogNamespaceIDs, projectIDs []uuid.UUID, cursor *uuid.UUID, limit int) ([]model.ScopedSourceRepo, bool, error) {
	if limit < 1 {
		limit = model.DefaultSourceRepoPageLimit
	}
	if limit > model.MaxSourceRepoPageLimit {
		limit = model.MaxSourceRepoPageLimit
	}

	var cursorArg interface{}
	if cursor != nil {
		cursorArg = *cursor
	}

	rows, err := r.db.QueryContext(ctx, sourceReposAcrossQuery,
		pq.Array(catalogNamespaceIDs), pq.Array(projectIDs), cursorArg, limit+1)
	if err != nil {
		return nil, false, fmt.Errorf("querying source repositories across namespaces: %w", err)
	}
	defer rows.Close()

	result := make([]model.ScopedSourceRepo, 0, limit)
	for rows.Next() {
		var row model.ScopedSourceRepo
		var linked pq.StringArray
		if err := scanSourceRepo(rows, &row.Repo, &row.NamespaceSlug, &row.NamespaceName,
			&row.NamespaceIcon, &row.NamespaceColor, &linked); err != nil {
			return nil, false, fmt.Errorf("scanning source repository row: %w", err)
		}
		row.LinkedProjectIDs = make([]uuid.UUID, len(linked))
		for i, v := range linked {
			id, err := uuid.Parse(v)
			if err != nil {
				return nil, false, fmt.Errorf("parsing linked project ID %q: %w", v, err)
			}
			row.LinkedProjectIDs[i] = id
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("iterating source repositories: %w", err)
	}

	hasMore := len(result) > limit
	if hasMore {
		result = result[:limit]
	}
	return result, hasMore, nil
}

// updateSourceRepoQuery is SourceRepoRepository.Update's statement. Writing the
// code graph switch off also deletes the repository's graph, leased or not, in
// the same statement, so that turning it on again starts afresh, without the old
// graph or the wait after its last failure.
const updateSourceRepoQuery = `WITH updated AS (
	 UPDATE source_repositories
	 SET name = $2, token_enc = $3, sync_status = $4, sync_error = $5, loom_workspace = $6,
	     code_intelligence = $7, code_graph = $8, updated_at = now()
	 WHERE id = $1 AND deleted_at IS NULL
	 RETURNING id, code_graph, updated_at
	), dropped AS (
	 DELETE FROM repository_code_graphs AS g USING updated u
	 WHERE g.source_repository_id = u.id AND NOT u.code_graph
	)
	SELECT updated_at FROM updated`

// Update writes the fields a client can change (name, token, loom workspace,
// code intelligence, code graph) and the sync status the service resets
// alongside a token change. With the code graph off, the stored graph is deleted.
func (r *SourceRepoRepository) Update(ctx context.Context, repo *model.SourceRepo) error {
	err := r.db.QueryRowContext(ctx, updateSourceRepoQuery,
		repo.ID, repo.Name, repo.TokenEnc, repo.SyncStatus, repo.SyncError, repo.LoomWorkspace,
		repo.CodeIntelligence, repo.CodeGraph,
	).Scan(&repo.UpdatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return model.ErrNotFound
		}
		return fmt.Errorf("updating source repository: %w", err)
	}
	return nil
}

// softDeleteSourceRepoQuery is the soft delete of a repository, which
// SourceRepoRepository.SoftDelete and LabelRepository.DeleteRepo both run.
const softDeleteSourceRepoQuery = `UPDATE source_repositories SET deleted_at = now(), updated_at = now()
	WHERE id = $1 AND deleted_at IS NULL`

// SoftDelete sets deleted_at; the repository's links stop showing everywhere.
// No service path calls it: delete a repository through
// LabelRepository.DeleteRepo, which deletes the repository's labels, agent
// environment variables and default names in the same transaction. This one
// leaves them all in place: the labels attached to items and hidden but
// counted by nothing that cleans them up, the variables and defaults
// encrypted and unreachable.
func (r *SourceRepoRepository) SoftDelete(ctx context.Context, id uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, softDeleteSourceRepoQuery, id)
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
