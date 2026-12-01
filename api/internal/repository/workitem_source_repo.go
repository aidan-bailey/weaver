package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// WorkItemSourceRepoRepository handles work item <-> repository links.
type WorkItemSourceRepoRepository struct {
	db *sql.DB
}

// NewWorkItemSourceRepoRepository creates a new WorkItemSourceRepoRepository.
func NewWorkItemSourceRepoRepository(db *sql.DB) *WorkItemSourceRepoRepository {
	return &WorkItemSourceRepoRepository{db: db}
}

// Link links a repository to a work item. It reports false when the link
// already existed.
func (r *WorkItemSourceRepoRepository) Link(ctx context.Context, workItemID, repoID, userID uuid.UUID) (bool, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO work_item_source_repositories (work_item_id, source_repository_id, created_by)
		 VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, workItemID, repoID, userID)
	if err != nil {
		return false, fmt.Errorf("linking source repository: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("checking rows affected: %w", err)
	}
	return n > 0, nil
}

// LinkMany links several repositories to a work item in one statement.
func (r *WorkItemSourceRepoRepository) LinkMany(ctx context.Context, workItemID uuid.UUID, repoIDs []uuid.UUID, userID uuid.UUID) error {
	if len(repoIDs) == 0 {
		return nil
	}
	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO work_item_source_repositories (work_item_id, source_repository_id, created_by)
		 SELECT $1, unnest($2::uuid[]), $3
		 ON CONFLICT DO NOTHING`, workItemID, pq.Array(repoIDs), userID); err != nil {
		return fmt.Errorf("linking source repositories: %w", err)
	}
	return nil
}

// Unlink removes a link.
func (r *WorkItemSourceRepoRepository) Unlink(ctx context.Context, workItemID, repoID uuid.UUID) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM work_item_source_repositories WHERE work_item_id = $1 AND source_repository_id = $2`,
		workItemID, repoID)
	if err != nil {
		return fmt.Errorf("unlinking source repository: %w", err)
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

// ListByWorkItem returns a work item's links to non-deleted repositories, by
// name. Assigned reports whether the repository is still assigned to projectID.
func (r *WorkItemSourceRepoRepository) ListByWorkItem(ctx context.Context, workItemID, projectID uuid.UUID) ([]model.WorkItemSourceRepo, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+sourceRepoColumns+`, (psr.project_id IS NOT NULL), wsr.created_by, wsr.created_at
		 FROM work_item_source_repositories wsr
		 JOIN source_repositories sr ON sr.id = wsr.source_repository_id AND sr.deleted_at IS NULL
		 LEFT JOIN project_source_repositories psr
		   ON psr.source_repository_id = sr.id AND psr.project_id = $2
		 WHERE wsr.work_item_id = $1
		 ORDER BY lower(sr.name)`, workItemID, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing work item source repositories: %w", err)
	}
	defer rows.Close()

	var links []model.WorkItemSourceRepo
	for rows.Next() {
		var l model.WorkItemSourceRepo
		if err := scanSourceRepo(rows, &l.SourceRepo, &l.Assigned, &l.LinkedBy, &l.LinkedAt); err != nil {
			return nil, fmt.Errorf("scanning work item source repository row: %w", err)
		}
		l.LinkedAt = l.LinkedAt.UTC()
		links = append(links, l)
	}
	return links, rows.Err()
}

// ListSummariesByWorkItems returns lightweight repository summaries grouped by
// work item ID, excluding soft-deleted repositories, ordered by name.
func (r *WorkItemSourceRepoRepository) ListSummariesByWorkItems(ctx context.Context, workItemIDs []uuid.UUID) (map[uuid.UUID][]model.WorkItemRepoSummary, error) {
	if len(workItemIDs) == 0 {
		return nil, nil
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT wsr.work_item_id, sr.id, sr.name, sr.url, sr.provider
		 FROM work_item_source_repositories wsr
		 JOIN source_repositories sr ON sr.id = wsr.source_repository_id AND sr.deleted_at IS NULL
		 WHERE wsr.work_item_id = ANY($1)
		 ORDER BY lower(sr.name)`, pq.Array(workItemIDs))
	if err != nil {
		return nil, fmt.Errorf("listing work item source repository summaries: %w", err)
	}
	defer rows.Close()

	out := make(map[uuid.UUID][]model.WorkItemRepoSummary)
	for rows.Next() {
		var itemID uuid.UUID
		var s model.WorkItemRepoSummary
		if err := rows.Scan(&itemID, &s.ID, &s.Name, &s.URL, &s.Provider); err != nil {
			return nil, fmt.Errorf("scanning work item source repository summary: %w", err)
		}
		out[itemID] = append(out[itemID], s)
	}
	return out, rows.Err()
}
