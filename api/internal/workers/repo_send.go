package workers

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// sendStore is the persistence SendTask needs (repository.RepoSendRepository).
type sendStore interface {
	Claim(ctx context.Context, lease time.Duration) (*model.RepoSend, error)
	Finish(ctx context.Context, id uuid.UUID, attempts int, state string, errorKey *string, detail string) error
}

// sendRepos loads the repository a send belongs to (repository.SourceRepoRepository).
type sendRepos interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.SourceRepo, error)
}

// sendGit pushes a branch to its upstream (*gitmirror.Mirror).
type sendGit interface {
	Send(ctx context.Context, dir, token string, req gitmirror.SendRequest) error
}

// sendSyncer asks for a repository's copy to be fetched on the next sync
// run (repository.RepoMirrorRepository).
type sendSyncer interface {
	RequestSync(ctx context.Context, id uuid.UUID) (bool, error)
}

// sendPullSync asks the worker's repository.pulls task to read repositories'
// pull requests from GitHub soon (repository.GitHubPullSyncRepository).
type sendPullSync interface {
	RequestSync(ctx context.Context, repoIDs []uuid.UUID, minAge time.Duration) (int64, error)
}

// SendConfig configures SendTask.
type SendConfig struct {
	Dir         string        // MIRROR_DIR
	Timeout     time.Duration // one push; the sync's FetchTimeout
	Concurrency int           // pushes at once
}

// SendTask is the repository.sends periodic task: it claims each requested
// send (a namespace owner or admin's press of Send to GitHub, or an open pull
// request's own head branch), pushes the confirmed commit through gitmirror,
// and records how it ended. Like MirrorTask it never waits on slow work:
// pushes run in a pool of Concurrency goroutines apart from the sync's pool,
// each under a database lease so other worker replicas skip the row.
type SendTask struct {
	store  sendStore
	repos  sendRepos
	git    sendGit
	creds  credentialResolver
	syncs  sendSyncer
	pulls  sendPullSync // nil: no pull sync is requested
	cfg    SendConfig
	logger zerolog.Logger

	slots   chan struct{}
	wg      sync.WaitGroup
	baseCtx context.Context
	cancel  context.CancelFunc
}

