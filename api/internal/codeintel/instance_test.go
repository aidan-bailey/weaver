//go:build linux

// These tests read /proc to see whether processes are gone, so they run on
// Linux only, like the code under test.

package codeintel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// fakeBin is the fake Serena, built once by TestMain.
var fakeBin string

func TestMain(m *testing.M) { os.Exit(runTests(m)) }

func runTests(m *testing.M) int {
	dir, err := os.MkdirTemp("", "fakeserena")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)
	goBin, err := exec.LookPath("go")
	if err != nil {
		fmt.Fprintln(os.Stderr, "building the fake serena needs go on PATH:", err)
		return 1
	}
	fakeBin = filepath.Join(dir, "fakeserena")
	build := exec.Command(goBin, "build", "-o", fakeBin, "./testdata/fakeserena")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building the fake serena: %v\n%s", err, out)
		return 1
	}
	return m.Run()
}

// fakeConfig is the fake's fake.json.
type fakeConfig struct {
	Tools           []string `json:"tools"`
	BrokenLanguages []string `json:"broken_languages,omitempty"`
	BrokenLSLangs   []string `json:"broken_ls_languages,omitempty"`
	CallLog         string   `json:"call_log,omitempty"`
	CallHang        bool     `json:"call_hang,omitempty"`
	RefusePaths     []string `json:"refuse_paths,omitempty"`
	EnvDump         string   `json:"env_dump,omitempty"`
	StartLog        string   `json:"start_log,omitempty"`
	SpawnChild      bool     `json:"spawn_child,omitempty"`
	ScrubEnv        bool     `json:"scrub_env,omitempty"`
	ExitAfterSpawn  bool     `json:"exit_after_spawn,omitempty"`
	Hang            bool     `json:"hang,omitempty"`
	OwnerPID        int      `json:"owner_pid,omitempty"`
	OwnerStart      string   `json:"owner_start,omitempty"`
}

// installFake copies the fake into its own directory (it reads fake.json
// beside itself) and returns its path.
func installFake(t *testing.T, cfg fakeConfig) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "serena")
	src, err := os.Open(fakeBin)
	check(t, err)
	defer src.Close()
	dst, err := os.OpenFile(bin, os.O_CREATE|os.O_WRONLY, 0o755)
	check(t, err)
	_, err = io.Copy(dst, src)
	check(t, err)
	check(t, dst.Close())
	// Every fake process dies with this test binary: a kill or a timeout runs
	// no cleanup, and the fake and its child would sleep for good.
	if cfg.OwnerPID == 0 {
		if st, ok := readStat(os.Getpid()); ok {
			cfg.OwnerPID, cfg.OwnerStart = os.Getpid(), strconv.FormatUint(st.start, 10)
		}
	}
	b, err := json.Marshal(cfg)
	check(t, err)
	check(t, os.WriteFile(filepath.Join(dir, "fake.json"), b, 0o644))
	return bin
}

// shortTimings makes probing fast; the readiness deadline and the stop grace
// get the given values.
func shortTimings(t *testing.T, ready, grace time.Duration) {
	t.Helper()
	oldReady, oldInterval, oldGrace := readyTimeout, probeInterval, stopGrace
	readyTimeout, probeInterval, stopGrace = ready, 20*time.Millisecond, grace
	t.Cleanup(func() { readyTimeout, probeInterval, stopGrace = oldReady, oldInterval, oldGrace })
}

func allowedConfig() fakeConfig { return fakeConfig{Tools: slices.Clone(AllowedTools)} }

// startFake starts an instance of the fake. A started instance is stopped
// when the test ends.
func startFake(t *testing.T, cfg fakeConfig, langs ...string) (*Instance, InstanceSpec, string, error) {
	t.Helper()
	bin := installFake(t, cfg)
	spec := testSpec(t, langs...)
	env := childEnv("/usr/bin", spec.Home, filepath.Join(spec.Home, "cache"))
	inst, err := StartInstance(context.Background(), bin, spec, env, zerolog.Nop())
	if inst != nil {
		t.Cleanup(inst.Stop)
	}
	return inst, spec, bin, err
}

