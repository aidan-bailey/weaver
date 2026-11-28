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

// RepoSyncer fetches a repository's metadata from its provider and records
// the outcome. Both RepoSyncTask and RepoRefreshTask use it.
type RepoSyncer struct {
	store     repoSyncStore
	decryptor repoTokenDecryptor
	providers map[string]vcs.Provider
	now       func() time.Time
	logger    zerolog.Logger
}

// NewRepoSyncer creates a RepoSyncer. providers is keyed by provider name;
// repositories whose provider has no entry are never synced.
func NewRepoSyncer(store repoSyncStore, decryptor repoTokenDecryptor, providers map[string]vcs.Provider, logger zerolog.Logger) *RepoSyncer {
	return &RepoSyncer{store: store, decryptor: decryptor, providers: providers, now: time.Now, logger: logger}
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

	token := ""
	if repo.HasToken() {
		plain, err := s.decryptor.Decrypt(*repo.TokenEnc)
		if err != nil {
			if recErr := s.record(ctx, repo.ID, failure(model.SourceRepoErrAuthFailed, s.now())); recErr != nil {
				return recErr
			}
			return fmt.Errorf("%w: decrypting token: %v", vcs.ErrAuth, err)
		}
		token = plain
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
		errors.Is(err, vcs.ErrRateLimited) || errors.Is(err, vcs.ErrInvalidURL)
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
	syncer *RepoSyncer
	logger zerolog.Logger
}

// NewRepoRefreshTask creates a RepoRefreshTask.
func NewRepoRefreshTask(syncer *RepoSyncer, logger zerolog.Logger) *RepoRefreshTask {
	return &RepoRefreshTask{syncer: syncer, logger: logger}
}

// Run syncs up to repoRefreshBatch stale repositories, oldest first. It stops
// at the first rate limit, so the remaining repos are not marked
// rate-limited, and returns the joined transient failures.
func (t *RepoRefreshTask) Run(ctx context.Context) error {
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
