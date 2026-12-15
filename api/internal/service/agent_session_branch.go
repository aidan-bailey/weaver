package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// AgentBranchMirror reads a repository's mirror (gitmirror.Reader), for a
// continuing start to check that the branch it would continue still exists.
// The service holds it as a nil interface when mirroring is off.
type AgentBranchMirror interface {
	Exists(repoID uuid.UUID) bool
	Resolve(ctx context.Context, repoID uuid.UUID, ref string) (model.CodeRef, error)
}

// continuedBranch is the earlier branch a start continues, and its open pull
// request (nil for none), which moves to the new session once loom accepts it.
type continuedBranch struct {
	Branch      string
	PullRequest *model.PullRequest
}

// continueBranch picks the branch a start with ContinueBranch sends loom: the
// item's newest session's branch in repoID. It returns nil, so the start cuts
// a new branch, when the item has no such session, when any pull request from
// the branch is merged, when one is closed and none is open (closing the pull
// request is how the user starts fresh), or when the branch has no open pull
// request and the mirror is on, has the repository, and lacks the branch. A
// mirror that fails otherwise (busy, timing out) keeps the branch: loom checks
// it anyway, and refuses one it can't use. An open pull request skips the
// mirror check, since a new branch would leave it open beside the new
// session's: loom decides, and its refusal fails the start. With several open
// pull requests, the newest is the one that moves.
func (s *AgentSessionService) continueBranch(ctx context.Context, itemID, repoID uuid.UUID) (*continuedBranch, error) {
	sessions, err := s.sessions.ListBranchedForItem(ctx, itemID)
	if err != nil {
		return nil, fmt.Errorf("picking the branch to continue: %w", err)
	}
	var cont *continuedBranch
	for i := range sessions {
		if r := sessions[i].SourceRepositoryID; r != nil && *r == repoID {
			cont = &continuedBranch{Branch: *sessions[i].Branch}
			break
		}
	}
	if cont == nil {
		return nil, nil
	}

	if s.pullRequests != nil {
		prs, err := s.pullRequests.ListForBranch(ctx, repoID, cont.Branch)
		if err != nil {
			return nil, fmt.Errorf("checking the continued branch's pull requests: %w", err)
		}
		closed := false
		for i := range prs {
			switch prs[i].State {
			case model.PullRequestMerged:
				return nil, nil
			case model.PullRequestOpen:
				if cont.PullRequest == nil {
					cont.PullRequest = &prs[i]
				}
			case model.PullRequestClosed:
				closed = true
			}
		}
		if closed && cont.PullRequest == nil {
			return nil, nil
		}
	}

	if cont.PullRequest == nil && s.branchMirror != nil && s.branchMirror.Exists(repoID) {
		if _, err := s.branchMirror.Resolve(ctx, repoID, cont.Branch); err != nil {
			if errors.Is(err, gitmirror.ErrRefNotFound) {
				return nil, nil
			}
			log.Ctx(ctx).Warn().Err(err).Str("repository_id", repoID.String()).Str("branch", cont.Branch).
				Msg("checking the continued branch in the mirror; sending it to loom unchecked")
		}
	}
	return cont, nil
}

// takePullRequest makes row's session the session of cont's open pull request,
// so its open_pull_request answers with it and the pull request page shows the
// live session. It does nothing without a pull request to take, or without the
// pull request store. A failure (the pull request closed or merged since the
// start read it) is logged, not returned: the session has started, and runs on
// the branch either way.
func (s *AgentSessionService) takePullRequest(ctx context.Context, row *model.LoomSession, cont *continuedBranch) {
	if cont == nil || cont.PullRequest == nil || s.pullRequests == nil {
		return
	}
	if err := s.pullRequests.MoveToSession(ctx, cont.PullRequest.ID, row.ID); err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("pull_request_id", cont.PullRequest.ID.String()).
			Str("session_id", row.ID.String()).Msg("moving the continued branch's pull request to the new session")
	}
}
