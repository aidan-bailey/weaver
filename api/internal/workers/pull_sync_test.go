package workers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/vcs"
	"github.com/aidan-bailey/weaver/internal/vcs/github"
)

var pullNow = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

type pullRecord struct {
	repoID, token uuid.UUID
	res           model.PullSyncResult
}

// fakePullSyncStore hands out claims in order and records every call.
type fakePullSyncStore struct {
	mu          sync.Mutex
	claims      []*model.PullSyncClaim
	claimErr    error
	emptyErr    error // answered, instead of nothing due, once claims run out
	recordErr   error
	staleBefore []time.Time
	closedSince []time.Time
	leases      []time.Duration
	records     []pullRecord
}

func (s *fakePullSyncStore) ClaimDue(_ context.Context, staleBefore, closedSince time.Time, lease time.Duration) (*model.PullSyncClaim, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.staleBefore = append(s.staleBefore, staleBefore)
	s.closedSince = append(s.closedSince, closedSince)
	s.leases = append(s.leases, lease)
	if s.claimErr != nil {
		return nil, s.claimErr
	}
	if len(s.claims) == 0 {
		return nil, s.emptyErr
	}
	c := s.claims[0]
	s.claims = s.claims[1:]
	return c, nil
}

func (s *fakePullSyncStore) RecordResult(_ context.Context, repoID, token uuid.UUID, res model.PullSyncResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, pullRecord{repoID, token, res})
	return s.recordErr
}

func (s *fakePullSyncStore) claimCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.leases)
}

func (s *fakePullSyncStore) recorded() []pullRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]pullRecord(nil), s.records...)
}

// singleRecord returns the one result recorded, or fails the test.
func (s *fakePullSyncStore) singleRecord(t *testing.T) pullRecord {
	t.Helper()
	recs := s.recorded()
	if len(recs) != 1 {
		t.Fatalf("records = %+v, want exactly one", recs)
	}
	return recs[0]
}

// fakePullSyncer is the service's sync. SyncRepository runs fn with the
// session when set, then answers etag, or the ETag it was given and err.
type fakePullSyncer struct {
	mu        sync.Mutex
	etag      string
	err       error
	noCredErr error
	block     bool          // wait for the context to end
	started   chan struct{} // one value per SyncRepository, when set
	fn        func(ctx context.Context, gh service.PullRequestGitHubSession)

	repos    []uuid.UUID
	etagsIn  []string
	noCred   []uuid.UUID
	noCredBy []string // the key of each CredentialFailed call
}

func (s *fakePullSyncer) SyncRepository(ctx context.Context, repo *model.SourceRepo, gh service.PullRequestGitHubSession, etag string) (string, error) {
	s.mu.Lock()
	s.repos = append(s.repos, repo.ID)
	s.etagsIn = append(s.etagsIn, etag)
	s.mu.Unlock()
	if s.started != nil {
		s.started <- struct{}{}
	}
	if s.block {
		<-ctx.Done()
		return etag, fmt.Errorf("syncing: %w", ctx.Err())
	}
	if s.fn != nil {
		s.fn(ctx, gh)
	}
	if s.err != nil {
		return etag, s.err
	}
	return s.etag, nil
}

func (s *fakePullSyncer) CredentialFailed(_ context.Context, repo *model.SourceRepo, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noCred = append(s.noCred, repo.ID)
	s.noCredBy = append(s.noCredBy, key)
	return s.noCredErr
}

func (s *fakePullSyncer) synced() ([]uuid.UUID, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uuid.UUID(nil), s.repos...), append([]string(nil), s.etagsIn...)
}

// fakePullsClient is GitHub's pull request endpoints: each call answers the
// page, pull or rate set for it.
type fakePullsClient struct {
	mu      sync.Mutex
	page    github.PullPage
	listErr error
	rate    github.RateInfo // what Get and Create report
	getErr  error

	urls     []string
	tokens   []string
	lists    []github.PullListQuery
	gets     []int
	creates  []github.PullCreate
	patches  []pullPatch
	patchErr error
}

type pullPatch struct {
	number int
	in     model.GitHubPullPatch
}

func (c *fakePullsClient) note(url, token string) {
	c.urls = append(c.urls, url)
	c.tokens = append(c.tokens, token)
}

