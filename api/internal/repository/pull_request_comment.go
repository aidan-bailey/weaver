package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// PullRequestCommentRepository handles the comments on pull requests. A
// comment is soft-deleted; every read skips a deleted one.
type PullRequestCommentRepository struct {
	db *sql.DB
}

// NewPullRequestCommentRepository creates a PullRequestCommentRepository.
func NewPullRequestCommentRepository(db *sql.DB) *PullRequestCommentRepository {
	return &PullRequestCommentRepository{db: db}
}

// pullRequestCommentSelect reads a comment (alias c) with its author (alias u,
// LEFT JOINed so a deleted account leaves the comment) and the author's agent
// (alias a, agentJoin).
const pullRequestCommentSelect = `SELECT c.id, c.pull_request_id, c.author_id, u.display_name, u.avatar_url,
		COALESCE(u.kind, 'person'), COALESCE(a.icon, ''), c.body, c.edit_count, c.created_at, c.updated_at
	FROM pull_request_comments c
	LEFT JOIN users u ON u.id = c.author_id
	` + agentJoin

// listPullRequestCommentsQuery reads a pull request's ($1) comments, oldest
// first (comment IDs are UUIDv7).
const listPullRequestCommentsQuery = pullRequestCommentSelect + `
	WHERE c.pull_request_id = $1 AND c.deleted_at IS NULL
	ORDER BY c.id`

// getPullRequestCommentQuery reads one comment ($2) of a pull request ($1).
const getPullRequestCommentQuery = pullRequestCommentSelect + `
	WHERE c.pull_request_id = $1 AND c.id = $2 AND c.deleted_at IS NULL`

const insertPullRequestCommentQuery = `INSERT INTO pull_request_comments (id, pull_request_id, author_id, body)
	VALUES ($1, $2, $3, $4)
	RETURNING created_at, updated_at`

const updatePullRequestCommentQuery = `UPDATE pull_request_comments
	SET body = $2, edit_count = edit_count + 1, updated_at = now()
	WHERE id = $1 AND deleted_at IS NULL`

const softDeletePullRequestCommentQuery = `UPDATE pull_request_comments
	SET deleted_at = now()
	WHERE id = $1 AND deleted_at IS NULL`

// Create stores c, whose ID the caller gave, and sets its CreatedAt and
// UpdatedAt. The author's name is not read back: Get does that.
func (r *PullRequestCommentRepository) Create(ctx context.Context, c *model.PullRequestComment) error {
	err := r.db.QueryRowContext(ctx, insertPullRequestCommentQuery, c.ID, c.PullRequestID, c.AuthorID, c.Body).
		Scan(&c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return fmt.Errorf("creating pull request comment: %w", err)
	}
	c.CreatedAt, c.UpdatedAt = c.CreatedAt.UTC(), c.UpdatedAt.UTC()
	return nil
}

// List returns a pull request's comments, oldest first.
func (r *PullRequestCommentRepository) List(ctx context.Context, prID uuid.UUID) ([]model.PullRequestComment, error) {
	rows, err := r.db.QueryContext(ctx, listPullRequestCommentsQuery, prID)
	if err != nil {
		return nil, fmt.Errorf("listing pull request comments: %w", err)
	}
	defer rows.Close()

	var comments []model.PullRequestComment
	for rows.Next() {
		c, err := scanPullRequestComment(rows)
		if err != nil {
			return nil, err
		}
		comments = append(comments, *c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing pull request comments: %w", err)
	}
	return comments, nil
}

// Get returns one comment of a pull request, or model.ErrNotFound when it
// does not exist, is deleted or belongs to another pull request.
func (r *PullRequestCommentRepository) Get(ctx context.Context, prID, id uuid.UUID) (*model.PullRequestComment, error) {
	c, err := scanPullRequestComment(r.db.QueryRowContext(ctx, getPullRequestCommentQuery, prID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	return c, err
}

// Update replaces a comment's body and counts the edit. A missing or deleted
// comment is model.ErrNotFound.
func (r *PullRequestCommentRepository) Update(ctx context.Context, id uuid.UUID, body string) error {
	res, err := r.db.ExecContext(ctx, updatePullRequestCommentQuery, id, body)
	if err != nil {
		return fmt.Errorf("updating pull request comment: %w", err)
	}
	return requireOneRow(res)
}

// SoftDelete deletes a comment. A missing or already deleted comment is
// model.ErrNotFound.
func (r *PullRequestCommentRepository) SoftDelete(ctx context.Context, id uuid.UUID) error {
	res, err := r.db.ExecContext(ctx, softDeletePullRequestCommentQuery, id)
	if err != nil {
		return fmt.Errorf("deleting pull request comment: %w", err)
	}
	return requireOneRow(res)
}

func scanPullRequestComment(row interface{ Scan(dest ...any) error }) (*model.PullRequestComment, error) {
	var (
		c            model.PullRequestComment
		authorID     uuid.NullUUID
		name, avatar sql.NullString
	)
	if err := row.Scan(&c.ID, &c.PullRequestID, &authorID, &name, &avatar,
		&c.AuthorKind, &c.AuthorAgentIcon, &c.Body, &c.EditCount, &c.CreatedAt, &c.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return nil, fmt.Errorf("scanning pull request comment: %w", err)
	}
	c.AuthorID = nullUUIDPtr(authorID)
	c.AuthorName = nullStringToPtr(name)
	c.AuthorAvatarURL = nullStringToPtr(avatar)
	c.CreatedAt, c.UpdatedAt = c.CreatedAt.UTC(), c.UpdatedAt.UTC()
	return &c, nil
}
