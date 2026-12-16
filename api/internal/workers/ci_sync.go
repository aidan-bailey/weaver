package workers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	"github.com/aidan-bailey/weaver/internal/vcs/github"
)

const (
	ciSyncRequestBudget     = 30 // requests one sync with a credential may send
	ciSyncAnonRequestBudget = 5  // the same without a credential
	// ciSyncTokenReserve is the part of a credential's quota a sync leaves
	// alone, as issue sync does: an installation's quota also serves metadata
	// sync, issue sync and every other repository under it.
	ciSyncTokenReserve    = 500
	ciSyncAnonReserve     = 20        // anonymous quota below which the shared gate closes
	ciSyncAnonBlock       = time.Hour // gate closed after an anonymous rate limit
	ciSyncBelowFloorLimit = 5         // unfinished runs below the list's floor read alone per sync
	// ciSyncUnfinishedJobsLimit caps the unfinished runs whose jobs one sync
	// reads. Reading them is polling, which never ends while they run, so a
	// long queue is read in turns and never counts against caught_up.
	ciSyncUnfinishedJobsLimit = 15
	ciSyncLogLimit            = 3         // job logs downloaded per sync
	ciSyncLogAttempts         = 3         // downloads of one log before it is given up as gone
	ciSyncActiveWindow        = time.Hour // an unfinished run updated this recently makes the repository active
	ciSyncRetention           = 90 * 24 * time.Hour
	// ciSyncWorkflowsEvery is how often a repository's workflows are read at
	// most: its runs list changes every active interval while a run is in
	// flight, its workflows only when someone edits a workflow file.
	ciSyncWorkflowsEvery = 10 * time.Minute
	// ciSyncBelowFloorEvery is how often an unfinished run below the list's
	// floor is read alone at most, so a run stuck for days does not cost a
	// request on every sync.
	ciSyncBelowFloorEvery = 10 * time.Minute
	// ciSyncPruneEvery is how often one task prunes at most: the prune scans
	// the runs table, and the task runs every poll interval.
	ciSyncPruneEvery = 10 * time.Minute
)

// ciReserveError ends a sync that stopped, with work left, to keep the
// credential's quota above ciSyncTokenReserve. It is a rate limit.
type ciReserveError struct {
	rate github.RateInfo
}

func (e *ciReserveError) Error() string {
	return fmt.Sprintf("CI sync held back to keep the credential's rate-limit reserve (%d requests left)", e.rate.Remaining)
}

func (e *ciReserveError) Unwrap() error { return vcs.ErrRateLimited }

// ciSyncStore is the persistence CISyncTask needs
// (repository.GitHubCISyncRepository).
type ciSyncStore interface {
	ClaimDue(ctx context.Context, staleBefore, activeStaleBefore, anonStaleBefore time.Time, allowAnonymous bool, lease time.Duration) (*model.CISyncClaim, error)
	UpsertRuns(ctx context.Context, repoID uuid.UUID, runs []model.GitHubCIRun) (int, error)
	DeleteRun(ctx context.Context, repoID uuid.UUID, runID int64) error
	ListUnfinishedBelowFloor(ctx context.Context, repoID uuid.UUID, floor, checkedBefore time.Time, limit int) ([]int64, error)
	MarkChecked(ctx context.Context, repoID uuid.UUID, runID int64) error
	ListJobsTargets(ctx context.Context, repoID uuid.UUID, unfinishedLimit, finishedLimit int) ([]model.CIJobsTarget, error)
	ReplaceJobs(ctx context.Context, repoID uuid.UUID, runID int64, jobs []model.GitHubCIJob, etag string, final bool) (bool, error)
	UpsertJobs(ctx context.Context, repoID uuid.UUID, runID int64, jobs []model.GitHubCIJob) error
	TouchJobs(ctx context.Context, repoID uuid.UUID, runID int64, final bool) error
	ResetLogsForCredential(ctx context.Context, repoID uuid.UUID) error
	MarkLogsNeedCredential(ctx context.Context, repoID uuid.UUID) error
	ListLogTargets(ctx context.Context, repoID uuid.UUID, limit int) ([]model.CILogTarget, error)
	SaveLog(ctx context.Context, repoID uuid.UUID, jobID int64, state string, excerpt *string, truncated bool) error
	NoteLogAttempt(ctx context.Context, repoID uuid.UUID, jobID int64) (int, error)
	Backlog(ctx context.Context, repoID uuid.UUID, activeSince time.Time) (model.CIBacklog, error)
	RecordResult(ctx context.Context, repoID, token uuid.UUID, res model.CISyncResult) error
	Prune(ctx context.Context, updatedBefore time.Time) (int64, error)
}

