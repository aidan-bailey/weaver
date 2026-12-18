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
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/vcs"
	"github.com/aidan-bailey/weaver/internal/vcs/github"
)

const (
	pullSyncRequestBudget = 30 // requests one repository's sync may send
	// pullSyncTokenReserve is the part of a credential's quota a sync leaves
	// alone, as CI sync does: an installation's quota also serves metadata
	// sync, issue sync, CI sync and every other repository under it.
	pullSyncTokenReserve = 500
	// pullSyncFeedPerPage is the change feed's page size; the feed reads page
	// 1 only, the most recently updated pull requests.
	pullSyncFeedPerPage = 100
	// pullSyncErrForbidden is the key of a credential that lacks the pull
	// request permission.
	pullSyncErrForbidden = "pull_request_github_forbidden"
)

// errPullSessionSpent answers a request a spent session would have sent. It
// is a rate limit: the next sync has a budget again.
var errPullSessionSpent = fmt.Errorf("the pull request sync's request budget is spent: %w", vcs.ErrRateLimited)

// pullSyncStore is the persistence PullSyncTask needs
// (repository.GitHubPullSyncRepository).
type pullSyncStore interface {
	ClaimDue(ctx context.Context, staleBefore, closedSince time.Time, lease time.Duration) (*model.PullSyncClaim, error)
	RecordResult(ctx context.Context, repoID, token uuid.UUID, res model.PullSyncResult) error
}

// pullsClient is GitHub's pull request endpoints (*github.PullsClient).
type pullsClient interface {
	List(ctx context.Context, repoURL, token string, q github.PullListQuery) (github.PullPage, error)
	Get(ctx context.Context, repoURL, token string, number int) (model.GitHubPull, github.RateInfo, error)
	Create(ctx context.Context, repoURL, token string, in github.PullCreate) (model.GitHubPull, github.RateInfo, error)
	Patch(ctx context.Context, repoURL, token string, number int, in model.GitHubPullPatch) (model.GitHubPull, github.RateInfo, error)
}

// pullSyncer holds the sync's rules (*service.PullRequestGitHubService).
type pullSyncer interface {
	SyncRepository(ctx context.Context, repo *model.SourceRepo, gh service.PullRequestGitHubSession, etag string) (string, error)
	CredentialFailed(ctx context.Context, repo *model.SourceRepo, key string) error
}

// PullSyncConfig is what the environment fixes for the worker's lifetime
// (config.PullSync): Interval is the age of a repository's last attempt
// before it is synced again.
type PullSyncConfig struct {
	Interval    time.Duration
	Timeout     time.Duration
	Concurrency int
}

// PullSyncTask is the repository.pulls periodic task: for every GitHub
// repository with a pull request to watch, it gets the open pull requests'
// branches and GitHub pull requests made and reads GitHub's state back, through
// the service's SyncRepository. Like CISyncTask, Run never waits on a sync:
// syncs run in a pool of Concurrency goroutines, each under a database lease
// so that other worker replicas skip the repository.
type PullSyncTask struct {
	store  pullSyncStore
	client pullsClient
	creds  credentialResolver
	syncer pullSyncer
	cfg    PullSyncConfig
	logger zerolog.Logger
	now    func() time.Time

	slots   chan struct{}
	wg      sync.WaitGroup
	baseCtx context.Context
	cancel  context.CancelFunc
}

