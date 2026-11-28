package workers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

type srFakeStore struct {
	repos        map[uuid.UUID]*model.SourceRepo
	results      map[uuid.UUID][]model.SourceRepoSyncResult
	stale        []model.SourceRepo
	staleBefore  time.Time
	pendingAfter time.Time
	limit        int
}

func newSRFakeStore(repos ...*model.SourceRepo) *srFakeStore {
	s := &srFakeStore{repos: map[uuid.UUID]*model.SourceRepo{}, results: map[uuid.UUID][]model.SourceRepoSyncResult{}}
	for _, r := range repos {
		s.repos[r.ID] = r
		s.stale = append(s.stale, *r)
	}
	return s
}

func (s *srFakeStore) GetByID(_ context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	r, ok := s.repos[id]
	if !ok {
		return nil, model.ErrNotFound
	}
	return r, nil
}

func (s *srFakeStore) RecordSync(_ context.Context, id uuid.UUID, res model.SourceRepoSyncResult) error {
	s.results[id] = append(s.results[id], res)
	return nil
}

func (s *srFakeStore) ListStale(_ context.Context, staleBefore, pendingBefore time.Time, limit int) ([]model.SourceRepo, error) {
	s.staleBefore, s.pendingAfter, s.limit = staleBefore, pendingBefore, limit
	return s.stale, nil
}

type srFakeProvider struct {
	errs      map[string]error // by repo URL
	calls     []string
	gotTokens []string
}

func (p *srFakeProvider) Name() string { return model.SourceRepoProviderGitHub }

func (p *srFakeProvider) Fetch(_ context.Context, repoURL, token string) (model.SourceRepoMetadata, error) {
	p.calls = append(p.calls, repoURL)
	p.gotTokens = append(p.gotTokens, token)
	if err := p.errs[repoURL]; err != nil {
		return model.SourceRepoMetadata{}, err
	}
	return model.SourceRepoMetadata{FullName: "acme/api", DefaultBranch: "main", Visibility: "public", Stars: 3}, nil
}

type srFakeDecryptor struct{ err error }

func (d srFakeDecryptor) Decrypt(s string) (string, error) {
	if d.err != nil {
		return "", d.err
	}
	return strings.TrimPrefix(s, "enc:"), nil
}

var srFixedNow = time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)

func newTestSyncer(store *srFakeStore, p *srFakeProvider, dec srFakeDecryptor) *RepoSyncer {
	s := NewRepoSyncer(store, dec, map[string]vcs.Provider{model.SourceRepoProviderGitHub: p}, zerolog.Nop())
	s.now = func() time.Time { return srFixedNow }
	return s
}

func ghRepo(url string) *model.SourceRepo {
	return &model.SourceRepo{ID: uuid.New(), URL: url, Provider: model.SourceRepoProviderGitHub, SyncStatus: model.SourceRepoSyncPending}
}