// ciClient reads GitHub Actions (*github.ActionsClient).
type ciClient interface {
	ListRuns(ctx context.Context, repoURL, token, branch, etag string) (github.RunPage, error)
	GetRun(ctx context.Context, repoURL, token string, runID int64) (model.GitHubCIRun, github.RateInfo, error)
	ListJobs(ctx context.Context, repoURL, token string, runID int64, page int, etag string) (github.JobPage, error)
	ListWorkflows(ctx context.Context, repoURL, token string) (github.WorkflowList, error)
	JobLog(ctx context.Context, repoURL, token string, jobID int64) (io.ReadCloser, github.RateInfo, error)
}

// ciSyncSettings tells the task, before every claim, whether CI sync is on
// and its intervals (service.CISyncSettingsReader).
type ciSyncSettings interface {
	Effective(ctx context.Context) (model.CISyncSettings, error)
}

// CISyncConfig is what the environment fixes for the worker's lifetime. The
// switch and the intervals are not here: an administrator changes them at run
// time, so the task asks ciSyncSettings.
type CISyncConfig struct {
	Timeout     time.Duration
	Concurrency int
}

// CISyncTask is the repository.ci periodic task: it keeps a read-only copy of
// every wanted GitHub repository's Actions runs, their jobs and the excerpts
// of failed jobs' logs. Like IssueSyncTask, Run never waits on a sync: syncs
// run in a pool of Concurrency goroutines, each under a database lease so that
// other worker replicas skip the repository.
type CISyncTask struct {
	store    ciSyncStore
	client   ciClient
	creds    credentialResolver
	settings ciSyncSettings
	cfg      CISyncConfig
	gate     *AnonGate // shared with every task that sends requests without a credential
	logger   zerolog.Logger
	now      func() time.Time

	pruneMu    sync.Mutex
	lastPruned time.Time // when Run last pruned; zero: never

	slots   chan struct{}
	wg      sync.WaitGroup
	baseCtx context.Context
	cancel  context.CancelFunc
}

