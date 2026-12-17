//go:build linux

// These tests run the fake Serena and read /proc, so they run on Linux only,
// like instance_test.go.

package codeintel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/codeintel/manifest"
)

// syncBuffer is a log sink that tests read while the supervisor writes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// supFixture is a Supervisor over real mirrors, the fake Serena and the
// recorder installers, with a clock the test moves.
type supFixture struct {
	t       *testing.T
	cfg     Config
	sup     *Supervisor
	rec     *recorder
	fakeBin string
	logs    *syncBuffer
	clock   time.Time
	repos   []manifest.Repository
}

func newSupFixture(t *testing.T, fake fakeConfig) *supFixture {
	t.Helper()
	shortTimings(t, time.Minute, 2*time.Second)
	f := &supFixture{
		t:       t,
		rec:     newRecorder(t),
		fakeBin: installFake(t, fake),
		logs:    &syncBuffer{},
		clock:   time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC),
	}
	f.cfg = Config{
		MirrorDir:    t.TempDir(),
		DataDir:      t.TempDir(),
		Token:        "secret",
		SerenaBin:    f.fakeBin,
		PathEnv:      f.rec.pathEnv + ":" + realGitDir(t),
		PollInterval: time.Hour,
	}
	f.sup = f.newSupervisor()
	return f
}

// newSupervisor returns another Supervisor over the same directories.
func (f *supFixture) newSupervisor() *Supervisor {
	s := New(f.cfg, zerolog.New(f.logs).Level(zerolog.InfoLevel))
	s.now = func() time.Time { return f.clock }
	f.t.Cleanup(s.stopAll)
	return s
}

func (f *supFixture) advance(d time.Duration) { f.clock = f.clock.Add(d) }

// testRepo is a mirror in the fixture's mirror directory.
type testRepo struct {
	id     uuid.UUID
	mirror string
	commit func(map[string]string) string
}

// goFiles are the files of a small Go repository the language detection
// accepts.
func goFiles() map[string]string {
	files := map[string]string{"go.mod": "module example.com/x\n\ngo 1.22\n"}
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		files[n+".go"] = "package x\n"
	}
	return files
}

// addRepo creates an empty mirror and lists it.
func (f *supFixture) addRepo(name string) *testRepo {
	f.t.Helper()
	id := uuid.New()
	dir := filepath.Join(f.cfg.MirrorDir, id.String()+".git")
	_, commit := newMirrorAt(f.t, dir, filepath.Join(f.t.TempDir(), "work"))
	f.repos = append(f.repos, manifest.Repository{ID: id, Name: name})
	f.writeList()
	return &testRepo{id: id, mirror: dir, commit: commit}
}

// addGoRepo is addRepo with a first commit of goFiles.
func (f *supFixture) addGoRepo(name string) (*testRepo, string) {
	f.t.Helper()
	r := f.addRepo(name)
	return r, r.commit(goFiles())
}

func (f *supFixture) writeList() {
	f.t.Helper()
	_, err := manifest.Write(f.cfg.MirrorDir, f.repos)
	check(f.t, err)
}

func (f *supFixture) unlist(id uuid.UUID) {
	f.t.Helper()
	f.repos = slices.DeleteFunc(f.repos, func(r manifest.Repository) bool { return r.ID == id })
	f.writeList()
}

func (f *supFixture) reconcile() { f.sup.Reconcile(context.Background()) }

// status returns the repository's status, failing the test when it has none.
func (f *supFixture) status(id uuid.UUID) RepoStatus {
	f.t.Helper()
	for _, s := range f.sup.Status() {
		if s.ID == id {
			return s
		}
	}
	f.t.Fatalf("no status for %s", id)
	return RepoStatus{}
}

func (f *supFixture) hasStatus(id uuid.UUID) bool {
	for _, s := range f.sup.Status() {
		if s.ID == id {
			return true
		}
	}
	return false
}

// instance returns the repository's running instance.
func (f *supFixture) instance(id uuid.UUID) *Instance {
	f.t.Helper()
	f.sup.mu.Lock()
	defer f.sup.mu.Unlock()
	st := f.sup.repos[id]
	if st == nil || st.inst == nil {
		f.t.Fatalf("no instance for %s", id)
	}
	return st.inst
}

func (f *supFixture) checkout(id uuid.UUID) string {
	return filepath.Join(f.cfg.DataDir, "checkouts", id.String())
}

func (f *supFixture) instanceDir(id uuid.UUID) string {
	return filepath.Join(f.cfg.DataDir, "instances", id.String())
}

