package workers

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	"github.com/aidan-bailey/weaver/internal/vcs/github"
)

const (
	issueSyncRequestBudget     = 30
	issueSyncAnonRequestBudget = 10
	issueSyncAnonReserve       = 20
	issueSyncReconcileLimit    = 20
	issueSyncAnonBlock         = time.Hour // after an anonymous rate limit with no reset time
	// issueSyncTokenReserve is the part of a credential's quota a sync leaves
	// alone: an App installation's quota also serves metadata sync and every
	// other repository under it, and a personal token's serves its owner.
	issueSyncTokenReserve = 500
)

// errIssueLeaseLost stops a sync whose lease another worker now holds. It is
// internal: the sync records nothing.
var errIssueLeaseLost = errors.New("issue sync lease lost")

// issueReserveError ends a sync that stopped, with work left, to keep the
// credential's quota above issueSyncTokenReserve. It is a rate limit.
type issueReserveError struct {
	rate github.RateInfo
}

func (e *issueReserveError) Error() string {
	return fmt.Sprintf("issue sync held back to keep the credential's rate-limit reserve (%d requests left)", e.rate.Remaining)
}

func (e *issueReserveError) Unwrap() error { return vcs.ErrRateLimited }

// errIssueSameSecondBlock fails a sync that spent its request budget paging
// through rows that share the cursor's second, without ever moving the cursor.
var errIssueSameSecondBlock = errors.New("the sync could not get past a block of rows sharing the same timestamp within its request budget")

// issueSyncStore is the persistence IssueSyncTask needs
// (repository.GitHubIssueSyncRepository).
type issueSyncStore interface {
	ClaimDue(ctx context.Context, staleBefore, anonStaleBefore time.Time, allowAnonymous bool, lease time.Duration) (*model.IssueSyncClaim, error)
	SaveProgress(ctx context.Context, repoID, token uuid.UUID, p model.IssueSyncProgress) error
	RecordResult(ctx context.Context, repoID, token uuid.UUID, res model.IssueSyncResult) error
	UpsertIssues(ctx context.Context, repoID uuid.UUID, issues []model.GitHubIssue) error
	UpsertComments(ctx context.Context, repoID uuid.UUID, comments []model.GitHubIssueComment) (int, error)
	ListDriftedIssues(ctx context.Context, repoID uuid.UUID, limit int) ([]model.GitHubIssueDrift, error)
	ReplaceThread(ctx context.Context, repoID uuid.UUID, number int, comments []model.GitHubIssueComment) error
	MarkThreadSynced(ctx context.Context, repoID uuid.UUID, number int) error
	PruneDeleted(ctx context.Context) (int64, error)
}

// issueClient reads issues and comments from GitHub (*github.IssueClient).
type issueClient interface {
	ListIssues(ctx context.Context, repoURL, token string, q github.PageQuery) (github.IssuePage, error)
	ListRepoComments(ctx context.Context, repoURL, token string, q github.PageQuery) (github.CommentPage, error)
	ListIssueComments(ctx context.Context, repoURL, token string, number, page int) (github.CommentPage, error)
}

// issueSyncSettings tells the task, before every claim, whether issue sync is
// on and how old a repository's last attempt may be before it is due again
// (service.IssueSyncSettingsReader).
type issueSyncSettings interface {
	Effective(ctx context.Context) (model.IssueSyncSettings, error)
}

// IssueSyncConfig is what the environment fixes for the worker's lifetime. The
// switch and the intervals are not here: an administrator changes them at run
// time, so the task asks issueSyncSettings.
type IssueSyncConfig struct {
	Timeout     time.Duration
	Concurrency int
}