// NewSendTask creates a SendTask. Call Shutdown when the worker stops.
func NewSendTask(store sendStore, repos sendRepos, git sendGit, creds credentialResolver, syncs sendSyncer, cfg SendConfig, logger zerolog.Logger) *SendTask {
	if cfg.Concurrency < 1 {
		cfg.Concurrency = 1
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &SendTask{
		store: store, repos: repos, git: git, creds: creds, syncs: syncs, cfg: cfg, logger: logger,
		slots: make(chan struct{}, cfg.Concurrency), baseCtx: ctx, cancel: cancel,
	}
}

// SetPullSync sets where a finished send made for a pull request asks for a
// pull sync of its repository, so the pull request's next step does not wait
// a whole interval. Unset, nothing is asked.
func (t *SendTask) SetPullSync(p sendPullSync) { t.pulls = p }

// Run claims sends for every free pool slot and returns without waiting for
// them; each pool goroutine goes on claiming until nothing is due.
func (t *SendTask) Run(ctx context.Context) error {
	if t.baseCtx.Err() != nil {
		return nil // shut down
	}
	var errs []error
	for ctx.Err() == nil && t.baseCtx.Err() == nil {
		select {
		case t.slots <- struct{}{}:
		default:
			return errors.Join(errs...) // pool full
		}
		send, err := t.claim(ctx)
		if err != nil || send == nil {
			<-t.slots
			if err != nil {
				errs = append(errs, fmt.Errorf("claiming requested send: %w", err))
			}
			break
		}
		t.start(send)
	}
	return errors.Join(errs...)
}

// Shutdown cancels the running pushes and waits for them. A cancelled send
// records nothing; its lease expires and a later run claims it again.
func (t *SendTask) Shutdown() {
	t.cancel()
	t.wait()
}

func (t *SendTask) wait() { t.wg.Wait() }

func (t *SendTask) claim(ctx context.Context) (*model.RepoSend, error) {
	return t.store.Claim(ctx, t.cfg.Timeout+time.Minute)
}

// start runs send in a pool goroutine that holds one slot, and keeps the
// slot, claiming the next send itself, until nothing is due.
func (t *SendTask) start(send *model.RepoSend) {
	t.wg.Add(1)
	go func() {
		defer func() {
			<-t.slots
			t.wg.Done()
		}()
		for send != nil {
			t.process(send)
			send = t.claimNext()
		}
	}()
}

// claimNext claims another send for the slot one just freed, or returns nil
// when nothing is due or the task is shutting down.
func (t *SendTask) claimNext() *model.RepoSend {
	if t.baseCtx.Err() != nil {
		return nil
	}
	send, err := t.claim(t.baseCtx)
	if err != nil {
		if t.baseCtx.Err() == nil {
			t.logger.Error().Err(err).Msg("claiming next requested send failed")
		}
		return nil
	}
	return send
}

// process pushes one claimed send and records the outcome. The outcome is
// recorded under the base context, not the push's, so a push that timed out
// is still recorded. A send made for a pull request then asks for a pull
// sync, however it ended.
func (t *SendTask) process(send *model.RepoSend) {
	log := t.logger.With().Str("send_id", send.ID.String()).Str("repository_id", send.RepositoryID.String()).Logger()
	ctx, cancel := context.WithTimeout(t.baseCtx, t.cfg.Timeout)
	defer cancel()

	token, err := t.sendOne(ctx, send)
	if t.baseCtx.Err() != nil {
		log.Info().Msg("send cancelled by shutdown; its lease will expire")
		return
	}

	state, key, detail := model.RepoSendSent, (*string)(nil), ""
	if err != nil {
		k, d := sendErrorKey(err)
		state, key, detail = model.RepoSendFailed, &k, d
		// An error from gitmirror is already scrubbed; one from the credential
		// resolver or the database never passed through it. Scrub them all
		// against the token this send resolved before logging.
		log.Warn().Str(zerolog.ErrorFieldName, gitmirror.Scrub(err.Error(), token)).Str("error_key", k).Msg("send failed")
		if k == model.SendErrUpstreamMoved {
			// Look again at once, so the next press sees GitHub's branch as it is.
			t.requestSync(send.RepositoryID, log)
		}
	} else {
		t.requestSync(send.RepositoryID, log)
	}

	switch ferr := t.store.Finish(t.baseCtx, send.ID, send.Attempts, state, key, detail); {
	case errors.Is(ferr, model.ErrNotFound):
		log.Info().Msg("send result dropped: the lease was lost")
	case ferr != nil:
		log.Error().Err(ferr).Msg("recording send result failed")
	}
	if send.PullRequestID != nil {
		t.requestPullSync(send.RepositoryID, log)
	}
}

func (t *SendTask) requestPullSync(repoID uuid.UUID, log zerolog.Logger) {
	if t.pulls == nil {
		return
	}
	if _, err := t.pulls.RequestSync(t.baseCtx, []uuid.UUID{repoID}, 0); err != nil {
		log.Warn().Err(err).Msg("requesting a pull request sync failed")
	}
}

func (t *SendTask) requestSync(repoID uuid.UUID, log zerolog.Logger) {
	if _, err := t.syncs.RequestSync(t.baseCtx, repoID); err != nil {
		log.Warn().Err(err).Msg("requesting a mirror sync failed")
	}
}

// sendOne does a send's work: it loads the repository, resolves a
// credential and pushes. It returns the first failure and the token it
// resolved ("" before one was), so the caller can scrub what it logs.
func (t *SendTask) sendOne(ctx context.Context, send *model.RepoSend) (token string, err error) {
	repo, err := t.repos.GetByID(ctx, send.RepositoryID)
	if errors.Is(err, model.ErrNotFound) {
		// The only place model.ErrNotFound means the repository is gone.
		return "", fmt.Errorf("loading repository: %w", errSendRepoNotFound)
	}
	if err != nil {
		return "", fmt.Errorf("loading repository: %w", err)
	}
	if repo.Provider != model.SourceRepoProviderGitHub {
		return "", errSendProviderUnsupported
	}
	token, err = t.creds.Resolve(ctx, repo)
	if err != nil {
		return "", err
	}
	if token == "" {
		return "", errSendNoCredential
	}
	req := gitmirror.SendRequest{Branch: send.Branch, Commit: send.Commit}
	if send.ExpectedUpstream != nil {
		req.ExpectedUpstream = *send.ExpectedUpstream
	}
	return token, t.git.Send(ctx, filepath.Join(t.cfg.Dir, send.RepositoryID.String()+".git"), token, req)
}

var (
	errSendProviderUnsupported = errors.New("the repository is not a GitHub repository")
	errSendNoCredential        = errors.New("the repository has no token and no GitHub App installation")
	errSendRepoNotFound        = errors.New("the repository is gone")
)

// sendErrorKey names a failed send: the key to store and, for a refusal by
// the upstream, its detail (already scrubbed and bounded by gitmirror).
func sendErrorKey(err error) (key, detail string) {
	var ce *CredentialError
	var rejected *gitmirror.SendRejectedError
	switch {
	case errors.As(err, &ce):
		if ce.Key == model.SourceRepoErrFetchFailed {
			// That key's text promises a retry, which a send never gets.
			return model.SendErrFailed, ""
		}
		return ce.Key, ""
	case errors.Is(err, errSendNoCredential):
		return model.SendErrNoCredential, ""
	case errors.Is(err, errSendProviderUnsupported):
		return model.SendErrProviderUnsupported, ""
	case errors.Is(err, gitmirror.ErrSendNoWriteAccess):
		return model.SendErrNoWriteAccess, ""
	case errors.Is(err, gitmirror.ErrSendUpstreamMoved):
		return model.SendErrUpstreamMoved, ""
	case errors.Is(err, gitmirror.ErrSendBranchMoved):
		return model.SendErrBranchMoved, ""
	case errors.As(err, &rejected):
		if rejected.Protected {
			return model.SendErrBranchProtected, rejected.Detail
		}
		return model.SendErrRefused, rejected.Detail
	case errors.Is(err, gitmirror.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		// A push killed at its context's deadline shows as the deadline, before
		// the runner wraps it as ErrTimeout.
		return model.SendErrTimeout, ""
	case errors.Is(err, gitmirror.ErrHostBlocked):
		return model.SourceRepoErrMirrorHostBlocked, ""
	case errors.Is(err, vcs.ErrNotFound), errors.Is(err, errSendRepoNotFound):
		return model.SourceRepoErrNotFound, ""
	case errors.Is(err, vcs.ErrRateLimited):
		return model.SourceRepoErrRateLimited, ""
	case errors.Is(err, vcs.ErrAuth):
		return model.SourceRepoErrAuthFailed, ""
	default:
		return model.SendErrFailed, ""
	}
}
