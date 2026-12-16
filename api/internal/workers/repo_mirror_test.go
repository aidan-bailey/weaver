package workers

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/codeintel/manifest"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

type fakeMirrorStore struct {
	mu          sync.Mutex
	claims      []*model.MirrorClaim
	claimCalls  int
	staleBefore time.Time
	lease       time.Duration
	results     map[uuid.UUID]model.MirrorSyncResult
	tokens      map[uuid.UUID]uuid.UUID
	recordErr   error
	claimErr    error
	prunableErr error
	idsErr      error
	prunable    []uuid.UUID
	ids         map[uuid.UUID]bool
	deleted     []uuid.UUID
	codeIntel   []model.CodeIntelligenceRepo
	codeIntelEr error
}

func newFakeMirrorStore(claims ...*model.MirrorClaim) *fakeMirrorStore {
	return &fakeMirrorStore{claims: claims, results: map[uuid.UUID]model.MirrorSyncResult{}, tokens: map[uuid.UUID]uuid.UUID{}, ids: map[uuid.UUID]bool{}}
}

func (s *fakeMirrorStore) ClaimDue(_ context.Context, staleBefore time.Time, lease time.Duration) (*model.MirrorClaim, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.claimCalls++
	s.staleBefore, s.lease = staleBefore, lease
	if s.claimErr != nil {
		return nil, s.claimErr
	}
	if len(s.claims) == 0 {
		return nil, nil
	}
	c := s.claims[0]
	s.claims = s.claims[1:]
	return c, nil
}

func (s *fakeMirrorStore) RecordResult(_ context.Context, id, token uuid.UUID, res model.MirrorSyncResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recordErr != nil {
		return s.recordErr
	}
	s.results[id] = res
	s.tokens[id] = token
	return nil
}

func (s *fakeMirrorStore) ListPrunable(context.Context) ([]uuid.UUID, error) {
	return s.prunable, s.prunableErr
}

func (s *fakeMirrorStore) Delete(_ context.Context, id uuid.UUID) error {
	s.deleted = append(s.deleted, id)
	return nil
}

func (s *fakeMirrorStore) ListIDs(context.Context) (map[uuid.UUID]bool, error) {
	return s.ids, s.idsErr
}

func (s *fakeMirrorStore) ListCodeIntelligence(context.Context) ([]model.CodeIntelligenceRepo, error) {
	return s.codeIntel, s.codeIntelEr
}

func (s *fakeMirrorStore) result(id uuid.UUID) (model.MirrorSyncResult, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.results[id]
	return r, ok
}

type fakeMirrorGit struct {
	mu                         sync.Mutex
	ensureErr, fetchErr, inErr error
	info                       model.MirrorInfo
	block                      chan struct{} // when set, Fetch waits on it or ctx
	started                    chan uuid.UUID
	calls                      []string
	hasOwnWork                 map[string]bool // by mirror directory
	ownWorkErr                 error
}

func (g *fakeMirrorGit) record(s string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, s)
}

func (g *fakeMirrorGit) Ensure(_ context.Context, dir, url string) error {
	g.record("ensure " + dir + " " + url)
	return g.ensureErr
}