func (c *fakePullsClient) List(_ context.Context, repoURL, token string, q github.PullListQuery) (github.PullPage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.note(repoURL, token)
	c.lists = append(c.lists, q)
	if c.listErr != nil {
		return github.PullPage{Rate: c.page.Rate}, c.listErr // a failure still carries its rate
	}
	return c.page, nil
}

func (c *fakePullsClient) Get(_ context.Context, repoURL, token string, number int) (model.GitHubPull, github.RateInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.note(repoURL, token)
	c.gets = append(c.gets, number)
	return model.GitHubPull{Number: number}, c.rate, c.getErr
}

func (c *fakePullsClient) Create(_ context.Context, repoURL, token string, in github.PullCreate) (model.GitHubPull, github.RateInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.note(repoURL, token)
	c.creates = append(c.creates, in)
	return model.GitHubPull{Number: 41}, c.rate, nil
}

func (c *fakePullsClient) Patch(_ context.Context, repoURL, token string, number int, in model.GitHubPullPatch) (model.GitHubPull, github.RateInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.note(repoURL, token)
	c.patches = append(c.patches, pullPatch{number, in})
	return model.GitHubPull{Number: number}, c.rate, c.patchErr
}

func (c *fakePullsClient) calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.urls)
}

func pullClaim() *model.PullSyncClaim {
	return &model.PullSyncClaim{
		Repo:  model.SourceRepo{ID: uuid.New(), Provider: model.SourceRepoProviderGitHub, URL: "https://github.com/acme/api"},
		Token: uuid.New(),
		ETag:  `W/"e0"`,
	}
}

func testPullCfg() PullSyncConfig {
	return PullSyncConfig{Interval: time.Minute, Timeout: 2 * time.Minute, Concurrency: 2}
}

func newTestPullTask(store pullSyncStore, client pullsClient, creds credentialResolver, syncer pullSyncer, logger zerolog.Logger) *PullSyncTask {
	task := NewPullSyncTask(store, client, creds, syncer, testPullCfg(), logger)
	task.now = func() time.Time { return pullNow }
	return task
}

// runPullTask runs one Run and waits for the syncs it started.
func runPullTask(t *testing.T, task *PullSyncTask) {
	t.Helper()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
}

func TestPullSyncTask_SyncsAClaimedRepository(t *testing.T) {
	claim := pullClaim()
	store := &fakePullSyncStore{claims: []*model.PullSyncClaim{claim}}
	client := &fakePullsClient{}
	syncer := &fakePullSyncer{etag: `W/"e1"`, fn: func(ctx context.Context, gh service.PullRequestGitHubSession) {
		if _, err := gh.Get(ctx, 7); err != nil {
			t.Errorf("Get through the session: %v", err)
		}
	}}
	runPullTask(t, newTestPullTask(store, client, fakeCreds{token: "ghs_tok"}, syncer, zerolog.Nop()))

	repos, etags := syncer.synced()
	if len(repos) != 1 || repos[0] != claim.Repo.ID || etags[0] != claim.ETag {
		t.Errorf("SyncRepository got %v with ETags %q, want %v with the claim's %q", repos, etags, claim.Repo.ID, claim.ETag)
	}
	rec := store.singleRecord(t)
	if rec.repoID != claim.Repo.ID || rec.token != claim.Token {
		t.Errorf("recorded for %v with token %v, want %v with the claim's token %v", rec.repoID, rec.token, claim.Repo.ID, claim.Token)
	}
	if rec.res.Status != model.PullSyncOK || rec.res.ErrorKey != nil || rec.res.ETag != `W/"e1"` {
		t.Errorf("result = %+v, want ok with the syncer's ETag", rec.res)
	}
	if len(client.tokens) != 1 || client.tokens[0] != "ghs_tok" || client.urls[0] != claim.Repo.URL {
		t.Errorf("client calls = %v with tokens %v, want one to %s with the resolved token", client.urls, client.tokens, claim.Repo.URL)
	}
	// The claim passes the interval's cutoff, the closed window and a lease
	// that outlasts the sync's timeout.
	if len(store.leases) == 0 || !store.staleBefore[0].Equal(pullNow.Add(-time.Minute)) ||
		!store.closedSince[0].Equal(pullNow.Add(-model.PullSyncClosedWindow)) || store.leases[0] != 3*time.Minute {
		t.Errorf("ClaimDue(%v, %v, %v), want (now-1m, now-30d, timeout+1m)", store.staleBefore, store.closedSince, store.leases)
	}
}