// eventually polls cond until it holds or ten seconds pass.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// runningCopies returns the pids of the live processes that run the
// executable at bin, wherever they are in the process tree.
func runningCopies(bin string) []int {
	entries, _ := os.ReadDir("/proc")
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if exe, err := os.Readlink("/proc/" + e.Name() + "/exe"); err == nil && exe == bin {
			if st, ok := readStat(pid); ok && st.state != 'Z' {
				pids = append(pids, pid)
			}
		}
	}
	return pids
}

func startLog(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	check(t, err)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func TestStart_Ready(t *testing.T) {
	shortTimings(t, time.Minute, 5*time.Second)
	inst, spec, bin, err := startFake(t, allowedConfig(), "go", "typescript")
	check(t, err)

	wantEqual(t, "Languages", inst.Languages(), []string{"go", "typescript"})
	if len(inst.Dropped()) != 0 {
		t.Errorf("Dropped = %v", inst.Dropped())
	}
	if inst.Port() <= 0 {
		t.Errorf("Port = %d", inst.Port())
	}
	names, err := ProbeTools(context.Background(), "http://127.0.0.1:"+strconv.Itoa(inst.Port()))
	check(t, err)
	wantEqual(t, "tools served", names, AllowedTools)
	select {
	case <-inst.Done():
		t.Error("Done is closed for a running instance")
	default:
	}
	if !exists(filepath.Join(spec.Checkout, ".serena", "project.yml")) {
		t.Error("the project file was not written")
	}
	wantEqual(t, "running copies", len(runningCopies(bin)), 1)
}

func TestStart_ExtraToolIsError(t *testing.T) {
	shortTimings(t, time.Minute, 5*time.Second)
	cfg := allowedConfig()
	cfg.Tools = append(cfg.Tools, "execute_shell_command")
	cfg.StartLog = filepath.Join(t.TempDir(), "starts")
	inst, _, bin, err := startFake(t, cfg, "go", "typescript")
	if inst != nil {
		t.Fatal("an instance with an extra tool was returned")
	}
	wantErr(t, err, "execute_shell_command")
	wantEqual(t, "attempts: a wrong tool list is not retried with fewer languages", startLog(t, cfg.StartLog), []string{"go,typescript"})
	wantEqual(t, "running copies", runningCopies(bin), []int(nil))
}

func TestStart_MissingToolIsError(t *testing.T) {
	shortTimings(t, time.Minute, 5*time.Second)
	cfg := fakeConfig{Tools: []string{"find_symbol", "get_symbols_overview"}}
	inst, _, bin, err := startFake(t, cfg, "go")
	if inst != nil {
		t.Fatal("an instance with a missing tool was returned")
	}
	wantErr(t, err, "find_referencing_symbols")
	wantEqual(t, "running copies", runningCopies(bin), []int(nil))
}

func TestStart_RenamedToolIsError(t *testing.T) {
	shortTimings(t, time.Minute, 5*time.Second)
	cfg := fakeConfig{Tools: []string{"find_referencing_symbols", "find_symbol", "get_symbols_overview_v2"}}
	_, _, _, err := startFake(t, cfg, "go")
	wantErr(t, err, "get_symbols_overview_v2", "get_symbols_overview")
}

func TestStart_DropsLeastCommonLanguage(t *testing.T) {
	shortTimings(t, time.Minute, 5*time.Second)
	t.Run("one language is broken", func(t *testing.T) {
		cfg := allowedConfig()
		cfg.BrokenLanguages = []string{"python"}
		cfg.StartLog = filepath.Join(t.TempDir(), "starts")
		inst, _, _, err := startFake(t, cfg, "go", "typescript", "python")
		check(t, err)
		wantEqual(t, "Languages", inst.Languages(), []string{"go", "typescript"})
		wantEqual(t, "Dropped", inst.Dropped(), []string{"python"})
		wantEqual(t, "attempts", startLog(t, cfg.StartLog), []string{"go,typescript,python", "go,typescript"})
	})
	t.Run("two are broken", func(t *testing.T) {
		cfg := allowedConfig()
		cfg.BrokenLanguages = []string{"typescript", "python"}
		inst, _, _, err := startFake(t, cfg, "go", "typescript", "python")
		check(t, err)
		wantEqual(t, "Languages", inst.Languages(), []string{"go"})
		wantEqual(t, "Dropped, in the original order", inst.Dropped(), []string{"typescript", "python"})
	})
	t.Run("the main language is broken", func(t *testing.T) {
		cfg := allowedConfig()
		cfg.BrokenLanguages = []string{"go"}
		cfg.StartLog = filepath.Join(t.TempDir(), "starts")
		inst, _, bin, err := startFake(t, cfg, "go", "typescript", "python")
		if inst != nil {
			t.Fatal("an instance was returned")
		}
		wantErr(t, err, "exited before it was ready", "language server go failed to start")
		wantEqual(t, "attempts", startLog(t, cfg.StartLog), []string{"go,typescript,python", "go,typescript", "go"})
		wantEqual(t, "running copies", runningCopies(bin), []int(nil))
	})
}

// startFakeProbing is startFake with the spec's ProbeFiles set.
func startFakeProbing(t *testing.T, cfg fakeConfig, probeFiles []string, langs ...string) (*Instance, string, error) {
	t.Helper()
	bin := installFake(t, cfg)
	spec := testSpec(t, langs...)
	spec.ProbeFiles = probeFiles
	env := childEnv("/usr/bin", spec.Home, filepath.Join(spec.Home, "cache"))
	inst, err := StartInstance(context.Background(), bin, spec, env, zerolog.Nop())
	if inst != nil {
		t.Cleanup(inst.Stop)
	}
	return inst, bin, err
}

// Serena serves its tool list while its language servers start in the
// background, and keeps serving it when they failed: a list alone is no
// readiness.
func TestStart_ProbeFilesWaitForALanguageServerCall(t *testing.T) {
	shortTimings(t, time.Minute, 5*time.Second)
	cfg := allowedConfig()
	cfg.CallLog = filepath.Join(t.TempDir(), "calls")
	inst, _, err := startFakeProbing(t, cfg, []string{"pkg/main.go"}, "go")
	check(t, err)
	wantEqual(t, "Languages", inst.Languages(), []string{"go"})
	wantEqual(t, "calls", startLog(t, cfg.CallLog), []string{"get_symbols_overview pkg/main.go"})
}

// Serena refusing one file says nothing about the language servers: the next
// candidate decides, and a healthy repository stays ready with every language.
func TestStart_AFileSerenaRefusesDoesNotFailTheStart(t *testing.T) {
	shortTimings(t, time.Minute, 5*time.Second)
	cfg := allowedConfig()
	cfg.RefusePaths = []string{"gen.go"}
	cfg.CallLog = filepath.Join(t.TempDir(), "calls")
	cfg.StartLog = filepath.Join(t.TempDir(), "starts")
	inst, bin, err := startFakeProbing(t, cfg, []string{"gen.go", "pkg/main.go", "pkg/other.go"}, "go", "python")
	check(t, err)
	wantEqual(t, "Languages", inst.Languages(), []string{"go", "python"})
	wantEqual(t, "Dropped", inst.Dropped(), []string(nil))
	wantEqual(t, "calls", startLog(t, cfg.CallLog), []string{"get_symbols_overview gen.go", "get_symbols_overview pkg/main.go"})
	wantEqual(t, "attempts", startLog(t, cfg.StartLog), []string{"go,python"})
	wantEqual(t, "running copies", len(runningCopies(bin)), 1)
}

func TestStart_FailedLanguageServersDropTheLastLanguage(t *testing.T) {
	shortTimings(t, time.Minute, 5*time.Second)
	cfg := allowedConfig()
	cfg.BrokenLSLangs = []string{"python"}
	cfg.StartLog = filepath.Join(t.TempDir(), "starts")
	inst, bin, err := startFakeProbing(t, cfg, []string{"pkg/main.go"}, "go", "python")
	check(t, err)
	wantEqual(t, "Languages", inst.Languages(), []string{"go"})
	wantEqual(t, "Dropped", inst.Dropped(), []string{"python"})
	wantEqual(t, "attempts", startLog(t, cfg.StartLog), []string{"go,python", "go"})
	wantEqual(t, "running copies", len(runningCopies(bin)), 1)

	t.Run("every candidate refused is the same failure", func(t *testing.T) {
		cfg := allowedConfig()
		cfg.BrokenLSLangs = []string{"go"}
		cfg.CallLog = filepath.Join(t.TempDir(), "calls")
		_, _, err := startFakeProbing(t, cfg, []string{"a.go", "b.go", "c.go"}, "go")
		wantErr(t, err, "language servers are not usable")
		wantEqual(t, "every candidate was tried", startLog(t, cfg.CallLog), []string{"get_symbols_overview a.go", "get_symbols_overview b.go", "get_symbols_overview c.go"})
	})

	t.Run("the main language's own failure is an error that says why", func(t *testing.T) {
		cfg := allowedConfig()
		cfg.BrokenLSLangs = []string{"go"}
		inst, bin, err := startFakeProbing(t, cfg, []string{"pkg/main.go"}, "go")
		if inst != nil {
			t.Fatal("an instance whose language servers failed was returned")
		}
		wantErr(t, err, "language servers are not usable", "language server manager is not initialized", "python: [Errno 13]")
		wantEqual(t, "running copies", runningCopies(bin), []int(nil))
	})
}

func TestStart_NoProbeFilesTrustTheToolList(t *testing.T) {
	shortTimings(t, time.Minute, 5*time.Second)
	cfg := allowedConfig()
	cfg.BrokenLSLangs = []string{"go"}
	cfg.CallLog = filepath.Join(t.TempDir(), "calls")
	_, _, err := startFakeProbing(t, cfg, nil, "go")
	check(t, err)
	if exists(cfg.CallLog) {
		t.Error("a tool was called without a probe file")
	}
}

func TestStart_ALanguageServerCallThatNeverAnswersHitsTheDeadline(t *testing.T) {
	shortTimings(t, 500*time.Millisecond, 5*time.Second)
	cfg := allowedConfig()
	cfg.CallHang = true
	cfg.StartLog = filepath.Join(t.TempDir(), "starts")
	inst, bin, err := startFakeProbing(t, cfg, []string{"pkg/main.go"}, "go", "python")
	if inst != nil {
		t.Fatal("an instance was returned")
	}
	wantErr(t, err, "not ready within")
	wantEqual(t, "attempts: the deadline drops the last language", startLog(t, cfg.StartLog), []string{"go,python", "go"})
	wantEqual(t, "running copies", runningCopies(bin), []int(nil))
}

func TestStart_DeadlinePassed(t *testing.T) {
	shortTimings(t, 300*time.Millisecond, 5*time.Second)
	cfg := fakeConfig{Hang: true, StartLog: filepath.Join(t.TempDir(), "starts")}
	inst, _, bin, err := startFake(t, cfg, "go", "typescript")
	if inst != nil {
		t.Fatal("an instance was returned")
	}
	wantErr(t, err, "not ready within")
	wantEqual(t, "attempts: a deadline drops the last language", startLog(t, cfg.StartLog), []string{"go,typescript", "go"})
	wantEqual(t, "running copies", runningCopies(bin), []int(nil))
}

func TestStart_ContextCancelStopsTheProcess(t *testing.T) {
	shortTimings(t, time.Minute, 5*time.Second)
	bin := installFake(t, fakeConfig{Hang: true})
	spec := testSpec(t, "go")
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	inst, err := StartInstance(ctx, bin, spec, childEnv("/usr/bin", spec.Home, spec.Home), zerolog.Nop())
	if inst != nil {
		inst.Stop()
		t.Fatal("an instance was returned")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want the context's", err)
	}
	wantEqual(t, "running copies", runningCopies(bin), []int(nil))
}

func TestStart_CancelledContextStartsNothing(t *testing.T) {
	bin := installFake(t, allowedConfig())
	spec := testSpec(t, "go")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := StartInstance(ctx, bin, spec, nil, zerolog.Nop())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
}

func TestStart_BinaryMissing(t *testing.T) {
	spec := testSpec(t, "go", "typescript")
	_, err := StartInstance(context.Background(), filepath.Join(t.TempDir(), "nope"), spec, nil, zerolog.Nop())
	wantErr(t, err, "starting serena")
}

func TestStart_RejectsBadSpec(t *testing.T) {
	spec := testSpec(t)
	_, err := StartInstance(context.Background(), fakeBin, spec, nil, zerolog.Nop())
	wantErr(t, err, "language")
}

func TestStart_EnvHasNoToken(t *testing.T) {
	shortTimings(t, time.Minute, 5*time.Second)
	t.Setenv("SERENA_TOKEN", "secret-token-value")
	t.Setenv("WEAVER_TEST_INHERIT", "inherited")

	cfg := allowedConfig()
	cfg.EnvDump = filepath.Join(t.TempDir(), "env")
	inst, spec, _, err := startFake(t, cfg, "go")
	check(t, err)
	inst.Stop()

	dump, err := os.ReadFile(cfg.EnvDump)
	check(t, err)
	if strings.Contains(string(dump), "secret-token-value") || strings.Contains(string(dump), "SERENA_TOKEN") {
		t.Errorf("the token reached the child:\n%s", dump)
	}
	if strings.Contains(string(dump), "WEAVER_TEST_INHERIT") {
		t.Errorf("the supervisor's environment reached the child:\n%s", dump)
	}
	if !slices.Contains(strings.Split(string(dump), "\n"), "SERENA_HOME="+spec.Home) {
		t.Errorf("no SERENA_HOME=%s in:\n%s", spec.Home, dump)
	}
}

func TestStart_EnvPassedInIsFiltered(t *testing.T) {
	shortTimings(t, time.Minute, 5*time.Second)
	cfg := allowedConfig()
	cfg.EnvDump = filepath.Join(t.TempDir(), "env")
	bin := installFake(t, cfg)
	spec := testSpec(t, "go")
	env := []string{"PATH=/usr/bin", "SERENA_TOKEN=leaked", "SERENA_HOME=/elsewhere", markerName + "=forged"}
	inst, err := StartInstance(context.Background(), bin, spec, env, zerolog.Nop())
	check(t, err)
	inst.Stop()

	dump, err := os.ReadFile(cfg.EnvDump)
	check(t, err)
	lines := strings.Split(string(dump), "\n")
	if len(lines) != 3 {
		t.Fatalf("environment = %q", lines)
	}
	wantEqual(t, "the child's environment", lines[:2], []string{"PATH=/usr/bin", "SERENA_HOME=" + spec.Home})
	if !strings.HasPrefix(lines[2], markerName+"=") || lines[2] == markerName+"=forged" {
		t.Errorf("want the instance's own marker as the third entry, got %q", lines[2])
	}
}

func TestStop_KillsTree(t *testing.T) {
	shortTimings(t, time.Minute, 300*time.Millisecond)
	cfg := allowedConfig()
	cfg.SpawnChild = true
	inst, _, bin, err := startFake(t, cfg, "go")
	check(t, err)

	pid := inst.cmd.Process.Pid
	// The child is in a session of its own, so the process group does not
	// cover it, and it ignores SIGTERM.
	kids := snapshotTree(pid)
	if len(kids) != 1 {
		t.Fatalf("tree below the fake = %v, want its one child", kids)
	}
	if sid := sessionOf(t, kids[0].pid); sid == sessionOf(t, pid) {
		t.Fatalf("the child shares the fake's session %d", sid)
	}

	inst.Stop()

	select {
	case <-inst.Done():
	default:
		t.Error("Done is not closed after Stop")
	}
	if kids[0].alive() {
		t.Error("the child in its own session survived Stop")
	}
	wantEqual(t, "running copies", runningCopies(bin), []int(nil))
	if got := inst.RSS(); got != 0 {
		t.Errorf("RSS after Stop = %d", got)
	}
}

func sessionOf(t *testing.T, pid int) int {
	t.Helper()
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	check(t, err)
	fields := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
	sid, err := strconv.Atoi(fields[3]) // field 6 of the file; fields[0] is field 3
	check(t, err)
	return sid
}

func TestStop_IdempotentAndConcurrent(t *testing.T) {
	shortTimings(t, time.Minute, 300*time.Millisecond)
	inst, _, bin, err := startFake(t, allowedConfig(), "go")
	check(t, err)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			inst.Stop()
		}()
	}
	wg.Wait()
	inst.Stop()
	wantEqual(t, "running copies", runningCopies(bin), []int(nil))
}