func syncPayload(t *testing.T, id uuid.UUID) []byte {
	t.Helper()
	b, err := json.Marshal(model.RepositorySyncEvent{RepositoryID: id})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRepoSyncTask_Name(t *testing.T) {
	if got := NewRepoSyncTask(nil, zerolog.Nop()).Name(); got != model.EventRepositorySync {
		t.Fatalf("Name() = %q, want %q", got, model.EventRepositorySync)
	}
}

func TestRepoSyncTask_SuccessRecordsMetadataAndDecryptsToken(t *testing.T) {
	repo := ghRepo("https://github.com/acme/api")
	tok := "enc:secret"
	repo.TokenEnc = &tok
	store, p := newSRFakeStore(repo), &srFakeProvider{}
	task := NewRepoSyncTask(newTestSyncer(store, p, srFakeDecryptor{}), zerolog.Nop())

	if err := task.Execute(context.Background(), syncPayload(t, repo.ID)); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(p.gotTokens) != 1 || p.gotTokens[0] != "secret" {
		t.Fatalf("tokens = %v", p.gotTokens)
	}
	res := store.results[repo.ID]
	if len(res) != 1 || res[0].Status != model.SourceRepoSyncOK || res[0].Metadata == nil ||
		res[0].Metadata.FullName != "acme/api" || !res[0].SyncedAt.Equal(srFixedNow) {
		t.Fatalf("results = %+v", res)
	}
}

func TestRepoSyncTask_PermanentErrorsAreRecordedNotRetried(t *testing.T) {
	cases := map[error]string{
		vcs.ErrNotFound:    model.SourceRepoErrNotFound,
		vcs.ErrAuth:        model.SourceRepoErrAuthFailed,
		vcs.ErrRateLimited: model.SourceRepoErrRateLimited,
	}
	for fetchErr, key := range cases {
		t.Run(key, func(t *testing.T) {
			repo := ghRepo("https://github.com/acme/api")
			store := newSRFakeStore(repo)
			p := &srFakeProvider{errs: map[string]error{repo.URL: fetchErr}}
			task := NewRepoSyncTask(newTestSyncer(store, p, srFakeDecryptor{}), zerolog.Nop())

			if err := task.Execute(context.Background(), syncPayload(t, repo.ID)); err != nil {
				t.Fatalf("permanent failure must not be retried, got %v", err)
			}
			res := store.results[repo.ID]
			if len(res) != 1 || res[0].Status != model.SourceRepoSyncError || res[0].ErrorKey == nil || *res[0].ErrorKey != key || res[0].Metadata != nil {
				t.Fatalf("results = %+v", res)
			}
		})
	}
}

func TestRepoSyncTask_TransientErrorIsRecordedAndReturned(t *testing.T) {
	repo := ghRepo("https://github.com/acme/api")
	store := newSRFakeStore(repo)
	p := &srFakeProvider{errs: map[string]error{repo.URL: errors.New("connection reset")}}
	task := NewRepoSyncTask(newTestSyncer(store, p, srFakeDecryptor{}), zerolog.Nop())

	if err := task.Execute(context.Background(), syncPayload(t, repo.ID)); err == nil {
		t.Fatal("transient failure must be returned so the dispatcher redelivers it")
	}
	res := store.results[repo.ID]
	if len(res) != 1 || *res[0].ErrorKey != model.SourceRepoErrFetchFailed || res[0].SyncedAt.IsZero() {
		t.Fatalf("results = %+v", res)
	}
}

func TestRepoSyncTask_Noops(t *testing.T) {
	generic := &model.SourceRepo{ID: uuid.New(), URL: "https://gitlab.com/a/b", Provider: model.SourceRepoProviderGeneric}
	store, p := newSRFakeStore(generic), &srFakeProvider{}
	task := NewRepoSyncTask(newTestSyncer(store, p, srFakeDecryptor{}), zerolog.Nop())

	for name, payload := range map[string][]byte{
		"missing repo": syncPayload(t, uuid.New()),
		"generic repo": syncPayload(t, generic.ID),
		"bad payload":  []byte(`{`),
		"nil id":       []byte(`{}`),
	} {
		if err := task.Execute(context.Background(), payload); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(p.calls) != 0 || len(store.results) != 0 {
		t.Fatalf("no-op payloads fetched %v / recorded %v", p.calls, store.results)
	}
}

func TestRepoSyncTask_DecryptFailureRecordsAuthFailed(t *testing.T) {
	repo := ghRepo("https://github.com/acme/api")
	tok := "enc:x"
	repo.TokenEnc = &tok
	store, p := newSRFakeStore(repo), &srFakeProvider{}
	task := NewRepoSyncTask(newTestSyncer(store, p, srFakeDecryptor{err: errors.New("bad key")}), zerolog.Nop())

	if err := task.Execute(context.Background(), syncPayload(t, repo.ID)); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(p.calls) != 0 {
		t.Fatal("must not call the provider without a usable token")
	}
	if res := store.results[repo.ID]; len(res) != 1 || *res[0].ErrorKey != model.SourceRepoErrAuthFailed {
		t.Fatalf("results = %+v", res)
	}
}

func TestRepoRefreshTask_WindowsAndStopOnRateLimit(t *testing.T) {
	a, b, c := ghRepo("https://github.com/a/a"), ghRepo("https://github.com/b/b"), ghRepo("https://github.com/c/c")
	store := newSRFakeStore(a, b, c)
	p := &srFakeProvider{errs: map[string]error{b.URL: vcs.ErrRateLimited}}
	task := NewRepoRefreshTask(newTestSyncer(store, p, srFakeDecryptor{}), zerolog.Nop())

	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !store.staleBefore.Equal(srFixedNow.Add(-24*time.Hour)) || !store.pendingAfter.Equal(srFixedNow.Add(-10*time.Minute)) || store.limit != 50 {
		t.Fatalf("windows: stale %v pending %v limit %d", store.staleBefore, store.pendingAfter, store.limit)
	}
	if len(p.calls) != 2 {
		t.Fatalf("calls = %v, want the batch to stop after the rate-limited repo", p.calls)
	}
}

func TestRepoRefreshTask_ContinuesPastPermanentAndJoinsTransient(t *testing.T) {
	a, b, c := ghRepo("https://github.com/a/a"), ghRepo("https://github.com/b/b"), ghRepo("https://github.com/c/c")
	store := newSRFakeStore(a, b, c)
	p := &srFakeProvider{errs: map[string]error{a.URL: vcs.ErrNotFound, b.URL: errors.New("timeout")}}
	task := NewRepoRefreshTask(newTestSyncer(store, p, srFakeDecryptor{}), zerolog.Nop())

	err := task.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("Run error = %v, want the transient failure", err)
	}
	if len(p.calls) != 3 {
		t.Fatalf("calls = %v", p.calls)
	}
}
