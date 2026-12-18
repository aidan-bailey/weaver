package workers

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

type sendFinish struct {
	id       uuid.UUID
	attempts int
	state    string
	errorKey string // "" for a nil key
	detail   string
}

type fakeSendStore struct {
	mu        sync.Mutex
	rows      []*model.RepoSend
	lease     time.Duration
	claimErr  error
	finishErr error
	finishes  []sendFinish
}

func (s *fakeSendStore) Claim(_ context.Context, lease time.Duration) (*model.RepoSend, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lease = lease
	if s.claimErr != nil {
		return nil, s.claimErr
	}
	if len(s.rows) == 0 {
		return nil, nil
	}
	r := s.rows[0]
	s.rows = s.rows[1:]
	return r, nil
}

func (s *fakeSendStore) Finish(_ context.Context, id uuid.UUID, attempts int, state string, errorKey *string, detail string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := sendFinish{id: id, attempts: attempts, state: state, detail: detail}
	if errorKey != nil {
		f.errorKey = *errorKey
	}
	s.finishes = append(s.finishes, f)
	return s.finishErr
}

func (s *fakeSendStore) finished() []sendFinish {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]sendFinish(nil), s.finishes...)
}

type fakeSendRepos struct {
	repo *model.SourceRepo // returned for every ID
	err  error
}

func (r fakeSendRepos) GetByID(_ context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	if r.err != nil {
		return nil, r.err
	}
	cp := *r.repo
	cp.ID = id
	return &cp, nil
}

type sendCall struct {
	dir, token string
	req        gitmirror.SendRequest
}

type fakeSendGit struct {
	mu      sync.Mutex
	calls   []sendCall
	running int
	maxRun  int
	started chan struct{}                                                                 // one value per Send that starts, when set
	fn      func(ctx context.Context, dir, token string, req gitmirror.SendRequest) error // the Send's body, when set
}

func (g *fakeSendGit) Send(ctx context.Context, dir, token string, req gitmirror.SendRequest) error {
	g.mu.Lock()
	g.calls = append(g.calls, sendCall{dir, token, req})
	g.running++
	g.maxRun = max(g.maxRun, g.running)
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.running--
		g.mu.Unlock()
	}()
	if g.started != nil {
		g.started <- struct{}{}
	}
	if g.fn != nil {
		return g.fn(ctx, dir, token, req)
	}
	return nil
}

func (g *fakeSendGit) sent() []sendCall {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]sendCall(nil), g.calls...)
}

type fakeSendSyncer struct {
	mu  sync.Mutex
	ids []uuid.UUID
	err error
}

func (s *fakeSendSyncer) RequestSync(_ context.Context, id uuid.UUID) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ids = append(s.ids, id)
	return true, s.err
}

func (s *fakeSendSyncer) requested() []uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uuid.UUID(nil), s.ids...)
}

const (
	sendCommit   = "0123456789abcdef0123456789abcdef01234567"
	sendUpstream = "89abcdef0123456789abcdef0123456789abcdef"
)

func sendRow(branch string, upstream *string) *model.RepoSend {
	return &model.RepoSend{
		ID: uuid.New(), RepositoryID: uuid.New(), Branch: branch, Commit: sendCommit,
		ExpectedUpstream: upstream, State: model.RepoSendSending, Attempts: 1,
	}
}

func githubRepo() *model.SourceRepo {
	return &model.SourceRepo{Provider: model.SourceRepoProviderGitHub, URL: "https://github.com/acme/api"}
}

type sendHarness struct {
	store  *fakeSendStore
	git    *fakeSendGit
	syncs  *fakeSendSyncer
	repos  fakeSendRepos
	creds  fakeCreds
	cfg    SendConfig
	logbuf *bytes.Buffer
}

func newSendHarness(t *testing.T, rows ...*model.RepoSend) *sendHarness {
	t.Helper()
	return &sendHarness{
		store:  &fakeSendStore{rows: rows},
		git:    &fakeSendGit{},
		syncs:  &fakeSendSyncer{},
		repos:  fakeSendRepos{repo: githubRepo()},
		creds:  fakeCreds{token: "ghs_tok"},
		cfg:    SendConfig{Dir: t.TempDir(), Timeout: 10 * time.Second, Concurrency: 1},
		logbuf: &bytes.Buffer{},
	}
}

