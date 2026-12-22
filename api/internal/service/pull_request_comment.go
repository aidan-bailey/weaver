package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// PullRequestCommentStore persists pull request comments
// (repository.PullRequestCommentRepository). Get, Update and SoftDelete answer
// model.ErrNotFound for a missing or deleted comment, and Get for a comment of
// another pull request.
type PullRequestCommentStore interface {
	Create(ctx context.Context, c *model.PullRequestComment) error
	List(ctx context.Context, prID uuid.UUID) ([]model.PullRequestComment, error)
	Get(ctx context.Context, prID, id uuid.UUID) (*model.PullRequestComment, error)
	Update(ctx context.Context, id uuid.UUID, body string) error
	SoftDelete(ctx context.Context, id uuid.UUID) error
}

// validatePullRequestComment returns the keyed 400 for a blank or over-long
// comment body. The body is stored as written: only a blank one is refused.
func validatePullRequestComment(body string) error {
	if strings.TrimSpace(body) == "" {
		return model.NewKeyedError(model.ErrValidation, "pull_request_comment_required", "comment is required", nil)
	}
	if utf8.RuneCountInString(body) > model.MaxWorkItemDescriptionLen {
		return model.NewKeyedError(model.ErrValidation, "pull_request_comment_too_long",
			fmt.Sprintf("comment exceeds %d characters", model.MaxWorkItemDescriptionLen),
			map[string]string{"max": strconv.Itoa(model.MaxWorkItemDescriptionLen)})
	}
	return nil
}

// isCommentAuthor reports whether info wrote c. A comment whose author's
// account is gone has no author.
func isCommentAuthor(info *model.AuthInfo, c *model.PullRequestComment) bool {
	return c.AuthorID != nil && *c.AuthorID == info.UserID
}

// ListComments returns a pull request's comments, oldest first. Comments are
// allowed on a closed or merged pull request.
func (s *PullRequestService) ListComments(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int) ([]model.PullRequestComment, error) {
	_, pr, err := s.load(ctx, info, projectKey, repoID, number, false)
	if err != nil {
		return nil, err
	}
	comments, err := s.comments.List(ctx, pr.ID)
	if err != nil {
		return nil, fmt.Errorf("listing pull request comments: %w", err)
	}
	return comments, nil
}

// CreateComment adds a comment by the caller and returns it as stored.
func (s *PullRequestService) CreateComment(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int, body string) (*model.PullRequestComment, error) {
	_, pr, err := s.load(ctx, info, projectKey, repoID, number, true)
	if err != nil {
		return nil, err
	}
	if err := validatePullRequestComment(body); err != nil {
		return nil, err
	}
	c := &model.PullRequestComment{
		ID:            uuid.Must(uuid.NewV7()),
		PullRequestID: pr.ID,
		AuthorID:      &info.UserID,
		Body:          body,
	}
	if err := s.comments.Create(ctx, c); err != nil {
		return nil, fmt.Errorf("creating pull request comment: %w", err)
	}
	return s.comment(ctx, pr.ID, c.ID)
}

// comment reads a comment of a pull request. A missing one is model.ErrNotFound.
func (s *PullRequestService) comment(ctx context.Context, prID, id uuid.UUID) (*model.PullRequestComment, error) {
	c, err := s.comments.Get(ctx, prID, id)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("loading pull request comment: %w", err)
	}
	return c, nil
}

// UpdateComment edits a comment and returns it as re-read. Only its author
// may: a system administrator may delete another person's words but not
// rewrite them.
func (s *PullRequestService) UpdateComment(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int, commentID uuid.UUID, body string) (*model.PullRequestComment, error) {
	_, pr, err := s.load(ctx, info, projectKey, repoID, number, true)
	if err != nil {
		return nil, err
	}
	c, err := s.comment(ctx, pr.ID, commentID)
	if err != nil {
		return nil, err
	}
	if !isCommentAuthor(info, c) {
		return nil, model.ErrForbidden
	}
	if err := validatePullRequestComment(body); err != nil {
		return nil, err
	}
	if err := s.comments.Update(ctx, c.ID, body); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("updating pull request comment: %w", err)
	}
	return s.comment(ctx, pr.ID, c.ID)
}

// DeleteComment deletes a comment. Its author, a project owner or admin and a
// system administrator may, and an agent user not while the project's delete
// switch is on.
func (s *PullRequestService) DeleteComment(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int, commentID uuid.UUID) error {
	project, role, pr, err := s.loadAs(ctx, info, projectKey, repoID, number, true)
	if err != nil {
		return err
	}
	if err := requirePerson(info, project, AgentActDelete); err != nil {
		return err
	}
	c, err := s.comment(ctx, pr.ID, commentID)
	if err != nil {
		return err
	}
	moderator := info.GlobalRole == model.RoleAdmin || role == model.ProjectRoleOwner || role == model.ProjectRoleAdmin
	if !isCommentAuthor(info, c) && !moderator {
		return model.ErrForbidden
	}
	if err := s.comments.SoftDelete(ctx, c.ID); err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return model.ErrNotFound
		}
		return fmt.Errorf("deleting pull request comment: %w", err)
	}
	return nil
}