// wantReady reconciles once and expects the repository to be ready.
func (f *supFixture) wantReady(id uuid.UUID) RepoStatus {
	f.t.Helper()
	f.reconcile()
	st := f.status(id)
	if st.State != "ready" {
		f.t.Fatalf("state = %q (%s), want ready\n%s", st.State, st.Error, f.logs.String())
	}
	return st
}

// startAttempts is how many times the fake was started, from its start log.
func startAttempts(t *testing.T, log string) int {
	t.Helper()
	b, err := os.ReadFile(log)
	if os.IsNotExist(err) {
		return 0
	}
	check(t, err)
	return len(strings.Split(strings.TrimSpace(string(b)), "\n"))
}

func (f *supFixture) installerCalls() int { return len(f.rec.lines("CALL")) }

func TestReconcile_StartsListedRepo(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r, commit := f.addGoRepo("example")

	st := f.wantReady(r.id)
	wantEqual(t, "name", st.Name, "example")
	wantEqual(t, "branch", st.Branch, "main")
	wantEqual(t, "commit", st.Commit, commit)
	wantEqual(t, "languages", st.Languages, []string{"go"})
	wantEqual(t, "languages dropped", st.LanguagesDropped, []string{})
	wantEqual(t, "dependencies", st.Dependencies, DepResult{"go": "ok", "node": "skipped", "python": "skipped"})
	wantEqual(t, "since", st.Since, f.clock)
	wantEqual(t, "error", st.Error, "")
	if !exists(filepath.Join(f.checkout(r.id), "a.go")) {
		t.Error("the checkout is missing")
	}
	wantEqual(t, "running copies", len(runningCopies(f.fakeBin)), 1)
	wantEqual(t, "state.json", readSavedState(f.instanceDir(r.id)), savedState{Commit: commit, Dependencies: st.Dependencies})
	if !strings.Contains(f.logs.String(), `"rss_bytes"`) {
		t.Errorf("no RSS logged when the instance became ready:\n%s", f.logs.String())
	}

	// A pass over a ready repository changes nothing and starts nothing.
	f.advance(time.Second)
	f.reconcile()
	wantEqual(t, "since after a quiet pass", f.status(r.id).Since, st.Since)
	wantEqual(t, "running copies", len(runningCopies(f.fakeBin)), 1)
}

func TestReconcile_DroppedLanguageIsReported(t *testing.T) {
	cfg := allowedConfig()
	cfg.BrokenLanguages = []string{"typescript"}
	f := newSupFixture(t, cfg)
	r := f.addRepo("mixed")
	files := goFiles()
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		files[n+".ts"] = "export {}\n"
	}
	files["f.go"] = "package x\n"
	r.commit(files)

	st := f.wantReady(r.id)
	wantEqual(t, "languages", st.Languages, []string{"go"})
	wantEqual(t, "languages dropped", st.LanguagesDropped, []string{"typescript"})
}

// An instance whose language servers failed to start serves its tool list
// all the same; the supervisor must not call it ready.
func TestReconcile_FailedLanguageServersAreNotReady(t *testing.T) {
	cfg := allowedConfig()
	cfg.CallLog = filepath.Join(t.TempDir(), "calls")
	cfg.BrokenLSLangs = []string{"typescript"}
	f := newSupFixture(t, cfg)
	r := f.addRepo("mixed")
	files := goFiles()
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		files["web/"+n+".ts"] = "export {}\n"
	}
	files["f.go"] = "package x\n"
	r.commit(files)

	st := f.wantReady(r.id)
	wantEqual(t, "languages", st.Languages, []string{"go"})
	wantEqual(t, "languages dropped", st.LanguagesDropped, []string{"typescript"})
	calls := startLog(t, cfg.CallLog)
	wantEqual(t, "the probe tries the main language's shallowest files, every one of them while the language servers fail, and a.go again on the next attempt", calls,
		[]string{"get_symbols_overview a.go", "get_symbols_overview b.go", "get_symbols_overview c.go", "get_symbols_overview a.go"})
}

// A file the repository tracks and also ignores is a file Serena refuses
// ("Cannot extract symbols"); it must neither be the probe file nor fail a
// healthy repository.
func TestReconcile_TrackedButIgnoredFileIsNotTheProbeFile(t *testing.T) {
	cfg := allowedConfig()
	cfg.CallLog = filepath.Join(t.TempDir(), "calls")
	cfg.RefusePaths = []string{"a.go"}
	f := newSupFixture(t, cfg)
	r := f.addRepo("ignored")
	r.commit(goFiles())
	r.commit(map[string]string{".gitignore": "/a.go\n"}) // a.go stays tracked

	st := f.wantReady(r.id)
	wantEqual(t, "languages", st.Languages, []string{"go"})
	wantEqual(t, "languages dropped", len(st.LanguagesDropped), 0)
	wantEqual(t, "the ignored file is never asked about", startLog(t, cfg.CallLog), []string{"get_symbols_overview b.go"})
}