func TestStop_AfterTheProcessExitedByItself(t *testing.T) {
	shortTimings(t, time.Minute, 300*time.Millisecond)
	inst, _, bin, err := startFake(t, allowedConfig(), "go")
	check(t, err)

	check(t, syscall.Kill(inst.cmd.Process.Pid, syscall.SIGKILL))
	waitDone(t, inst)
	if got := inst.RSS(); got != 0 {
		t.Errorf("RSS of an exited instance = %d", got)
	}
	if portHeld(inst.Port()) {
		t.Error("the port of an exited instance is still held")
	}
	inst.Stop()
	wantEqual(t, "running copies", runningCopies(bin), []int(nil))
}

func TestInstance_RSS(t *testing.T) {
	shortTimings(t, time.Minute, 300*time.Millisecond)
	cfg := allowedConfig()
	cfg.SpawnChild = true
	inst, _, _, err := startFake(t, cfg, "go")
	check(t, err)

	got := inst.RSS()
	if got <= 0 {
		t.Fatalf("RSS = %d, want a positive size", got)
	}
	// The tree holds the fake and its child, so it is no smaller than the fake.
	if own := rss(inst.cmd.Process.Pid); got < own {
		t.Errorf("RSS = %d, smaller than the fake's own %d", got, own)
	}
}

