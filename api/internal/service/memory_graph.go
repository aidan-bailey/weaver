package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/graphiti"
	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	// memoryIngestBudget is how long one memory.ingest tick keeps starting new work.
	memoryIngestBudget = 2 * time.Minute
	// memoryGraphLease is how long a worker holds a repository's queue.
	memoryGraphLease = 15 * time.Minute
	// memoryDiscoverBatch is how many undiscovered versions discovery reads at once.
	memoryDiscoverBatch = 500
)

// GraphitiClient is the Graphiti service as the memory graph uses it.
type GraphitiClient interface {
	Health(ctx context.Context) (graphiti.Health, error)
	Ingest(ctx context.Context, group string, req graphiti.IngestRequest) (*graphiti.IngestResult, error)
	RemoveEpisode(ctx context.Context, group, episodeID string) (*graphiti.RemoveResult, error)
	ListGroups(ctx context.Context) ([]string, error)
	DropGroup(ctx context.Context, group string) error
	Draft(ctx context.Context, req graphiti.DraftRequest) (*graphiti.DraftResult, error)
}

// MemoryGraphStore is the memory graph's queue and facts copy in Postgres.
type MemoryGraphStore interface {
	ListUndiscovered(ctx context.Context, limit int) ([]model.MemoryGraphCandidate, error)
	InsertStates(ctx context.Context, states []model.MemoryGraphStateInsert) error
	ReposWithPending(ctx context.Context) ([]uuid.UUID, error)
	ClaimRepo(ctx context.Context, repoID uuid.UUID, until time.Time) (generation int64, ok bool, err error)
	ReleaseRepo(ctx context.Context, repoID uuid.UUID) error
	ListPending(ctx context.Context, repoID uuid.UUID) ([]model.MemoryGraphPending, error)
	IngestInput(ctx context.Context, versionID uuid.UUID) (*model.MemoryGraphIngestInput, error)
	EpisodeVersions(ctx context.Context, repoID uuid.UUID, episodeIDs []string) ([]model.MemoryEpisodeRef, error)
	FileHasOpenProposal(ctx context.Context, repoID, fileID uuid.UUID) (bool, error)
	ApplyIngest(ctx context.Context, a model.MemoryGraphIngestApply) error
	MarkRetry(ctx context.Context, versionID uuid.UUID, attempts int, next time.Time, lastErr string) error
	MarkFailed(ctx context.Context, versionID uuid.UUID, attempts int, lastErr string) error
	MarkSkipped(ctx context.Context, versionID uuid.UUID, reason string) error
	IngestedEpisodesBefore(ctx context.Context, fileID uuid.UUID, version int) ([]model.MemoryEpisodeRef, error)
	ApplyRemoval(ctx context.Context, a model.MemoryGraphRemovalApply) error
	MarkCaughtUp(ctx context.Context, now time.Time) error
	RebuildRequests(ctx context.Context) ([]uuid.UUID, error)
	ResetRepo(ctx context.Context, repoID uuid.UUID) error
	LiveRepoIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error)
	ForgetRepo(ctx context.Context, repoID uuid.UUID) error
}

// MemoryGraphDeps is what MemoryGraphService is built from.
type MemoryGraphDeps struct {
	Store MemoryGraphStore
	Graph GraphitiClient
	// CurationDebounce is how long after a triggering ingest curation waits for
	// more memory writes before it drafts.
	CurationDebounce time.Duration
	// Now defaults to time.Now in UTC.
	Now func() time.Time
}

// MemoryGraphService keeps each repository's Graphiti graph, and its copy of
// the facts in Postgres, in step with the repository's memory files.
type MemoryGraphService struct {
	store            MemoryGraphStore
	graph            GraphitiClient
	curationDebounce time.Duration
	now              func() time.Time
	// lastSweep is when the orphan sweep last ran. The scheduler runs one
	// task's Fn at a time, so it needs no lock.
	lastSweep time.Time
}

// NewMemoryGraphService returns a MemoryGraphService over the given dependencies.
func NewMemoryGraphService(d MemoryGraphDeps) *MemoryGraphService {
	now := d.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &MemoryGraphService{store: d.Store, graph: d.Graph, curationDebounce: d.CurationDebounce, now: now}
}

