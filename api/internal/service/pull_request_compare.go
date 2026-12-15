package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// PullRequestCode compares two revisions of a mirrored repository as the
// caller (RepoCodeService).
type PullRequestCode interface {
	Compare(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, base, head string) (*RepoCodeCompare, error)
}

// PullRequestCompare is a pull request's compare. AlreadyInBase is true when
// the head's commits were already on the base, so there is nothing to show.
type PullRequestCompare struct {
	RepoCodeCompare
	AlreadyInBase bool
}

// Compare reads a pull request's commits and diff from the mirror by the
// commits it stored, so the page still works after its session is gone:
//
//   - open: the base branch by name against the stored head; when that answer's
//     merge base is the head (the commits are already on the base), the stored
//     merge base against the head, flagged AlreadyInBase;
//   - closed or merged: the stored merge base against the stored head.
//
// With no stored merge base, those reads use the base branch by name, and
// AlreadyInBase says whether the answer is empty for that reason.
func (s *PullRequestService) Compare(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int) (*PullRequestCompare, error) {
	_, pr, err := s.load(ctx, info, projectKey, repoID, number, false)
	if err != nil {
		return nil, err
	}
	if pr.HeadCommit == nil {
		return nil, pullRequestNotInMirror()
	}
	head := *pr.HeadCommit
	open := pr.State == model.PullRequestOpen
	if !open && pr.MergeBase != nil {
		res, err := s.compareStored(ctx, info, repoID, *pr.MergeBase, head, false)
		if err != nil {
			return nil, err
		}
		return &PullRequestCompare{RepoCodeCompare: *res}, nil
	}
	res, err := s.compareStored(ctx, info, repoID, pr.BaseBranch, head, true)
	if err != nil {
		return nil, err
	}
	already := res.MergeBase == head
	if open && already && pr.MergeBase != nil {
		res, err = s.compareStored(ctx, info, repoID, *pr.MergeBase, head, false)
		if err != nil {
			return nil, err
		}
	}
	return &PullRequestCompare{RepoCodeCompare: *res, AlreadyInBase: already}, nil
}

// compareStored runs the code compare and keys its ref_not_found: a missing
// base branch (sent by name) is pull_request_base_missing; any other missing
// revision is a stored commit the mirror pruned, pull_request_commits_gone.
func (s *PullRequestService) compareStored(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, base, head string, baseByName bool) (*RepoCodeCompare, error) {
	res, err := s.code.Compare(ctx, info, repoID, base, head)
	if err == nil {
		return res, nil
	}
	if key, params := model.ErrorKey(err); key == "ref_not_found" {
		if baseByName && params["revision"] == "base" {
			return nil, model.NewKeyedError(model.ErrConflict, "pull_request_base_missing",
				"the base branch is gone from the mirror", nil)
		}
		return nil, model.NewKeyedError(model.ErrNotFound, "pull_request_commits_gone",
			"the mirror no longer has this pull request's commits", nil)
	}
	return nil, fmt.Errorf("comparing pull request: %w", err)
}

func pullRequestNotInMirror() error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_not_in_mirror",
		"the branch has not reached the mirror yet", nil)
}
