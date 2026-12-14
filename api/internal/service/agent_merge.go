package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

const (
	// agentMergeBudget is how long one Advance keeps reading mirrors; the rest
	// waits for the next tick.
	agentMergeBudget = time.Minute
	// agentMergeWindow is how long after a session ended its branch is still
	// looked for on the default branch.
	agentMergeWindow = 30 * 24 * time.Hour
)

// AgentMergeStore is the sessions still waiting for their merge, and where a
// found merge is recorded (*repository.LoomSessionRepository).
type AgentMergeStore interface {
	PendingMerges(ctx context.Context, endedAfter time.Time) ([]model.PendingMerge, error)
	SetMerged(ctx context.Context, id uuid.UUID, at time.Time, commit string) error
}

// MirrorHistory is a repository mirror's merge history (*gitmirror.Reader).
type MirrorHistory interface {
	Exists(repoID uuid.UUID) bool
	MergeCommits(ctx context.Context, repoID uuid.UUID, ref string, since time.Time) (model.MergeCommitList, error)
}

// AgentMergeService finds, for each agent session whose branch is not yet known
// to be merged, the merge commit on its repository mirror's default branch.
type AgentMergeService struct {
	sessions AgentMergeStore
	mirror   MirrorHistory
	now      func() time.Time
}

// NewAgentMergeService returns an AgentMergeService over the given store and mirror.
func NewAgentMergeService(sessions AgentMergeStore, mirror MirrorHistory) *AgentMergeService {
	return &AgentMergeService{sessions: sessions, mirror: mirror, now: func() time.Time { return time.Now().UTC() }}
}

// Advance reads each pending session's repository once and records the first
// merge of the session's branch made after the session began. It stops when
// agentMergeBudget is spent; the repositories it did not reach wait for the
// next run. A repository that cannot be read is skipped, so one broken mirror
// never holds up the others. A session whose merge is not found stays pending.
func (s *AgentMergeService) Advance(ctx context.Context) error {
	now := s.now()
	deadline := now.Add(agentMergeBudget)
	rows, err := s.sessions.PendingMerges(ctx, now.Add(-agentMergeWindow))
	if err != nil {
		return fmt.Errorf("listing sessions pending a merge: %w", err)
	}
	// The rows arrive grouped by repository, oldest session first.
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
		s.advanceRepository(ctx, run)
	}
	return nil
}

// advanceRepository reads one repository's merges since its oldest pending
// session began and records each session's merge.
func (s *AgentMergeService) advanceRepository(ctx context.Context, run []model.PendingMerge) {
	repo := run[0].RepositoryID
	if !s.mirror.Exists(repo) {
		return
	}
	lg := log.Ctx(ctx).With().Str("repository_id", repo.String()).Logger()
	list, err := s.mirror.MergeCommits(ctx, repo, "", run[0].StartedAt)
	if errors.Is(err, gitmirror.ErrMirrorMissing) || errors.Is(err, gitmirror.ErrRefNotFound) {
		return
	}
	if err != nil {
		lg.Warn().Err(err).Msg("reading the repository's merge history failed")
		return
	}
	if list.Truncated {
		lg.Warn().Int("merges", len(list.Commits)).Msg("the repository's merge history was cut short: older merges are not matched")
	}
	for _, p := range run {
		c, ok := firstMerge(p, list.Commits)
		if !ok {
			continue
		}
		if err := s.sessions.SetMerged(ctx, p.SessionID, c.CommittedAt.UTC(), c.Hash); err != nil {
			lg.Warn().Err(err).Str("loom_session_row", p.SessionID.String()).Msg("recording the session's merge failed")
		}
	}
}

// firstMerge returns the oldest of commits (newest first) made after the
// session began whose subject names its branch in git's merge wording. The
// branch is only compared with the subject here, never passed to git.
func firstMerge(p model.PendingMerge, commits []model.MergeCommit) (model.MergeCommit, bool) {
	needle := "Merge branch '" + p.Branch + "'"
	var found model.MergeCommit
	ok := false
	for _, c := range commits {
		if c.CommittedAt.After(p.StartedAt) && strings.Contains(c.Subject, needle) {
			found, ok = c, true
		}
	}
	return found, ok
}