// NewCISyncTask creates a CISyncTask. gate is the anonymous-quota gate it
// shares with issue sync. Call Shutdown when the worker stops.
func NewCISyncTask(store ciSyncStore, client ciClient, creds credentialResolver, settings ciSyncSettings, cfg CISyncConfig, gate *AnonGate, logger zerolog.Logger) *CISyncTask {
	if cfg.Concurrency < 1 {
		cfg.Concurrency = 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &CISyncTask{
		store: store, client: client, creds: creds, settings: settings, cfg: cfg, gate: gate, logger: logger, now: time.Now,
		slots:   make(chan struct{}, cfg.Concurrency),
		baseCtx: ctx, cancel: cancel,
	}
}

// Run prunes old runs and deleted repositories' copies (at most every
// ciSyncPruneEvery), then claims due repositories for every free pool slot and
// starts their syncs. It returns without waiting for them; each pool goroutine
// goes on claiming due repositories (see start). With CI sync switched off it
// still prunes, and claims nothing.
func (t *CISyncTask) Run(ctx context.Context) error {
	if t.baseCtx.Err() != nil {
		return nil // shut down
	}
	var errs []error
	if err := t.prune(ctx); err != nil {
		errs = append(errs, err)
	}
	for ctx.Err() == nil && t.baseCtx.Err() == nil {
		select {
		case t.slots <- struct{}{}:
		default:
			return errors.Join(errs...) // pool full
		}
		claim, err := t.claim(ctx)
		if err != nil || claim == nil {
			<-t.slots
			if err != nil {
				errs = append(errs, fmt.Errorf("claiming due CI sync: %w", err))
			}
			break
		}
		t.start(claim)
	}
	return errors.Join(errs...)
}

// prune removes runs past ciSyncRetention and deleted repositories' copies,
// unless this task pruned less than ciSyncPruneEvery ago. The time is taken
// before the prune, so a failed prune also waits out the interval: the next
// try comes with the next interval, not the next poll.
func (t *CISyncTask) prune(ctx context.Context) error {
	now := t.now().UTC()
	t.pruneMu.Lock()
	if !t.lastPruned.IsZero() && now.Sub(t.lastPruned) < ciSyncPruneEvery {
		t.pruneMu.Unlock()
		return nil
	}
	t.lastPruned = now
	t.pruneMu.Unlock()
	n, err := t.store.Prune(ctx, now.Add(-ciSyncRetention))
	if err != nil {
		return fmt.Errorf("pruning CI runs: %w", err)
	}
	if n > 0 {
		t.logger.Info().Int64("runs_removed", n).Msg("removed old CI runs and those of deleted repositories")
	}
	return nil
}

// Shutdown cancels in-flight syncs and waits for them. A cancelled sync
// records nothing; its lease expires and a later run retries it.
func (t *CISyncTask) Shutdown() {
	t.cancel()
	t.wait()
}

func (t *CISyncTask) wait() { t.wg.Wait() }

// claim reads the settings, so a change applies to the very next claim: sync
// switched off claims nothing (nil, nil), and a sync under way is left to
// finish. The lease outlasts the sync's own timeout by a minute, so a sync's
// unguarded writes end before another worker can claim the repository.
func (t *CISyncTask) claim(ctx context.Context) (*model.CISyncClaim, error) {
	settings, err := t.settings.Effective(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading CI sync settings: %w", err)
	}
	if !settings.Enabled {
		return nil, nil
	}
	now := t.now().UTC()
	return t.store.ClaimDue(ctx, now.Add(-settings.Interval), now.Add(-settings.ActiveInterval), now.Add(-settings.AnonInterval),
		!t.gate.Closed(now), t.cfg.Timeout+time.Minute)
}

// start runs claim's sync in a pool goroutine that holds one slot. When the
// sync finishes, the goroutine claims the next due repository itself and
// keeps the slot until nothing is due.
func (t *CISyncTask) start(claim *model.CISyncClaim) {
	t.wg.Add(1)
	go func() {
		defer func() {
			<-t.slots
			t.wg.Done()
		}()
		for claim != nil {
			t.sync(claim)
			claim = t.claimNext()
		}
	}()
}

// claimNext claims another due repository for the slot a sync just freed, or
// returns nil when nothing is due or the task is shutting down.
func (t *CISyncTask) claimNext() *model.CISyncClaim {
	if t.baseCtx.Err() != nil {
		return nil
	}
	claim, err := t.claim(t.baseCtx)
	if err != nil {
		if t.baseCtx.Err() == nil {
			t.logger.Error().Err(err).Msg("claiming next due CI sync failed")
		}
		return nil
	}
	return claim
}

// sync runs one repository's sync under its timeout and records the result
// with the task's own context, so a sync that hit its timeout still records.
// Only the record carries the lease token: a lost lease drops the result.
func (t *CISyncTask) sync(claim *model.CISyncClaim) {
	repo := &claim.Repo
	log := t.logger.With().Str("repository_id", repo.ID.String()).Logger()
	ctx, cancel := context.WithTimeout(t.baseCtx, t.cfg.Timeout)
	defer cancel()

	res := t.syncOne(ctx, claim, log)
	if t.baseCtx.Err() != nil {
		log.Info().Msg("CI sync cancelled by shutdown; its lease will expire")
		return
	}
	err := t.store.RecordResult(t.baseCtx, repo.ID, claim.Token, res)
	switch {
	case errors.Is(err, model.ErrNotFound):
		log.Info().Msg("CI sync result dropped: the lease was lost or the repository was removed")
	case err != nil:
		log.Error().Err(err).Msg("recording CI sync result failed")
	}
}

// syncOne runs one repository's sync and returns the result to record. Its
// progress holds only what was applied: what the claim held, moved by each
// step that finished.
func (t *CISyncTask) syncOne(ctx context.Context, claim *model.CISyncClaim, log zerolog.Logger) model.CISyncResult {
	r := &ciRun{t: t, ctx: ctx, claim: claim, p: claim.Progress, log: log}
	token, err := t.creds.Resolve(ctx, &claim.Repo)
	if err == nil {
		r.token, r.anonymous = token, token == ""
		r.p.Anonymous = r.anonymous
		r.budget = ciSyncRequestBudget
		if r.anonymous {
			r.budget = ciSyncAnonRequestBudget
		}
		r.total = r.budget
		err = r.run()
	}
	res := model.CISyncResult{Status: model.CISyncOK, Progress: r.p, Changed: r.changed}
	if err == nil {
		log.Debug().Int("requests", r.requests).Bool("caught_up", r.p.CaughtUp).Bool("active", r.p.Active).
			Bool("anonymous", r.anonymous).Msg("CI sync finished")
		return res
	}
	key := ciSyncErrorKey(err)
	res.Status, res.ErrorKey = model.CISyncError, &key
	var reserve *ciReserveError
	if errors.As(err, &reserve) {
		log.Warn().Int("rate_remaining", reserve.rate.Remaining).Time("rate_reset", reserve.rate.Reset.UTC()).
			Str("error_key", key).Msg("CI sync held back to keep the credential's rate-limit reserve")
		return res
	}
	res.Progress.CaughtUp = false
	if t.baseCtx.Err() == nil {
		log.Warn().Err(err).Str("error_key", key).Msg("CI sync failed")
	}
	return res
}

// ciSyncErrorKey maps a sync's error to the key it records.
func ciSyncErrorKey(err error) string {
	var ce *CredentialError
	switch {
	case errors.As(err, &ce):
		return ce.Key
	case errors.Is(err, vcs.ErrActionsForbidden):
		return model.SourceRepoErrActionsForbidden
	case errors.Is(err, vcs.ErrNotFound):
		return model.SourceRepoErrNotFound
	case errors.Is(err, vcs.ErrAuth):
		return model.SourceRepoErrAuthFailed
	case errors.Is(err, vcs.ErrRateLimited):
		return model.SourceRepoErrRateLimited
	default:
		return model.SourceRepoErrFetchFailed
	}
}

// ciRun is the state of one repository's sync: the request budget, the rate
// state and the progress to record.
type ciRun struct {
	t         *CISyncTask
	ctx       context.Context
	claim     *model.CISyncClaim
	token     string // "" sends requests without a credential
	anonymous bool
	total     int // the sync's whole request budget
	budget    int // requests left
	requests  int
	p         model.CISyncProgress
	changed   bool // a run, job or log change was written
	log       zerolog.Logger

	listUnchanged bool            // the list answered 304
	reserved      int             // requests the jobs step leaves to the logs step
	heldBack      bool            // a credential response fell below ciSyncTokenReserve
	reserveRate   github.RateInfo // that response's rate
}

func (r *ciRun) repoID() uuid.UUID { return r.claim.Repo.ID }

// run takes the steps of one sync in order, then reads what the repository
// still owes. It is caught up unless work that ends is left: a finished run
// owing its jobs or a pending log. A budget cut or unfinished runs, however
// many, never count, so a long queue cannot make the repository due at once
// sync after sync. A sync the credential reserve stopped with work left fails
// as rate limited, so it waits out its interval; one with none left is ok.
func (r *ciRun) run() error {
	if r.anonymous && r.t.gate.Closed(r.t.now()) {
		return fmt.Errorf("requests without a credential are paused until the rate limit resets: %w", vcs.ErrRateLimited)
	}
	for _, step := range []func() error{r.list, r.workflows, r.seed, r.belowFloor, r.reserveLogs, r.jobs, r.logs} {
		if err := step(); err != nil {
			return err
		}
	}
	backlog, err := r.t.store.Backlog(r.ctx, r.repoID(), r.t.now().UTC().Add(-ciSyncActiveWindow))
	if err != nil {
		return fmt.Errorf("reading the CI backlog: %w", err)
	}
	r.p.Active = backlog.Active
	r.p.CaughtUp = !backlog.JobsOwed && !backlog.LogsPending
	if r.heldBack && !r.p.CaughtUp {
		return &ciReserveError{rate: r.reserveRate}
	}
	return nil
}

// send reports whether the sync may send one more request: the budget, less
// what is reserved for the logs step, is not spent, and the sync is not
// stopped.
func (r *ciRun) send() bool { return r.budget > r.reserved && !r.stopped() }

// stopped reports whether this sync must send no further request: it is
// anonymous and the anonymous gate is closed, or the credential reserve was
// reached.
func (r *ciRun) stopped() bool { return r.heldBack || (r.anonymous && r.t.gate.Closed(r.t.now())) }

// spend counts one request, so the budget covers failed calls and 304s too.
func (r *ciRun) spend() {
	r.budget--
	r.requests++
}

// noteRate reads the quota a response reports. Without a credential, a quota
// below ciSyncAnonReserve closes the shared anonymous gate. With one, a quota
// below ciSyncTokenReserve stops this sync only; a 304 does not count, since
// GitHub does not charge a credential for it.
func (r *ciRun) noteRate(rate github.RateInfo, notModified bool) {
	switch {
	case !rate.Known:
	case r.anonymous:
		if rate.Remaining < ciSyncAnonReserve {
			r.t.gate.Block(rate.Reset)
		}
	case !notModified && rate.Remaining < ciSyncTokenReserve && !r.heldBack:
		r.heldBack, r.reserveRate = true, rate
	}
}

// noteError closes the anonymous gate for an hour when a request sent without
// a credential was rate limited.
func (r *ciRun) noteError(err error) {
	if r.anonymous && errors.Is(err, vcs.ErrRateLimited) {
		r.t.gate.Block(r.t.now().Add(ciSyncAnonBlock))
	}
}

// upsertRuns stores runs and notes whether any was inserted or changed.
func (r *ciRun) upsertRuns(runs []model.GitHubCIRun) error {
	if len(runs) == 0 {
		return nil
	}
	n, err := r.t.store.UpsertRuns(r.ctx, r.repoID(), runs)
	if err != nil {
		return fmt.Errorf("storing CI runs: %w", err)
	}
	if n > 0 {
		r.changed = true
	}
	return nil
}

// list reads the newest runs with the saved ETag. A 304 leaves the progress
// as it was. Otherwise the runs are upserted, and only then are the new ETag
// and the floor (the oldest listed run's creation, or none when the page
// covers every run) taken into the progress.
func (r *ciRun) list() error {
	if !r.send() {
		return nil
	}
	pg, err := r.t.client.ListRuns(r.ctx, r.claim.Repo.URL, r.token, "", r.p.RunsETag)
	r.spend()
	if err != nil {
		r.noteError(err)
		return err
	}
	r.noteRate(pg.Rate, pg.NotModified)
	if pg.NotModified {
		r.listUnchanged = true
		return nil
	}
	if err := r.upsertRuns(pg.Runs); err != nil {
		return err
	}
	r.p.RunsETag = pg.ETag
	r.p.ListFloorAt = nil
	if len(pg.Runs) >= github.ActionsPerPage {
		floor := pg.Runs[0].GitHubCreatedAt
		for _, run := range pg.Runs[1:] {
			if run.GitHubCreatedAt.Before(floor) {
				floor = run.GitHubCreatedAt
			}
		}
		floor = floor.UTC()
		r.p.ListFloorAt = &floor
	}
	return nil
}

// workflows reads which GitHub workflows are active, unless the list was
// unchanged or they were read less than ciSyncWorkflowsEvery ago. A listing
// longer than one page keeps the stored IDs; it still counts as a read, since
// reading it again would not make it shorter.
func (r *ciRun) workflows() error {
	if r.listUnchanged || !r.send() {
		return nil
	}
	now := r.t.now().UTC()
	if at := r.p.WorkflowsReadAt; at != nil && now.Sub(*at) < ciSyncWorkflowsEvery {
		return nil
	}
	wl, err := r.t.client.ListWorkflows(r.ctx, r.claim.Repo.URL, r.token)
	r.spend()
	if err != nil {
		r.noteError(err)
		return err
	}
	r.noteRate(wl.Rate, false)
	if wl.Complete {
		ids := make([]int64, 0, len(wl.ActiveIDs)) // non-nil: nil means never read
		r.p.ActiveWorkflowIDs = append(ids, wl.ActiveIDs...)
	}
	r.p.WorkflowsReadAt = &now
	return nil
}

// seed reads the default branch's newest runs when the default branch is
// known and was not seeded yet (or was renamed), so the gate knows workflows
// that last ran there before the newest page of runs.
func (r *ciRun) seed() error {
	branch := r.claim.Repo.DefaultBranch
	if branch == nil || *branch == "" || (r.p.SeededBranch != nil && *r.p.SeededBranch == *branch) {
		return nil
	}
	if !r.send() {
		return nil
	}
	pg, err := r.t.client.ListRuns(r.ctx, r.claim.Repo.URL, r.token, *branch, "")
	r.spend()
	if err != nil {
		r.noteError(err)
		return err
	}
	r.noteRate(pg.Rate, pg.NotModified)
	if err := r.upsertRuns(pg.Runs); err != nil {
		return err
	}
	seeded := *branch
	r.p.SeededBranch = &seeded
	return nil
}

// belowFloor reads alone the unfinished runs the list no longer covers, the
// least recently read first and none read alone in the last
// ciSyncBelowFloorEvery, so none stays running for good and a stuck one costs
// little. A 404 deletes the stored run.
func (r *ciRun) belowFloor() error {
	if r.p.ListFloorAt == nil {
		return nil
	}
	checkedBefore := r.t.now().UTC().Add(-ciSyncBelowFloorEvery)
	ids, err := r.t.store.ListUnfinishedBelowFloor(r.ctx, r.repoID(), *r.p.ListFloorAt, checkedBefore, ciSyncBelowFloorLimit)
	if err != nil {
		return fmt.Errorf("listing unfinished CI runs below the floor: %w", err)
	}
	for _, id := range ids {
		if !r.send() {
			return nil
		}
		run, rate, err := r.t.client.GetRun(r.ctx, r.claim.Repo.URL, r.token, id)
		r.spend()
		if errors.Is(err, vcs.ErrNotFound) {
			if err := r.deleteRun(id); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			r.noteError(err)
			return err
		}
		r.noteRate(rate, false)
		if err := r.upsertRuns([]model.GitHubCIRun{run}); err != nil {
			return err
		}
		if err := r.t.store.MarkChecked(r.ctx, r.repoID(), id); err != nil {
			return fmt.Errorf("marking CI run %d checked: %w", id, err)
		}
	}
	return nil
}

func (r *ciRun) deleteRun(runID int64) error {
	if err := r.t.store.DeleteRun(r.ctx, r.repoID(), runID); err != nil {
		return fmt.Errorf("deleting CI run %d: %w", runID, err)
	}
	r.changed = true
	return nil
}

// reserveLogs puts the logs that needed a credential back to pending, when
// the sync has one, and reserves a request for each log the logs step will
// fetch (at most ciSyncLogLimit), so the jobs step cannot take them all.
func (r *ciRun) reserveLogs() error {
	if r.anonymous {
		return nil
	}
	if err := r.t.store.ResetLogsForCredential(r.ctx, r.repoID()); err != nil {
		return fmt.Errorf("resetting CI logs that needed a credential: %w", err)
	}
	pending, err := r.t.store.ListLogTargets(r.ctx, r.repoID(), ciSyncLogLimit)
	if err != nil {
		return fmt.Errorf("listing pending CI logs: %w", err)
	}
	r.reserved = len(pending)
	return nil
}

// jobs reads the jobs of the runs that want them, in the store's order, while
// the budget less the logs' reserve lasts: at most ciSyncUnfinishedJobsLimit
// unfinished runs, the least recently read first, then finished runs.
func (r *ciRun) jobs() error {
	avail := r.budget - r.reserved
	if avail <= 0 {
		return nil
	}
	targets, err := r.t.store.ListJobsTargets(r.ctx, r.repoID(), min(ciSyncUnfinishedJobsLimit, avail), avail)
	if err != nil {
		return fmt.Errorf("listing CI runs whose jobs are owed: %w", err)
	}
	for _, target := range targets {
		if !r.send() {
			return nil
		}
		if err := r.readJobs(target); err != nil {
			return err
		}
	}
	return nil
}

// readJobs reads one run's jobs page by page. Every read stamps the run as
// read (ReplaceJobs, TouchJobs and UpsertJobs all do), which moves an
// unfinished run back in the rotation.
//   - A 304 on the first page stamps the stored jobs as read.
//   - A whole read replaces the stored jobs, and is final when the run has
//     finished. Its ETag is kept only when it took one page: page 1's ETag
//     says nothing of later pages, so a 304 on it must never stand for them
//     (a matrix run's later jobs finish while page 1 stays the same). A read
//     of several pages keeps none, and the next one asks for every page.
//   - A read the budget, the gate or the reserve cuts short stores the pages
//     it got and deletes nothing.
//   - A run with more pages than a whole budget less two can read stores the
//     pages it gets, at most that many, as final, so it cannot take every sync.
//   - A 404 deletes the stored run.
//
// A run no longer stored (pruned or deleted mid-sync) is skipped.
func (r *ciRun) readJobs(target model.CIJobsTarget) error {
	var (
		jobs     []model.GitHubCIJob
		etag     string
		pages    = 1
		maxPages = r.total - 2
	)
	for page := 1; ; page++ {
		if page > 1 && !r.send() {
			if pages > maxPages {
				return r.replaceJobs(target.RunID, jobs, "", true) // a partial read: no ETag covers it
			}
			return r.upsertJobs(target.RunID, jobs)
		}
		sendETag := ""
		if page == 1 {
			sendETag = target.ETag
		}
		pg, err := r.t.client.ListJobs(r.ctx, r.claim.Repo.URL, r.token, target.RunID, page, sendETag)
		r.spend()
		if errors.Is(err, vcs.ErrNotFound) {
			return r.deleteRun(target.RunID)
		}
		if err != nil {
			r.noteError(err)
			return err
		}
		r.noteRate(pg.Rate, pg.NotModified)
		if pg.NotModified && page == 1 {
			return r.touchJobs(target)
		}
		if page == 1 {
			etag = pg.ETag
			pages = max(1, (pg.Total+github.ActionsPerPage-1)/github.ActionsPerPage)
			if pages > maxPages {
				r.log.Warn().Int64("run_id", target.RunID).Int("job_count", pg.Total).
					Msg("CI run has more jobs than one sync can read; keeping the pages read as final")
			}
		}
		jobs = append(jobs, pg.Jobs...)
		if page > 1 {
			etag = "" // page 1's ETag does not cover this page
		}
		switch {
		case pages > maxPages && page >= maxPages:
			return r.replaceJobs(target.RunID, jobs, etag, true)
		case page >= pages || len(pg.Jobs) < github.ActionsPerPage:
			return r.replaceJobs(target.RunID, jobs, etag, target.Finished)
		}
	}
}

func (r *ciRun) replaceJobs(runID int64, jobs []model.GitHubCIJob, etag string, final bool) error {
	changed, err := r.t.store.ReplaceJobs(r.ctx, r.repoID(), runID, jobs, etag, final)
	switch {
	case errors.Is(err, model.ErrNotFound):
		return nil // the run was removed mid-sync
	case err != nil:
		return fmt.Errorf("replacing the jobs of CI run %d: %w", runID, err)
	}
	if changed {
		r.changed = true
	}
	return nil
}

// upsertJobs stores a partial read. The store does not say whether a job
// changed, so any job stored counts as a change.
func (r *ciRun) upsertJobs(runID int64, jobs []model.GitHubCIJob) error {
	if len(jobs) == 0 {
		return nil
	}
	if err := r.t.store.UpsertJobs(r.ctx, r.repoID(), runID, jobs); err != nil {
		return fmt.Errorf("storing jobs of CI run %d: %w", runID, err)
	}
	r.changed = true
	return nil
}

func (r *ciRun) touchJobs(target model.CIJobsTarget) error {
	err := r.t.store.TouchJobs(r.ctx, r.repoID(), target.RunID, target.Finished)
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return fmt.Errorf("stamping the jobs of CI run %d read: %w", target.RunID, err)
	}
	return nil
}