// Ingest is the memory.ingest worker's tick. It does nothing while Graphiti is
// down. Otherwise it discovers new memory file versions into the queue, then
// ingests them one at a time, a repository per turn, until the queue is empty,
// nothing more can be picked (every version left is backing off) or the
// budget is spent.
func (s *MemoryGraphService) Ingest(ctx context.Context) error {
	health, err := s.graph.Health(ctx)
	if err != nil {
		log.Ctx(ctx).Debug().Err(err).Msg("memory graph: graphiti is unreachable, skipping the tick")
		return nil
	}
	if !health.OK {
		log.Ctx(ctx).Debug().Msg("memory graph: graphiti reports itself unhealthy, skipping the tick")
		return nil
	}

	start := s.now()
	spent := func() bool { return ctx.Err() != nil || s.now().Sub(start) >= memoryIngestBudget }

	if err := s.handleRebuilds(ctx); err != nil {
		return fmt.Errorf("handling memory graph rebuilds: %w", err)
	}
	if err := s.sweepOrphansIfDue(ctx); err != nil {
		// The sweep is housekeeping and retries in an hour; it must not stop
		// the ingest.
		log.Ctx(ctx).Error().Err(err).Msg("memory graph: sweeping orphaned graphs failed")
	}
	if err := s.discover(ctx, spent); err != nil {
		return err
	}

	var firstErr error
	outage := false
	for !outage && !spent() {
		repos, err := s.store.ReposWithPending(ctx)
		if err != nil {
			return fmt.Errorf("listing repositories with pending memory versions: %w", err)
		}
		progress := false
		for _, repoID := range repos {
			if spent() {
				break
			}
			did, err := s.processRepo(ctx, repoID)
			progress = progress || did
			if errors.Is(err, errOutageRecorded) {
				// Health is only checked at the tick's start; carrying on
				// would cost every other pending version an attempt.
				log.Ctx(ctx).Warn().Msg("memory graph: graphiti went away mid-tick, ending the tick")
				outage = true
				break
			}
			if err != nil {
				log.Ctx(ctx).Error().Err(err).Str("repo_id", repoID.String()).Msg("memory graph: processing a repository failed")
				if firstErr == nil {
					firstErr = err
				}
			}
		}
		if !progress {
			break
		}
	}
	if firstErr != nil {
		return firstErr
	}
	if err := s.store.MarkCaughtUp(ctx, s.now()); err != nil {
		return fmt.Errorf("marking memory graph repositories caught up: %w", err)
	}
	return nil
}

// discover moves versions that have no graph state into the queue, as pending
// or as skipped, until a batch comes back short or the budget is spent.
func (s *MemoryGraphService) discover(ctx context.Context, spent func() bool) error {
	for !spent() {
		batch, err := s.store.ListUndiscovered(ctx, memoryDiscoverBatch)
		if err != nil {
			return fmt.Errorf("listing undiscovered memory versions: %w", err)
		}
		if len(batch) == 0 {
			return nil
		}
		states := make([]model.MemoryGraphStateInsert, 0, len(batch))
		for _, c := range batch {
			state, reason := classifyCandidate(c)
			states = append(states, model.MemoryGraphStateInsert{
				VersionID: c.VersionID, RepoID: c.RepoID, FileID: c.FileID, State: state, SkipReason: reason,
			})
		}
		if err := s.store.InsertStates(ctx, states); err != nil {
			return fmt.Errorf("recording discovered memory versions: %w", err)
		}
		if len(batch) < memoryDiscoverBatch {
			return nil
		}
	}
	return nil
}

// errOutageRecorded is returned, after the failure itself was recorded, when
// the failure was Graphiti being unreachable. Ingest ends its round loop on it
// and does not count it as a failure of the repository.
var errOutageRecorded = errors.New("graphiti became unavailable")

