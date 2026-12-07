package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/graphiti"
	"github.com/aidan-bailey/weaver/internal/model"
)

// memoryOrphanSweepEvery is how often the worker looks for Graphiti groups
// whose repository is gone.
const memoryOrphanSweepEvery = time.Hour

// processTombstone removes a deleted file's earlier versions from the graph,
// oldest first, then records the removal. An episode Graphiti no longer has
// counts as removed, so a retry after a partial run finishes the job. Any other
// failure is recorded on the tombstone, which stops it there. progress is true
// when the removal was applied or the failure was recorded.
func (s *MemoryGraphService) processTombstone(ctx context.Context, repoID uuid.UUID, generation int64, p model.MemoryGraphPending) (progress bool, err error) {
	refs, err := s.store.IngestedEpisodesBefore(ctx, p.FileID, p.Version)
	if err != nil {
		return false, fmt.Errorf("listing episodes to remove for memory tombstone %s: %w", p.VersionID, err)
	}
	group := graphiti.GroupID(repoID)
	removed := make([]uuid.UUID, 0, len(refs))
	for _, ref := range refs {
		if _, err := s.graph.RemoveEpisode(ctx, group, ref.EpisodeID); err != nil && !errors.Is(err, graphiti.ErrEpisodeNotFound) {
			return s.recordFailure(ctx, p, err)
		}
		removed = append(removed, ref.VersionID)
	}
	err = s.store.ApplyRemoval(ctx, model.MemoryGraphRemovalApply{
		RepoID: repoID, Generation: generation, TombstoneID: p.VersionID, RemovedVersionIDs: removed,
	})
	if errors.Is(err, model.ErrMemoryGraphGenerationChanged) {
		log.Ctx(ctx).Info().Str("repo_id", repoID.String()).Str("version_id", p.VersionID.String()).
			Msg("memory graph: a rebuild started during removal, dropping the result")
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("recording removal for memory tombstone %s: %w", p.VersionID, err)
	}
	return true, nil
}

// handleRebuilds drops and resets the graph of each repository that asked for
// a rebuild. The lease is taken first, so no ingest is in flight while the
// repository's state is cleared. A repository whose rebuild fails is logged and
// keeps its request for the next run; it never holds up the other rebuilds or
// the rest of the tick, since a rebuild that fails every time (a rejected drop,
// a group too big to drop in time) would otherwise stall every repository. Only
// a failure to list the requests is returned.
func (s *MemoryGraphService) handleRebuilds(ctx context.Context) error {
	repos, err := s.store.RebuildRequests(ctx)
	if err != nil {
		return fmt.Errorf("listing memory graph rebuild requests: %w", err)
	}
	for _, repoID := range repos {
		if err := s.rebuildRepo(ctx, repoID); err != nil {
			log.Ctx(ctx).Error().Err(err).Str("repo_id", repoID.String()).Msg("memory graph: a rebuild failed, leaving its request for the next run")
		}
	}
	return nil
}

// rebuildRepo rebuilds one repository's graph under its lease. A refused lease
// is not an error: the request stays for the next run.
func (s *MemoryGraphService) rebuildRepo(ctx context.Context, repoID uuid.UUID) (err error) {
	_, ok, err := s.store.ClaimRepo(ctx, repoID, s.now().Add(memoryGraphLease))
	if err != nil {
		return fmt.Errorf("claiming memory graph repository for a rebuild: %w", err)
	}
	if !ok {
		return nil
	}
	defer func() {
		if rerr := s.store.ReleaseRepo(context.WithoutCancel(ctx), repoID); rerr != nil && err == nil {
			err = fmt.Errorf("releasing memory graph repository: %w", rerr)
		}
	}()
	if err := s.graph.DropGroup(ctx, graphiti.GroupID(repoID)); err != nil {
		return fmt.Errorf("dropping the graph group for a rebuild: %w", err)
	}
	if err := s.store.ResetRepo(ctx, repoID); err != nil {
		return fmt.Errorf("resetting the memory graph repository: %w", err)
	}
	return nil
}

// sweepOrphansIfDue drops the Graphiti groups no live repository owns, at most
// once per memoryOrphanSweepEvery. The sweep counts as run from its start, so
// a failing one is retried an hour later rather than on every tick. A group
// that cannot be dropped is logged and left for the next sweep.
func (s *MemoryGraphService) sweepOrphansIfDue(ctx context.Context) error {
	now := s.now()
	if !s.lastSweep.IsZero() && now.Sub(s.lastSweep) < memoryOrphanSweepEvery {
		return nil
	}
	s.lastSweep = now

	groups, err := s.graph.ListGroups(ctx)
	if err != nil {
		return fmt.Errorf("listing graphiti groups: %w", err)
	}
	byRepo := make(map[uuid.UUID]string, len(groups))
	ids := make([]uuid.UUID, 0, len(groups))
	for _, g := range groups {
		id, ok := graphiti.RepoIDFromGroup(g)
		if !ok {
			continue
		}
		byRepo[id] = g
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	live, err := s.store.LiveRepoIDs(ctx, ids)
	if err != nil {
		return fmt.Errorf("checking which memory graph repositories are live: %w", err)
	}
	for _, id := range ids {
		if live[id] {
			continue
		}
		if err := s.graph.DropGroup(ctx, byRepo[id]); err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("repo_id", id.String()).Msg("memory graph: dropping an orphaned group failed")
			continue
		}
		if err := s.store.ForgetRepo(ctx, id); err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("repo_id", id.String()).Msg("memory graph: forgetting an orphaned repository failed")
		}
	}
	return nil
}