func TestChildEnvWithout(t *testing.T) {
	got := childEnvWithout([]string{"A=1", "SERENA_TOKEN=x", "SERENA_TOKEN_2=y", "B"}, "SERENA_TOKEN")
	wantEqual(t, "env", got, []string{"A=1", "SERENA_TOKEN_2=y", "B"})
}

func TestOutputSink(t *testing.T) {
	var logged strings.Builder
	s := &outputSink{tail: tailBuffer{max: 16}, logger: zerolog.New(&logged).Level(zerolog.DebugLevel)}
	_, _ = s.Write([]byte("first li"))
	_, _ = s.Write([]byte("ne\r\nsecond line\n\npartial"))
	wantEqual(t, "tail", s.String(), "nd line\n\npartial")
	for _, want := range []string{`"output":"first line"`, `"output":"second line"`} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("log %q lacks %s", logged.String(), want)
		}
	}
	if n := strings.Count(logged.String(), "\n"); n != 2 {
		t.Errorf("%d lines logged, want 2 (no empty line, no partial one):\n%s", n, logged.String())
	}
	// A line without an end is cut at the bound rather than kept forever.
	_, _ = s.Write([]byte(strings.Repeat("x", maxLogLine+1)))
	if len(s.partial) != 0 {
		t.Errorf("%d bytes of an endless line are held", len(s.partial))
	}
}