func TestPullSyncTask_NoCredentialSendsNothing(t *testing.T) {
	claim := pullClaim()
	store := &fakePullSyncStore{claims: []*model.PullSyncClaim{claim}}
	client := &fakePullsClient{}
	syncer := &fakePullSyncer{}
	runPullTask(t, newTestPullTask(store, client, fakeCreds{}, syncer, zerolog.Nop()))

	if len(syncer.noCred) != 1 || syncer.noCred[0] != claim.Repo.ID || syncer.noCredBy[0] != model.SendErrNoCredential {
		t.Errorf("CredentialFailed calls = %v with %v, want one for %v with send_no_credential", syncer.noCred, syncer.noCredBy, claim.Repo.ID)
	}
	if repos, _ := syncer.synced(); len(repos) != 0 {
		t.Errorf("SyncRepository calls = %v, want none without a credential", repos)
	}
	if n := client.calls(); n != 0 {
		t.Errorf("client calls = %d, want none", n)
	}
	if rec := store.singleRecord(t); rec.res.Status != model.PullSyncOK || rec.res.ErrorKey != nil || rec.res.ETag != claim.ETag {
		t.Errorf("result = %+v, want ok with the claim's ETag", rec.res)
	}

	t.Run("a failure to store it is an error", func(t *testing.T) {
		store := &fakePullSyncStore{claims: []*model.PullSyncClaim{pullClaim()}}
		syncer := &fakePullSyncer{noCredErr: errors.New("database down")}
		runPullTask(t, newTestPullTask(store, &fakePullsClient{}, fakeCreds{}, syncer, zerolog.Nop()))
		rec := store.singleRecord(t)
		if rec.res.Status != model.PullSyncError || rec.res.ErrorKey == nil || *rec.res.ErrorKey != model.SourceRepoErrFetchFailed {
			t.Errorf("result = %+v, want error repo_fetch_failed", rec.res)
		}
	})
}

// pullCredStore is the service's store for a credential failure: the rows a
// repository's list answers and the errors stored on them. Any other method
// panics: a credential failure sends nothing and runs no step.
type pullCredStore struct {
	service.PullRequestGitHubStore
	rows   []model.PullRequest
	stored map[uuid.UUID]string
}

func (s *pullCredStore) ListForGitHubSync(context.Context, uuid.UUID, time.Time) ([]model.PullRequest, error) {
	return s.rows, nil
}

func (s *pullCredStore) SetGitHubError(_ context.Context, id uuid.UUID, key, _ string, _ *string, _ *time.Time) error {
	s.stored[id] = key
	return nil
}