// processRepo takes the repository's lease, supersedes the versions a later
// tombstone makes pointless, handles its next eligible version and releases
// the lease. did is false when it changed nothing that would alter the next
// pick: the lease was refused, nothing was eligible, or a rebuild made the
// result stale.
func (s *MemoryGraphService) processRepo(ctx context.Context, repoID uuid.UUID) (did bool, err error) {
	gen, ok, err := s.store.ClaimRepo(ctx, repoID, s.now().Add(memoryGraphLease))
	if err != nil {
		return false, fmt.Errorf("claiming memory graph repository: %w", err)
	}
	if !ok {
		return false, nil
	}
	defer func() {
		// The lease must go even when the tick's context is cancelled.
		if rerr := s.store.ReleaseRepo(context.WithoutCancel(ctx), repoID); rerr != nil && err == nil {
			err = fmt.Errorf("releasing memory graph repository: %w", rerr)
		}
	}()

	pending, err := s.store.ListPending(ctx, repoID)
	if err != nil {
		return false, fmt.Errorf("listing pending memory versions: %w", err)
	}
	superseded, err := s.supersedeBeforeTombstones(ctx, pending)
	if err != nil {
		return false, err
	}
	if len(superseded) > 0 {
		did = true
		pending = withoutVersions(pending, superseded)
	}
	next := pickNext(pending, s.now())
	if next == nil {
		return did, nil
	}
	if next.Deleted {
		progress, err := s.processTombstone(ctx, repoID, gen, *next)
		return did || progress, err
	}
	progress, err := s.ingestOne(ctx, repoID, gen, *next)
	return did || progress, err
}

// supersedeBeforeTombstones skips the pending versions of files that also have
// a later pending tombstone: ingesting them only to remove them again would
// waste Graphiti's LLM calls. It returns the versions it skipped.
func (s *MemoryGraphService) supersedeBeforeTombstones(ctx context.Context, pending []model.MemoryGraphPending) ([]uuid.UUID, error) {
	ids := supersededByTombstone(pending)
	for i, id := range ids {
		if err := s.store.MarkSkipped(ctx, id, model.MemorySkipSupersededByDelete); err != nil {
			return ids[:i], fmt.Errorf("skipping memory version %s superseded by a delete: %w", id, err)
		}
	}
	return ids, nil
}

// supersededByTombstone returns the IDs of the pending, non-tombstone versions
// that sit below a pending tombstone of the same file. Versions above the
// tombstone (the file was created again) are not included.
func supersededByTombstone(pending []model.MemoryGraphPending) []uuid.UUID {
	tombstone := map[uuid.UUID]int{}
	for _, p := range pending {
		if v, ok := tombstone[p.FileID]; p.Deleted && (!ok || p.Version > v) {
			tombstone[p.FileID] = p.Version
		}
	}
	var ids []uuid.UUID
	for _, p := range pending {
		if v, ok := tombstone[p.FileID]; ok && !p.Deleted && p.Version < v {
			ids = append(ids, p.VersionID)
		}
	}
	return ids
}

// withoutVersions returns pending minus the given versions.
func withoutVersions(pending []model.MemoryGraphPending, drop []uuid.UUID) []model.MemoryGraphPending {
	gone := make(map[uuid.UUID]bool, len(drop))
	for _, id := range drop {
		gone[id] = true
	}
	out := make([]model.MemoryGraphPending, 0, len(pending))
	for _, p := range pending {
		if !gone[p.VersionID] {
			out = append(out, p)
		}
	}
	return out
}

// ingestOne sends one version to Graphiti and records the outcome. progress is
// false when the generation moved, since the version is then still queued
// under a graph that is about to be rebuilt.
func (s *MemoryGraphService) ingestOne(ctx context.Context, repoID uuid.UUID, gen int64, p model.MemoryGraphPending) (progress bool, err error) {
	in, err := s.store.IngestInput(ctx, p.VersionID)
	if err != nil {
		return false, fmt.Errorf("reading memory version %s for ingest: %w", p.VersionID, err)
	}
	res, err := s.graph.Ingest(ctx, graphiti.GroupID(repoID), graphiti.IngestRequest{
		VersionID:         p.VersionID.String(),
		Path:              in.Path,
		Content:           in.Content,
		Author:            in.Author,
		Agent:             in.Agent,
		LoomSession:       in.LoomSession,
		ReferenceTime:     in.CreatedAt.UTC(),
		PreviousEpisodeID: in.PreviousEpisodeID,
	})
	if err != nil {
		return s.recordFailure(ctx, p, err)
	}

	episodeIDs := episodeIDsOf(res.Edges)
	refs, err := s.store.EpisodeVersions(ctx, repoID, episodeIDs)
	if err != nil {
		return false, fmt.Errorf("mapping memory episodes to versions: %w", err)
	}
	eps := make(map[string]model.MemoryEpisodeRef, len(refs)+1)
	versionFile := make(map[uuid.UUID]uuid.UUID, len(refs)+1)
	for _, r := range refs {
		eps[r.EpisodeID] = r
		versionFile[r.VersionID] = r.FileID
	}
	eps[res.EpisodeID] = model.MemoryEpisodeRef{EpisodeID: res.EpisodeID, VersionID: p.VersionID, FileID: p.FileID}
	versionFile[p.VersionID] = p.FileID

	facts := factsFromIngest(p.VersionID, res.Edges, eps)
	open, err := s.store.FileHasOpenProposal(ctx, repoID, p.FileID)
	if err != nil {
		return false, fmt.Errorf("checking for an open memory proposal: %w", err)
	}
	apply := model.MemoryGraphIngestApply{
		RepoID:     repoID,
		Generation: gen,
		VersionID:  p.VersionID,
		EpisodeID:  res.EpisodeID,
		Facts:      facts,
	}
	if ingestTriggersCuration(p.FileID, facts, versionFile, open) {
		due := s.now().Add(s.curationDebounce)
		apply.CurationDueAt = &due
	}
	if err := s.store.ApplyIngest(ctx, apply); err != nil {
		if errors.Is(err, model.ErrMemoryGraphGenerationChanged) {
			log.Ctx(ctx).Info().Str("repo_id", repoID.String()).Str("version_id", p.VersionID.String()).
				Msg("memory graph: a rebuild started during ingest, dropping the result")
			return false, nil
		}
		return false, fmt.Errorf("recording ingested memory version %s: %w", p.VersionID, err)
	}
	return true, nil
}