// IssueSyncTask is the repository.issues periodic task: it keeps a read-only
// copy of every wanted GitHub repository's issues and comments. Like
// MirrorTask, Run never waits on a sync: syncs run in a pool of Concurrency
// goroutines, each under a database lease so that other worker replicas skip
// the repository.
type IssueSyncTask struct {
	store    issueSyncStore
	client   issueClient
	creds    credentialResolver
	settings issueSyncSettings
	cfg      IssueSyncConfig
	logger   zerolog.Logger
	now      func() time.Time

	slots   chan struct{}
	wg      sync.WaitGroup
	baseCtx context.Context
	cancel  context.CancelFunc

	mu               sync.Mutex
	anonBlockedUntil time.Time // anonymous requests wait until then; guarded by mu
}

// NewIssueSyncTask creates an IssueSyncTask. Call Shutdown when the worker stops.
func NewIssueSyncTask(store issueSyncStore, client issueClient, creds credentialResolver, settings issueSyncSettings, cfg IssueSyncConfig, logger zerolog.Logger) *IssueSyncTask {
	if cfg.Concurrency < 1 {
		cfg.Concurrency = 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &IssueSyncTask{
		store: store, client: client, creds: creds, settings: settings, cfg: cfg, logger: logger, now: time.Now,
		slots:   make(chan struct{}, cfg.Concurrency),
		baseCtx: ctx, cancel: cancel,
	}
}

// Run removes the copy of deleted repositories, then claims due repositories
// for every free pool slot and starts their syncs. It returns without waiting
// for them; each pool goroutine goes on claiming due repositories (see start).
// With issue sync switched off it still prunes, and claims nothing.
func (t *IssueSyncTask) Run(ctx context.Context) error {
	if t.baseCtx.Err() != nil {
		return nil // shut down
	}
	var errs []error
	if n, err := t.store.PruneDeleted(ctx); err != nil {
		errs = append(errs, fmt.Errorf("pruning deleted repositories' issues: %w", err))
	} else if n > 0 {
		t.logger.Info().Int64("issues_removed", n).Msg("removed the issues of deleted repositories")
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
				errs = append(errs, fmt.Errorf("claiming due issue sync: %w", err))
			}
			break
		}
		t.start(claim)
	}
	return errors.Join(errs...)
}

// Shutdown cancels in-flight syncs and waits for them. A cancelled sync
// records nothing; its lease expires and a later run retries it.
func (t *IssueSyncTask) Shutdown() {
	t.cancel()
	t.wait()
}

func (t *IssueSyncTask) wait() { t.wg.Wait() }

// claim reads the settings, so a change applies to the very next claim: sync
// switched off claims nothing (nil, nil), and a sync under way is left to finish.
func (t *IssueSyncTask) claim(ctx context.Context) (*model.IssueSyncClaim, error) {
	settings, err := t.settings.Effective(ctx)
	if err != nil {
		return nil, fmt.Errorf("reading issue sync settings: %w", err)
	}
	if !settings.Enabled {
		return nil, nil
	}
	now := t.now().UTC()
	return t.store.ClaimDue(ctx, now.Add(-settings.Interval), now.Add(-settings.AnonInterval), !t.anonGateClosed(), t.cfg.Timeout+time.Minute)
}

// start runs claim's sync in a pool goroutine that holds one slot. When the
// sync finishes, the goroutine claims the next due repository itself and
// keeps the slot until nothing is due, so a backlog drains at pool speed
// instead of one claim per slot per tick.
func (t *IssueSyncTask) start(claim *model.IssueSyncClaim) {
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
func (t *IssueSyncTask) claimNext() *model.IssueSyncClaim {
	if t.baseCtx.Err() != nil {
		return nil
	}
	claim, err := t.claim(t.baseCtx)
	if err != nil {
		if t.baseCtx.Err() == nil {
			t.logger.Error().Err(err).Msg("claiming next due issue sync failed")
		}
		return nil
	}
	return claim
}

// anonGateClosed reports whether anonymous requests must wait.
func (t *IssueSyncTask) anonGateClosed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.now().Before(t.anonBlockedUntil)
}

// blockAnon closes the anonymous gate until at least until.
func (t *IssueSyncTask) blockAnon(until time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if until.After(t.anonBlockedUntil) {
		t.anonBlockedUntil = until
	}
}