// A credential a person must cure (the App installation gone or suspended, a
// token that no longer decrypts) is shown on the repository's open pull
// requests with no GitHub number, as a missing one is; one time may cure is
// not.
func TestPullSyncTask_CredentialFailureShownOnPullRequests(t *testing.T) {
	tests := []struct {
		name  string
		err   error
		shown string // the key stored on the unnumbered open pull request, "" for none
	}{
		{"app unavailable", &CredentialError{Key: model.SourceRepoErrAppUnavailable, Err: vcs.ErrInstallationGone}, model.SourceRepoErrAppUnavailable},
		{"auth failed", &CredentialError{Key: model.SourceRepoErrAuthFailed, Err: vcs.ErrAuth}, model.SourceRepoErrAuthFailed},
		{"rate limited", &CredentialError{Key: model.SourceRepoErrRateLimited, Err: vcs.ErrRateLimited}, ""},
		{"fetch failed", &CredentialError{Key: model.SourceRepoErrFetchFailed, Err: errors.New("boom")}, ""},
		{"a transient lookup failure", errors.New("database down"), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claim := pullClaim()
			head, seven, eight := "aaaa", 7, 8
			unnumbered := model.PullRequest{ID: uuid.New(), RepositoryID: claim.Repo.ID, State: model.PullRequestOpen, HeadCommit: &head}
			numbered := model.PullRequest{ID: uuid.New(), RepositoryID: claim.Repo.ID, State: model.PullRequestOpen, HeadCommit: &head, GitHubNumber: &seven}
			closed := model.PullRequest{ID: uuid.New(), RepositoryID: claim.Repo.ID, State: model.PullRequestClosed, HeadCommit: &head, GitHubNumber: &eight}
			prs := &pullCredStore{rows: []model.PullRequest{unnumbered, numbered, closed}, stored: map[uuid.UUID]string{}}
			syncer := service.NewPullRequestGitHubService(service.PullRequestGitHubDeps{PullRequests: prs, Now: func() time.Time { return pullNow }})
			store := &fakePullSyncStore{claims: []*model.PullSyncClaim{claim}}
			client := &fakePullsClient{}
			runPullTask(t, newTestPullTask(store, client, fakeCreds{token: "t", err: tt.err}, syncer, zerolog.Nop()))

			if tt.shown == "" {
				if len(prs.stored) != 0 {
					t.Errorf("stored = %v, want nothing on the pull requests", prs.stored)
				}
			} else if len(prs.stored) != 1 || prs.stored[unnumbered.ID] != tt.shown {
				t.Errorf("stored = %v, want %s on the open pull request with no number only", prs.stored, tt.shown)
			}
			if n := client.calls(); n != 0 {
				t.Errorf("client calls = %d, want none", n)
			}
			// The sync still fails with the credential's key.
			rec := store.singleRecord(t)
			want := pullSyncErrorKey(tt.err)
			if rec.res.Status != model.PullSyncError || rec.res.ErrorKey == nil || *rec.res.ErrorKey != want || rec.res.ETag != claim.ETag {
				t.Errorf("result = %+v, want error %s with the claim's ETag", rec.res, want)
			}
		})
	}

	t.Run("a failure to store it keeps the credential's key", func(t *testing.T) {
		claim := pullClaim()
		store := &fakePullSyncStore{claims: []*model.PullSyncClaim{claim}}
		syncer := &fakePullSyncer{noCredErr: errors.New("database down")}
		credErr := &CredentialError{Key: model.SourceRepoErrAuthFailed, Err: vcs.ErrAuth}
		var buf bytes.Buffer
		runPullTask(t, newTestPullTask(store, &fakePullsClient{}, fakeCreds{err: credErr}, syncer, zerolog.New(&buf)))
		if len(syncer.noCredBy) != 1 || syncer.noCredBy[0] != model.SourceRepoErrAuthFailed {
			t.Errorf("CredentialFailed keys = %v, want repo_auth_failed", syncer.noCredBy)
		}
		if rec := store.singleRecord(t); rec.res.ErrorKey == nil || *rec.res.ErrorKey != model.SourceRepoErrAuthFailed {
			t.Errorf("result = %+v, want repo_auth_failed", rec.res)
		}
		if !strings.Contains(buf.String(), "database down") {
			t.Errorf("log = %s, want the store's failure", buf.String())
		}
	})
}

func TestPullSyncTask_ErrorKeys(t *testing.T) {
	tests := []struct {
		name     string
		credErr  error
		syncErr  error
		key      string
		syncedTo bool // SyncRepository runs
	}{
		{"credential error", &CredentialError{Key: model.SourceRepoErrAppUnavailable, Err: errors.New("no app")}, nil, model.SourceRepoErrAppUnavailable, false},
		{"forbidden", nil, fmt.Errorf("reading: %w", vcs.ErrPullsForbidden), "pull_request_github_forbidden", true},
		{"not found", nil, fmt.Errorf("reading: %w", vcs.ErrNotFound), model.SourceRepoErrNotFound, true},
		{"auth", nil, fmt.Errorf("reading: %w", vcs.ErrAuth), model.SourceRepoErrAuthFailed, true},
		{"rate limited", nil, fmt.Errorf("reading: %w", vcs.ErrRateLimited), model.SourceRepoErrRateLimited, true},
		{"anything else", nil, errors.New("boom"), model.SourceRepoErrFetchFailed, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claim := pullClaim()
			store := &fakePullSyncStore{claims: []*model.PullSyncClaim{claim}}
			client := &fakePullsClient{}
			syncer := &fakePullSyncer{etag: `W/"new"`, err: tt.syncErr}
			var buf bytes.Buffer
			runPullTask(t, newTestPullTask(store, client, fakeCreds{token: "t", err: tt.credErr}, syncer, zerolog.New(&buf)))

			rec := store.singleRecord(t)
			if rec.res.Status != model.PullSyncError || rec.res.ErrorKey == nil || *rec.res.ErrorKey != tt.key {
				t.Errorf("result = %+v, want error %s", rec.res, tt.key)
			}
			if rec.res.ETag != claim.ETag {
				t.Errorf("ETag = %q, want the stored %q kept", rec.res.ETag, claim.ETag)
			}
			if repos, _ := syncer.synced(); (len(repos) == 1) != tt.syncedTo {
				t.Errorf("SyncRepository calls = %v, want a call: %v", repos, tt.syncedTo)
			}
			if !tt.syncedTo && client.calls() != 0 {
				t.Errorf("client calls = %d after a credential error, want none", client.calls())
			}
			if !strings.Contains(buf.String(), tt.key) {
				t.Errorf("log = %s, want the error key", buf.String())
			}
		})
	}
}

