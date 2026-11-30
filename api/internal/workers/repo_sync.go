package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

const (
	repoRefreshBatch = 50
	repoStaleAfter   = 24 * time.Hour
	// repoPendingAfter re-queues repositories whose create-time sync event
	// was lost (e.g. the worker was down).
	repoPendingAfter = 10 * time.Minute
)

// repoSyncStore is the persistence RepoSyncer needs (repository.SourceRepoRepository).
type repoSyncStore interface {
	GetByID(ctx context.Context, id uuid.UUID) (*model.SourceRepo, error)
	RecordSync(ctx context.Context, id uuid.UUID, result model.SourceRepoSyncResult) error
	ListStale(ctx context.Context, staleBefore, pendingBefore time.Time, limit int) ([]model.SourceRepo, error)
}

// repoTokenDecryptor decrypts stored tokens (crypto.Encryptor).
type repoTokenDecryptor interface {
	Decrypt(encoded string) (string, error)
}

// InstallationTokens mints GitHub App installation tokens (*app.Client).
type InstallationTokens interface {
	Token(ctx context.Context, installationID int64) (string, error)
}

// repoInstallationStore finds the installation that covers a repository
// (repository.GitHubInstallationRepository).
type repoInstallationStore interface {
	FindActiveGrantedInstallation(ctx context.Context, namespaceID uuid.UUID, owner string) (*model.GitHubInstallation, error)
	SetStatus(ctx context.Context, id uuid.UUID, status string) error
}

// installationReconciler refreshes the App's installations (service.GitHubAppService).
type installationReconciler interface {
	Reconcile(ctx context.Context) error
}

// RepoSyncer fetches a repository's metadata from its provider and records
// the outcome. Both RepoSyncTask and RepoRefreshTask use it.
type RepoSyncer struct {
	store     repoSyncStore
	decryptor repoTokenDecryptor
	providers map[string]vcs.Provider
	now       func() time.Time
	logger    zerolog.Logger

	installations repoInstallationStore // nil unless the GitHub App is configured
	tokens        InstallationTokens
}

// NewRepoSyncer creates a RepoSyncer. providers is keyed by provider name;
// repositories whose provider has no entry are never synced.
func NewRepoSyncer(store repoSyncStore, decryptor repoTokenDecryptor, providers map[string]vcs.Provider, logger zerolog.Logger) *RepoSyncer {
	return &RepoSyncer{store: store, decryptor: decryptor, providers: providers, now: time.Now, logger: logger}
}

// SetGitHubApp lets the syncer authenticate as the GitHub App for
// repositories without their own token. Call it only when the App is
// configured: without it, such repositories sync anonymously.
func (s *RepoSyncer) SetGitHubApp(installations repoInstallationStore, tokens InstallationTokens) {
	s.installations = installations
	s.tokens = tokens
}

// Sync syncs the repository with the given ID. It returns nil when there is
// nothing to do or the sync succeeded, an error matching a vcs sentinel
// (see isPermanentSyncError) after recording a permanent failure, and any
// other error for a transient failure worth retrying.
func (s *RepoSyncer) Sync(ctx context.Context, id uuid.UUID) error {
	repo, err := s.store.GetByID(ctx, id)
	if errors.Is(err, model.ErrNotFound) {
		return nil // deleted since the event was published
	}
	if err != nil {
		return fmt.Errorf("loading repository %s: %w", id, err)
	}
	return s.syncRepo(ctx, repo)
}

func (s *RepoSyncer) syncRepo(ctx context.Context, repo *model.SourceRepo) error {
	provider, ok := s.providers[repo.Provider]
	if !ok {
		return nil
	}

	token, err := s.resolveToken(ctx, repo)
	if err != nil {
		return err
	}

	md, err := provider.Fetch(ctx, repo.URL, token)
	if err != nil {
		if recErr := s.record(ctx, repo.ID, failure(syncErrorKey(err), s.now())); recErr != nil {
			return recErr
		}
		return fmt.Errorf("syncing repository %s: %w", repo.ID, err)
	}
	return s.record(ctx, repo.ID, model.SourceRepoSyncResult{
		Status: model.SourceRepoSyncOK, Metadata: &md, SyncedAt: s.now().UTC(),
	})
}

// resolveToken picks the repository's credential: its own token, else a
// token for the active installation granted to its namespace that covers its
// owner, else none. A failure is recorded before it is returned, wrapped so
// isPermanentSyncError classifies it.
func (s *RepoSyncer) resolveToken(ctx context.Context, repo *model.SourceRepo) (string, error) {
	if repo.HasToken() {
		plain, err := s.decryptor.Decrypt(*repo.TokenEnc)
		if err != nil {
			if recErr := s.record(ctx, repo.ID, failure(model.SourceRepoErrAuthFailed, s.now())); recErr != nil {
				return "", recErr
			}
			return "", fmt.Errorf("%w: decrypting token: %v", vcs.ErrAuth, err)
		}
		return plain, nil
	}
	if s.tokens == nil || repo.Provider != model.SourceRepoProviderGitHub {
		return "", nil
	}
	owner, ok := vcs.GitHubOwner(repo.URL)
	if !ok {
		return "", nil
	}
	inst, err := s.installations.FindActiveGrantedInstallation(ctx, repo.NamespaceID, owner)
	if errors.Is(err, model.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("finding github app installation for repository %s: %w", repo.ID, err)
	}

	token, err := s.tokens.Token(ctx, inst.InstallationID)
	if err == nil {
		return token, nil
	}
	key := model.SourceRepoErrFetchFailed
	switch {
	case errors.Is(err, vcs.ErrInstallationGone):
		key = model.SourceRepoErrAppUnavailable
		s.setInstallationStatus(ctx, inst, model.GitHubInstallationRemoved)
	case errors.Is(err, vcs.ErrInstallationSuspended):
		key = model.SourceRepoErrAppUnavailable
		s.setInstallationStatus(ctx, inst, model.GitHubInstallationSuspended)
	case errors.Is(err, vcs.ErrAppAuth):
		key = model.SourceRepoErrAppUnavailable
		s.logger.Error().Err(err).Msg("GitHub rejected the GitHub App's credentials; check GITHUB_APP_CLIENT_ID and the private key")
	case errors.Is(err, vcs.ErrRateLimited):
		key = model.SourceRepoErrRateLimited
	}
	if recErr := s.record(ctx, repo.ID, failure(key, s.now())); recErr != nil {
		return "", recErr
	}
	return "", fmt.Errorf("minting installation token for repository %s: %w", repo.ID, err)
}