func (t *IssueSyncTask) sync(claim *model.IssueSyncClaim) {
	repo := &claim.Repo
	log := t.logger.With().Str("repository_id", repo.ID.String()).Logger()
	ctx, cancel := context.WithTimeout(t.baseCtx, t.cfg.Timeout)
	defer cancel()

	res, record := t.syncOne(ctx, claim, log)
	if t.baseCtx.Err() != nil {
		log.Info().Msg("issue sync cancelled by shutdown; its lease will expire")
		return
	}
	if !record {
		log.Info().Msg("issue sync stopped: the lease was lost or the repository was removed")
		return
	}
	err := t.store.RecordResult(t.baseCtx, repo.ID, claim.Token, res)
	switch {
	case errors.Is(err, model.ErrNotFound):
		log.Info().Msg("issue sync result dropped: the lease was lost or the repository was removed")
	case err != nil:
		log.Error().Err(err).Msg("recording issue sync result failed")
	}
}

// syncOne runs one repository's sync and returns the result to record. record
// is false when the lease was lost or the task is shutting down, which leaves
// nothing to record.
func (t *IssueSyncTask) syncOne(ctx context.Context, claim *model.IssueSyncClaim, log zerolog.Logger) (res model.IssueSyncResult, record bool) {
	r := &issueRun{t: t, ctx: ctx, claim: claim, p: claim.Progress, log: log}
	token, err := t.creds.Resolve(ctx, &claim.Repo)
	if err == nil {
		r.token, r.anonymous = token, token == ""
		r.p.Anonymous = r.anonymous
		r.total = issueSyncRequestBudget
		if r.anonymous {
			r.total = issueSyncAnonRequestBudget
		}
		r.budget = r.total
		err = r.run()
	}
	var reserve *issueReserveError
	switch {
	case errors.Is(err, errIssueLeaseLost):
		return model.IssueSyncResult{}, false
	case err != nil && t.baseCtx.Err() != nil:
		return model.IssueSyncResult{}, false // shut down; sync logs it
	case errors.As(err, &reserve):
		key := issueSyncErrorKey(err)
		log.Warn().Int("rate_remaining", reserve.rate.Remaining).Time("rate_reset", reserve.rate.Reset.UTC()).
			Str("error_key", key).Msg("issue sync held back to keep the credential's rate-limit reserve")
		return model.IssueSyncResult{Status: model.IssueSyncError, ErrorKey: &key}, true
	case err != nil:
		key := issueSyncErrorKey(err)
		log.Warn().Err(err).Str("error_key", key).Msg("issue sync failed")
		return model.IssueSyncResult{Status: model.IssueSyncError, ErrorKey: &key}, true
	}
	log.Debug().Int("requests", r.requests).Bool("caught_up", r.p.CaughtUp).Bool("anonymous", r.anonymous).Msg("issue sync finished")
	return model.IssueSyncResult{Status: model.IssueSyncOK}, true
}

func issueSyncErrorKey(err error) string {
	var ce *CredentialError
	switch {
	case errors.As(err, &ce):
		return ce.Key
	case errors.Is(err, vcs.ErrNotFound):
		return model.SourceRepoErrNotFound
	case errors.Is(err, vcs.ErrIssuesForbidden):
		return model.SourceRepoErrIssuesForbidden
	case errors.Is(err, vcs.ErrIssuesDisabled):
		return model.SourceRepoErrIssuesDisabled
	case errors.Is(err, vcs.ErrAuth):
		return model.SourceRepoErrAuthFailed
	case errors.Is(err, vcs.ErrRateLimited):
		return model.SourceRepoErrRateLimited
	default:
		return model.SourceRepoErrFetchFailed
	}
}