func (h *sendHarness) task() *SendTask {
	return NewSendTask(h.store, h.repos, h.git, h.creds, h.syncs, h.cfg, zerolog.New(h.logbuf))
}

// await receives n values from ch or fails the test.
func awaitN(t *testing.T, ch <-chan struct{}, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for Send %d of %d to start", i+1, n)
		}
	}
}

func TestSendErrorKey(t *testing.T) {
	tests := []struct {
		name        string
		err         error
		key, detail string
	}{
		{"credential error", &CredentialError{Key: "repo_app_unavailable", Err: errors.New("x")}, "repo_app_unavailable", ""},
		{"wrapped credential error", fmt.Errorf("w: %w", &CredentialError{Key: "repo_auth_failed", Err: errors.New("x")}), "repo_auth_failed", ""},
		{"read refused", vcs.ErrAuth, "repo_auth_failed", ""},
		{"no write access", gitmirror.ErrSendNoWriteAccess, "send_no_write_access", ""},
		{"upstream moved", fmt.Errorf("w: %w", gitmirror.ErrSendUpstreamMoved), "send_upstream_moved", ""},
		{"branch moved", gitmirror.ErrSendBranchMoved, "send_branch_moved", ""},
		{"protected", &gitmirror.SendRejectedError{Protected: true, Detail: "x"}, "send_branch_protected", "x"},
		{"refused", &gitmirror.SendRejectedError{Detail: "x"}, "send_refused", "x"},
		{"git timeout", gitmirror.ErrTimeout, "send_timeout", ""},
		{"deadline", context.DeadlineExceeded, "send_timeout", ""},
		{"host blocked", gitmirror.ErrHostBlocked, "mirror_host_blocked", ""},
		{"not found", vcs.ErrNotFound, "repo_not_found", ""},
		{"repository row gone", fmt.Errorf("loading repository: %w", errSendRepoNotFound), "repo_not_found", ""},
		{"a not found that is not the repository's", fmt.Errorf("loading: %w", model.ErrNotFound), "send_failed", ""},
		{"installation token could not be minted", &CredentialError{Key: "repo_fetch_failed", Err: errors.New("x")}, "send_failed", ""},
		{"rate limited while minting a token", &CredentialError{Key: "repo_rate_limited", Err: vcs.ErrRateLimited}, "repo_rate_limited", ""},
		{"rate limited", vcs.ErrRateLimited, "repo_rate_limited", ""},
		{"anything else", errors.New("boom"), "send_failed", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key, detail := sendErrorKey(tt.err)
			if key != tt.key || detail != tt.detail {
				t.Errorf("sendErrorKey(%v) = (%q, %q), want (%q, %q)", tt.err, key, detail, tt.key, tt.detail)
			}
		})
	}
}

func TestSendTask_Sent(t *testing.T) {
	up := sendUpstream
	row := sendRow("feature", &up)
	h := newSendHarness(t, row)
	task := h.task()

	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()

	wantDir := filepath.Join(h.cfg.Dir, row.RepositoryID.String()+".git")
	calls := h.git.sent()
	if len(calls) != 1 || calls[0].dir != wantDir || calls[0].token != "ghs_tok" ||
		calls[0].req != (gitmirror.SendRequest{Branch: "feature", Commit: sendCommit, ExpectedUpstream: sendUpstream}) {
		t.Fatalf("Send calls = %+v", calls)
	}
	if got := h.store.finished(); len(got) != 1 || got[0] != (sendFinish{id: row.ID, attempts: 1, state: model.RepoSendSent}) {
		t.Errorf("finishes = %+v, want one sent", got)
	}
	if got := h.syncs.requested(); len(got) != 1 || got[0] != row.RepositoryID {
		t.Errorf("RequestSync = %v, want the repository once", got)
	}
	if h.store.lease != h.cfg.Timeout+time.Minute {
		t.Errorf("lease = %v, want timeout + 1m", h.store.lease)
	}
}

