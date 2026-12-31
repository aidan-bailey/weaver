package workers

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/codegraph"
	"github.com/aidan-bailey/weaver/internal/codegraph/graphbuild"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

const (
	// codeGraphLeaseMargin is how long a lease outlives the build's limit: after it, the builder may
	// take a few seconds to end what still runs and a minute to remove its files, and then the graph
	// is encoded and recorded. A lease that ends before that lets another worker start the same
	// build, and loses this one's result.
	codeGraphLeaseMargin = 3 * time.Minute
	// codeGraphSweepBudget bounds the sweep in Run, which the scheduler waits for.
	codeGraphSweepBudget = 10 * time.Second
	// codeGraphStoreTimeout bounds a claim and a release, which Shutdown does not cancel.
	codeGraphStoreTimeout = 5 * time.Second
)

// codeGraphStore is the persistence CodeGraphTask needs (repository.CodeGraphRepository).
type codeGraphStore interface {
	ClaimDue(ctx context.Context, extractor string, format int, lease time.Duration) (*model.CodeGraphClaim, error)
	RecordGraph(ctx context.Context, id, token uuid.UUID, b model.CodeGraphBuild) error
	RecordFailure(ctx context.Context, id, token uuid.UUID, commit, key string) error
	Release(ctx context.Context, id, token uuid.UUID) error
	DeleteUnwanted(ctx context.Context) (int64, error)
}

// codeGraphBuilder builds the graph of a commit (*graphbuild.Builder).
type codeGraphBuilder interface {
	Build(ctx context.Context, repoID uuid.UUID, commit string) (*graphbuild.Result, error)
	Sweep(ctx context.Context, olderThan time.Duration) error
}

// CodeGraphConfig configures CodeGraphTask.
type CodeGraphConfig struct {
	Timeout time.Duration // limit on one build
}

// CodeGraphTask is the repository.code_graph periodic task: it builds the code graph of every
// switched-on repository whose graph is missing or out of date. Run never waits for a build,
// because the scheduler runs it synchronously: builds run one at a time in a goroutine, each under
// a database lease so that other worker replicas skip the repository.
//
// A claim counts as a failure of its repository until it is recorded or released, so every path
// ends in one of the two, except a result the database can't take: there the failure stands.
type CodeGraphTask struct {
	store   codeGraphStore
	builder codeGraphBuilder
	cfg     CodeGraphConfig
	logger  zerolog.Logger

	slot    chan struct{} // held from a claim to the end of the last build that follows it
	mu      sync.Mutex    // no slot is taken once Stop has returned
	wg      sync.WaitGroup
	baseCtx context.Context
	cancel  context.CancelFunc
}

// NewCodeGraphTask creates a CodeGraphTask. Call Stop as soon as the worker begins to stop, and
// Shutdown to wait for the build it cancelled.
func NewCodeGraphTask(store codeGraphStore, builder codeGraphBuilder, cfg CodeGraphConfig, logger zerolog.Logger) *CodeGraphTask {
	ctx, cancel := context.WithCancel(context.Background())
	return &CodeGraphTask{
		store: store, builder: builder, cfg: cfg, logger: logger,
		slot: make(chan struct{}, 1), baseCtx: ctx, cancel: cancel,
	}
}

// Run deletes the graphs nobody wants any more, sweeps what a crashed build left on disk, both
// while a build runs too, and, unless one runs, claims a due repository and starts its build. It
// returns without waiting for it; the goroutine goes on claiming due repositories.
func (t *CodeGraphTask) Run(ctx context.Context) error {
	if t.baseCtx.Err() != nil {
		return nil // shut down
	}
	var errs []error
	if _, err := t.store.DeleteUnwanted(ctx); err != nil {
		errs = append(errs, err) // the store's errors say what it was doing
	}
	sweepCtx, cancel := context.WithTimeout(ctx, codeGraphSweepBudget)
	defer cancel()
	if err := t.builder.Sweep(sweepCtx, t.lease()); err != nil {
		errs = append(errs, err)
	}
	if ctx.Err() != nil || !t.take() {
		return errors.Join(errs...)
	}
	claim, err := t.claim()
	if err != nil {
		errs = append(errs, err)
	}
	if claim == nil {
		t.give()
	} else {
		go t.work(claim)
	}
	return errors.Join(errs...)
}

// Stop cancels the build under way, which then releases its lease, so that stopping the worker
// counts against no repository, and starts no other. It does not wait.
func (t *CodeGraphTask) Stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cancel()
}

// Shutdown is Stop, and then the wait for the build and its release.
func (t *CodeGraphTask) Shutdown() {
	t.Stop()
	t.wait()
}

func (t *CodeGraphTask) wait() { t.wg.Wait() }

// take takes the slot, unless it is held or the task is shutting down.
func (t *CodeGraphTask) take() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.baseCtx.Err() != nil {
		return false
	}
	select {
	case t.slot <- struct{}{}:
		t.wg.Add(1)
		return true
	default:
		return false
	}
}

func (t *CodeGraphTask) give() {
	<-t.slot
	t.wg.Done()
}

func (t *CodeGraphTask) lease() time.Duration { return t.cfg.Timeout + codeGraphLeaseMargin }

// claim is not cancelled by Shutdown: a claim the database made and nobody read could not be
// released.
func (t *CodeGraphTask) claim() (*model.CodeGraphClaim, error) {
	ctx, cancel := context.WithTimeout(context.Background(), codeGraphStoreTimeout)
	defer cancel()
	return t.store.ClaimDue(ctx, codegraph.ExtractorVersion, codegraph.FormatVersion, t.lease())
}