// A file Serena refuses for a reason git does not show is outvoted by the
// next candidate.
func TestReconcile_AFileSerenaRefusesDoesNotFailARepository(t *testing.T) {
	cfg := allowedConfig()
	cfg.CallLog = filepath.Join(t.TempDir(), "calls")
	cfg.RefusePaths = []string{"a.go"}
	f := newSupFixture(t, cfg)
	r := f.addRepo("refused")
	r.commit(goFiles())

	st := f.wantReady(r.id)
	wantEqual(t, "languages", st.Languages, []string{"go"})
	wantEqual(t, "languages dropped", len(st.LanguagesDropped), 0)
	wantEqual(t, "calls", startLog(t, cfg.CallLog), []string{"get_symbols_overview a.go", "get_symbols_overview b.go"})
}

func pythonFiles() map[string]string {
	files := map[string]string{"requirements.txt": "flask\n"}
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		files[n+".py"] = "x = 1\n"
	}
	return files
}

// Pyright cannot find the installed dependencies unless a pyrightconfig.json
// names the root .venv, and a repository's own file takes over from a head on.
func TestReconcile_PyrightConfigNamesTheRootVenv(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r := f.addRepo("py")
	r.commit(pythonFiles())

	st := f.wantReady(r.id)
	wantEqual(t, "languages", st.Languages, []string{"python"})
	wantEqual(t, "generated config", readFile(t, f.checkout(r.id), "pyrightconfig.json"), pyrightConfigContent)
	wantEqual(t, "tracked changes", runGit(t, f.checkout(r.id), "status", "--porcelain", "--untracked-files=no"), "")
	installs := f.installerCalls()

	// A source change only: nothing is installed again, and the file stays.
	r.commit(map[string]string{"a.py": "x = 2\n"})
	f.advance(time.Second)
	f.wantReady(r.id)
	wantEqual(t, "installer calls after a source-only head", f.installerCalls(), installs)
	wantEqual(t, "generated config after a source-only head", readFile(t, f.checkout(r.id), "pyrightconfig.json"), pyrightConfigContent)

	// The repository starts tracking its own file: the checkout updates, the
	// repository's file wins, and still nothing is installed.
	own := `{"typeCheckingMode": "off"}` + "\n"
	commit := r.commit(map[string]string{"pyrightconfig.json": own})
	f.advance(time.Second)
	st = f.wantReady(r.id)
	wantEqual(t, "commit", st.Commit, commit)
	wantEqual(t, "the repository's file wins", readFile(t, f.checkout(r.id), "pyrightconfig.json"), own)
	wantEqual(t, "installer calls after a head that tracks the file", f.installerCalls(), installs)
	wantEqual(t, "tracked changes", runGit(t, f.checkout(r.id), "status", "--porcelain", "--untracked-files=no"), "")
}

func TestReconcile_FailedDependenciesStillStart(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	f.rec.marker(t, "fail", "go")
	r, _ := f.addGoRepo("example")

	st := f.wantReady(r.id)
	wantEqual(t, "dependencies", st.Dependencies, DepResult{"go": "failed", "node": "skipped", "python": "skipped"})
}

func TestReconcile_NewHead(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r, first := f.addGoRepo("example")
	st := f.wantReady(r.id)
	wantEqual(t, "commit", st.Commit, first)
	oldPIDs := runningCopies(f.fakeBin)
	wantEqual(t, "running copies", len(oldPIDs), 1)

	second := r.commit(map[string]string{"f.go": "package x\n"})
	f.advance(time.Minute)
	st = f.wantReady(r.id)
	wantEqual(t, "commit", st.Commit, second)
	wantEqual(t, "since", st.Since, f.clock)
	newPIDs := runningCopies(f.fakeBin)
	wantEqual(t, "running copies", len(newPIDs), 1)
	if newPIDs[0] == oldPIDs[0] {
		t.Error("the old process is still the one running")
	}
	if !exists(filepath.Join(f.checkout(r.id), "f.go")) {
		t.Error("the checkout was not moved to the new head")
	}
	wantEqual(t, "state.json commit", readSavedState(f.instanceDir(r.id)).Commit, second)
}