func TestPullSyncTask_SessionBudget(t *testing.T) {
	repo := &pullClaim().Repo
	t.Run("the request budget", func(t *testing.T) {
		client := &fakePullsClient{}
		s := newPullSession(client, repo, "t")
		for i := 0; i < pullSyncRequestBudget; i++ {
			if s.Spent() {
				t.Fatalf("Spent after %d requests, want after %d", i, pullSyncRequestBudget)
			}
			if _, err := s.Get(context.Background(), i); err != nil {
				t.Fatalf("Get %d: %v", i, err)
			}
		}
		if !s.Spent() {
			t.Fatalf("Spent = false after %d requests", pullSyncRequestBudget)
		}
		if _, err := s.Get(context.Background(), 99); !errors.Is(err, vcs.ErrRateLimited) {
			t.Errorf("Get past the budget = %v, want a rate limit", err)
		}
		if _, _, _, err := s.ListUpdated(context.Background(), ""); !errors.Is(err, vcs.ErrRateLimited) {
			t.Errorf("ListUpdated past the budget = %v, want a rate limit", err)
		}
		if _, err := s.Create(context.Background(), "t", "feat", "main", ""); !errors.Is(err, vcs.ErrRateLimited) {
			t.Errorf("Create past the budget = %v, want a rate limit", err)
		}
		if _, err := s.ListOpenByHead(context.Background(), "feat", "main"); !errors.Is(err, vcs.ErrRateLimited) {
			t.Errorf("ListOpenByHead past the budget = %v, want a rate limit", err)
		}
		if n := client.calls(); n != pullSyncRequestBudget {
			t.Errorf("client calls = %d, want %d: a spent session sends nothing", n, pullSyncRequestBudget)
		}
	})

	low := github.RateInfo{Known: true, Remaining: pullSyncTokenReserve - 1, Reset: pullNow}
	t.Run("a response below the reserve", func(t *testing.T) {
		s := newPullSession(&fakePullsClient{rate: low}, repo, "t")
		if _, err := s.Get(context.Background(), 1); err != nil {
			t.Fatal(err)
		}
		if !s.Spent() {
			t.Error("Spent = false after a response below the reserve")
		}
	})
	t.Run("a failed response below the reserve", func(t *testing.T) {
		client := &fakePullsClient{rate: low, getErr: vcs.ErrNotFound}
		s := newPullSession(client, repo, "t")
		if _, err := s.Get(context.Background(), 1); !errors.Is(err, vcs.ErrNotFound) {
			t.Fatalf("Get = %v, want the client's error", err)
		}
		if !s.Spent() {
			t.Error("Spent = false after a failed response below the reserve")
		}
	})
	t.Run("a list below the reserve", func(t *testing.T) {
		s := newPullSession(&fakePullsClient{page: github.PullPage{Rate: low}}, repo, "t")
		if _, _, _, err := s.ListUpdated(context.Background(), ""); err != nil {
			t.Fatal(err)
		}
		if !s.Spent() {
			t.Error("Spent = false after a list below the reserve")
		}
	})
	t.Run("a failed list below the reserve", func(t *testing.T) {
		client := &fakePullsClient{page: github.PullPage{Rate: low}, listErr: vcs.ErrRateLimited}
		s := newPullSession(client, repo, "t")
		if _, _, _, err := s.ListUpdated(context.Background(), ""); !errors.Is(err, vcs.ErrRateLimited) {
			t.Fatalf("ListUpdated = %v, want the client's error", err)
		}
		if !s.Spent() {
			t.Error("Spent = false after a failed change feed read below the reserve")
		}
		s = newPullSession(client, repo, "t")
		if _, err := s.ListOpenByHead(context.Background(), "feat", "main"); !errors.Is(err, vcs.ErrRateLimited) {
			t.Fatalf("ListOpenByHead = %v, want the client's error", err)
		}
		if !s.Spent() {
			t.Error("Spent = false after a failed list by head below the reserve")
		}
	})
	t.Run("a 304 below the reserve", func(t *testing.T) {
		s := newPullSession(&fakePullsClient{page: github.PullPage{Rate: low, NotModified: true}}, repo, "t")
		if _, _, _, err := s.ListUpdated(context.Background(), `W/"e0"`); err != nil {
			t.Fatal(err)
		}
		if s.Spent() {
			t.Error("Spent = true after a 304: GitHub does not charge for one")
		}
	})
	t.Run("an unknown rate", func(t *testing.T) {
		s := newPullSession(&fakePullsClient{}, repo, "t")
		if _, err := s.Create(context.Background(), "t", "feat", "main", ""); err != nil {
			t.Fatal(err)
		}
		if s.Spent() {
			t.Error("Spent = true after a response with no rate")
		}
	})
}

