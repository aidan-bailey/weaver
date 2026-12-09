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
)

// errIssueLeaseLost stops a sync whose lease another worker now holds. It is
// internal: the sync records nothing.
var errIssueLeaseLost = errors.New("issue sync lease lost")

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
	ListDriftedIssues(ctx context.Context, repoID uuid.UUID, limit int) ([]int, error)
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

// IssueSyncConfig configures IssueSyncTask.
type IssueSyncConfig struct {
	Interval, AnonInterval, Timeout time.Duration
	Concurrency                     int
}

// IssueSyncTask is the repository.issues periodic task: it keeps a read-only
// copy of every wanted GitHub repository's issues and comments. Like
// MirrorTask, Run never waits on a sync: syncs run in a pool of Concurrency
// goroutines, each under a database lease so that other worker replicas skip
// the repository.
type IssueSyncTask struct {
	store  issueSyncStore
	client issueClient
	creds  credentialResolver
	cfg    IssueSyncConfig
	logger zerolog.Logger
	now    func() time.Time

	slots   chan struct{}
	wg      sync.WaitGroup
	baseCtx context.Context
	cancel  context.CancelFunc

	mu               sync.Mutex
	anonBlockedUntil time.Time // anonymous requests wait until then; guarded by mu
}

// NewIssueSyncTask creates an IssueSyncTask. Call Shutdown when the worker stops.
func NewIssueSyncTask(store issueSyncStore, client issueClient, creds credentialResolver, cfg IssueSyncConfig, logger zerolog.Logger) *IssueSyncTask {
	if cfg.Concurrency < 1 {
		cfg.Concurrency = 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &IssueSyncTask{
		store: store, client: client, creds: creds, cfg: cfg, logger: logger, now: time.Now,
		slots:   make(chan struct{}, cfg.Concurrency),
		baseCtx: ctx, cancel: cancel,
	}
}

// Run removes the copy of deleted repositories, then claims due repositories
// for every free pool slot and starts their syncs. It returns without waiting
// for them; each pool goroutine goes on claiming due repositories (see start).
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

func (t *IssueSyncTask) claim(ctx context.Context) (*model.IssueSyncClaim, error) {
	now := t.now().UTC()
	return t.store.ClaimDue(ctx, now.Add(-t.cfg.Interval), now.Add(-t.cfg.AnonInterval), !t.anonGateClosed(), t.cfg.Timeout+time.Minute)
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
// is false when the lease was lost, which leaves nothing to record.
func (t *IssueSyncTask) syncOne(ctx context.Context, claim *model.IssueSyncClaim, log zerolog.Logger) (res model.IssueSyncResult, record bool) {
	r := &issueRun{t: t, ctx: ctx, claim: claim, p: claim.Progress, log: log}
	token, err := t.creds.Resolve(ctx, &claim.Repo)
	if err == nil {
		r.token, r.anonymous = token, token == ""
		r.p.Anonymous = r.anonymous
		r.budget = issueSyncRequestBudget
		if r.anonymous {
			r.budget = issueSyncAnonRequestBudget
		}
		err = r.run()
	}
	switch {
	case errors.Is(err, errIssueLeaseLost):
		return model.IssueSyncResult{}, false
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

// issueRun is the state of one repository's sync: the request budget left and
// the progress to save.
type issueRun struct {
	t         *IssueSyncTask
	ctx       context.Context
	claim     *model.IssueSyncClaim
	token     string // "" sends requests without a credential
	anonymous bool
	budget    int
	requests  int
	p         model.IssueSyncProgress
	log       zerolog.Logger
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

func (r *issueRun) run() error {
	if r.anonymous && r.t.anonGateClosed() {
		if err := r.save(); err != nil {
			return err
		}
		return vcs.ErrRateLimited
	}

	issuesDone, err := r.pageLoop("issues", r.listIssues, &r.p.IssuesCursor, &r.p.IssuesETag)
	if err != nil {
		return err
	}
	if issuesDone {
		commentsDone, err := r.pageLoop("comments", r.listComments, &r.p.CommentsCursor, &r.p.CommentsETag)
		if err != nil {
			return err
		}
		if commentsDone {
			if err := r.reconcile(); err != nil {
				return err
			}
			r.p.CaughtUp = true
		}
	}
	return r.save() // also when nothing moved, so Anonymous and CaughtUp are current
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

// gateClosed reports whether this sync is anonymous and must stop sending.
func (r *issueRun) gateClosed() bool { return r.anonymous && r.t.anonGateClosed() }

// spend counts one request, so the budget covers failed calls too.
func (r *issueRun) spend() {
	r.budget--
	r.requests++
}

// noteRate closes the anonymous gate when a response to a request sent
// without a token shows the quota nearly spent. Token requests never do.
func (r *issueRun) noteRate(rate github.RateInfo) {
	if r.anonymous && rate.Known && rate.Remaining < issueSyncAnonReserve {
		r.t.blockAnon(rate.Reset)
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
// budget or the anonymous gate stopped it. cursor and etag point into r.p, and
// progress is saved after every page.
//
// The listing is read by the updated-since timestamp. GitHub's since is
// inclusive and counts whole seconds, so each query starts one second before
// the cursor and a row updated in that second is never skipped. A full page
// whose newest row is later than the cursor moves the cursor; a full page
// that does not move it (a hundred rows share its second) is followed by
// page 2, 3, and so on at the same cursor.
//
// A loop that spends the whole budget paging by number (two requests or more)
// without the cursor ever moving cannot get past a block of rows sharing one
// timestamp. The sync fails visibly instead of resuming by page number, which
// would skip rows when the listing changes between syncs; progress already
// saved stays. name is the endpoint, for that error.
//
// The saved ETag always belongs to a first-page request made at the saved
// cursor, which is the request the next poll repeats.
func (r *issueRun) pageLoop(name string, list pageLister, cursor **time.Time, etag *string) (bool, error) {
	page := 1
	requests := 0
	moved := false
	for r.budget > 0 {
		if r.gateClosed() {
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
		r.noteRate(res.Rate)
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
	if requests >= 2 && !moved {
		return false, fmt.Errorf("%w: %s", errIssueSameSecondBlock, name)
	}
	return false, nil
}

// reconcile re-fetches the whole thread of issues whose stored comments differ
// in number from GitHub's count (a comment edited, deleted or missed), while
// the request budget lasts. A thread it cannot finish is left as it was, and a
// thread GitHub answers 404 or 410 for is marked checked and kept as stored.
func (r *issueRun) reconcile() error {
	numbers, err := r.t.store.ListDriftedIssues(r.ctx, r.claim.Repo.ID, issueSyncReconcileLimit)
	if err != nil {
		return fmt.Errorf("listing drifted issues: %w", err)
	}
	for _, number := range numbers {
		thread, complete, err := r.fetchThread(number)
		if errors.Is(err, vcs.ErrNotFound) || errors.Is(err, vcs.ErrIssuesDisabled) {
			// The issue is gone on GitHub (404, or 410 for a deleted issue,
			// which the client reports as ErrIssuesDisabled; issues disabled
			// for the whole repository already failed the issue poll): keep what is stored, stop asking
			// until the issue changes, and go on with the next one.
			r.log.Info().Int("issue_number", number).Msg("issue thread no longer exists on GitHub; keeping the stored comments")
			if err := r.t.store.MarkThreadSynced(r.ctx, r.claim.Repo.ID, number); err != nil {
				return fmt.Errorf("marking thread of issue %d checked: %w", number, err)
			}
			continue
		}
		if err != nil {
			return err
		}
		if !complete {
			return nil
		}
		if err := r.t.store.ReplaceThread(r.ctx, r.claim.Repo.ID, number, thread); err != nil {
			return fmt.Errorf("replacing thread of issue %d: %w", number, err)
		}
	}
	return nil
}

// fetchThread reads every page of an issue's comments. complete is false when
// the budget or the anonymous gate stopped it first.
func (r *issueRun) fetchThread(number int) (thread []model.GitHubIssueComment, complete bool, err error) {
	for page := 1; ; page++ {
		if r.budget <= 0 || r.gateClosed() {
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
		r.noteRate(pg.Rate)
		thread = append(thread, pg.Comments...)
		if pg.Rows != github.IssuesPerPage {
			return thread, true, nil
		}
	}
}