func TestReconcile_NewHeadReinstallsOnlyChangedManifests(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r, _ := f.addGoRepo("example")
	f.wantReady(r.id)
	wantEqual(t, "installer calls", f.installerCalls(), 1)

	r.commit(map[string]string{"f.go": "package x\n"})
	f.wantReady(r.id)
	wantEqual(t, "installer calls after a source change", f.installerCalls(), 1)

	r.commit(map[string]string{"go.mod": "module example.com/y\n\ngo 1.22\n"})
	f.wantReady(r.id)
	wantEqual(t, "installer calls after go.mod changed", f.installerCalls(), 2)
}

// An update that fails makes Sync clone the checkout again, and a fresh
// checkout has no node_modules or .venv: the installers must run in full, not
// only for the manifests the diff names.
func TestReconcile_ARecloneInstallsEverythingAgain(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r, _ := f.addGoRepo("example")
	f.wantReady(r.id)
	wantEqual(t, "installer calls", f.installerCalls(), 1)

	// The checkout still reports its commit but cannot fetch, so Sync clones it again.
	runGit(t, f.checkout(r.id), "config", "remote.origin.url", filepath.Join(t.TempDir(), "gone.git"))
	r.commit(map[string]string{"f.go": "package x\n"})
	f.wantReady(r.id)
	wantEqual(t, "installer calls after the checkout was cloned again", f.installerCalls(), 2)
}

// A repository with no supported language gets no install: nothing would
// use it, and its manifests are as untrusted as any.
func TestReconcile_UnsupportedLanguageRunsNoInstaller(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r := f.addRepo("rust-with-npm")
	files := map[string]string{"package.json": "{}\n", "go.mod": "module x\n"}
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		files[n+".rs"] = "fn main() {}\n"
	}
	r.commit(files)

	f.reconcile()
	wantEqual(t, "state", f.status(r.id).State, "unsupported")
	wantEqual(t, "installer calls", f.installerCalls(), 0)
}

func TestReconcile_NewHeadTriesDroppedLanguageAgain(t *testing.T) {
	cfg := allowedConfig()
	cfg.BrokenLanguages = []string{"typescript"}
	cfg.StartLog = filepath.Join(t.TempDir(), "starts")
	f := newSupFixture(t, cfg)
	r := f.addRepo("mixed")
	files := goFiles()
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		files[n+".ts"] = "export {}\n"
	}
	files["f.go"] = "package x\n"
	r.commit(files)
	f.wantReady(r.id)
	wantEqual(t, "starts", startLog(t, cfg.StartLog), []string{"go,typescript", "go"})

	r.commit(map[string]string{"g.go": "package x\n"})
	f.wantReady(r.id)
	wantEqual(t, "starts", startLog(t, cfg.StartLog)[2:], []string{"go,typescript", "go"})
}

func TestReconcile_UnlistedRemoves(t *testing.T) {
	remove := map[string]func(f *supFixture, r *testRepo){
		"unlisted":    func(f *supFixture, r *testRepo) { f.unlist(r.id) },
		"mirror gone": func(f *supFixture, r *testRepo) { check(t, os.RemoveAll(r.mirror)) },
	}
	for name, do := range remove {
		t.Run(name, func(t *testing.T) {
			f := newSupFixture(t, allowedConfig())
			keep, _ := f.addGoRepo("keep")
			gone, _ := f.addGoRepo("gone")
			f.reconcile()
			f.status(keep.id)
			f.status(gone.id)
			wantEqual(t, "running copies", len(runningCopies(f.fakeBin)), 2)

			do(f, gone)
			f.reconcile()
			if f.hasStatus(gone.id) {
				t.Error("the removed repository is still in Status")
			}
			if exists(f.checkout(gone.id)) || exists(f.instanceDir(gone.id)) {
				t.Error("the removed repository's checkout or instance directory is still there")
			}
			if st := f.status(keep.id); st.State != "ready" {
				t.Errorf("the other repository is %q", st.State)
			}
			wantEqual(t, "running copies", len(runningCopies(f.fakeBin)), 1)
		})
	}
}

func TestReconcile_RemovesLeftoversOfUnlistedRepos(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	stale := uuid.New()
	for _, d := range []string{f.checkout(stale), f.instanceDir(stale), filepath.Join(f.cfg.DataDir, "checkouts", "not-a-uuid")} {
		check(t, os.MkdirAll(d, 0o755))
	}
	f.reconcile()
	if exists(f.checkout(stale)) || exists(f.instanceDir(stale)) {
		t.Error("the leftovers of an unlisted repository were kept")
	}
	if !exists(filepath.Join(f.cfg.DataDir, "checkouts", "not-a-uuid")) {
		t.Error("a directory that is no repository's was removed")
	}
}