// recordFailure records a Graphiti failure on the version. progress is true
// only when the failure was recorded, so an unrecorded one is not picked again
// in the same tick. When the cause is Graphiti being unreachable it also
// returns errOutageRecorded.
func (s *MemoryGraphService) recordFailure(ctx context.Context, p model.MemoryGraphPending, cause error) (progress bool, err error) {
	if err := s.recordIngestFailure(ctx, p, cause); err != nil {
		return false, err
	}
	if errors.Is(cause, graphiti.ErrUnavailable) {
		return true, errOutageRecorded
	}
	return true, nil
}

// recordIngestFailure parks the version after Graphiti refused it: skipped when
// it is too large to ever fit, otherwise retried with a backoff until
// retryDelay gives up.
func (s *MemoryGraphService) recordIngestFailure(ctx context.Context, p model.MemoryGraphPending, cause error) error {
	if errors.Is(cause, graphiti.ErrTooLarge) {
		if err := s.store.MarkSkipped(ctx, p.VersionID, model.MemorySkipTooLarge); err != nil {
			return fmt.Errorf("skipping oversized memory version %s: %w", p.VersionID, err)
		}
		return nil
	}
	attempts := p.Attempts + 1
	log.Ctx(ctx).Warn().Err(cause).Str("version_id", p.VersionID.String()).Int("attempts", attempts).
		Msg("memory graph: a memory version failed against graphiti")
	delay, giveUp := retryDelay(attempts)
	if giveUp {
		if err := s.store.MarkFailed(ctx, p.VersionID, attempts, cause.Error()); err != nil {
			return fmt.Errorf("marking memory version %s failed: %w", p.VersionID, err)
		}
		return nil
	}
	if err := s.store.MarkRetry(ctx, p.VersionID, attempts, s.now().Add(delay), cause.Error()); err != nil {
		return fmt.Errorf("scheduling a retry of memory version %s: %w", p.VersionID, err)
	}
	return nil
}