// issueRun is the state of one repository's sync: the request budget, the
// credential reserve and the progress to save.
type issueRun struct {
	t         *IssueSyncTask
	ctx       context.Context
	claim     *model.IssueSyncClaim
	token     string // "" sends requests without a credential
	anonymous bool
	total     int // the run's whole request budget
	budget    int // requests left
	requests  int
	p         model.IssueSyncProgress
	log       zerolog.Logger

	heldBack    bool            // a token response fell below issueSyncTokenReserve
	reserveRate github.RateInfo // that response's rate
}

// pageResult is what the page loop reads from one list response. store writes
// the page's rows and runs only for a response that is not NotModified.
type pageResult struct {
	Rows        int
	MaxUpdated  time.Time
	ETag        string
	NotModified bool
	Rate        github.RateInfo
	store       func(ctx context.Context) error
}

type pageLister func(ctx context.Context, q github.PageQuery) (pageResult, error)

// run polls issues, then comments, then reconciles threads. CaughtUp is set
// and saved as soon as both polls reach their end, before the reconcile, so a
// failed reconcile leaves it set. A sync the credential reserve stopped with
// work left fails as rate limited; one that had finished anyway is ok.
func (r *issueRun) run() error {
	if r.anonymous && r.t.anonGateClosed() {
		if err := r.save(); err != nil {
			return err
		}
		return fmt.Errorf("requests without a credential are paused until the rate limit resets: %w", vcs.ErrRateLimited)
	}

	done, err := r.pageLoop("issues", r.listIssues, &r.p.IssuesCursor, &r.p.IssuesETag)
	if err != nil {
		return err
	}
	if done {
		if done, err = r.pageLoop("comments", r.listComments, &r.p.CommentsCursor, &r.p.CommentsETag); err != nil {
			return err
		}
	}
	if done {
		r.p.CaughtUp = true
	}
	// Saved also when nothing moved, so Anonymous and CaughtUp are current.
	if err := r.save(); err != nil {
		return err
	}
	if done {
		if done, err = r.reconcile(); err != nil {
			return err
		}
	}
	if r.heldBack && !done {
		return &issueReserveError{rate: r.reserveRate}
	}
	return nil
}

// save stores the progress. It returns errIssueLeaseLost when the lease is gone.
func (r *issueRun) save() error {
	err := r.t.store.SaveProgress(r.ctx, r.claim.Repo.ID, r.claim.Token, r.p)
	switch {
	case errors.Is(err, model.ErrNotFound):
		return errIssueLeaseLost
	case err != nil:
		return fmt.Errorf("saving issue sync progress: %w", err)
	}
	return nil
}

// stopped reports whether this sync must send no further request: it is
// anonymous and the anonymous gate is closed, or the credential reserve was
// reached.
func (r *issueRun) stopped() bool { return r.heldBack || (r.anonymous && r.t.anonGateClosed()) }

// spend counts one request, so the budget covers failed calls too.
func (r *issueRun) spend() {
	r.budget--
	r.requests++
}

// noteRate reads the quota a response reports. Without a token, a quota below
// issueSyncAnonReserve closes the anonymous gate for every sync. With a token,
// a quota below issueSyncTokenReserve stops this sync only; a NotModified
// response does not count, since GitHub does not charge for it. A token
// response never touches the anonymous gate.
func (r *issueRun) noteRate(rate github.RateInfo, notModified bool) {
	switch {
	case !rate.Known:
	case r.anonymous:
		if rate.Remaining < issueSyncAnonReserve {
			r.t.blockAnon(rate.Reset)
		}
	case !notModified && rate.Remaining < issueSyncTokenReserve && !r.heldBack:
		r.heldBack, r.reserveRate = true, rate
	}
}

// noteError closes the anonymous gate for an hour when a request sent without
// a token was rate limited.
func (r *issueRun) noteError(err error) {
	if r.anonymous && errors.Is(err, vcs.ErrRateLimited) {
		r.t.blockAnon(r.t.now().Add(issueSyncAnonBlock))
	}
}