func waitDone(t *testing.T, inst *Instance) {
	t.Helper()
	eventually(t, "Done to close", func() bool {
		select {
		case <-inst.Done():
			return true
		default:
			return false
		}
	})
}

// A process that exits by itself leaves its children in sessions of their own
// to init: they must still be found and killed, and by the time Done is
// closed.
func TestExit_KillsReparentedLanguageServers(t *testing.T) {
	shortTimings(t, time.Minute, 300*time.Millisecond)
	cfg := allowedConfig()
	cfg.SpawnChild = true
	inst, _, bin, err := startFake(t, cfg, "go")
	check(t, err)
	wantEqual(t, "running copies (the fake and its child)", len(runningCopies(bin)), 2)

	check(t, syscall.Kill(inst.cmd.Process.Pid, syscall.SIGKILL))
	waitDone(t, inst)
	wantEqual(t, "running copies when Done is closed", runningCopies(bin), []int(nil))
}

// A child that clears its environment carries no marker; the tree seen while
// the instance ran still finds it.
func TestExit_KillsChildThatScrubbedItsEnvironmentWhenSeenWhileRunning(t *testing.T) {
	shortTimings(t, time.Minute, 300*time.Millisecond)
	cfg := allowedConfig()
	cfg.SpawnChild = true
	cfg.ScrubEnv = true
	inst, _, bin, err := startFake(t, cfg, "go")
	check(t, err)

	for _, r := range findByMarker(inst.marker) {
		if r.pid != inst.cmd.Process.Pid {
			t.Fatalf("process %d carries the marker: the child did not scrub its environment", r.pid)
		}
	}
	if inst.RSS() <= 0 { // takes the tree's refs
		t.Fatal("no RSS")
	}
	check(t, syscall.Kill(inst.cmd.Process.Pid, syscall.SIGKILL))
	waitDone(t, inst)
	wantEqual(t, "running copies when Done is closed", runningCopies(bin), []int(nil))
}