// logs fetches the excerpts of failed jobs' logs, the newest first, with the
// requests reserveLogs kept for them and whatever the jobs step left. Without
// a credential it fetches none and marks the pending ones (including those
// the jobs step just stored) as needing one.
func (r *ciRun) logs() error {
	if r.anonymous {
		if err := r.t.store.MarkLogsNeedCredential(r.ctx, r.repoID()); err != nil {
			return fmt.Errorf("marking CI logs as needing a credential: %w", err)
		}
		return nil
	}
	r.reserved = 0
	targets, err := r.t.store.ListLogTargets(r.ctx, r.repoID(), ciSyncLogLimit)
	if err != nil {
		return fmt.Errorf("listing pending CI logs: %w", err)
	}
	for _, target := range targets {
		if !r.send() {
			return nil
		}
		if err := r.fetchLog(target); err != nil {
			return err
		}
	}
	return nil
}

// fetchLog downloads one job's log and stores its outcome: the excerpt, gone
// for a 404 or 410, too_large past the size limit. A rate limit or an auth
// failure ends the sync. Any other failure is transient: it counts an
// attempt, and the last attempt gives the log up as gone. A download error's
// text may carry the storage host's signed URL, so it is never logged or
// returned.
func (r *ciRun) fetchLog(target model.CILogTarget) error {
	body, rate, err := r.t.client.JobLog(r.ctx, r.claim.Repo.URL, r.token, target.JobID)
	r.spend()
	if err != nil {
		switch {
		case errors.Is(err, vcs.ErrNotFound):
			return r.saveLog(target.JobID, model.CILogGone, nil, false)
		case errors.Is(err, github.ErrLogTooLarge):
			return r.saveLog(target.JobID, model.CILogTooLarge, nil, false)
		case errors.Is(err, vcs.ErrRateLimited):
			r.noteError(err)
			return fmt.Errorf("downloading the log of CI job %d: %w", target.JobID, vcs.ErrRateLimited)
		case errors.Is(err, vcs.ErrAuth):
			return fmt.Errorf("downloading the log of CI job %d: %w", target.JobID, vcs.ErrAuth)
		}
		return r.logAttemptFailed(target)
	}
	r.noteRate(rate, false)
	excerpt, truncated, err := github.LogExcerpt(body, failedStepWindows(target.Steps))
	body.Close()
	switch {
	case errors.Is(err, github.ErrLogTooLarge):
		return r.saveLog(target.JobID, model.CILogTooLarge, nil, false)
	case err != nil:
		return r.logAttemptFailed(target)
	}
	return r.saveLog(target.JobID, model.CILogStored, &excerpt, truncated)
}