func TestPullSyncTask_SessionListByHeadNamesTheOwner(t *testing.T) {
	repo := &pullClaim().Repo
	ctx := context.Background()

	t.Run("by head", func(t *testing.T) {
		client := &fakePullsClient{page: github.PullPage{Pulls: []model.GitHubPull{{Number: 4}}}}
		s := newPullSession(client, repo, "t")
		pulls, err := s.ListOpenByHead(ctx, "feat/x", "main")
		if err != nil {
			t.Fatal(err)
		}
		if len(pulls) != 1 || pulls[0].Number != 4 {
			t.Errorf("pulls = %+v, want the page's", pulls)
		}
		want := github.PullListQuery{Head: "acme:feat/x", Base: "main", State: "open"}
		if len(client.lists) != 1 || client.lists[0] != want {
			t.Errorf("queries = %+v, want %+v", client.lists, want)
		}
	})

	t.Run("by head of a repository with no GitHub owner", func(t *testing.T) {
		client := &fakePullsClient{}
		other := &model.SourceRepo{URL: "https://git.example.com/a/b"}
		if _, err := newPullSession(client, other, "t").ListOpenByHead(ctx, "feat", "main"); !errors.Is(err, vcs.ErrInvalidURL) {
			t.Errorf("err = %v, want an invalid URL", err)
		}
		if client.calls() != 0 {
			t.Errorf("client calls = %d, want none", client.calls())
		}
	})

	t.Run("create", func(t *testing.T) {
		client := &fakePullsClient{}
		if _, err := newPullSession(client, repo, "t").Create(ctx, "Title", "feat/x", "main", "Body"); err != nil {
			t.Fatal(err)
		}
		want := github.PullCreate{Title: "Title", Head: "feat/x", Base: "main", Body: "Body"}
		if len(client.creates) != 1 || client.creates[0] != want {
			t.Errorf("creates = %+v, want %+v", client.creates, want)
		}
	})
}

// Close undoes a create the store refused: it is sent even once the session
// is spent, since the pull request it closes was made by this run.
func TestPullSyncTask_SessionClose(t *testing.T) {
	repo := &pullClaim().Repo
	ctx := context.Background()
	client := &fakePullsClient{}
	s := newPullSession(client, repo, "t")
	s.requests = pullSyncRequestBudget
	if err := s.Close(ctx, 41); err != nil {
		t.Fatal(err)
	}
	if len(client.patches) != 1 || client.patches[0].number != 41 || client.patches[0].in.State == nil ||
		*client.patches[0].in.State != "closed" || client.patches[0].in.Title != nil || client.patches[0].in.Body != nil {
		t.Errorf("patches = %+v, want #41 closed and nothing else", client.patches)
	}
	if client.urls[0] != repo.URL || client.tokens[0] != "t" {
		t.Errorf("sent to %v with %v, want the repository with the session's token", client.urls, client.tokens)
	}

	failing := &fakePullsClient{patchErr: vcs.ErrNotFound}
	if err := newPullSession(failing, repo, "t").Close(ctx, 41); !errors.Is(err, vcs.ErrNotFound) {
		t.Errorf("Close = %v, want the client's error", err)
	}
}