func TestSendTask_NewBranchHasEmptyExpectedUpstream(t *testing.T) {
	h := newSendHarness(t, sendRow("fresh", nil))
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	if calls := h.git.sent(); len(calls) != 1 || calls[0].req.ExpectedUpstream != "" {
		t.Errorf("Send calls = %+v, want an empty ExpectedUpstream", calls)
	}
}

func TestSendTask_NoCredential(t *testing.T) {
	row := sendRow("feature", nil)
	h := newSendHarness(t, row)
	h.creds = fakeCreds{}
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	if got := h.store.finished(); len(got) != 1 || got[0].state != model.RepoSendFailed || got[0].errorKey != "send_no_credential" {
		t.Errorf("finishes = %+v, want failed send_no_credential", got)
	}
	if len(h.git.sent()) != 0 {
		t.Error("Send was called without a credential")
	}
}

func TestSendTask_CredentialError(t *testing.T) {
	h := newSendHarness(t, sendRow("feature", nil))
	h.creds = fakeCreds{err: &CredentialError{Key: "repo_app_unavailable", Err: errors.New("no app")}}
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	if got := h.store.finished(); len(got) != 1 || got[0].errorKey != "repo_app_unavailable" {
		t.Errorf("finishes = %+v, want repo_app_unavailable", got)
	}
	if len(h.git.sent()) != 0 {
		t.Error("Send was called after a credential error")
	}
}

func TestSendTask_NotGitHub(t *testing.T) {
	h := newSendHarness(t, sendRow("feature", nil))
	h.repos = fakeSendRepos{repo: &model.SourceRepo{Provider: model.SourceRepoProviderGeneric, URL: "https://git.example.com/a/b"}}
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	if got := h.store.finished(); len(got) != 1 || got[0].state != model.RepoSendFailed || got[0].errorKey != "send_provider_unsupported" {
		t.Errorf("finishes = %+v, want failed send_provider_unsupported", got)
	}
	if len(h.git.sent()) != 0 {
		t.Error("Send was called for a generic repository")
	}
}

func TestSendTask_RepositoryGone(t *testing.T) {
	h := newSendHarness(t, sendRow("feature", nil))
	h.repos = fakeSendRepos{err: model.ErrNotFound}
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	if got := h.store.finished(); len(got) != 1 || got[0].state != model.RepoSendFailed || got[0].errorKey != "repo_not_found" {
		t.Errorf("finishes = %+v, want failed repo_not_found", got)
	}
	if len(h.git.sent()) != 0 {
		t.Error("Send was called for a missing repository")
	}
}

func TestSendTask_RepositoryLookupFails(t *testing.T) {
	h := newSendHarness(t, sendRow("feature", nil))
	h.repos = fakeSendRepos{err: errors.New("db down")}
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	if got := h.store.finished(); len(got) != 1 || got[0].errorKey != "send_failed" {
		t.Errorf("finishes = %+v, want failed send_failed", got)
	}
}

func TestSendTask_UpstreamMovedRequestsASync(t *testing.T) {
	row := sendRow("feature", nil)
	h := newSendHarness(t, row)
	h.git.fn = func(context.Context, string, string, gitmirror.SendRequest) error {
		return fmt.Errorf("main is at x: %w", gitmirror.ErrSendUpstreamMoved)
	}
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	if got := h.store.finished(); len(got) != 1 || got[0].state != model.RepoSendFailed || got[0].errorKey != "send_upstream_moved" {
		t.Errorf("finishes = %+v, want failed send_upstream_moved", got)
	}
	if got := h.syncs.requested(); len(got) != 1 || got[0] != row.RepositoryID {
		t.Errorf("RequestSync = %v, want the repository once", got)
	}
}

