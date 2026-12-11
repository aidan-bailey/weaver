package codeintel

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/rs/zerolog"
)

// Timings, variables so tests can shorten them.
var (
	// readyTimeout is how long one start attempt may take to serve its tools.
	readyTimeout = 5 * time.Minute
	// probeInterval is the time between two probes of a starting instance.
	probeInterval = time.Second
	// stopGrace is how long a stopping instance has to exit after SIGTERM.
	stopGrace = 10 * time.Second
)

const (
	// outputTail is how much of Serena's output a failure error carries.
	outputTail = 4096
	// maxLogLine bounds one logged line of Serena's output.
	maxLogLine = 4096
	// waitDelay bounds the wait for Serena's output pipes after it exits, in
	// case a language server it left behind holds them.
	waitDelay = 5 * time.Second
	// killWait is how long to wait for killed processes to be gone.
	killWait = 5 * time.Second
	// markerName is the variable that carries an instance's marker.
	markerName = "WEAVER_SERENA_INSTANCE"
	// orphanRounds bounds the sweeps for processes that outlived their parent.
	orphanRounds = 5
)

// Instance is one running Serena process, serving the three allowed tools.
type Instance struct {
	logger     zerolog.Logger
	cmd        *exec.Cmd
	port       int
	languages  []string
	dropped    []string
	probeFiles []string // see InstanceSpec.ProbeFiles
	out        *outputSink
	done       chan struct{}
	waitErr    error // set before done is closed
	cancelProc context.CancelFunc
	stopOnce   sync.Once

	// root names the Serena process, so its pid is never acted on once it has
	// been reaped and possibly reused.
	root procRef
	// marker is a random NAME=value pair in the environment of the process and
	// of everything it starts, whatever session they move to: it identifies
	// the instance's processes after their parent has gone and they have been
	// re-parented.
	marker string
	// stopping is set when Stop takes over the cleanup, which gives the
	// descendants a grace period.
	stopping    atomic.Bool
	releaseOnce sync.Once

	mu    sync.Mutex
	known []procRef // descendants seen while the instance ran
}

// Port is the loopback port the instance serves MCP on.
func (i *Instance) Port() int { return i.port }

// Languages are the language servers the instance runs, main language first.
func (i *Instance) Languages() []string { return slices.Clone(i.languages) }

// Dropped are the languages that were left out of the instance, in their
// original order, because it did not start with them.
func (i *Instance) Dropped() []string { return slices.Clone(i.dropped) }

// Done is closed once the Serena process has exited and been reaped.
func (i *Instance) Done() <-chan struct{} { return i.done }

// RSS is the resident memory in bytes of the instance's process tree, 0 once
// the process is gone.
func (i *Instance) RSS() int64 {
	if i.exited() || !i.root.exists() {
		return 0
	}
	return sumRSS(i.root.pid, i.liveTree())
}

// liveTree returns the processes below the running Serena process, and
// remembers them, so that they can still be found when it exits by itself and
// they are re-parented. It returns nil once the process has exited: the pid
// may be another process's by then.
func (i *Instance) liveTree() []procRef {
	if i.exited() {
		return nil
	}
	refs := snapshotRooted(i.root)
	i.mu.Lock()
	defer i.mu.Unlock()
	i.known = slices.DeleteFunc(i.known, func(r procRef) bool { return !r.alive() })
	for _, r := range refs {
		if !slices.Contains(i.known, r) {
			i.known = append(i.known, r)
		}
	}
	return refs
}