func (s *RepoSyncer) setInstallationStatus(ctx context.Context, inst *model.GitHubInstallation, status string) {
	if err := s.installations.SetStatus(ctx, inst.ID, status); err != nil {
		s.logger.Warn().Err(err).Int64("installation_id", inst.InstallationID).Msg("failed to record github app installation status")
	}
}

// record stores a result. A repository deleted mid-sync is not an error.
func (s *RepoSyncer) record(ctx context.Context, id uuid.UUID, result model.SourceRepoSyncResult) error {
	if err := s.store.RecordSync(ctx, id, result); err != nil && !errors.Is(err, model.ErrNotFound) {
		return fmt.Errorf("recording repository sync: %w", err)
	}
	return nil
}

func failure(key string, at time.Time) model.SourceRepoSyncResult {
	return model.SourceRepoSyncResult{Status: model.SourceRepoSyncError, ErrorKey: &key, SyncedAt: at.UTC()}
}

func syncErrorKey(err error) string {
	switch {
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

// isPermanentSyncError reports whether err is a recorded outcome that an
// immediate retry cannot change.
func isPermanentSyncError(err error) bool {
	return errors.Is(err, vcs.ErrNotFound) || errors.Is(err, vcs.ErrAuth) ||
		errors.Is(err, vcs.ErrRateLimited) || errors.Is(err, vcs.ErrInvalidURL) ||
		errors.Is(err, vcs.ErrInstallationGone) || errors.Is(err, vcs.ErrInstallationSuspended) ||
		errors.Is(err, vcs.ErrAppAuth)
}

// RepoSyncTask handles repository.sync events.
type RepoSyncTask struct {
	syncer *RepoSyncer
	logger zerolog.Logger
}

// NewRepoSyncTask creates a RepoSyncTask.
func NewRepoSyncTask(syncer *RepoSyncer, logger zerolog.Logger) *RepoSyncTask {
	return &RepoSyncTask{syncer: syncer, logger: logger}
}

// Name returns model.EventRepositorySync, the subject SourceRepoService publishes.
func (t *RepoSyncTask) Name() string { return model.EventRepositorySync }

// Execute syncs the repository in the payload. Permanent failures are
// recorded and acknowledged; transient ones are returned for redelivery.
func (t *RepoSyncTask) Execute(ctx context.Context, payload []byte) error {
	var evt model.RepositorySyncEvent
	if err := json.Unmarshal(payload, &evt); err != nil || evt.RepositoryID == uuid.Nil {
		t.logger.Error().Err(err).Msg("invalid repository sync payload")
		return nil
	}
	err := t.syncer.Sync(ctx, evt.RepositoryID)
	if err != nil && isPermanentSyncError(err) {
		t.logger.Info().Err(err).Str("repository_id", evt.RepositoryID.String()).Msg("repository sync failed permanently")
		return nil
	}
	return err
}

// RepoRefreshTask re-syncs stale repositories on a schedule.
type RepoRefreshTask struct {
	syncer     *RepoSyncer
	logger     zerolog.Logger
	reconciler installationReconciler // nil unless the GitHub App is configured
}

// NewRepoRefreshTask creates a RepoRefreshTask.
func NewRepoRefreshTask(syncer *RepoSyncer, logger zerolog.Logger) *RepoRefreshTask {
	return &RepoRefreshTask{syncer: syncer, logger: logger}
}

// SetReconciler makes each run refresh the App's installations first. Call
// it only when the App is configured.
func (t *RepoRefreshTask) SetReconciler(r installationReconciler) {
	t.reconciler = r
}

// Run syncs up to repoRefreshBatch stale repositories, oldest first. It stops
// at the first rate limit, so the remaining repos are not marked
// rate-limited, and returns the joined transient failures.
func (t *RepoRefreshTask) Run(ctx context.Context) error {
	if t.reconciler != nil {
		if err := t.reconciler.Reconcile(ctx); err != nil {
			t.logger.Warn().Err(err).Msg("reconciling github app installations failed; syncing repositories anyway")
		}
	}
	now := t.syncer.now().UTC()
	repos, err := t.syncer.store.ListStale(ctx, now.Add(-repoStaleAfter), now.Add(-repoPendingAfter), repoRefreshBatch)
	if err != nil {
		return fmt.Errorf("listing stale repositories: %w", err)
	}
	var errs []error
	for i := range repos {
		if ctx.Err() != nil {
			break
		}
		err := t.syncer.syncRepo(ctx, &repos[i])
		if errors.Is(err, vcs.ErrRateLimited) {
			t.logger.Warn().Msg("provider rate limit reached; stopping repository refresh batch")
			break
		}
		if err != nil && !isPermanentSyncError(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