func TestSendTask_OtherFailuresRequestNoSync(t *testing.T) {
	h := newSendHarness(t, sendRow("feature", nil))
	h.git.fn = func(context.Context, string, string, gitmirror.SendRequest) error {
		return gitmirror.ErrSendNoWriteAccess
	}
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	if got := h.store.finished(); len(got) != 1 || got[0].errorKey != "send_no_write_access" {
		t.Errorf("finishes = %+v, want send_no_write_access", got)
	}
	if got := h.syncs.requested(); len(got) != 0 {
		t.Errorf("RequestSync = %v, want none", got)
	}
}

func TestSendTask_SyncRequestFailureIsNotTheSendsFailure(t *testing.T) {
	h := newSendHarness(t, sendRow("feature", nil))
	h.syncs.err = errors.New("db down")
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	if got := h.store.finished(); len(got) != 1 || got[0].state != model.RepoSendSent {
		t.Errorf("finishes = %+v, want sent", got)
	}
	if !strings.Contains(h.logbuf.String(), "requesting a mirror sync failed") {
		t.Errorf("the failed sync request was not logged: %s", h.logbuf.String())
	}
}

func TestSendTask_RejectionKeepsDetail(t *testing.T) {
	h := newSendHarness(t, sendRow("feature", nil))
	h.git.fn = func(context.Context, string, string, gitmirror.SendRequest) error {
		return &gitmirror.SendRejectedError{Detail: "remote: file too large"}
	}
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	got := h.store.finished()
	if len(got) != 1 || got[0].state != model.RepoSendFailed || got[0].errorKey != "send_refused" || got[0].detail != "remote: file too large" {
		t.Errorf("finishes = %+v, want failed send_refused with the detail", got)
	}
}