// orphans returns the live processes that are provably the instance's: the
// extra ones given, those seen while it ran and those that carry its marker.
// Each is identified by pid and start time.
func (i *Instance) orphans(extra []procRef) []procRef {
	i.mu.Lock()
	all := append(slices.Clone(extra), i.known...)
	i.mu.Unlock()
	all = append(all, findByMarker(i.marker)...)
	var out []procRef
	for _, r := range all {
		if r.alive() && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// killOrphans SIGKILLs the instance's processes that are still alive and waits
// for them to be gone, until a sweep finds none (what a dying process forked
// last is caught by the next one).
func (i *Instance) killOrphans(extra []procRef) {
	for range orphanRounds {
		refs := i.orphans(extra)
		if len(refs) == 0 {
			return
		}
		for _, r := range refs {
			r.signal(syscall.SIGKILL)
		}
		waitFor(killWait, func() bool { return !slices.ContainsFunc(refs, procRef.alive) })
	}
}

// releasePort gives the instance's port back for other instances to use.
func (i *Instance) releasePort() {
	i.releaseOnce.Do(func() { releasePort(i.port) })
}

func (i *Instance) exited() bool {
	select {
	case <-i.done:
		return true
	default:
		return false
	}
}

// startFailure marks a failed attempt that a smaller language list may cure:
// the process exited before it was ready, or was not ready in time.
type startFailure struct{ err error }

func (e *startFailure) Error() string { return e.err.Error() }
func (e *startFailure) Unwrap() error { return e.err }

// StartInstance writes the instance's configuration, launches Serena and
// returns once the instance serves exactly AllowedTools. env is the child's
// whole environment (SERENA_HOME is added; SERENA_TOKEN is never passed on,
// whatever env holds). When Serena exits or is not ready in time and the spec
// has more than one language, the last language is dropped and the start is
// tried again; a tool list that differs is an error at once. It honours ctx:
// when ctx ends the process tree is stopped and ctx.Err() returned. A failed
// start leaves no process behind.
func StartInstance(ctx context.Context, bin string, spec InstanceSpec, env []string, logger zerolog.Logger) (*Instance, error) {
	logger = logger.With().Str("instance", spec.ID.String()).Logger()
	langs := slices.Clone(spec.Languages)
	var dropped []string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		attempt := spec
		attempt.Languages = langs
		inst, err := startOnce(ctx, bin, attempt, env, logger)
		if err == nil {
			inst.dropped = dropped
			return inst, nil
		}
		var sf *startFailure
		if !errors.As(err, &sf) || len(langs) <= 1 {
			return nil, err
		}
		last := langs[len(langs)-1]
		logger.Warn().Err(err).Strs("languages", langs).Str("dropped", last).Msg("serena did not start, retrying without its last language")
		dropped = append([]string{last}, dropped...)
		langs = langs[:len(langs)-1]
	}
}

// startOnce is one start attempt with spec.Languages as given.
func startOnce(ctx context.Context, bin string, spec InstanceSpec, env []string, logger zerolog.Logger) (*Instance, error) {
	contextPath, err := WriteSerenaFiles(spec)
	if err != nil {
		return nil, fmt.Errorf("writing serena files: %w", err)
	}
	port, err := reservePort()
	if err != nil {
		return nil, err
	}
	marker, err := newMarker()
	if err != nil {
		releasePort(port)
		return nil, err
	}
	argv := SerenaArgv(bin, spec, contextPath, port)

	// The process outlives no caller context: Stop, not cancellation, ends it,
	// so that it can be given a chance to exit cleanly.
	procCtx, cancelProc := context.WithCancel(context.Background())
	cmd := exec.CommandContext(procCtx, argv[0], argv[1:]...)
	// The working directory is the supervisor's, not the checkout: an
	// interpreter puts its working directory on the module search path, and a
	// repository's json.py would run.
	cmd.Dir = spec.Home
	cmd.Env = append(childEnvWithout(env, "SERENA_HOME", "SERENA_TOKEN", markerName), "SERENA_HOME="+spec.Home, marker)
	cmd.WaitDelay = waitDelay
	ownGroup(cmd)
	out := &outputSink{tail: tailBuffer{max: outputTail}, logger: logger}
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Start(); err != nil {
		cancelProc()
		releasePort(port)
		return nil, fmt.Errorf("starting serena: %w", err)
	}
	pid := cmd.Process.Pid
	root, _ := refOf(pid)
	inst := &Instance{
		root:       root,
		marker:     marker,
		logger:     logger,
		cmd:        cmd,
		port:       port,
		languages:  slices.Clone(spec.Languages),
		probeFiles: slices.Clone(spec.ProbeFiles),
		out:        out,
		done:       make(chan struct{}),
		cancelProc: cancelProc,
	}
	go func() {
		inst.waitErr = cmd.Wait()
		// Whatever is left in the process group goes with the leader. Pids are
		// handed out in turn, so the one just freed is the last to be reused.
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		cancelProc()
		// A process that exits by itself (a failed start included) must not
		// leave language servers behind, in their own sessions or not. When
		// Stop is in charge it does this after the grace period.
		if !inst.stopping.Load() {
			inst.killOrphans(nil)
			inst.releasePort()
		}
		close(inst.done)
	}()

	if err := inst.awaitReady(ctx); err != nil {
		inst.Stop()
		return nil, err
	}
	return inst, nil
}

// childEnvWithout returns env without the variables named in drop.
func childEnvWithout(env []string, drop ...string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(drop, name) {
			out = append(out, kv)
		}
	}
	return out
}

// newMarker returns a NAME=value environment entry no other instance has.
func newMarker() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("creating an instance marker: %w", err)
	}
	return markerName + "=" + hex.EncodeToString(b), nil
}