func (r *issueRun) listIssues(ctx context.Context, q github.PageQuery) (pageResult, error) {
	pg, err := r.t.client.ListIssues(ctx, r.claim.Repo.URL, r.token, q)
	if err != nil {
		return pageResult{}, err
	}
	return pageResult{
		Rows: pg.Rows, MaxUpdated: pg.MaxUpdated, ETag: pg.ETag, NotModified: pg.NotModified, Rate: pg.Rate,
		store: func(ctx context.Context) error {
			if len(pg.Issues) == 0 {
				return nil
			}
			return r.t.store.UpsertIssues(ctx, r.claim.Repo.ID, pg.Issues)
		},
	}, nil
}

func (r *issueRun) listComments(ctx context.Context, q github.PageQuery) (pageResult, error) {
	pg, err := r.t.client.ListRepoComments(ctx, r.claim.Repo.URL, r.token, q)
	if err != nil {
		return pageResult{}, err
	}
	return pageResult{
		Rows: pg.Rows, MaxUpdated: pg.MaxUpdated, ETag: pg.ETag, NotModified: pg.NotModified, Rate: pg.Rate,
		store: func(ctx context.Context) error {
			if len(pg.Comments) == 0 {
				return nil
			}
			_, err := r.t.store.UpsertComments(ctx, r.claim.Repo.ID, pg.Comments)
			return err
		},
	}, nil
}

// pageLoop copies one listing (issues or comments), oldest update first, from
// *cursor on, and reports whether it reached the end of the listing before the
// budget, the anonymous gate or the credential reserve stopped it. cursor and
// etag point into r.p, and progress is saved after every page.
//
// The listing is read by the updated-since timestamp. GitHub's since is
// inclusive and counts whole seconds, so each query starts one second before
// the cursor and a row updated in that second is never skipped. A full page
// whose newest row is later than the cursor moves the cursor; a full page
// that does not move it (a hundred rows share its second) is followed by
// page 2, 3, and so on at the same cursor.
//
// A loop that spends the budget without the cursor ever moving, after at
// least the run's whole budget less two requests (what is left when each
// earlier poll took one), cannot get past a block of rows sharing one
// timestamp. The sync fails visibly instead of resuming by page number, which
// would skip rows when the listing changes between syncs; progress already
// saved stays. A loop that started with less budget is only unfinished: a
// later sync gives it more. name is the endpoint, for that error.
//
// The saved ETag always belongs to a first-page request made at the saved
// cursor, which is the request the next poll repeats.
func (r *issueRun) pageLoop(name string, list pageLister, cursor **time.Time, etag *string) (bool, error) {
	page := 1
	requests := 0
	moved := false
	for r.budget > 0 {
		if r.stopped() {
			return false, nil
		}
		if err := r.ctx.Err(); err != nil {
			return false, fmt.Errorf("issue sync interrupted: %w", err)
		}
		q := github.PageQuery{Page: page}
		if *cursor != nil {
			q.Since = (*cursor).Add(-time.Second)
		}
		if page == 1 {
			q.ETag = *etag
		}
		res, err := list(r.ctx, q)
		r.spend()
		requests++
		if err != nil {
			r.noteError(err)
			return false, err
		}
		r.noteRate(res.Rate, res.NotModified)
		if res.NotModified {
			return true, nil
		}
		if page == 1 {
			*etag = "" // a 200 means the saved ETag is spent
		}
		if err := res.store(r.ctx); err != nil {
			return false, fmt.Errorf("storing page %d: %w", page, err)
		}

		advanced := !res.MaxUpdated.IsZero() && (*cursor == nil || res.MaxUpdated.After(**cursor))
		full := res.Rows == github.IssuesPerPage
		moveCursor := func() {
			c := res.MaxUpdated.UTC()
			*cursor = &c
			moved = true
		}
		switch {
		case !full:
			if advanced {
				moveCursor()
			} else if page == 1 {
				*etag = res.ETag
			}
			if err := r.save(); err != nil {
				return false, err
			}
			return true, nil
		case advanced:
			moveCursor()
			page = 1
		default:
			page++
		}
		if err := r.save(); err != nil {
			return false, err
		}
	}
	if !moved && !r.heldBack && requests >= r.total-2 {
		return false, fmt.Errorf("%w: %s", errIssueSameSecondBlock, name)
	}
	return false, nil
}