// logAttemptFailed counts a failed download of a job's log and gives the log
// up as gone on the last attempt. A sync whose own context ended reports that
// instead, and counts nothing.
func (r *ciRun) logAttemptFailed(target model.CILogTarget) error {
	if err := r.ctx.Err(); err != nil {
		return fmt.Errorf("CI sync interrupted: %w", err)
	}
	attempts, err := r.t.store.NoteLogAttempt(r.ctx, r.repoID(), target.JobID)
	switch {
	case errors.Is(err, model.ErrNotFound):
		return nil // the job was removed mid-sync
	case err != nil:
		return fmt.Errorf("counting a log download of CI job %d: %w", target.JobID, err)
	}
	r.log.Warn().Int64("job_id", target.JobID).Int("attempts", attempts).Msg("downloading a CI job's log failed")
	if attempts >= ciSyncLogAttempts {
		return r.saveLog(target.JobID, model.CILogGone, nil, false)
	}
	return nil
}

func (r *ciRun) saveLog(jobID int64, state string, excerpt *string, truncated bool) error {
	err := r.t.store.SaveLog(r.ctx, r.repoID(), jobID, state, excerpt, truncated)
	switch {
	case errors.Is(err, model.ErrNotFound):
		return nil // the job was removed mid-sync
	case err != nil:
		return fmt.Errorf("saving the log of CI job %d: %w", jobID, err)
	}
	r.changed = true
	return nil
}

// failedStepWindows returns the time windows of the steps that failed or
// timed out and have both a start and an end.
func failedStepWindows(steps []model.GitHubCIStep) []github.StepWindow {
	var out []github.StepWindow
	for _, s := range steps {
		if s.Conclusion == nil || (*s.Conclusion != "failure" && *s.Conclusion != "timed_out") ||
			s.StartedAt == nil || s.CompletedAt == nil {
			continue
		}
		out = append(out, github.StepWindow{Start: *s.StartedAt, End: *s.CompletedAt})
	}
	return out
}
