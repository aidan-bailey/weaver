package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// pullRequestHeadsBudget is how long one Advance keeps reading mirrors; the
// rest waits for the next tick.
const pullRequestHeadsBudget = time.Minute

// PullRequestHeadsStore is the open pull requests to follow and where what the
// mirror says is recorded (*repository.PullRequestRepository). Both writes are
// conditional and report false when another writer got there first.
type PullRequestHeadsStore interface {
	OpenForFollow(ctx context.Context) ([]model.PullRequestFollow, error)
	RecordHead(ctx context.Context, u model.PullRequestHeadUpdate, ev *model.PullRequestEvent) (bool, error)
	RecordBranchDeleted(ctx context.Context, id uuid.UUID, ev *model.PullRequestEvent) (bool, error)
	// ClearBranchDeleted clears the branch-deleted mark of a pull request that
	// still holds head, recording no event.
	ClearBranchDeleted(ctx context.Context, id uuid.UUID, head string) (bool, error)
	// RecordMergeBase fills the missing merge base of a pull request that
	// still holds head, recording no event.
	RecordMergeBase(ctx context.Context, id uuid.UUID, head, mergeBase string) (bool, error)
}

// PullRequestHeadsService follows each open pull request's branch in its
// repository's mirror: it records a moved tip (pushed) and a vanished branch
// (branch_deleted). The worker task pull_requests.heads runs it.
type PullRequestHeadsService struct {
	store  PullRequestHeadsStore
	mirror PullRequestMirror
	now    func() time.Time
}

// NewPullRequestHeadsService returns a PullRequestHeadsService. A nil mirror
// (mirroring is off) makes Advance do nothing.
func NewPullRequestHeadsService(store PullRequestHeadsStore, mirror PullRequestMirror) *PullRequestHeadsService {
	return &PullRequestHeadsService{store: store, mirror: mirror, now: func() time.Time { return time.Now().UTC() }}
}

// Advance reads every open pull request's branch once, repository by
// repository, and records what moved. It stops when pullRequestHeadsBudget is
// spent, between repositories and between pull requests; what it did not reach
// waits for the next run. A repository whose mirror is absent is skipped, and
// so is the rest of one whose mirror is busy or timing out, since its other
// pull requests would only wait out the same timeout. Any other read failure
// is logged and leaves just that pull request for the next run. Only a failure
// to list the pull requests is returned.
func (s *PullRequestHeadsService) Advance(ctx context.Context) error {
	if s.mirror == nil {
		return nil
	}
	deadline := s.now().Add(pullRequestHeadsBudget)
	rows, err := s.store.OpenForFollow(ctx)
	if err != nil {
		return fmt.Errorf("listing open pull requests: %w", err)
	}
	// The rows arrive grouped by repository.
	for start := 0; start < len(rows); {
		end := start + 1
		for end < len(rows) && rows[end].RepositoryID == rows[start].RepositoryID {
			end++
		}
		run := rows[start:end]
		start = end
		if ctx.Err() != nil || !s.now().Before(deadline) {
			return nil
		}
		s.advanceRepository(ctx, run, deadline)
	}
	return nil
}

// advanceRepository follows each pull request of one repository.
func (s *PullRequestHeadsService) advanceRepository(ctx context.Context, run []model.PullRequestFollow, deadline time.Time) {
	repo := run[0].RepositoryID
	if !s.mirror.Exists(repo) {
		return
	}
	for _, pr := range run {
		if ctx.Err() != nil || !s.now().Before(deadline) {
			return
		}
		lg := log.Ctx(ctx).With().Str("repository_id", repo.String()).Str("pull_request_id", pr.ID.String()).Logger()
		tip, err := readPullRequestTip(ctx, s.mirror, repo, pr.HeadBranch, pr.BaseBranch)
		if err != nil {
			lg.Warn().Err(err).Msg("reading the pull request's branch failed")
			if errors.Is(err, model.ErrUnavailable) {
				return
			}
			continue
		}
		if tip.Found {
			s.recordTip(ctx, lg, pr, tip)
			continue
		}
		// "Not found" is also what a mirror directory that vanished during
		// the run reads as; the branch is only gone while the mirror is there.
		if !s.mirror.Exists(repo) {
			return
		}
		s.recordBranchGone(ctx, lg, pr)
	}
}

// recordTip stores a head that differs from the stored one, with a pushed
// event. The merge base is stored only when the read found one, so a branch
// that has landed on its base keeps the base it was cut from. An unchanged
// head with no stored merge base (its base was missing when the head was
// stored) gets the one the read found, with no event, so the pull request
// shows its diff once closed.
func (s *PullRequestHeadsService) recordTip(ctx context.Context, lg zerolog.Logger, pr model.PullRequestFollow, tip pullRequestTip) {
	if pr.HeadCommit != nil && *pr.HeadCommit == tip.Head {
		// The branch was deleted and pushed again at the commit stored before:
		// only the mark is stale, and no push happened.
		if pr.BranchDeletedAt != nil {
			if _, err := s.store.ClearBranchDeleted(ctx, pr.ID, tip.Head); err != nil {
				lg.Warn().Err(err).Msg("clearing the pull request's deleted-branch mark failed")
			}
		}
		// tip.MergeBase is never the head (the merge-base guard), so a head
		// already on the base fills nothing.
		if pr.MergeBase == nil && tip.MergeBase != "" {
			if _, err := s.store.RecordMergeBase(ctx, pr.ID, tip.Head, tip.MergeBase); err != nil {
				lg.Warn().Err(err).Msg("recording the pull request's merge base failed")
			}
		}
		return
	}
	update := model.PullRequestHeadUpdate{ID: pr.ID, From: pr.HeadCommit, To: tip.Head}
	if tip.MergeBase != "" {
		update.MergeBase = &tip.MergeBase
	}
	var from any
	if pr.HeadCommit != nil {
		from = *pr.HeadCommit
	}
	ev := &model.PullRequestEvent{
		ID: uuid.Must(uuid.NewV7()), PullRequestID: pr.ID, EventType: model.PullRequestEventPushed,
		Metadata: map[string]any{"from": from, "to": tip.Head},
	}
	if _, err := s.store.RecordHead(ctx, update, ev); err != nil {
		lg.Warn().Err(err).Msg("recording the pull request's new head failed")
	}
}

// recordBranchGone marks a pull request whose branch was pushed once and is
// now missing from the mirror. A branch never pushed was never deleted, and a
// pull request already marked is left alone.
func (s *PullRequestHeadsService) recordBranchGone(ctx context.Context, lg zerolog.Logger, pr model.PullRequestFollow) {
	if pr.HeadCommit == nil || pr.BranchDeletedAt != nil {
		return
	}
	ev := &model.PullRequestEvent{
		ID: uuid.Must(uuid.NewV7()), PullRequestID: pr.ID, EventType: model.PullRequestEventBranchDeleted,
	}
	if _, err := s.store.RecordBranchDeleted(ctx, pr.ID, ev); err != nil {
		lg.Warn().Err(err).Msg("recording the pull request's deleted branch failed")
	}
}