// The change feed reads page 1 only, sent with the stored ETag, so the ETag it
// answers is that one page's, which is the whole read: it may be kept.
func TestPullSyncTask_ETagOnlyFromTheSinglePageRead(t *testing.T) {
	repo := &pullClaim().Repo
	ctx := context.Background()

	t.Run("the change feed", func(t *testing.T) {
		client := &fakePullsClient{page: github.PullPage{Pulls: []model.GitHubPull{{Number: 4}}, ETag: `W/"e1"`}}
		s := newPullSession(client, repo, "t")
		pulls, etag, notModified, err := s.ListUpdated(ctx, `W/"e0"`)
		if err != nil {
			t.Fatal(err)
		}
		if len(pulls) != 1 || etag != `W/"e1"` || notModified {
			t.Errorf("ListUpdated = (%+v, %q, %v), want the page's rows and its ETag", pulls, etag, notModified)
		}
		want := github.PullListQuery{State: "all", UpdatedDesc: true, PerPage: 100, ETag: `W/"e0"`}
		if len(client.lists) != 1 || client.lists[0] != want {
			t.Errorf("queries = %+v, want one page: %+v", client.lists, want)
		}
	})

	t.Run("the change feed unchanged", func(t *testing.T) {
		client := &fakePullsClient{page: github.PullPage{NotModified: true, ETag: `W/"e0"`}}
		_, _, notModified, err := newPullSession(client, repo, "t").ListUpdated(ctx, `W/"e0"`)
		if err != nil || !notModified {
			t.Errorf("ListUpdated = (notModified %v, %v), want not modified", notModified, err)
		}
	})

	t.Run("the change feed failing", func(t *testing.T) {
		client := &fakePullsClient{listErr: vcs.ErrAuth}
		_, etag, _, err := newPullSession(client, repo, "t").ListUpdated(ctx, `W/"e0"`)
		if !errors.Is(err, vcs.ErrAuth) || etag != "" {
			t.Errorf("ListUpdated = (%q, %v), want no ETag and the client's error", etag, err)
		}
	})

}

func TestPullSyncTask_LostLeaseDropsTheResult(t *testing.T) {
	var buf bytes.Buffer
	store := &fakePullSyncStore{claims: []*model.PullSyncClaim{pullClaim()}, recordErr: model.ErrNotFound}
	runPullTask(t, newTestPullTask(store, &fakePullsClient{}, fakeCreds{token: "t"}, &fakePullSyncer{}, zerolog.New(&buf)))

	if n := len(store.recorded()); n != 1 {
		t.Errorf("RecordResult calls = %d, want 1", n)
	}
	if out := buf.String(); strings.Contains(out, `"level":"error"`) || !strings.Contains(out, "lease was lost") {
		t.Errorf("log = %s, want an info line about the lost lease and no error", out)
	}

	t.Run("a failed record is logged", func(t *testing.T) {
		var buf bytes.Buffer
		store := &fakePullSyncStore{claims: []*model.PullSyncClaim{pullClaim()}, recordErr: errors.New("database down")}
		runPullTask(t, newTestPullTask(store, &fakePullsClient{}, fakeCreds{token: "t"}, &fakePullSyncer{}, zerolog.New(&buf)))
		if out := buf.String(); !strings.Contains(out, `"level":"error"`) || !strings.Contains(out, "database down") {
			t.Errorf("log = %s, want the failed record logged as an error", out)
		}
	})
}