func TestReconcile_MissingListIsEmpty(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r, _ := f.addGoRepo("example")
	f.wantReady(r.id)

	check(t, os.Remove(filepath.Join(f.cfg.MirrorDir, manifest.FileName)))
	f.reconcile()
	wantEqual(t, "status", f.sup.Status(), []RepoStatus{})
	wantEqual(t, "running copies", len(runningCopies(f.fakeBin)), 0)
	if exists(f.checkout(r.id)) || exists(f.instanceDir(r.id)) {
		t.Error("the files of a repository that is no longer listed were kept")
	}
}

func TestReconcile_MalformedListChangesNothing(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r, _ := f.addGoRepo("example")
	f.wantReady(r.id)

	check(t, os.WriteFile(filepath.Join(f.cfg.MirrorDir, manifest.FileName), []byte("{"), 0o644))
	f.reconcile()
	if st := f.status(r.id); st.State != "ready" {
		t.Errorf("state = %q after a malformed list", st.State)
	}
	wantEqual(t, "running copies", len(runningCopies(f.fakeBin)), 1)
	if !exists(filepath.Join(f.checkout(r.id), "a.go")) {
		t.Error("the checkout was removed")
	}
	if !strings.Contains(f.logs.String(), "reading the repository list") {
		t.Errorf("the malformed list was not logged:\n%s", f.logs.String())
	}
}

func TestReconcile_NoHeadWaits(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r := f.addRepo("empty")

	f.reconcile()
	st := f.status(r.id)
	wantEqual(t, "state", st.State, "preparing")
	wantEqual(t, "commit", st.Commit, "")
	if exists(f.checkout(r.id)) {
		t.Error("a checkout of an empty mirror was made")
	}
	wantEqual(t, "running copies", len(runningCopies(f.fakeBin)), 0)

	commit := r.commit(goFiles())
	st = f.wantReady(r.id)
	wantEqual(t, "commit", st.Commit, commit)
}

func TestReconcile_Unsupported(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r := f.addRepo("rust")
	files := map[string]string{}
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		files[n+".rs"] = "fn main() {}\n"
	}
	commit := r.commit(files)

	f.reconcile()
	st := f.status(r.id)
	wantEqual(t, "state", st.State, "unsupported")
	wantEqual(t, "languages", st.Languages, []string{})
	wantEqual(t, "running copies", len(runningCopies(f.fakeBin)), 0)

	// Nothing is retried while the head stays.
	since := st.Since
	f.advance(time.Hour)
	f.reconcile()
	wantEqual(t, "since", f.status(r.id).Since, since)

	// A new head with a supported language takes it out of the state.
	commit2 := r.commit(goFiles())
	if commit2 == commit {
		t.Fatal("the second commit is the first")
	}
	f.wantReady(r.id)
}

func TestReconcile_RestartsExited(t *testing.T) {
	cfg := allowedConfig()
	cfg.StartLog = filepath.Join(t.TempDir(), "starts")
	f := newSupFixture(t, cfg)
	r, _ := f.addGoRepo("example")
	f.wantReady(r.id)
	wantEqual(t, "starts", startAttempts(t, cfg.StartLog), 1)

	killAndNotice := func() {
		t.Helper()
		inst := f.instance(r.id)
		pids := runningCopies(f.fakeBin)
		wantEqual(t, "running copies", len(pids), 1)
		check(t, syscall.Kill(pids[0], syscall.SIGKILL))
		waitDone(t, inst)
		f.reconcile()
		st := f.status(r.id)
		wantEqual(t, "state after the exit", st.State, "error")
		if !strings.Contains(st.Error, "exited") {
			t.Errorf("error = %q, want a reason about the exit", st.Error)
		}
		wantEqual(t, "running copies", len(runningCopies(f.fakeBin)), 0)
	}

	killAndNotice()
	f.advance(9 * time.Second)
	f.reconcile()
	wantEqual(t, "state before the backoff has passed", f.status(r.id).State, "error")
	wantEqual(t, "starts", startAttempts(t, cfg.StartLog), 1)

	f.advance(time.Second)
	f.reconcile()
	wantEqual(t, "state after the backoff", f.status(r.id).State, "ready")
	wantEqual(t, "starts", startAttempts(t, cfg.StartLog), 2)
	wantEqual(t, "running copies", len(runningCopies(f.fakeBin)), 1)

	// A successful start resets the backoff to ten seconds.
	killAndNotice()
	f.advance(10 * time.Second)
	f.wantReady(r.id)
	wantEqual(t, "starts", startAttempts(t, cfg.StartLog), 3)
}