// episodeIDsOf lists the distinct episodes the edges cite, in first-seen order.
func episodeIDsOf(edges []graphiti.Edge) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, e := range edges {
		for _, id := range e.Episodes {
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	return out
}

// classifyCandidate decides the state a newly discovered version enters the
// queue in, first match winning: a tombstone is always pending (it removes
// earlier versions from the graph); a version of a file now deleted, or from
// before its latest tombstone, is skipped as superseded; a version Weaver's own
// curation wrote is skipped, since the graph already holds what it restates;
// anything else is pending.
func classifyCandidate(c model.MemoryGraphCandidate) (state, skipReason string) {
	switch {
	case c.Deleted:
		return model.MemoryGraphStatePending, ""
	case c.FileDeleted || c.Version < c.LatestTombstone:
		return model.MemoryGraphSkipped, model.MemorySkipSupersededByDelete
	case c.Author == model.MemoryAuthorCuration:
		return model.MemoryGraphSkipped, model.MemorySkipCuration
	default:
		return model.MemoryGraphStatePending, ""
	}
}

// pickNext returns the pending version to handle next: of each file only the
// lowest version is a candidate, so a file's versions go in order and one
// backing off holds its later ones back. The first candidate by version ID
// that is not waiting on a backoff wins; nil when there is none.
func pickNext(pending []model.MemoryGraphPending, now time.Time) *model.MemoryGraphPending {
	lowest := make(map[uuid.UUID]int, len(pending))
	for i, p := range pending {
		if j, ok := lowest[p.FileID]; !ok || p.Version < pending[j].Version {
			lowest[p.FileID] = i
		}
	}
	idx := make([]int, 0, len(lowest))
	for _, i := range lowest {
		idx = append(idx, i)
	}
	sort.Slice(idx, func(a, b int) bool {
		return uuidLess(pending[idx[a]].VersionID, pending[idx[b]].VersionID)
	})
	for _, i := range idx {
		p := pending[i]
		if p.NextAttemptAt == nil || !p.NextAttemptAt.After(now) {
			return &p
		}
	}
	return nil
}

func uuidLess(a, b uuid.UUID) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// retryDelay is how long to wait before the attempt after the given number of
// failed ones; giveUp is true once there have been too many.
func retryDelay(attempts int) (delay time.Duration, giveUp bool) {
	switch attempts {
	case 1:
		return time.Minute, false
	case 2:
		return 5 * time.Minute, false
	case 3:
		return 30 * time.Minute, false
	case 4:
		return 2 * time.Hour, false
	default:
		return 0, true
	}
}

// factsFromIngest turns the edges an ingest returned into fact rows. A fact's
// sources are the versions whose episodes support it; episodes Weaver does not
// know are dropped, and an edge left with no source is skipped, as is one
// whose UUIDs do not parse. A fact is marked invalidated by this version only
// when the edge expired and this version is not among its sources: when it is,
// the version restates the fact, so the expiry is not its doing.
func factsFromIngest(versionID uuid.UUID, edges []graphiti.Edge, eps map[string]model.MemoryEpisodeRef) []model.MemoryFactUpsert {
	facts := []model.MemoryFactUpsert{}
	for _, e := range edges {
		id, err := uuid.Parse(e.UUID)
		if err != nil {
			continue
		}
		srcEntity, err := uuid.Parse(e.Source.UUID)
		if err != nil {
			continue
		}
		tgtEntity, err := uuid.Parse(e.Target.UUID)
		if err != nil {
			continue
		}
		var sources []uuid.UUID
		seen := map[uuid.UUID]bool{}
		for _, epID := range e.Episodes {
			ref, ok := eps[epID]
			if !ok || seen[ref.VersionID] {
				continue
			}
			seen[ref.VersionID] = true
			sources = append(sources, ref.VersionID)
		}
		if len(sources) == 0 {
			continue
		}
		f := model.MemoryFactUpsert{
			ID:             id,
			Fact:           e.Fact,
			Relation:       e.Name,
			SourceEntityID: srcEntity,
			TargetEntityID: tgtEntity,
			SourceEntity:   e.Source.Name,
			TargetEntity:   e.Target.Name,
			ValidAt:        e.ValidAt,
			InvalidAt:      e.InvalidAt,
			Sources:        sources,
		}
		if e.ExpiredAt != nil && !seen[versionID] {
			v := versionID
			f.InvalidatedBy = &v
		}
		facts = append(facts, f)
	}
	return facts
}

// ingestTriggersCuration reports whether an ingest should schedule curation: it
// invalidated a fact, some fact is now supported by more than one file (the
// files may disagree), or an open proposal already rewrites the file, which
// this ingest may have made stale. versionFile maps a version to its file; a
// version it does not hold counts toward no file.
func ingestTriggersCuration(_ uuid.UUID, facts []model.MemoryFactUpsert, versionFile map[uuid.UUID]uuid.UUID, hasOpenProposal bool) bool {
	if hasOpenProposal {
		return true
	}
	for _, f := range facts {
		if f.InvalidatedBy != nil {
			return true
		}
		files := map[uuid.UUID]bool{}
		for _, v := range f.Sources {
			if file, ok := versionFile[v]; ok {
				files[file] = true
			}
		}
		if len(files) >= 2 {
			return true
		}
	}
	return false
}