func TestSendTask_RunDoesNotWait(t *testing.T) {
	h := newSendHarness(t, sendRow("feature", nil))
	release := make(chan struct{})
	h.git.started = make(chan struct{}, 1)
	h.git.fn = func(ctx context.Context, _, _ string, _ gitmirror.SendRequest) error {
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	}
	task := h.task()
	t.Cleanup(task.Shutdown)

	done := make(chan error, 1)
	go func() { done <- task.Run(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run waited for the push")
	}
	awaitN(t, h.git.started, 1)
	if len(h.store.finished()) != 0 {
		t.Fatal("a send was recorded before its push ended")
	}
	close(release)
	task.wait()
	if got := h.store.finished(); len(got) != 1 || got[0].state != model.RepoSendSent {
		t.Errorf("finishes = %+v, want sent", got)
	}
}

func TestSendTask_PoolIsBounded(t *testing.T) {
	h := newSendHarness(t, sendRow("a", nil), sendRow("b", nil), sendRow("c", nil))
	h.cfg.Concurrency = 2
	gate := make(chan struct{})
	h.git.started = make(chan struct{}, 3)
	h.git.fn = func(ctx context.Context, _, _ string, _ gitmirror.SendRequest) error {
		select {
		case <-gate:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	task := h.task()
	t.Cleanup(task.Shutdown)

	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	awaitN(t, h.git.started, 2)
	select {
	case <-h.git.started:
		t.Fatal("a third push started while two were running")
	case <-time.After(150 * time.Millisecond):
	}
	gate <- struct{}{} // one push ends: its slot claims the third row
	awaitN(t, h.git.started, 1)
	gate <- struct{}{}
	gate <- struct{}{}
	task.wait()

	if h.git.maxRun != 2 {
		t.Errorf("most pushes at once = %d, want 2", h.git.maxRun)
	}
	if got := h.store.finished(); len(got) != 3 {
		t.Errorf("finishes = %+v, want 3", got)
	}
}

func TestSendTask_ShutdownRecordsNothing(t *testing.T) {
	h := newSendHarness(t, sendRow("feature", nil))
	h.git.started = make(chan struct{}, 1)
	h.git.fn = func(ctx context.Context, _, _ string, _ gitmirror.SendRequest) error {
		<-ctx.Done()
		return ctx.Err()
	}
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	awaitN(t, h.git.started, 1)

	task.Shutdown()

	if got := h.store.finished(); len(got) != 0 {
		t.Errorf("finishes = %+v, want none after shutdown", got)
	}
	if err := task.Run(context.Background()); err != nil {
		t.Errorf("Run after Shutdown: %v", err)
	}
	if n := len(h.git.sent()); n != 1 {
		t.Errorf("Send ran %d times, want 1", n)
	}
}

func TestSendTask_LostClaimIsNotAnError(t *testing.T) {
	first, second := sendRow("a", nil), sendRow("b", nil)
	h := newSendHarness(t, first, second)
	h.store.finishErr = model.ErrNotFound
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	if got := h.git.sent(); len(got) != 2 {
		t.Errorf("Send ran %d times, want 2: the pool goes on after a lost claim", len(got))
	}
	if !strings.Contains(h.logbuf.String(), "lease was lost") || strings.Contains(h.logbuf.String(), `"level":"error"`) {
		t.Errorf("a lost claim should be logged below error level: %s", h.logbuf.String())
	}
}

func TestSendTask_FinishFailureIsLogged(t *testing.T) {
	h := newSendHarness(t, sendRow("a", nil))
	h.store.finishErr = errors.New("db down")
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	if !strings.Contains(h.logbuf.String(), "recording send result failed") {
		t.Errorf("the failed Finish was not logged: %s", h.logbuf.String())
	}
}

func TestSendTask_PushTimeout(t *testing.T) {
	h := newSendHarness(t, sendRow("feature", nil))
	h.cfg.Timeout = 50 * time.Millisecond
	h.git.fn = func(ctx context.Context, _, _ string, _ gitmirror.SendRequest) error {
		<-ctx.Done()
		return ctx.Err()
	}
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	if got := h.store.finished(); len(got) != 1 || got[0].state != model.RepoSendFailed || got[0].errorKey != "send_timeout" {
		t.Errorf("finishes = %+v, want failed send_timeout", got)
	}
}

func TestSendTask_ClaimFailure(t *testing.T) {
	h := newSendHarness(t)
	h.store.claimErr = errors.New("db down")
	task := h.task()
	err := task.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "claiming") {
		t.Errorf("Run = %v, want a claiming error", err)
	}
	task.wait()
}

func TestSendTask_NothingDue(t *testing.T) {
	h := newSendHarness(t)
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(h.git.sent()) != 0 || len(h.store.finished()) != 0 {
		t.Error("something ran with nothing due")
	}
}

func TestSendTask_NeverLogsTheToken(t *testing.T) {
	// An error that holds the token in each form gitmirror scrubs: the task
	// scrubs what it logs itself, as an error from Resolve or the database
	// never passed through gitmirror.
	const token = "ghs_tok"
	h := newSendHarness(t, sendRow("feature", nil))
	h.git.fn = func(context.Context, string, string, gitmirror.SendRequest) error {
		return fmt.Errorf("git push failed: %s / %s / %s", token,
			base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)), url.QueryEscape(token))
	}
	task := h.task()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	logged := h.logbuf.String()
	if !strings.Contains(logged, "send failed") || !strings.Contains(logged, "***") {
		t.Errorf("the log should hold the failure with the token as ***: %s", logged)
	}
	for _, form := range []string{token, base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))} {
		if strings.Contains(logged, form) {
			t.Errorf("the log holds %q: %s", form, logged)
		}
	}
}

func TestSendTask_ANotFoundThatIsNotTheRepositoryIsSendFailed(t *testing.T) {
	// model.ErrNotFound is the repository's only where the repository is loaded.
	t.Run("from the credential", func(t *testing.T) {
		h := newSendHarness(t, sendRow("feature", nil))
		h.creds = fakeCreds{err: model.ErrNotFound}
		task := h.task()
		if err := task.Run(context.Background()); err != nil {
			t.Fatalf("Run: %v", err)
		}
		task.wait()
		if got := h.store.finished(); len(got) != 1 || got[0].errorKey != "send_failed" {
			t.Errorf("finishes = %+v, want failed send_failed", got)
		}
	})
	t.Run("from the push", func(t *testing.T) {
		h := newSendHarness(t, sendRow("feature", nil))
		h.git.fn = func(context.Context, string, string, gitmirror.SendRequest) error {
			return fmt.Errorf("reading the copy: %w", model.ErrNotFound)
		}
		task := h.task()
		if err := task.Run(context.Background()); err != nil {
			t.Fatalf("Run: %v", err)
		}
		task.wait()
		if got := h.store.finished(); len(got) != 1 || got[0].errorKey != "send_failed" {
			t.Errorf("finishes = %+v, want failed send_failed", got)
		}
	})
}