func (g *fakeMirrorGit) Fetch(ctx context.Context, dir, token string) error {
	g.record("fetch " + dir + " " + token)
	if g.started != nil {
		g.started <- uuid.MustParse(strings.TrimSuffix(filepath.Base(dir), ".git"))
	}
	if g.block != nil {
		select {
		case <-g.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return g.fetchErr
}

func (g *fakeMirrorGit) Inspect(_ context.Context, dir string) (model.MirrorInfo, error) {
	g.record("inspect " + dir)
	return g.info, g.inErr
}

func (g *fakeMirrorGit) HasOwnWork(_ context.Context, dir string) (bool, error) {
	g.record("hasownwork " + dir)
	return g.hasOwnWork[dir], g.ownWorkErr
}

func (g *fakeMirrorGit) ownWorkChecks() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, c := range g.calls {
		if strings.HasPrefix(c, "hasownwork ") {
			n++
		}
	}
	return n
}

type fakeCreds struct {
	token string
	err   error
}

func (c fakeCreds) Resolve(context.Context, *model.SourceRepo) (string, error) { return c.token, c.err }

func mirrorClaim() *model.MirrorClaim {
	return &model.MirrorClaim{Repo: model.SourceRepo{ID: uuid.New(), URL: "https://github.com/acme/api"}, Token: uuid.New()}
}

func testMirrorCfg(dir string) MirrorConfig {
	return MirrorConfig{Dir: dir, SyncInterval: 15 * time.Minute, FetchTimeout: 10 * time.Minute, Concurrency: 2}
}

func newTestMirrorTask(store mirrorStore, git mirrorGit, creds credentialResolver, cfg MirrorConfig, logger zerolog.Logger) *MirrorTask {
	t := NewMirrorTask(store, git, creds, cfg, logger)
	t.now = func() time.Time { return srFixedNow }
	return t
}

func TestMirrorTask_RecordsSuccess(t *testing.T) {
	dir := t.TempDir()
	claim := mirrorClaim()
	store := newFakeMirrorStore(claim)
	info := model.MirrorInfo{DefaultBranch: "main", HeadSHA: "abc", BranchCount: 2, SizeBytes: 2048}
	git := &fakeMirrorGit{info: info}
	task := newTestMirrorTask(store, git, fakeCreds{token: "ghs_x"}, testMirrorCfg(dir), zerolog.Nop())

	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()

	repoDir := filepath.Join(dir, claim.Repo.ID.String()+".git")
	want := []string{"ensure " + repoDir + " https://github.com/acme/api", "fetch " + repoDir + " ghs_x", "inspect " + repoDir}
	if strings.Join(git.calls, "|") != strings.Join(want, "|") {
		t.Errorf("git calls = %v, want %v", git.calls, want)
	}
	res, ok := store.result(claim.Repo.ID)
	if !ok || res.Status != model.MirrorStatusOK || res.Info == nil || *res.Info != info || res.ErrorKey != nil {
		t.Fatalf("result = %+v, want ok with info", res)
	}
	if store.tokens[claim.Repo.ID] != claim.Token {
		t.Error("RecordResult did not carry the claim's token")
	}
	if !store.staleBefore.Equal(srFixedNow.Add(-15*time.Minute)) || store.lease != 11*time.Minute {
		t.Errorf("ClaimDue(staleBefore=%v, lease=%v)", store.staleBefore, store.lease)
	}
}

func TestMirrorTask_ErrorKeys(t *testing.T) {
	tests := []struct {
		name  string
		creds fakeCreds
		git   *fakeMirrorGit
		want  string
	}{
		{"credential", fakeCreds{err: &CredentialError{Key: model.SourceRepoErrAppUnavailable, Err: vcs.ErrInstallationGone}}, &fakeMirrorGit{}, model.SourceRepoErrAppUnavailable},
		{"credential lookup", fakeCreds{err: errors.New("db down")}, &fakeMirrorGit{}, model.SourceRepoErrFetchFailed},
		{"timeout", fakeCreds{}, &fakeMirrorGit{fetchErr: gitmirror.ErrTimeout}, model.SourceRepoErrMirrorTimeout},
		{"host blocked", fakeCreds{}, &fakeMirrorGit{fetchErr: gitmirror.ErrHostBlocked}, model.SourceRepoErrMirrorHostBlocked},
		{"not found", fakeCreds{}, &fakeMirrorGit{fetchErr: vcs.ErrNotFound}, model.SourceRepoErrNotFound},
		{"auth", fakeCreds{}, &fakeMirrorGit{fetchErr: vcs.ErrAuth}, model.SourceRepoErrAuthFailed},
		{"other fetch", fakeCreds{}, &fakeMirrorGit{fetchErr: errors.New("early EOF")}, model.SourceRepoErrFetchFailed},
		{"ensure", fakeCreds{}, &fakeMirrorGit{ensureErr: errors.New("disk full")}, model.SourceRepoErrFetchFailed},
		{"inspect", fakeCreds{}, &fakeMirrorGit{inErr: errors.New("corrupt")}, model.SourceRepoErrFetchFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claim := mirrorClaim()
			store := newFakeMirrorStore(claim)
			task := newTestMirrorTask(store, tt.git, tt.creds, testMirrorCfg(t.TempDir()), zerolog.Nop())
			if err := task.Run(context.Background()); err != nil {
				t.Fatal(err)
			}
			task.wait()
			res, ok := store.result(claim.Repo.ID)
			if !ok || res.Status != model.MirrorStatusError || res.ErrorKey == nil || *res.ErrorKey != tt.want || res.Info != nil {
				t.Fatalf("result = %+v, want error %s without info", res, tt.want)
			}
		})
	}
}