// Every failed attempt of a start, the language-dropping retries included,
// leaves nothing behind.
func TestStart_FailedAttemptsLeaveNoOrphans(t *testing.T) {
	shortTimings(t, time.Minute, 300*time.Millisecond)
	cfg := fakeConfig{SpawnChild: true, ExitAfterSpawn: true, StartLog: filepath.Join(t.TempDir(), "starts")}
	inst, _, bin, err := startFake(t, cfg, "go", "typescript")
	if inst != nil {
		t.Fatal("an instance was returned")
	}
	wantErr(t, err, "exited before it was ready")
	wantEqual(t, "attempts", startLog(t, cfg.StartLog), []string{"go,typescript", "go"})
	wantEqual(t, "running copies", runningCopies(bin), []int(nil))
}

// Once the process has been reaped its pid may be another process's: Stop must
// not walk or signal anything below it.
func TestStop_AfterExitLeavesTheReusedPidAlone(t *testing.T) {
	shortTimings(t, time.Minute, 200*time.Millisecond)
	inst, _, _, err := startFake(t, allowedConfig(), "go")
	check(t, err)
	check(t, syscall.Kill(inst.cmd.Process.Pid, syscall.SIGKILL))
	waitDone(t, inst)

	// Another process takes over the pid.
	bystander := startSleepers(t)
	refs := snapshotTree(bystander.Process.Pid)
	inst.cmd.Process.Pid = bystander.Process.Pid

	if got := inst.liveTree(); got != nil {
		t.Errorf("liveTree of an exited instance = %v", got)
	}
	if got := inst.RSS(); got != 0 {
		t.Errorf("RSS = %d", got)
	}
	inst.Stop()
	for _, r := range refs {
		if !r.alive() {
			t.Errorf("Stop killed %v, which is not the instance's", r)
		}
	}
	if _, ok := readStat(bystander.Process.Pid); !ok {
		t.Error("Stop killed the process that took the pid")
	}
}