// fakeSendPullSync records the pull sync requests a SendTask makes.
type fakeSendPullSync struct {
	mu      sync.Mutex
	repoIDs [][]uuid.UUID
	minAges []time.Duration
	err     error
}

func (p *fakeSendPullSync) RequestSync(_ context.Context, repoIDs []uuid.UUID, minAge time.Duration) (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.repoIDs = append(p.repoIDs, repoIDs)
	p.minAges = append(p.minAges, minAge)
	return int64(len(repoIDs)), p.err
}

func (p *fakeSendPullSync) requested() ([][]uuid.UUID, []time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([][]uuid.UUID(nil), p.repoIDs...), append([]time.Duration(nil), p.minAges...)
}

// A send made for a pull request asks repository.pulls to read the repository
// once it has finished, sent or failed, so the pull request's next step does
// not wait a whole interval. A pressed send requests none, and a failed
// request is only logged.
func TestSendTask_FinishedPullRequestSendRequestsAPullSync(t *testing.T) {
	forPullRequest := func() *model.RepoSend {
		row := sendRow("feature", nil)
		prID := uuid.New()
		row.PullRequestID = &prID
		return row
	}
	tests := []struct {
		name    string
		row     *model.RepoSend
		pushErr error
		want    bool
	}{
		{"sent", forPullRequest(), nil, true},
		{"failed", forPullRequest(), gitmirror.ErrSendNoWriteAccess, true},
		{"pressed", sendRow("feature", nil), nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newSendHarness(t, tt.row)
			h.git.fn = func(context.Context, string, string, gitmirror.SendRequest) error { return tt.pushErr }
			pulls := &fakeSendPullSync{}
			task := h.task()
			task.SetPullSync(pulls)
			if err := task.Run(context.Background()); err != nil {
				t.Fatalf("Run: %v", err)
			}
			task.wait()

			if got := h.store.finished(); len(got) != 1 {
				t.Fatalf("finishes = %+v, want one", got)
			}
			ids, ages := pulls.requested()
			switch {
			case tt.want && (len(ids) != 1 || len(ids[0]) != 1 || ids[0][0] != tt.row.RepositoryID || ages[0] != 0):
				t.Errorf("pull sync requests = %v (min ages %v), want one for %v at min age 0", ids, ages, tt.row.RepositoryID)
			case !tt.want && len(ids) != 0:
				t.Errorf("pull sync requests = %v, want none for a pressed send", ids)
			}
		})
	}

	t.Run("a failed request is only logged", func(t *testing.T) {
		h := newSendHarness(t, forPullRequest())
		pulls := &fakeSendPullSync{err: errors.New("pull sync down")}
		task := h.task()
		task.SetPullSync(pulls)
		if err := task.Run(context.Background()); err != nil {
			t.Fatalf("Run: %v", err)
		}
		task.wait()
		if got := h.store.finished(); len(got) != 1 || got[0].state != model.RepoSendSent {
			t.Errorf("finishes = %+v, want one sent", got)
		}
		if !strings.Contains(h.logbuf.String(), "pull sync down") {
			t.Errorf("log = %s, want the failed request logged", h.logbuf.String())
		}
	})

	t.Run("without a pull sync nothing is requested", func(t *testing.T) {
		h := newSendHarness(t, forPullRequest())
		task := h.task()
		if err := task.Run(context.Background()); err != nil {
			t.Fatalf("Run: %v", err)
		}
		task.wait()
		if got := h.store.finished(); len(got) != 1 {
			t.Errorf("finishes = %+v, want one", got)
		}
	})
}