func TestMirrorTask_RunDoesNotBlock(t *testing.T) {
	a, b, c := mirrorClaim(), mirrorClaim(), mirrorClaim()
	store := newFakeMirrorStore(a, b, c)
	git := &fakeMirrorGit{block: make(chan struct{}), started: make(chan uuid.UUID, 3)}
	task := newTestMirrorTask(store, git, fakeCreds{}, testMirrorCfg(t.TempDir()), zerolog.Nop())

	done := make(chan error, 1)
	go func() { done <- task.Run(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run blocked on in-flight fetches")
	}
	<-git.started
	<-git.started
	if store.claimCalls != 2 {
		t.Fatalf("ClaimDue called %d times with 2 slots, want 2", store.claimCalls)
	}

	git.block <- struct{}{} // finish one fetch, freeing a slot
	deadline := time.Now().Add(time.Second)
	for {
		if _, okA := store.result(a.Repo.ID); okA {
			break
		}
		if _, okB := store.result(b.Repo.ID); okB {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("finished fetch never recorded")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(10 * time.Millisecond) // let the finished goroutine release its slot
	if err := task.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := <-git.started; got != c.Repo.ID {
		t.Fatalf("third fetch started for %s, want %s", got, c.Repo.ID)
	}
	close(git.block)
	task.wait()
}

func TestMirrorTask_PruneSkipsLeased(t *testing.T) {
	dir := t.TempDir()
	prunable, kept, orphan, inFlightOrphan, inFlightPrunable := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{prunable, kept, orphan, inFlightOrphan, inFlightPrunable} {
		if err := os.Mkdir(filepath.Join(dir, id.String()+".git"), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{".tmp-fresh", ".tmp-stale", "not-a-mirror"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, ".tmp-stale"), old, old); err != nil {
		t.Fatal(err)
	}

	store := newFakeMirrorStore()
	store.prunable = []uuid.UUID{prunable, inFlightPrunable}
	store.ids = map[uuid.UUID]bool{prunable: true, kept: true, inFlightPrunable: true}
	task := newTestMirrorTask(store, &fakeMirrorGit{}, fakeCreds{}, testMirrorCfg(dir), zerolog.Nop())
	task.inFlight[inFlightOrphan] = true
	task.inFlight[inFlightPrunable] = true

	if err := task.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	exists := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
	for name, want := range map[string]bool{
		prunable.String() + ".git":         false,
		kept.String() + ".git":             true,
		orphan.String() + ".git":           false,
		inFlightOrphan.String() + ".git":   true,
		inFlightPrunable.String() + ".git": true,
		".tmp-fresh":                       true,
		".tmp-stale":                       false,
		"not-a-mirror":                     true,
	} {
		if got := exists(name); got != want {
			t.Errorf("%s exists = %v, want %v", name, got, want)
		}
	}
	if len(store.deleted) != 1 || store.deleted[0] != prunable {
		t.Errorf("deleted rows = %v, want only %s", store.deleted, prunable)
	}
}

func TestMirrorTask_StaleTokenWriteIsNoop(t *testing.T) {
	var buf bytes.Buffer
	store := newFakeMirrorStore(mirrorClaim())
	store.recordErr = model.ErrNotFound
	task := newTestMirrorTask(store, &fakeMirrorGit{}, fakeCreds{}, testMirrorCfg(t.TempDir()), zerolog.New(&buf))
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	task.wait()
	if !strings.Contains(buf.String(), "lease") || strings.Contains(buf.String(), `"level":"error"`) {
		t.Errorf("log = %s, want an info line about the lost lease and no error", buf.String())
	}
}

func TestMirrorTask_ShutdownCancelsInFlight(t *testing.T) {
	claim := mirrorClaim()
	store := newFakeMirrorStore(claim)
	git := &fakeMirrorGit{block: make(chan struct{}), started: make(chan uuid.UUID, 1)}
	task := newTestMirrorTask(store, git, fakeCreds{}, testMirrorCfg(t.TempDir()), zerolog.Nop())
	if err := task.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-git.started
	claimsBefore := store.claimCalls

	done := make(chan struct{})
	go func() { task.Shutdown(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Shutdown did not cancel the in-flight fetch")
	}
	if _, ok := store.result(claim.Repo.ID); ok {
		t.Error("a fetch cancelled by shutdown recorded a result; it should leave the lease to expire")
	}
	if err := task.Run(context.Background()); err != nil || store.claimCalls != claimsBefore {
		t.Errorf("Run after Shutdown: err=%v claimCalls=%d (was %d), want no new claims", err, store.claimCalls, claimsBefore)
	}
}

func TestMirrorTask_RunReportsErrors(t *testing.T) {
	boom := errors.New("db down")
	tests := []struct {
		name  string
		setup func(*fakeMirrorStore, *MirrorConfig)
		want  string
	}{
		{"prunable", func(s *fakeMirrorStore, _ *MirrorConfig) { s.prunableErr = boom }, "listing prunable mirrors"},
		{"ids", func(s *fakeMirrorStore, _ *MirrorConfig) { s.idsErr = boom }, "listing mirrors"},
		{"claim", func(s *fakeMirrorStore, _ *MirrorConfig) { s.claimErr = boom }, "claiming due mirror"},
		{"missing dir", func(_ *fakeMirrorStore, c *MirrorConfig) { c.Dir = filepath.Join(c.Dir, "missing") }, "reading mirror dir"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeMirrorStore()
			cfg := testMirrorCfg(t.TempDir())
			tt.setup(store, &cfg)
			task := newTestMirrorTask(store, &fakeMirrorGit{}, fakeCreds{}, cfg, zerolog.Nop())
			err := task.Run(context.Background())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Run error = %v, want it to mention %q", err, tt.want)
			}
		})
	}
}

func TestMirrorTask_RecordFailureIsLogged(t *testing.T) {
	var buf bytes.Buffer
	store := newFakeMirrorStore(mirrorClaim())
	store.recordErr = errors.New("db down")
	task := newTestMirrorTask(store, &fakeMirrorGit{}, fakeCreds{}, testMirrorCfg(t.TempDir()), zerolog.New(&buf))
	if err := task.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	task.wait()
	if !strings.Contains(buf.String(), `"level":"error"`) || !strings.Contains(buf.String(), "recording mirror sync result failed") {
		t.Errorf("log = %s, want an error line", buf.String())
	}
}

func TestNewMirrorTask_ConcurrencyAtLeastOne(t *testing.T) {
	cfg := testMirrorCfg(t.TempDir())
	cfg.Concurrency = 0
	if task := NewMirrorTask(newFakeMirrorStore(), &fakeMirrorGit{}, fakeCreds{}, cfg, zerolog.Nop()); cap(task.slots) != 1 {
		t.Errorf("slots = %d, want 1", cap(task.slots))
	}
}

func TestMirrorTask_FinishedSyncClaimsNextDue(t *testing.T) {
	// A slot freed mid-interval claims the next due mirror at once instead
	// of idling until the next tick.
	a, b, c := mirrorClaim(), mirrorClaim(), mirrorClaim()
	store := newFakeMirrorStore(a, b, c)
	cfg := testMirrorCfg(t.TempDir())
	cfg.Concurrency = 1
	task := newTestMirrorTask(store, &fakeMirrorGit{}, fakeCreds{}, cfg, zerolog.Nop())
	if err := task.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	task.wait()
	for _, claim := range []*model.MirrorClaim{a, b, c} {
		if _, ok := store.result(claim.Repo.ID); !ok {
			t.Errorf("mirror %s never synced after one tick", claim.Repo.ID)
		}
	}
}

func TestMirrorTask_WritesList(t *testing.T) {
	a := model.CodeIntelligenceRepo{ID: uuid.MustParse("00000000-0000-4000-8000-000000000001"), Name: "acme/api"}
	b := model.CodeIntelligenceRepo{ID: uuid.MustParse("00000000-0000-4000-8000-000000000002"), Name: "acme/web"}

	t.Run("two repositories", func(t *testing.T) {
		store := newFakeMirrorStore()
		store.codeIntel = []model.CodeIntelligenceRepo{b, a}
		cfg := testMirrorCfg(t.TempDir())
		task := newTestMirrorTask(store, &fakeMirrorGit{}, fakeCreds{}, cfg, zerolog.Nop())
		if err := task.Run(context.Background()); err != nil {
			t.Fatalf("Run: %v", err)
		}
		got, err := manifest.Read(cfg.Dir)
		if err != nil {
			t.Fatal(err)
		}
		want := []manifest.Repository{{ID: a.ID, Name: a.Name}, {ID: b.ID, Name: b.Name}}
		if got.Version != manifest.Version || len(got.Repositories) != 2 || got.Repositories[0] != want[0] || got.Repositories[1] != want[1] {
			t.Errorf("list = %+v, want %+v", got, want)
		}
	})

	t.Run("none", func(t *testing.T) {
		store := newFakeMirrorStore()
		cfg := testMirrorCfg(t.TempDir())
		task := newTestMirrorTask(store, &fakeMirrorGit{}, fakeCreds{}, cfg, zerolog.Nop())
		if err := task.Run(context.Background()); err != nil {
			t.Fatalf("Run: %v", err)
		}
		got, err := manifest.Read(cfg.Dir)
		if err != nil || got.Version != manifest.Version || got.Repositories == nil || len(got.Repositories) != 0 {
			t.Errorf("list = %+v, %v; want a written, empty list", got, err)
		}
	})
}

func TestMirrorTask_ListSurvivesPrune(t *testing.T) {
	store := newFakeMirrorStore() // knows no mirrors
	cfg := testMirrorCfg(t.TempDir())
	task := newTestMirrorTask(store, &fakeMirrorGit{}, fakeCreds{}, cfg, zerolog.Nop())
	for i := 0; i < 2; i++ {
		if err := task.Run(context.Background()); err != nil {
			t.Fatalf("Run %d: %v", i, err)
		}
		if _, err := os.Stat(filepath.Join(cfg.Dir, manifest.FileName)); err != nil {
			t.Fatalf("after Run %d the list is gone: %v", i, err)
		}
	}
}

func TestMirrorTask_ListErrorDoesNotStopSyncs(t *testing.T) {
	boom := errors.New("db down")
	claim := mirrorClaim()
	store := newFakeMirrorStore(claim)
	store.codeIntelEr = boom
	cfg := testMirrorCfg(t.TempDir())
	task := newTestMirrorTask(store, &fakeMirrorGit{}, fakeCreds{}, cfg, zerolog.Nop())

	err := task.Run(context.Background())
	task.wait()
	if !errors.Is(err, boom) {
		t.Fatalf("Run error = %v, want it to wrap the list error", err)
	}
	if store.claimCalls == 0 {
		t.Error("the due mirror was never claimed")
	}
	if _, ok := store.result(claim.Repo.ID); !ok {
		t.Error("the claimed mirror's sync was not recorded")
	}
	if _, err := os.Stat(filepath.Join(cfg.Dir, manifest.FileName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a list was written despite the error: %v", err)
	}
}

// pruneFixture makes a mirror directory "<id>.git" under a fresh mirrors
// directory. withLayout writes the layout marker a converted mirror carries.
func pruneFixture(t *testing.T, withLayout bool) (dir string, id uuid.UUID, mirrorDir string) {
	t.Helper()
	dir = t.TempDir()
	id = uuid.New()
	mirrorDir = filepath.Join(dir, id.String()+".git")
	if err := os.Mkdir(mirrorDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if withLayout {
		if err := os.WriteFile(filepath.Join(mirrorDir, gitmirror.LayoutFile), []byte("2\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, id, mirrorDir
}

func dirExists(path string) bool { _, err := os.Stat(path); return err == nil }

func TestMirrorTask_Prune_KeepsMirrorWithOwnWork(t *testing.T) {
	dir, id, mirrorDir := pruneFixture(t, true)
	store := newFakeMirrorStore()
	store.prunable = []uuid.UUID{id}
	store.ids = map[uuid.UUID]bool{id: true}
	git := &fakeMirrorGit{hasOwnWork: map[string]bool{mirrorDir: true}}
	var buf bytes.Buffer
	task := newTestMirrorTask(store, git, fakeCreds{}, testMirrorCfg(dir), zerolog.New(&buf))

	if err := task.prune(context.Background()); err != nil {
		t.Fatalf("prune: %v", err)
	}
	if !dirExists(mirrorDir) {
		t.Error("a mirror holding own work was removed")
	}
	if len(store.deleted) != 0 {
		t.Errorf("deleted rows = %v, want none", store.deleted)
	}
	if !strings.Contains(buf.String(), `"level":"info"`) || !strings.Contains(buf.String(), id.String()) {
		t.Errorf("log = %s, want an info line naming %s", buf.String(), id)
	}
}

// keptLines counts the "kept" lines in the task's log.
func keptLines(buf *bytes.Buffer) int { return strings.Count(buf.String(), "mirror kept") }

func TestMirrorTask_Prune_LogsAKeptMirrorOncePerProcess(t *testing.T) {
	dir, id, mirrorDir := pruneFixture(t, true)
	orphanID := uuid.New()
	orphanDir := filepath.Join(dir, orphanID.String()+".git")
	if err := os.Mkdir(orphanDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(orphanDir, gitmirror.LayoutFile), []byte("2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := newFakeMirrorStore()
	store.prunable = []uuid.UUID{id}
	store.ids = map[uuid.UUID]bool{id: true}
	git := &fakeMirrorGit{hasOwnWork: map[string]bool{mirrorDir: true, orphanDir: true}}
	var buf bytes.Buffer
	task := newTestMirrorTask(store, git, fakeCreds{}, testMirrorCfg(dir), zerolog.New(&buf))

	for range 3 { // three prune ticks
		if err := task.prune(context.Background()); err != nil {
			t.Fatalf("prune: %v", err)
		}
	}
	// One line for the kept mirror and one for the orphan, not three each.
	if got := keptLines(&buf); got != 2 {
		t.Errorf("%d kept lines over three prunes, want 2:\n%s", got, buf.String())
	}
	if git.ownWorkChecks() != 6 {
		t.Errorf("%d own-work checks, want 6: a kept mirror is still checked on every prune", git.ownWorkChecks())
	}
}

func TestMirrorTask_Prune_ForgetsAKeptMirrorThatIsNoLongerKept(t *testing.T) {
	dir, id, mirrorDir := pruneFixture(t, true)
	store := newFakeMirrorStore()
	store.prunable = []uuid.UUID{id}
	store.ids = map[uuid.UUID]bool{id: true}
	git := &fakeMirrorGit{hasOwnWork: map[string]bool{mirrorDir: true}}
	var buf bytes.Buffer
	task := newTestMirrorTask(store, git, fakeCreds{}, testMirrorCfg(dir), zerolog.New(&buf))
	prune := func() {
		t.Helper()
		if err := task.prune(context.Background()); err != nil {
			t.Fatalf("prune: %v", err)
		}
	}
	remembered := func() int {
		task.mu.Lock()
		defer task.mu.Unlock()
		return len(task.keptLogged)
	}

	prune()
	if remembered() != 1 || keptLines(&buf) != 1 {
		t.Fatalf("after the first prune: remembered %d, %d lines; want 1 and 1", remembered(), keptLines(&buf))
	}

	// A project links the repository again: it is no longer prunable.
	store.prunable = nil
	prune()
	if remembered() != 0 {
		t.Errorf("remembered %d IDs after the mirror was relinked, want 0", remembered())
	}

	// Unlinked again, it is a new case and is logged again.
	store.prunable = []uuid.UUID{id}
	prune()
	if keptLines(&buf) != 2 {
		t.Errorf("%d kept lines after it was unlinked again, want 2", keptLines(&buf))
	}

	// Its work is gone upstream (the copy now holds nothing of its own): it is removed.
	git.hasOwnWork[mirrorDir] = false
	prune()
	if dirExists(mirrorDir) || remembered() != 0 {
		t.Errorf("removed = %v, remembered %d; want the mirror gone and no memory of it", !dirExists(mirrorDir), remembered())
	}
}

// A layout version this build does not know is no proof the mirror holds
// nothing: a newer Weaver may have taken pushes into it, so prune keeps it,
// reports the check as failed and never asks git about its branches.
func TestMirrorTask_Prune_KeepsMirrorWithUnknownLayout(t *testing.T) {
	dir, id, mirrorDir := pruneFixture(t, true)
	if err := os.WriteFile(filepath.Join(mirrorDir, gitmirror.LayoutFile), []byte("3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := newFakeMirrorStore()
	store.prunable = []uuid.UUID{id}
	store.ids = map[uuid.UUID]bool{id: true}
	git := &fakeMirrorGit{}
	task := newTestMirrorTask(store, git, fakeCreds{}, testMirrorCfg(dir), zerolog.Nop())

	err := task.prune(context.Background())
	if !errors.Is(err, gitmirror.ErrUnknownLayout) {
		t.Errorf("prune = %v, want an error wrapping ErrUnknownLayout", err)
	}
	if !dirExists(mirrorDir) {
		t.Error("a mirror with an unknown layout version was removed")
	}
	if len(store.deleted) != 0 {
		t.Errorf("deleted rows = %v, want none", store.deleted)
	}
	if git.ownWorkChecks() != 0 {
		t.Errorf("%d own-work checks, want 0", git.ownWorkChecks())
	}
}

func TestMirrorTask_Prune_RemovesMirrorWithoutOwnWork(t *testing.T) {
	dir, id, mirrorDir := pruneFixture(t, true)
	store := newFakeMirrorStore()
	store.prunable = []uuid.UUID{id}
	store.ids = map[uuid.UUID]bool{id: true}
	git := &fakeMirrorGit{hasOwnWork: map[string]bool{mirrorDir: false}}
	task := newTestMirrorTask(store, git, fakeCreds{}, testMirrorCfg(dir), zerolog.Nop())

	if err := task.prune(context.Background()); err != nil {
		t.Fatalf("prune: %v", err)
	}
	if dirExists(mirrorDir) {
		t.Error("a mirror with no own work was kept")
	}
	if len(store.deleted) != 1 || store.deleted[0] != id {
		t.Errorf("deleted rows = %v, want only %s", store.deleted, id)
	}
}

func TestMirrorTask_Prune_KeepsMirrorWhenTheCheckFails(t *testing.T) {
	dir, id, mirrorDir := pruneFixture(t, true)
	store := newFakeMirrorStore()
	store.prunable = []uuid.UUID{id}
	store.ids = map[uuid.UUID]bool{id: true}
	boom := errors.New("git broke")
	git := &fakeMirrorGit{ownWorkErr: boom}
	task := newTestMirrorTask(store, git, fakeCreds{}, testMirrorCfg(dir), zerolog.Nop())

	err := task.prune(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("prune error = %v, want it to wrap %v", err, boom)
	}
	if !dirExists(mirrorDir) {
		t.Error("a mirror was removed although the check failed")
	}
	if len(store.deleted) != 0 {
		t.Errorf("deleted rows = %v, want none", store.deleted)
	}
}

func TestMirrorTask_Prune_KeepsOrphanWithOwnWork(t *testing.T) {
	dir, _, mirrorDir := pruneFixture(t, true) // no row for it
	git := &fakeMirrorGit{hasOwnWork: map[string]bool{mirrorDir: true}}
	task := newTestMirrorTask(newFakeMirrorStore(), git, fakeCreds{}, testMirrorCfg(dir), zerolog.Nop())

	if err := task.prune(context.Background()); err != nil {
		t.Fatalf("prune: %v", err)
	}
	if !dirExists(mirrorDir) {
		t.Error("an orphan holding own work was removed")
	}
}

func TestMirrorTask_Prune_RemovesOrphanWithoutOwnWork(t *testing.T) {
	dir, _, mirrorDir := pruneFixture(t, true)
	git := &fakeMirrorGit{}
	task := newTestMirrorTask(newFakeMirrorStore(), git, fakeCreds{}, testMirrorCfg(dir), zerolog.Nop())

	if err := task.prune(context.Background()); err != nil {
		t.Fatalf("prune: %v", err)
	}
	if dirExists(mirrorDir) {
		t.Error("an orphan with no own work was kept")
	}
}

func TestMirrorTask_Prune_KeepsOrphanWhenTheCheckFails(t *testing.T) {
	dir, _, mirrorDir := pruneFixture(t, true)
	boom := errors.New("git broke")
	git := &fakeMirrorGit{ownWorkErr: boom}
	task := newTestMirrorTask(newFakeMirrorStore(), git, fakeCreds{}, testMirrorCfg(dir), zerolog.Nop())

	if err := task.prune(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("prune error = %v, want it to wrap %v", err, boom)
	}
	if !dirExists(mirrorDir) {
		t.Error("an orphan was removed although the check failed")
	}
}

func TestMirrorTask_Prune_MissingDirectoryStillDeletesRow(t *testing.T) {
	dir := t.TempDir()
	id := uuid.New()
	store := newFakeMirrorStore()
	store.prunable = []uuid.UUID{id}
	store.ids = map[uuid.UUID]bool{id: true}
	git := &fakeMirrorGit{ownWorkErr: errors.New("must not be asked")}
	task := newTestMirrorTask(store, git, fakeCreds{}, testMirrorCfg(dir), zerolog.Nop())

	if err := task.prune(context.Background()); err != nil {
		t.Fatalf("prune: %v", err)
	}
	if n := git.ownWorkChecks(); n != 0 {
		t.Errorf("HasOwnWork called %d times for a missing directory, want 0", n)
	}
	if len(store.deleted) != 1 || store.deleted[0] != id {
		t.Errorf("deleted rows = %v, want only %s", store.deleted, id)
	}
}

func TestMirrorTask_Prune_RemovesOldLayoutMirror(t *testing.T) {
	// An old-layout mirror has no refs/upstream/*, so every branch would
	// look like own work; it never took a push, so it holds nothing to keep.
	dir, id, mirrorDir := pruneFixture(t, false)
	store := newFakeMirrorStore()
	store.prunable = []uuid.UUID{id}
	store.ids = map[uuid.UUID]bool{id: true}
	git := &fakeMirrorGit{hasOwnWork: map[string]bool{mirrorDir: true}}
	task := newTestMirrorTask(store, git, fakeCreds{}, testMirrorCfg(dir), zerolog.Nop())

	if err := task.prune(context.Background()); err != nil {
		t.Fatalf("prune: %v", err)
	}
	if dirExists(mirrorDir) {
		t.Error("an old-layout mirror was kept")
	}
	if n := git.ownWorkChecks(); n != 0 {
		t.Errorf("HasOwnWork called %d times for an old-layout mirror, want 0", n)
	}
	if len(store.deleted) != 1 || store.deleted[0] != id {
		t.Errorf("deleted rows = %v, want only %s", store.deleted, id)
	}
}