func TestReconcile_ErrorState(t *testing.T) {
	cfg := allowedConfig()
	cfg.Tools = append(cfg.Tools, "execute_shell_command")
	cfg.StartLog = filepath.Join(t.TempDir(), "starts")
	f := newSupFixture(t, cfg)
	r, commit := f.addGoRepo("example")

	f.reconcile()
	st := f.status(r.id)
	wantEqual(t, "state", st.State, "error")
	wantEqual(t, "commit", st.Commit, commit)
	if !strings.Contains(st.Error, "execute_shell_command") || strings.Contains(st.Error, "\n") {
		t.Errorf("error = %q, want the one-line reason naming the tool", st.Error)
	}
	wantEqual(t, "running copies", len(runningCopies(f.fakeBin)), 0)
	wantEqual(t, "starts", startAttempts(t, cfg.StartLog), 1)

	// Retried under the backoff: 10 s, then 20 s after the second failure.
	wait := func(d time.Duration, wantStarts int) {
		t.Helper()
		f.advance(d)
		f.reconcile()
		wantEqual(t, fmt.Sprintf("starts after %s more", d), startAttempts(t, cfg.StartLog), wantStarts)
	}
	wait(9*time.Second, 1)
	wait(time.Second, 2)
	wait(19*time.Second, 2)
	wait(time.Second, 3)

	// Serena is fixed: the next retry succeeds and clears the error.
	good, err := json.Marshal(allowedConfig())
	check(t, err)
	check(t, os.WriteFile(filepath.Join(filepath.Dir(f.fakeBin), "fake.json"), good, 0o644))
	f.advance(39 * time.Second)
	f.reconcile()
	wantEqual(t, "state before the third backoff has passed", f.status(r.id).State, "error")
	f.advance(time.Second)
	st = f.wantReady(r.id)
	wantEqual(t, "error", st.Error, "")
}

func TestReconcile_NewHeadResetsBackoff(t *testing.T) {
	cfg := allowedConfig()
	cfg.Tools = append(cfg.Tools, "execute_shell_command")
	cfg.StartLog = filepath.Join(t.TempDir(), "starts")
	f := newSupFixture(t, cfg)
	r, _ := f.addGoRepo("example")
	f.reconcile()
	wantEqual(t, "starts", startAttempts(t, cfg.StartLog), 1)

	r.commit(map[string]string{"f.go": "package x\n"})
	f.reconcile()
	wantEqual(t, "starts: a new head is tried at once", startAttempts(t, cfg.StartLog), 2)
}

func TestBackoff(t *testing.T) {
	want := []time.Duration{10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second, 160 * time.Second, 300 * time.Second, 300 * time.Second}
	for i, w := range want {
		wantEqual(t, fmt.Sprintf("backoff(%d)", i+1), backoff(i+1), w)
	}
	wantEqual(t, "backoff(1000)", backoff(1000), 5*time.Minute)
}

func TestReconcile_BrokenMirrorIsAnErrorNotACrash(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	id := uuid.New()
	check(t, os.MkdirAll(filepath.Join(f.cfg.MirrorDir, id.String()+".git"), 0o755))
	f.repos = []manifest.Repository{{ID: id, Name: "broken"}}
	f.writeList()

	f.reconcile()
	st := f.status(id)
	wantEqual(t, "state", st.State, "error")
	if st.Error == "" {
		t.Error("no reason")
	}
}

func TestReconcile_RestartKeepsCheckout(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	f.rec.marker(t, "fail", "npm") // a failed result must be carried over too
	r := f.addRepo("example")
	files := goFiles()
	files["package.json"] = "{}"
	r.commit(files)
	first := f.wantReady(r.id)
	wantEqual(t, "dependencies", first.Dependencies, DepResult{"go": "ok", "node": "failed", "python": "skipped"})
	calls := f.installerCalls()
	f.sup.stopAll()
	wantEqual(t, "running copies", len(runningCopies(f.fakeBin)), 0)

	second := f.newSupervisor()
	f.sup = second
	st := f.wantReady(r.id)
	wantEqual(t, "installer calls", f.installerCalls(), calls)
	wantEqual(t, "dependencies", st.Dependencies, first.Dependencies)
	wantEqual(t, "commit", st.Commit, first.Commit)
	wantEqual(t, "running copies", len(runningCopies(f.fakeBin)), 1)
}

func TestReconcile_RestartCarriesDependenciesToNewHead(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r, _ := f.addGoRepo("example")
	f.wantReady(r.id)
	f.sup.stopAll()
	calls := f.installerCalls()

	r.commit(map[string]string{"f.go": "package x\n"})
	f.sup = f.newSupervisor()
	f.wantReady(r.id)
	wantEqual(t, "installer calls: nothing a step watches changed", f.installerCalls(), calls)
}