// recordPorts makes the ports the instances pick observable.
func recordPorts(t *testing.T) func() []int {
	t.Helper()
	var mu sync.Mutex
	var got []int
	old := portSource
	portSource = func() (int, error) {
		p, err := kernelPort()
		mu.Lock()
		got = append(got, p)
		mu.Unlock()
		return p, err
	}
	t.Cleanup(func() { portSource = old })
	return func() []int {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

func TestStop_ReleasesThePort(t *testing.T) {
	shortTimings(t, time.Minute, 300*time.Millisecond)
	inst, _, _, err := startFake(t, allowedConfig(), "go")
	check(t, err)
	if !portHeld(inst.Port()) {
		t.Error("the port of a running instance is not held")
	}
	inst.Stop()
	if portHeld(inst.Port()) {
		t.Error("the port of a stopped instance is still held")
	}
}

func TestStart_FailedStartReleasesItsPorts(t *testing.T) {
	shortTimings(t, time.Minute, 300*time.Millisecond)
	picked := recordPorts(t)
	cfg := allowedConfig()
	cfg.BrokenLanguages = []string{"go"}
	_, _, _, err := startFake(t, cfg, "go", "typescript")
	wantErr(t, err, "exited before")
	ports := picked()
	wantEqual(t, "ports picked, one per attempt", len(ports), 2)
	for _, p := range ports {
		if portHeld(p) {
			t.Errorf("port %d is still held after the start failed", p)
		}
	}
}

// Two starts that are given the same port by the kernel never share it: the
// slower one's probe would otherwise reach the faster one's server.
func TestStart_OverlappingStartsDoNotShareAPort(t *testing.T) {
	shortTimings(t, time.Minute, 300*time.Millisecond)
	fixed, err := kernelPort()
	check(t, err)
	var calls atomic.Int32
	old := portSource
	portSource = func() (int, error) {
		if calls.Add(1) <= 2 {
			return fixed, nil // both starts are offered the same port first
		}
		return kernelPort()
	}
	t.Cleanup(func() { portSource = old })

	var bins [2]string
	var specs [2]InstanceSpec
	for i := range bins {
		bins[i] = installFake(t, allowedConfig())
		specs[i] = testSpec(t, "go")
	}
	var insts [2]*Instance
	var errs [2]error
	var wg sync.WaitGroup
	for i := range insts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			insts[i], errs[i] = StartInstance(context.Background(), bins[i], specs[i], nil, zerolog.Nop())
		}()
	}
	wg.Wait()
	for i := range insts {
		check(t, errs[i])
		t.Cleanup(insts[i].Stop)
	}
	if insts[0].Port() == insts[1].Port() {
		t.Fatalf("both instances got port %d", insts[0].Port())
	}
	for _, in := range insts {
		if !portHeld(in.Port()) {
			t.Errorf("port %d of a running instance is not held", in.Port())
		}
	}
}