// work builds claim's graph, then claims and builds due repositories until none is left. It holds
// the slot.
func (t *CodeGraphTask) work(claim *model.CodeGraphClaim) {
	defer t.give()
	for claim != nil {
		log := t.logger.With().Str("repository_id", claim.RepositoryID.String()).Str("commit", claim.Commit).Logger()
		if t.baseCtx.Err() != nil {
			t.release(claim, log)
			return
		}
		t.buildAndRecord(claim, log)
		claim = t.claimNext()
	}
}

// claimNext claims another due repository, or returns nil when nothing is due or the task is
// shutting down.
func (t *CodeGraphTask) claimNext() *model.CodeGraphClaim {
	if t.baseCtx.Err() != nil {
		return nil
	}
	claim, err := t.claim()
	if err != nil {
		t.logger.Error().Err(err).Msg("claiming next due code graph failed")
		return nil
	}
	return claim
}

// builtCodeGraph is a graph as it is stored, with what the log tells beside it.
type builtCodeGraph struct {
	model.CodeGraphBuild
	nodes, links int
	warnings     string // graphify's own words, which are untrusted
}

func (t *CodeGraphTask) buildAndRecord(claim *model.CodeGraphClaim, log zerolog.Logger) {
	start := time.Now()
	built, err := t.build(claim)
	if t.baseCtx.Err() != nil { // whatever the build says, the shutdown ended it
		t.release(claim, log)
		return
	}
	seconds := time.Since(start).Seconds()

	var recordErr error
	if err != nil {
		// err can end in what graphify printed, which is untrusted: it goes into this field and
		// nowhere else.
		key := codeGraphErrorKey(err)
		log.Warn().Err(err).Str("error_key", key).Float64("seconds", seconds).Msg("code graph build failed")
		recordErr = t.store.RecordFailure(t.baseCtx, claim.RepositoryID, claim.Token, claim.Commit, key)
	} else {
		recordErr = t.store.RecordGraph(t.baseCtx, claim.RepositoryID, claim.Token, built.CodeGraphBuild)
	}
	switch {
	case errors.Is(recordErr, model.ErrNotFound):
		log.Info().Msg("code graph result dropped: the lease was lost or the repository is no longer wanted")
	case recordErr != nil && t.baseCtx.Err() != nil:
		t.release(claim, log)
	case recordErr != nil:
		// The claim has counted a failure, which stands, and the lease ends by itself.
		log.Error().Err(recordErr).Msg("recording code graph result failed")
	case err == nil:
		done := log.Info().Int("nodes", built.nodes).Int("links", built.links).Int("files", built.Files).
			Int("files_read", built.FilesRead).Float64("seconds", seconds)
		if built.warnings != "" { // this field and nowhere else, as with an error
			done.Str("graphify_warnings", built.warnings)
		}
		done.Msg("code graph built")
	}
}

// build builds the claim's commit within the limit. A panic is an error like any other, so that
// no repository's code ends the worker.
func (t *CodeGraphTask) build(claim *model.CodeGraphClaim) (built builtCodeGraph, err error) {
	ctx, cancel := context.WithTimeout(t.baseCtx, t.cfg.Timeout)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("building the code graph panicked: %v\n%s", r, debug.Stack())
		}
	}()
	result, err := t.builder.Build(ctx, claim.RepositoryID, claim.Commit)
	if err != nil {
		// With the context's own error: what the limit ended need not say so.
		return built, errors.Join(err, ctx.Err())
	}
	data, err := result.Graph.Encode()
	if err != nil {
		return built, err
	}
	return builtCodeGraph{
		CodeGraphBuild: model.CodeGraphBuild{
			Commit: claim.Commit, ExtractorVersion: codegraph.ExtractorVersion, FormatVersion: codegraph.FormatVersion,
			Files: result.Files, FilesRead: result.Graph.FilesRead(), Data: data,
		},
		nodes: len(result.Graph.Nodes), links: len(result.Graph.Links), warnings: result.Warnings,
	}, nil
}

// release gives the claim up without a result, under a context that Shutdown leaves alone.
func (t *CodeGraphTask) release(claim *model.CodeGraphClaim, log zerolog.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), codeGraphStoreTimeout)
	defer cancel()
	if err := t.store.Release(ctx, claim.RepositoryID, claim.Token); err != nil {
		log.Warn().Err(err).Msg("releasing the code graph's lease at shutdown failed: the attempt counts as failed")
		return
	}
	log.Info().Msg("code graph build given up for shutdown; its lease is released")
}

func codeGraphErrorKey(err error) string {
	switch {
	case errors.Is(err, graphbuild.ErrExtractorMissing):
		return model.CodeGraphErrExtractorMissing
	case errors.Is(err, graphbuild.ErrExtractorBlocked):
		return model.CodeGraphErrExtractorBlocked
	case errors.Is(err, codegraph.ErrExtractorVersion):
		return model.CodeGraphErrExtractorVersion
	case errors.Is(err, gitmirror.ErrExportTooLarge), errors.Is(err, codegraph.ErrTooLarge):
		return model.CodeGraphErrTooLarge
	case errors.Is(err, context.DeadlineExceeded):
		return model.CodeGraphErrTimeout
	default:
		return model.CodeGraphErrExtractFailed
	}
}