func TestReconcile_UnreadableStateReinstalls(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r, _ := f.addGoRepo("example")
	f.wantReady(r.id)
	f.sup.stopAll()
	calls := f.installerCalls()
	check(t, os.WriteFile(filepath.Join(f.instanceDir(r.id), stateFile), []byte("{"), 0o600))

	f.sup = f.newSupervisor()
	f.wantReady(r.id)
	wantEqual(t, "installer calls", f.installerCalls(), calls+1)
}

func TestReconcile_OneAtATime(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	var repos []*testRepo
	for _, name := range []string{"one", "two"} {
		r := f.addRepo(name)
		files := goFiles()
		files["package.json"] = "{}"
		r.commit(files)
		repos = append(repos, r)
	}
	slices.SortFunc(repos, func(a, b *testRepo) int { return strings.Compare(a.id.String(), b.id.String()) })

	f.reconcile()
	var order []string
	for _, c := range f.rec.calls(f.cfg.DataDir) {
		order = append(order, strings.Split(c.dir, "/")[1]+" "+c.tool)
	}
	first, second := repos[0].id.String(), repos[1].id.String()
	wantEqual(t, "installer calls in order", order, []string{
		first + " go", first + " npm", second + " go", second + " npm",
	})
}

// A repository that is preparing does not stop the others from being
// reported, nor stop a ready instance from serving.
func TestReconcile_StatusReadableWhileAnotherPrepares(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	ready, _ := f.addGoRepo("ready")
	f.wantReady(ready.id)

	gate := filepath.Join(t.TempDir(), "gate")
	script := fmt.Sprintf("#!/bin/sh\nwhile [ ! -e %q ]; do sleep 0.02; done\n", gate)
	check(t, os.WriteFile(filepath.Join(f.rec.pathEnv, "go"), []byte(script), 0o755))
	slow, _ := f.addGoRepo("slow")

	done := make(chan struct{})
	go func() {
		defer close(done)
		f.reconcile()
	}()
	eventually(t, "the slow repository to be preparing", func() bool {
		for _, s := range f.sup.Status() {
			if s.ID == slow.id && s.State == "preparing" {
				return true
			}
		}
		return false
	})
	st := f.status(ready.id)
	wantEqual(t, "state of the ready repository meanwhile", st.State, "ready")
	if st.RSSBytes <= 0 {
		t.Errorf("rss_bytes = %d", st.RSSBytes)
	}
	check(t, os.WriteFile(gate, nil, 0o644))
	<-done
	wantEqual(t, "state of the slow repository", f.status(slow.id).State, "ready")
}

func TestReconcile_LogsRSSPeriodically(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r, _ := f.addGoRepo("example")
	f.wantReady(r.id)
	count := func() int { return strings.Count(f.logs.String(), `"rss_bytes"`) }
	wantEqual(t, "RSS lines when ready", count(), 1)

	f.advance(9 * time.Minute)
	f.reconcile()
	wantEqual(t, "RSS lines after nine minutes", count(), 1)
	f.advance(2 * time.Minute)
	f.reconcile()
	wantEqual(t, "RSS lines after eleven minutes", count(), 2)
}

func TestReconcile_ChildrenGetNoSupervisorEnvironment(t *testing.T) {
	t.Setenv("SERENA_TOKEN", "do-not-leak")
	cfg := allowedConfig()
	cfg.EnvDump = filepath.Join(t.TempDir(), "env")
	f := newSupFixture(t, cfg)
	r, _ := f.addGoRepo("example")
	f.wantReady(r.id)

	dump, err := os.ReadFile(cfg.EnvDump)
	check(t, err)
	if strings.Contains(string(dump), "do-not-leak") || strings.Contains(string(dump), "SERENA_TOKEN") {
		t.Errorf("the token reached serena:\n%s", dump)
	}
	if strings.Contains(f.rec.env(), "do-not-leak") {
		t.Error("the token reached an installer")
	}
	if !strings.Contains(string(dump), "HOME="+filepath.Join(f.cfg.DataDir, "home")) {
		t.Errorf("serena's HOME is not the supervisor's home directory:\n%s", dump)
	}
}