// A fake (and the child that ignores SIGTERM) must not outlive the process
// that installed it: when the owner is gone, both exit by themselves.
func TestFake_ExitsWhenItsOwnerIsGone(t *testing.T) {
	owner := exec.Command("sleep", "300")
	check(t, owner.Start())
	t.Cleanup(func() { _ = owner.Process.Kill(); _, _ = owner.Process.Wait() })
	st, ok := readStat(owner.Process.Pid)
	if !ok {
		t.Skip("no /proc")
	}
	cfg := fakeConfig{Hang: true, SpawnChild: true, OwnerPID: owner.Process.Pid, OwnerStart: strconv.FormatUint(st.start, 10)}
	bin := installFake(t, cfg)
	spec := testSpec(t, "go")
	check(t, os.MkdirAll(filepath.Join(spec.Checkout, ".serena"), 0o755))
	_, err := WriteSerenaFiles(spec)
	check(t, err)
	cmd := exec.Command(bin, "start-mcp-server", "--transport", "streamable-http", "--host", "127.0.0.1", "--port", "1",
		"--project", spec.Checkout, "--context", filepath.Join(spec.Home, serenaContextFile))
	check(t, cmd.Start())
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	deadline := time.Now().Add(5 * time.Second)
	for len(runningCopies(bin)) < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	wantEqual(t, "the fake and its child run while the owner lives", len(runningCopies(bin)), 2)

	check(t, owner.Process.Kill())
	_, _ = owner.Process.Wait()
	go func() { _ = cmd.Wait() }() // reap the fake, as the supervisor would
	deadline = time.Now().Add(5 * time.Second)
	for len(runningCopies(bin)) > 0 && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	wantEqual(t, "running copies once the owner is gone", runningCopies(bin), []int(nil))
}