// NewPullSyncTask creates a PullSyncTask. Call Shutdown when the worker stops.
func NewPullSyncTask(store pullSyncStore, client pullsClient, creds credentialResolver, syncer pullSyncer, cfg PullSyncConfig, logger zerolog.Logger) *PullSyncTask {
	if cfg.Concurrency < 1 {
		cfg.Concurrency = 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &PullSyncTask{
		store: store, client: client, creds: creds, syncer: syncer, cfg: cfg, logger: logger, now: time.Now,
		slots:   make(chan struct{}, cfg.Concurrency),
		baseCtx: ctx, cancel: cancel,
	}
}

// Run claims due repositories for every free pool slot and starts their
// syncs. It returns without waiting for them; each pool goroutine goes on
// claiming due repositories (see start).
func (t *PullSyncTask) Run(ctx context.Context) error {
	for ctx.Err() == nil && t.baseCtx.Err() == nil {
		select {
		case t.slots <- struct{}{}:
		default:
			return nil // pool full
		}
		claim, err := t.claim(ctx)
		if err != nil || claim == nil {
			<-t.slots
			if err != nil {
				return fmt.Errorf("claiming due pull request sync: %w", err)
			}
			return nil
		}
		t.start(claim)
	}
	return nil
}

// Shutdown cancels in-flight syncs and waits for them. A cancelled sync
// records nothing; its lease expires and a later run retries it.
func (t *PullSyncTask) Shutdown() {
	t.cancel()
	t.wait()
}

func (t *PullSyncTask) wait() { t.wg.Wait() }

// claim leases the most overdue repository: one last attempted an interval
// ago, or asked for since, with an open pull request or one closed within
// model.PullSyncClosedWindow. The lease outlasts the sync's own timeout by a
// minute, so a sync's unguarded writes end before another worker can claim
// the repository.
func (t *PullSyncTask) claim(ctx context.Context) (*model.PullSyncClaim, error) {
	now := t.now().UTC()
	return t.store.ClaimDue(ctx, now.Add(-t.cfg.Interval), now.Add(-model.PullSyncClosedWindow), t.cfg.Timeout+time.Minute)
}

// start runs claim's sync in a pool goroutine that holds one slot. When the
// sync finishes, the goroutine claims the next due repository itself and
// keeps the slot until nothing is due.
func (t *PullSyncTask) start(claim *model.PullSyncClaim) {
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
func (t *PullSyncTask) claimNext() *model.PullSyncClaim {
	if t.baseCtx.Err() != nil {
		return nil
	}
	claim, err := t.claim(t.baseCtx)
	if err != nil {
		if t.baseCtx.Err() == nil {
			t.logger.Error().Err(err).Msg("claiming next due pull request sync failed")
		}
		return nil
	}
	return claim
}

// sync runs one repository's sync under its timeout and records the result
// with the task's own context, so a sync that hit its timeout still records.
// Only the record carries the lease token: a lost lease drops the result.
func (t *PullSyncTask) sync(claim *model.PullSyncClaim) {
	repo := &claim.Repo
	log := t.logger.With().Str("repository_id", repo.ID.String()).Logger()
	ctx, cancel := context.WithTimeout(t.baseCtx, t.cfg.Timeout)
	defer cancel()

	res := t.syncOne(ctx, claim, log)
	if t.baseCtx.Err() != nil {
		log.Info().Msg("pull request sync cancelled by shutdown; its lease will expire")
		return
	}
	err := t.store.RecordResult(t.baseCtx, repo.ID, claim.Token, res)
	switch {
	case errors.Is(err, model.ErrNotFound):
		log.Info().Msg("pull request sync result dropped: the lease was lost or the repository was removed")
	case err != nil:
		log.Error().Err(err).Msg("recording pull request sync result failed")
	}
}

// pullSyncShownCredentialKeys are the credential failures a person must cure
// (the App installation removed or suspended, a token that no longer
// decrypts): they are stored on the pull requests waiting for GitHub, as a
// missing credential is. One time may cure (a rate limit) is not.
var pullSyncShownCredentialKeys = map[string]bool{
	model.SourceRepoErrAppUnavailable: true,
	model.SourceRepoErrAuthFailed:     true,
}

// syncOne runs one repository's sync and returns the result to record. A
// repository without a credential sends nothing to GitHub: its pull requests
// store why they are not there, and the sync is ok. A credential that cannot
// be resolved fails with its key, and keeps the claim's ETag; a key a person
// must cure is stored on the pull requests too.
func (t *PullSyncTask) syncOne(ctx context.Context, claim *model.PullSyncClaim, log zerolog.Logger) model.PullSyncResult {
	repo := &claim.Repo
	etag := claim.ETag
	token, err := t.creds.Resolve(ctx, repo)
	var credErr *CredentialError
	switch {
	case errors.As(err, &credErr) && pullSyncShownCredentialKeys[credErr.Key]:
		if serr := t.syncer.CredentialFailed(ctx, repo, credErr.Key); serr != nil {
			err = errors.Join(err, fmt.Errorf("storing the credential failure: %w", serr))
		}
	case err != nil:
	case token == "":
		if err = t.syncer.CredentialFailed(ctx, repo, model.SendErrNoCredential); err != nil {
			err = fmt.Errorf("storing the missing credential: %w", err)
		}
	default:
		gh := newPullSession(t.client, repo, token)
		etag, err = t.syncer.SyncRepository(ctx, repo, gh, claim.ETag)
		log.Debug().Int("requests", gh.requests).Bool("spent", gh.Spent()).Msg("pull request sync sent its requests")
	}
	if err == nil {
		return model.PullSyncResult{Status: model.PullSyncOK, ETag: etag}
	}
	key := pullSyncErrorKey(err)
	if t.baseCtx.Err() == nil {
		log.Warn().Err(err).Str("error_key", key).Msg("pull request sync failed")
	}
	return model.PullSyncResult{Status: model.PullSyncError, ErrorKey: &key, ETag: etag}
}

// pullSyncErrorKey maps a sync's error to the key it records.
func pullSyncErrorKey(err error) string {
	var ce *CredentialError
	switch {
	case errors.As(err, &ce):
		return ce.Key
	case errors.Is(err, vcs.ErrPullsForbidden):
		return pullSyncErrForbidden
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

// pullSession is service.PullRequestGitHubSession for one repository's sync:
// the client with the resolved token, a request budget of
// pullSyncRequestBudget, and the credential's reserve. Once spent it sends
// nothing more and answers errPullSessionSpent. It is used by one sync only.
type pullSession struct {
	client   pullsClient
	repoURL  string
	token    string
	requests int  // requests sent
	heldBack bool // a response fell below pullSyncTokenReserve
}

func newPullSession(client pullsClient, repo *model.SourceRepo, token string) *pullSession {
	return &pullSession{client: client, repoURL: repo.URL, token: token}
}

// Spent reports whether the session sends no further request: the budget is
// used up, or a response reported the credential's quota below the reserve.
func (s *pullSession) Spent() bool { return s.requests >= pullSyncRequestBudget || s.heldBack }

// spend counts one request about to be sent, or answers errPullSessionSpent.
// A failed request counts too.
func (s *pullSession) spend() error {
	if s.Spent() {
		return errPullSessionSpent
	}
	s.requests++
	return nil
}

// noteRate reads the quota a response reports. A 304 does not count, since
// GitHub does not charge a credential for it.
func (s *pullSession) noteRate(rate github.RateInfo, notModified bool) {
	if rate.Known && !notModified && rate.Remaining < pullSyncTokenReserve {
		s.heldBack = true
	}
}

// ListOpenByHead lists the open pull requests from branch, a branch of the
// repository itself, into base.
func (s *pullSession) ListOpenByHead(ctx context.Context, branch, base string) ([]model.GitHubPull, error) {
	owner, ok := vcs.GitHubOwner(s.repoURL)
	if !ok {
		return nil, fmt.Errorf("naming the owner of %s: %w", s.repoURL, vcs.ErrInvalidURL)
	}
	if err := s.spend(); err != nil {
		return nil, err
	}
	pg, err := s.client.List(ctx, s.repoURL, s.token, github.PullListQuery{Head: owner + ":" + branch, Base: base, State: "open"})
	s.noteRate(pg.Rate, pg.NotModified) // a failure carries its rate too
	if err != nil {
		return nil, fmt.Errorf("listing the open pull requests of %s: %w", branch, err)
	}
	return pg.Pulls, nil
}

// ListUpdated reads the change feed: page 1 only of every pull request, the
// most recently updated first, sent with etag. The ETag it answers is that one
// page's, which is the whole read, so it may be kept.
func (s *pullSession) ListUpdated(ctx context.Context, etag string) ([]model.GitHubPull, string, bool, error) {
	if err := s.spend(); err != nil {
		return nil, "", false, err
	}
	pg, err := s.client.List(ctx, s.repoURL, s.token, github.PullListQuery{
		State: "all", UpdatedDesc: true, PerPage: pullSyncFeedPerPage, ETag: etag,
	})
	s.noteRate(pg.Rate, pg.NotModified) // a failure carries its rate too
	if err != nil {
		return nil, "", false, fmt.Errorf("listing the recently updated pull requests: %w", err)
	}
	return pg.Pulls, pg.ETag, pg.NotModified, nil
}

// Get reads one pull request.
func (s *pullSession) Get(ctx context.Context, number int) (model.GitHubPull, error) {
	if err := s.spend(); err != nil {
		return model.GitHubPull{}, err
	}
	pull, rate, err := s.client.Get(ctx, s.repoURL, s.token, number)
	s.noteRate(rate, false)
	if err != nil {
		return model.GitHubPull{}, fmt.Errorf("reading pull request #%d: %w", number, err)
	}
	return pull, nil
}

// Create opens a pull request from head, a branch of the repository, into
// base.
func (s *pullSession) Create(ctx context.Context, title, head, base, body string) (model.GitHubPull, error) {
	if err := s.spend(); err != nil {
		return model.GitHubPull{}, err
	}
	pull, rate, err := s.client.Create(ctx, s.repoURL, s.token, github.PullCreate{Title: title, Head: head, Base: base, Body: body})
	s.noteRate(rate, false)
	if err != nil {
		return model.GitHubPull{}, fmt.Errorf("creating the pull request from %s: %w", head, err)
	}
	return pull, nil
}

// Close closes a pull request the sync created, for a pull request closed in
// Weaver meanwhile. It is sent even once the session is spent: it undoes a
// create this session sent, and one request past the budget is the lesser
// harm than an open pull request nobody asked for.
func (s *pullSession) Close(ctx context.Context, number int) error {
	s.requests++
	closed := "closed"
	_, rate, err := s.client.Patch(ctx, s.repoURL, s.token, number, model.GitHubPullPatch{State: &closed})
	s.noteRate(rate, false)
	if err != nil {
		return fmt.Errorf("closing pull request #%d: %w", number, err)
	}
	return nil
}
