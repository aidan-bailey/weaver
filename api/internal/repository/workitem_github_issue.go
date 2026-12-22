package repository

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// WorkItemGitHubIssueRepository handles work item <-> GitHub issue links.
type WorkItemGitHubIssueRepository struct {
	db *sql.DB
}

// NewWorkItemGitHubIssueRepository creates a new WorkItemGitHubIssueRepository.
func NewWorkItemGitHubIssueRepository(db *sql.DB) *WorkItemGitHubIssueRepository {
	return &WorkItemGitHubIssueRepository{db: db}
}

// linkItemIssueQuery links an item ($1) to an issue ($2) for a user ($3).
const linkItemIssueQuery = `INSERT INTO work_item_github_issues (work_item_id, github_issue_id, created_by)
	VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`

// linkItemIssuesQuery links an item ($1) to several issues ($2) for a user ($3).
const linkItemIssuesQuery = `INSERT INTO work_item_github_issues (work_item_id, github_issue_id, created_by)
	SELECT $1::uuid, unnest($2::uuid[]), $3::uuid
	ON CONFLICT DO NOTHING`

// unlinkItemIssueQuery removes an item's ($1) link to an issue ($2).
const unlinkItemIssueQuery = `DELETE FROM work_item_github_issues WHERE work_item_id = $1 AND github_issue_id = $2`

// listItemIssuesQuery reads an item's ($1) links. The last column before the
// link's own says whether the repository is assigned to the project ($2) and
// in that project's namespace.
const listItemIssuesQuery = `SELECT ` + githubIssueListColumns + `,
		sr.name, sr.full_name, (psr.project_id IS NOT NULL), wig.created_by, wig.created_at
	FROM work_item_github_issues wig
	JOIN github_issues gi ON gi.id = wig.github_issue_id
	JOIN source_repositories sr ON sr.id = gi.source_repository_id AND sr.deleted_at IS NULL
	LEFT JOIN projects p ON p.id = $2 AND p.namespace_id = sr.namespace_id AND p.deleted_at IS NULL
	LEFT JOIN project_source_repositories psr
	  ON psr.source_repository_id = sr.id AND psr.project_id = p.id
	WHERE wig.work_item_id = $1
	ORDER BY lower(sr.name), gi.number, gi.id`

// Link links an issue to a work item. It reports false when the link already
// existed.
func (r *WorkItemGitHubIssueRepository) Link(ctx context.Context, workItemID, issueID, userID uuid.UUID) (bool, error) {
	res, err := r.db.ExecContext(ctx, linkItemIssueQuery, workItemID, issueID, userID)
	if err != nil {
		return false, fmt.Errorf("linking github issue: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("checking rows affected: %w", err)
	}
	return n > 0, nil
}

// LinkMany links several issues to a work item in one statement.
func (r *WorkItemGitHubIssueRepository) LinkMany(ctx context.Context, workItemID uuid.UUID, issueIDs []uuid.UUID, userID uuid.UUID) error {
	if len(issueIDs) == 0 {
		return nil
	}
	if _, err := r.db.ExecContext(ctx, linkItemIssuesQuery, workItemID, pq.Array(issueIDs), userID); err != nil {
		return fmt.Errorf("linking github issues: %w", err)
	}
	return nil
}

// Unlink removes a link.
func (r *WorkItemGitHubIssueRepository) Unlink(ctx context.Context, workItemID, issueID uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, unlinkItemIssueQuery, workItemID, issueID)
	if err != nil {
		return fmt.Errorf("unlinking github issue: %w", err)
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

// ListByWorkItem returns a work item's links to issues of non-deleted
// repositories, by repository name then number. A link whose repository is not
// assigned to projectID carries none of the issue's text.
func (r *WorkItemGitHubIssueRepository) ListByWorkItem(ctx context.Context, workItemID, projectID uuid.UUID) ([]model.WorkItemGitHubIssue, error) {
	rows, err := r.db.QueryContext(ctx, listItemIssuesQuery, workItemID, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing work item github issues: %w", err)
	}
	defer rows.Close()

	var links []model.WorkItemGitHubIssue
	for rows.Next() {
		var (
			l        model.WorkItemGitHubIssue
			fullName sql.NullString
		)
		issue, err := scanGitHubIssue(rows, false, &l.RepoName, &fullName, &l.Assigned, &l.LinkedBy, &l.LinkedAt)
		if err != nil {
			return nil, fmt.Errorf("scanning work item github issue row: %w", err)
		}
		l.Issue = *issue
		if !l.Assigned {
			l.Issue = model.GitHubIssue{ID: issue.ID, SourceRepositoryID: issue.SourceRepositoryID, Number: issue.Number}
		}
		l.RepoFullName = nullStringToPtr(fullName)
		l.LinkedAt = l.LinkedAt.UTC()
		links = append(links, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading work item github issue rows: %w", err)
	}
	return links, nil
}
