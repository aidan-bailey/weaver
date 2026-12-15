package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// pullRequestTip is where a pull request's branch stands in the mirror.
// Found is false when the mirror has no such branch (not mirrored, not
// pushed, or gone). MergeBase is "" when the base branch is missing, shares no
// history with the branch, or the branch is already on it (OnBase), so the
// merge-base guard holds: a merge base equal to the head is never reported.
type pullRequestTip struct {
	Found     bool
	Head      string
	MergeBase string
	OnBase    bool
}

// readPullRequestTip reads headBranch's tip from the repository's mirror and
// its merge base with baseBranch. A nil or absent mirror and a missing branch
// are answers (Found false), not errors; any other mirror failure is returned through mapRepoCodeError, so a busy
// mirror is a keyed 503 rather than a 500.
func readPullRequestTip(ctx context.Context, m PullRequestMirror, repoID uuid.UUID, headBranch, baseBranch string) (pullRequestTip, error) {
	if m == nil || !m.Exists(repoID) {
		return pullRequestTip{}, nil
	}
	head, err := m.Resolve(ctx, repoID, headBranch)
	if err != nil {
		if mirrorAnswersMissing(err) {
			return pullRequestTip{}, nil
		}
		return pullRequestTip{}, mapRepoCodeError(fmt.Errorf("resolving pull request head branch: %w", err))
	}
	tip := pullRequestTip{Found: true, Head: head.Commit}
	base, err := m.Resolve(ctx, repoID, baseBranch)
	if err != nil {
		if mirrorAnswersMissing(err) {
			return tip, nil
		}
		return pullRequestTip{}, mapRepoCodeError(fmt.Errorf("resolving pull request base branch: %w", err))
	}
	mb, err := m.MergeBase(ctx, repoID, base.Commit, head.Commit)
	if err != nil {
		if mirrorAnswersMissing(err) {
			return tip, nil
		}
		return pullRequestTip{}, mapRepoCodeError(fmt.Errorf("finding the pull request's merge base: %w", err))
	}
	switch mb {
	case "":
	case head.Commit:
		tip.OnBase = true
	default:
		tip.MergeBase = mb
	}
	return tip, nil
}

// mirrorAnswersMissing reports whether err says the ref, commit or mirror
// directory is not there, which a pull request reads as "not in the mirror".
func mirrorAnswersMissing(err error) bool {
	return errors.Is(err, gitmirror.ErrRefNotFound) ||
		errors.Is(err, gitmirror.ErrMirrorMissing) ||
		errors.Is(err, gitmirror.ErrInvalidRef)
}