func TestRun_StopsInstancesOnCancel(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	f.cfg.PollInterval = 20 * time.Millisecond
	sup := New(f.cfg, zerolog.Nop())
	r, first := f.addGoRepo("example")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- sup.Run(ctx) }()

	statusOf := func() (RepoStatus, bool) {
		for _, s := range sup.Status() {
			if s.ID == r.id {
				return s, true
			}
		}
		return RepoStatus{}, false
	}
	eventually(t, "the repository to be ready", func() bool {
		s, ok := statusOf()
		return ok && s.State == "ready" && s.Commit == first
	})
	// Later passes pick up a new head by themselves.
	second := r.commit(map[string]string{"f.go": "package x\n"})
	eventually(t, "the new head to be served", func() bool {
		s, ok := statusOf()
		return ok && s.State == "ready" && s.Commit == second
	})
	wantEqual(t, "running copies", len(runningCopies(f.fakeBin)), 1)

	cancel()
	select {
	case err := <-done:
		check(t, err)
	case <-time.After(30 * time.Second):
		t.Fatal("Run did not return after its context ended")
	}
	wantEqual(t, "running copies after cancel", len(runningCopies(f.fakeBin)), 0)
}

func TestRun_FailsWithoutADataDirectory(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	blocker := filepath.Join(t.TempDir(), "file")
	check(t, os.WriteFile(blocker, nil, 0o644))
	f.cfg.DataDir = filepath.Join(blocker, "data")
	err := New(f.cfg, zerolog.Nop()).Run(context.Background())
	wantErr(t, err, "creating")
}

func TestReason(t *testing.T) {
	wantEqual(t, "first line", reason(fmt.Errorf("serena exited\nlots of output")), "serena exited")
	long := reason(fmt.Errorf("%s", strings.Repeat("é", 1000)))
	if len(long) > maxReason+3 || !strings.HasSuffix(long, "...") {
		t.Errorf("reason of a long error has %d bytes: %q", len(long), long)
	}
}

// readyInvariantBroken describes the first repository that is not ready
// exactly when an instance is recorded for it, or returns "" when none is.
func (f *supFixture) readyInvariantBroken() string {
	f.sup.mu.Lock()
	defer f.sup.mu.Unlock()
	for id, st := range f.sup.repos {
		if (st.state == stateReady) != (st.inst != nil) {
			return fmt.Sprintf("%s: state %q, instance recorded: %v", id, st.state, st.inst != nil)
		}
	}
	return ""
}

// While an old instance is being stopped for a new head, the repository is
// not ready, in Status and at the proxy, from the moment the instance is no
// longer recorded. The fake's child ignores SIGTERM, so the stop takes the
// whole grace period and leaves a window to look through.
func TestReconcile_NeverReadyWithoutAnInstance(t *testing.T) {
	cfg := allowedConfig()
	cfg.SpawnChild = true
	f := newSupFixture(t, cfg)
	shortTimings(t, time.Minute, 1500*time.Millisecond)
	r, _ := f.addGoRepo("example")
	f.wantReady(r.id)
	handler := f.sup.Handler()

	second := r.commit(map[string]string{"f.go": "package x\n"})
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.reconcile()
	}()
	sawStopping := false
	for finished := false; !finished; {
		select {
		case <-done:
			finished = true
		default:
		}
		if msg := f.readyInvariantBroken(); msg != "" {
			t.Fatalf("ready and instance disagree: %s", msg)
		}
		st := f.status(r.id)
		if st.State == "ready" && st.Commit != second && st.RSSBytes == 0 {
			t.Fatalf("Status says ready for a stopped instance: %+v", st)
		}
		req := httptest.NewRequest("POST", "/repos/"+r.id.String()+"/mcp", strings.NewReader(initializeBody))
		req.Header.Set("Authorization", bearer)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusServiceUnavailable {
			if rec.Body.String() == `{"error":"ready"}`+"\n" {
				t.Fatal("the proxy answered 503 naming the state ready")
			}
			// The old process is still going down: the window.
			if st.State == "preparing" && len(runningCopies(f.fakeBin)) > 0 {
				sawStopping = true
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !sawStopping {
		t.Error("never saw the repository preparing while the old instance was stopping; the test looked at nothing")
	}
	wantEqual(t, "state after the pass", f.status(r.id).State, "ready")
	wantEqual(t, "invariant after the pass", f.readyInvariantBroken(), "")
}

func TestStatus_ExitedInstanceIsNotReady(t *testing.T) {
	f := newSupFixture(t, allowedConfig())
	r, _ := f.addGoRepo("example")
	f.wantReady(r.id)
	inst := f.instance(r.id)
	check(t, syscall.Kill(runningCopies(f.fakeBin)[0], syscall.SIGKILL))
	waitDone(t, inst)

	st := f.status(r.id)
	wantEqual(t, "state before a pass notices", st.State, "error")
	if !strings.Contains(st.Error, "exited") {
		t.Errorf("error = %q", st.Error)
	}
	wantEqual(t, "rss", st.RSSBytes, int64(0))
}