// reconcile re-fetches the whole thread of issues whose stored comments differ
// in number from GitHub's count (a comment edited, deleted or missed), while
// the request budget lasts, and reports whether it handled every one of them.
//   - A thread longer than one sync can ever read (more pages than the whole
//     budget less the two polls) is marked checked and kept as stored, so it
//     cannot take every sync's budget until the issue changes.
//   - A thread longer than the budget left is skipped; it comes first next time.
//   - A thread it cannot finish (GitHub's count was low, or the gate or the
//     reserve stopped it) is left as it was.
//   - A thread GitHub answers 404 or 410 for is marked checked and kept.
func (r *issueRun) reconcile() (bool, error) {
	drifted, err := r.t.store.ListDriftedIssues(r.ctx, r.claim.Repo.ID, issueSyncReconcileLimit)
	if err != nil {
		return false, fmt.Errorf("listing drifted issues: %w", err)
	}
	all := true
	for _, d := range drifted {
		if r.budget <= 0 || r.stopped() {
			return false, nil
		}
		pages := max(1, (d.CommentCount+github.IssuesPerPage-1)/github.IssuesPerPage)
		if pages > r.total-2 {
			r.log.Warn().Int("issue_number", d.Number).Int("comment_count", d.CommentCount).
				Msg("issue thread is too long to read within one sync; keeping the stored comments")
			if err := r.t.store.MarkThreadSynced(r.ctx, r.claim.Repo.ID, d.Number); err != nil {
				return false, fmt.Errorf("marking thread of issue %d checked: %w", d.Number, err)
			}
			continue
		}
		if pages > r.budget {
			all = false
			continue
		}
		thread, complete, err := r.fetchThread(d.Number)
		if errors.Is(err, vcs.ErrNotFound) || errors.Is(err, vcs.ErrIssuesDisabled) {
			// The issue is gone on GitHub (404, or 410 for a deleted issue,
			// which the client reports as ErrIssuesDisabled; issues disabled
			// for the whole repository already failed the issue poll): keep
			// what is stored, stop asking until the issue changes, and go on
			// with the next one.
			r.log.Info().Int("issue_number", d.Number).Msg("issue thread no longer exists on GitHub; keeping the stored comments")
			if err := r.t.store.MarkThreadSynced(r.ctx, r.claim.Repo.ID, d.Number); err != nil {
				return false, fmt.Errorf("marking thread of issue %d checked: %w", d.Number, err)
			}
			continue
		}
		if err != nil {
			return false, err
		}
		if !complete {
			all = false
			continue
		}
		if err := r.t.store.ReplaceThread(r.ctx, r.claim.Repo.ID, d.Number, thread); err != nil {
			return false, fmt.Errorf("replacing thread of issue %d: %w", d.Number, err)
		}
	}
	return all, nil
}

// fetchThread reads every page of an issue's comments. complete is false when
// the budget, the anonymous gate or the credential reserve stopped it first.
func (r *issueRun) fetchThread(number int) (thread []model.GitHubIssueComment, complete bool, err error) {
	for page := 1; ; page++ {
		if r.budget <= 0 || r.stopped() {
			return nil, false, nil
		}
		if err := r.ctx.Err(); err != nil {
			return nil, false, fmt.Errorf("issue sync interrupted: %w", err)
		}
		pg, err := r.t.client.ListIssueComments(r.ctx, r.claim.Repo.URL, r.token, number, page)
		r.spend()
		if err != nil {
			r.noteError(err)
			return nil, false, err
		}
		r.noteRate(pg.Rate, false)
		thread = append(thread, pg.Comments...)
		if pg.Rows != github.IssuesPerPage {
			return thread, true, nil
		}
	}
}