// awaitReady probes the instance until it serves exactly AllowedTools and, when
// it has a probe file, until a tool call on that file succeeds. It returns a
// *startFailure when the process exits, the readiness deadline passes or the
// call shows the language servers did not start, ctx.Err() when ctx ends, and
// a plain error for a tool list that differs. The caller stops the process on
// any error.
func (i *Instance) awaitReady(ctx context.Context) error {
	baseURL := "http://127.0.0.1:" + strconv.Itoa(i.port)
	// The deadline is a context, not a timer, so that it also bounds a tool
	// call, which waits for the language servers to start.
	rctx, cancelReady := context.WithTimeout(ctx, readyTimeout)
	defer cancelReady()
	tick := time.NewTicker(probeInterval)
	defer tick.Stop()
	var lastErr error
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-i.done:
			return i.exitFailure()
		case <-rctx.Done():
			if err := ctx.Err(); err != nil {
				return err
			}
			msg := fmt.Sprintf("serena was not ready within %s", readyTimeout)
			if lastErr != nil {
				msg += fmt.Sprintf(" (last probe: %v)", lastErr)
			}
			return &startFailure{fmt.Errorf("%s\n%s", msg, i.out.String())}
		case <-tick.C:
		}
		names, err := i.probe(rctx, baseURL)
		if err != nil {
			lastErr = err
			continue
		}
		if i.exited() {
			return i.exitFailure()
		}
		if !slices.Equal(names, AllowedTools) {
			return fmt.Errorf("serena serves the wrong tools: unexpected %v, missing %v", difference(names, AllowedTools), difference(AllowedTools, names))
		}
		if len(i.probeFiles) > 0 {
			if err := i.probeLanguageServers(rctx, baseURL); err != nil {
				var te *toolError
				if errors.As(err, &te) {
					return &startFailure{fmt.Errorf("serena's language servers are not usable: %s\n%s", strings.Join(strings.Fields(te.text), " "), i.out.String())}
				}
				lastErr = err
				continue
			}
		}
		return nil
	}
}

// probe is ProbeTools, abandoned as soon as the process exits.
func (i *Instance) probe(ctx context.Context, baseURL string) ([]string, error) {
	pctx, cancel := i.untilExit(ctx)
	defer cancel()
	return ProbeTools(pctx, baseURL)
}

// probeLanguageServers is ProbeLanguageServers on the instance's probe files,
// abandoned as soon as the process exits.
func (i *Instance) probeLanguageServers(ctx context.Context, baseURL string) error {
	pctx, cancel := i.untilExit(ctx)
	defer cancel()
	return ProbeLanguageServers(pctx, baseURL, i.probeFiles)
}

// untilExit returns a context that ends with ctx or when the process exits.
func (i *Instance) untilExit(ctx context.Context) (context.Context, context.CancelFunc) {
	pctx, cancel := context.WithCancel(ctx)
	go func() {
		select {
		case <-i.done:
			cancel()
		case <-pctx.Done():
		}
	}()
	return pctx, cancel
}

func (i *Instance) exitFailure() error {
	return &startFailure{fmt.Errorf("serena exited before it was ready: %v\n%s", i.waitErr, i.out.String())}
}

// difference returns the names of a that b does not hold, as a non-nil slice.
func difference(a, b []string) []string {
	out := []string{}
	for _, n := range a {
		if !slices.Contains(b, n) {
			out = append(out, n)
		}
	}
	return out
}

// Stop ends the instance's whole process tree and returns once it is gone. It
// collects the descendants first (a language server may live in a session of
// its own) and sends SIGTERM to the process group and to each of them, gives
// them stopGrace to exit, then SIGKILLs the group and whatever is left and
// waits for it to be gone. It is idempotent, and safe to call while the
// process exits by itself; once it has exited, Stop acts only on processes
// that are provably the instance's (its marker, or a pid and start time seen
// while it ran), never on the old pid.
func (i *Instance) Stop() {
	i.stopOnce.Do(i.stop)
}

func (i *Instance) stop() {
	i.stopping.Store(true)
	pid := i.cmd.Process.Pid
	refs := i.orphans(i.liveTree())
	if !i.exited() {
		_ = syscall.Kill(-pid, syscall.SIGTERM)
	}
	for _, r := range refs {
		r.signal(syscall.SIGTERM)
	}
	waitFor(stopGrace, func() bool { return i.exited() && !slices.ContainsFunc(refs, procRef.alive) })

	// Not gone in time: take another look at the tree, which may have grown,
	// and kill all of it.
	if !i.exited() {
		refs = append(refs, i.liveTree()...)
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
	i.cancelProc()
	<-i.done
	i.killOrphans(refs)
	i.releasePort()
}

// waitFor waits until cond holds, or d has passed.
func waitFor(d time.Duration, cond func() bool) {
	timeout := time.NewTimer(d)
	defer timeout.Stop()
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for !cond() {
		select {
		case <-timeout.C:
			return
		case <-poll.C:
		}
	}
}

// outputSink receives Serena's stdout and stderr: it keeps the last bytes for
// failure errors and logs each line at debug level. Nothing in it is parsed
// for a decision.
type outputSink struct {
	mu      sync.Mutex
	tail    tailBuffer
	partial []byte
	logger  zerolog.Logger
}

func (s *outputSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = s.tail.Write(p)
	s.partial = append(s.partial, p...)
	for {
		nl := slices.Index(s.partial, '\n')
		if nl < 0 {
			break
		}
		s.logLine(s.partial[:nl])
		s.partial = s.partial[nl+1:]
	}
	if len(s.partial) > maxLogLine {
		s.logLine(s.partial)
		s.partial = nil
	}
	return len(p), nil
}

func (s *outputSink) logLine(line []byte) {
	if line = []byte(strings.TrimRight(string(line), "\r")); len(line) > 0 {
		s.logger.Debug().Str("output", string(line)).Msg("serena")
	}
}

// String is the last bytes of output.
func (s *outputSink) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tail.String()
}