func TestPullSyncTask_ShutdownRecordsNothing(t *testing.T) {
	var buf bytes.Buffer
	store := &fakePullSyncStore{claims: []*model.PullSyncClaim{pullClaim()}}
	syncer := &fakePullSyncer{block: true, started: make(chan struct{}, 1)}
	task := newTestPullTask(store, &fakePullsClient{}, fakeCreds{token: "t"}, syncer, zerolog.New(&buf))

	done := make(chan error, 1)
	go func() { done <- task.Run(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run blocked on an in-flight sync")
	}
	<-syncer.started

	stopped := make(chan struct{})
	go func() { task.Shutdown(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Shutdown did not cancel the in-flight sync")
	}
	if n := len(store.recorded()); n != 0 {
		t.Errorf("a sync cancelled by shutdown recorded %d results", n)
	}
	if out := buf.String(); strings.Contains(out, `"level":"warn"`) || !strings.Contains(out, "cancelled by shutdown") {
		t.Errorf("log = %s, want only the shutdown line", out)
	}
	claims := store.claimCount()
	if err := task.Run(context.Background()); err != nil || store.claimCount() != claims {
		t.Errorf("Run after Shutdown: err=%v, claims %d -> %d, want none", err, claims, store.claimCount())
	}
}

// A slot that finished a sync claims the next itself; a failure there is
// logged, ends the slot's loop and records nothing more.
func TestPullSyncTask_ClaimNextFailureIsLogged(t *testing.T) {
	var buf bytes.Buffer
	store := &fakePullSyncStore{claims: []*model.PullSyncClaim{pullClaim()}, emptyErr: errors.New("database down")}
	release := make(chan struct{})
	// The sync waits until Run has returned, so only the slot's own loop
	// claims next. One slot: Run finds the pool full rather than claiming.
	syncer := &fakePullSyncer{fn: func(context.Context, service.PullRequestGitHubSession) { <-release }}
	cfg := testPullCfg()
	cfg.Concurrency = 1
	task := NewPullSyncTask(store, &fakePullsClient{}, fakeCreds{token: "t"}, syncer, cfg, zerolog.New(&buf))
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	close(release)
	task.wait()

	if n := len(store.recorded()); n != 1 {
		t.Errorf("records = %d, want the one claimed sync's", n)
	}
	if n := store.claimCount(); n != 2 {
		t.Errorf("claims = %d, want the first and the failed next", n)
	}
	if out := buf.String(); !strings.Contains(out, `"level":"error"`) || !strings.Contains(out, "claiming next due pull request sync failed") ||
		!strings.Contains(out, "database down") {
		t.Errorf("log = %s, want the failed claim logged as an error", out)
	}
}

func TestPullSyncTask_ConcurrencyAtLeastOne(t *testing.T) {
	for _, n := range []int{0, -3} {
		cfg := testPullCfg()
		cfg.Concurrency = n
		task := NewPullSyncTask(&fakePullSyncStore{}, &fakePullsClient{}, fakeCreds{}, &fakePullSyncer{}, cfg, zerolog.Nop())
		if task.cfg.Concurrency != 1 || cap(task.slots) != 1 {
			t.Errorf("Concurrency %d: got %d with %d slots, want 1 and 1", n, task.cfg.Concurrency, cap(task.slots))
		}
	}
}

func TestPullSyncTask_ClaimFailure(t *testing.T) {
	store := &fakePullSyncStore{claimErr: errors.New("database down")}
	task := newTestPullTask(store, &fakePullsClient{}, fakeCreds{token: "t"}, &fakePullSyncer{}, zerolog.Nop())
	err := task.Run(context.Background())
	task.wait()
	if err == nil || !strings.Contains(err.Error(), "database down") {
		t.Errorf("Run = %v, want the claim's error", err)
	}
}

// Run returns while syncs run, and never starts more than Concurrency at once.
func TestPullSyncTask_PoolIsBounded(t *testing.T) {
	store := &fakePullSyncStore{claims: []*model.PullSyncClaim{pullClaim(), pullClaim(), pullClaim()}}
	syncer := &fakePullSyncer{block: true, started: make(chan struct{}, 3)}
	task := newTestPullTask(store, &fakePullsClient{}, fakeCreds{token: "t"}, syncer, zerolog.Nop())
	if err := task.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-syncer.started
	<-syncer.started
	if n := store.claimCount(); n != testPullCfg().Concurrency {
		t.Errorf("claims = %d with the pool full, want %d", n, testPullCfg().Concurrency)
	}
	if err := task.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := store.claimCount(); n != testPullCfg().Concurrency {
		t.Errorf("claims = %d after a Run with the pool full, want %d", n, testPullCfg().Concurrency)
	}
	task.Shutdown()
}
