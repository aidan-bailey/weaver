package workers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/codegraph"
	"github.com/aidan-bailey/weaver/internal/codegraph/graphbuild"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

const codeGraphCommit = "0123456789abcdef0123456789abcdef01234567"

type recordedCodeGraph struct {
	id, token uuid.UUID
	build     model.CodeGraphBuild
	limited   bool // recorded under a context with a deadline
}

type recordedCodeGraphFailure struct {
	id, token   uuid.UUID
	commit, key string
	limited     bool
}

type releasedCodeGraph struct {
	id, token uuid.UUID
	within    time.Duration // what was left of the context's deadline; 0 without one
}

// fakeCodeGraphStore fails a call under a context that is over, as a database does.
type fakeCodeGraphStore struct {
	mu        sync.Mutex
	claims    []*model.CodeGraphClaim
	calls     []string // in order, the builder's sweeps among them
	extractor string
	format    int
	lease     time.Duration

	graphs   []recordedCodeGraph
	failures []recordedCodeGraphFailure
	released []releasedCodeGraph

	deleteErr, claimErr, recordErr, releaseErr error

	onClaim  func(n int)               // inside ClaimDue's n-th call, from 1
	onRecord func(ctx context.Context) // inside RecordGraph
}

func (s *fakeCodeGraphStore) note(call string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, call)
	n := 0
	for _, c := range s.calls {
		if c == call {
			n++
		}
	}
	return n
}

func (s *fakeCodeGraphStore) count(call string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		if c == call {
			n++
		}
	}
	return n
}

func (s *fakeCodeGraphStore) ClaimDue(ctx context.Context, extractor string, format int, lease time.Duration) (*model.CodeGraphClaim, error) {
	n := s.note("claim")
	if s.onClaim != nil {
		s.onClaim(n)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.extractor, s.format, s.lease = extractor, format, lease
	if s.claimErr != nil {
		return nil, s.claimErr
	}
	if len(s.claims) == 0 {
		return nil, nil
	}
	claim := s.claims[0]
	s.claims = s.claims[1:]
	return claim, nil
}

func (s *fakeCodeGraphStore) RecordGraph(ctx context.Context, id, token uuid.UUID, b model.CodeGraphBuild) error {
	s.note("record")
	if s.onRecord != nil {
		s.onRecord(ctx)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recordErr != nil {
		return s.recordErr
	}
	_, limited := ctx.Deadline()
	s.graphs = append(s.graphs, recordedCodeGraph{id: id, token: token, build: b, limited: limited})
	return nil
}

func (s *fakeCodeGraphStore) RecordFailure(ctx context.Context, id, token uuid.UUID, commit, key string) error {
	s.note("failure")
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recordErr != nil {
		return s.recordErr
	}
	_, limited := ctx.Deadline()
	s.failures = append(s.failures, recordedCodeGraphFailure{id: id, token: token, commit: commit, key: key, limited: limited})
	return nil
}

func (s *fakeCodeGraphStore) Release(ctx context.Context, id, token uuid.UUID) error {
	s.note("release")
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.releaseErr != nil {
		return s.releaseErr
	}
	released := releasedCodeGraph{id: id, token: token}
	if deadline, ok := ctx.Deadline(); ok {
		released.within = time.Until(deadline)
	}
	s.released = append(s.released, released)
	return nil
}

func (s *fakeCodeGraphStore) DeleteUnwanted(context.Context) (int64, error) {
	s.note("delete")
	return 0, s.deleteErr
}

type fakeCodeGraphBuilder struct {
	store *fakeCodeGraphStore // whose calls the sweeps are noted in
	// build answers the n-th Build, from 1.
	build func(ctx context.Context, n int) (*graphbuild.Result, error)

	mu        sync.Mutex
	built     []model.CodeGraphClaim // the repository and commit of each Build
	olderThan time.Duration
	sweepFor  time.Duration // what was left of the sweep's deadline
	sweepErr  error
}

func (b *fakeCodeGraphBuilder) Build(ctx context.Context, repoID uuid.UUID, commit string) (*graphbuild.Result, error) {
	b.mu.Lock()
	b.built = append(b.built, model.CodeGraphClaim{RepositoryID: repoID, Commit: commit})
	n := len(b.built)
	b.mu.Unlock()
	return b.build(ctx, n)
}

func (b *fakeCodeGraphBuilder) Sweep(ctx context.Context, olderThan time.Duration) error {
	b.store.note("sweep")
	b.mu.Lock()
	defer b.mu.Unlock()
	b.olderThan = olderThan
	if deadline, ok := ctx.Deadline(); ok {
		b.sweepFor = time.Until(deadline)
	}
	return b.sweepErr
}

func (b *fakeCodeGraphBuilder) builds() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.built)
}

// codeGraphLog is the task's log, one JSON object a line.
type codeGraphLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *codeGraphLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *codeGraphLog) lines(t *testing.T) []map[string]any {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	var lines []map[string]any
	for line := range strings.Lines(l.buf.String()) {
		var fields map[string]any
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		lines = append(lines, fields)
	}
	return lines
}

// at returns the lines of a level.
func (l *codeGraphLog) at(t *testing.T, level string) []map[string]any {
	t.Helper()
	return slices.DeleteFunc(l.lines(t), func(line map[string]any) bool { return line["level"] != level })
}

func (l *codeGraphLog) quiet(t *testing.T) {
	t.Helper()
	if warned, failed := l.at(t, "warn"), l.at(t, "error"); len(warned)+len(failed) > 0 {
		t.Errorf("warnings %v and errors %v, want none", warned, failed)
	}
}

func testCodeGraph() *codegraph.Graph {
	return &codegraph.Graph{
		Groups: []codegraph.Group{{ID: "g1", Name: "Mirrors", Place: "api/internal"}},
		Nodes: []codegraph.Node{
			{ID: "a", Name: "repo_mirror.go", Path: "api/repo_mirror.go", Kind: codegraph.KindFile},
			{ID: "b", Name: "MirrorTask.Run()", Path: "api/repo_mirror.go", Line: 12, Kind: codegraph.KindFunction, Comment: "Run syncs."},
			{ID: "c", Name: "Scheduler", Path: "api/scheduler.go", Line: 3, Kind: codegraph.KindDefinition},
		},
		Links: []codegraph.Link{{From: 1, To: 2, Relation: "calls"}},
	}
}

func testCodeGraphResult() *graphbuild.Result {
	return &graphbuild.Result{Graph: testCodeGraph(), Files: 5}
}

func codeGraphClaim() *model.CodeGraphClaim {
	return &model.CodeGraphClaim{RepositoryID: uuid.New(), Commit: codeGraphCommit, Token: uuid.New()}
}

// newTestCodeGraphTask returns a task whose builder gives testCodeGraphResult, until the test
// sets another build.
func newTestCodeGraphTask(t *testing.T, claims ...*model.CodeGraphClaim) (*CodeGraphTask, *fakeCodeGraphStore, *fakeCodeGraphBuilder, *codeGraphLog) {
	t.Helper()
	store := &fakeCodeGraphStore{claims: claims}
	builder := &fakeCodeGraphBuilder{store: store, build: func(context.Context, int) (*graphbuild.Result, error) {
		return testCodeGraphResult(), nil
	}}
	logs := &codeGraphLog{}
	task := NewCodeGraphTask(store, builder, CodeGraphConfig{Timeout: 5 * time.Minute}, zerolog.New(logs))
	t.Cleanup(task.Shutdown)
	return task, store, builder, logs
}

// await waits for a signal, and fails the test when it doesn't come.
func await(t *testing.T, signal <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func runCodeGraphTask(t *testing.T, task *CodeGraphTask) {
	t.Helper()
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run() = %v", err)
	}
	task.wait()
}

func TestCodeGraphTask_BuildsAndRecords(t *testing.T) {
	claim := codeGraphClaim()
	task, store, builder, logs := newTestCodeGraphTask(t, claim)
	var buildFor time.Duration
	builder.build = func(ctx context.Context, _ int) (*graphbuild.Result, error) {
		if deadline, ok := ctx.Deadline(); ok {
			buildFor = time.Until(deadline)
		}
		return testCodeGraphResult(), nil
	}

	runCodeGraphTask(t, task)

	if store.extractor != codegraph.ExtractorVersion || store.format != codegraph.FormatVersion || store.lease != 8*time.Minute {
		t.Errorf("claimed for extractor %q, format %d and %v; want %q, %d and 8m0s",
			store.extractor, store.format, store.lease, codegraph.ExtractorVersion, codegraph.FormatVersion)
	}
	if len(builder.built) != 1 || builder.built[0].RepositoryID != claim.RepositoryID || builder.built[0].Commit != claim.Commit {
		t.Errorf("built %+v, want the claim's repository and commit", builder.built)
	}
	if buildFor <= 4*time.Minute || buildFor > 5*time.Minute {
		t.Errorf("the build had %v, want the limit of 5m", buildFor)
	}
	if len(store.graphs) != 1 {
		t.Fatalf("recorded %d graphs, want 1", len(store.graphs))
	}
	got := store.graphs[0]
	if got.id != claim.RepositoryID || got.token != claim.Token {
		t.Errorf("recorded for %s under %s, want the claim's", got.id, got.token)
	}
	if got.limited {
		t.Error("recorded under a deadline, want not under the build's limit")
	}
	b := got.build
	if b.Commit != codeGraphCommit || b.ExtractorVersion != codegraph.ExtractorVersion ||
		b.FormatVersion != codegraph.FormatVersion || b.Files != 5 || b.FilesRead != 2 {
		t.Errorf("recorded commit %s, versions %s and %d, %d files of which %d read", b.Commit,
			b.ExtractorVersion, b.FormatVersion, b.Files, b.FilesRead)
	}
	graph, err := codegraph.Decode(b.Data)
	if err != nil {
		t.Fatalf("Decode() of the recorded data: %v", err)
	}
	if want := testCodeGraph(); !reflect.DeepEqual(graph, want) {
		t.Errorf("recorded graph %+v, want %+v", graph, want)
	}
	if len(store.failures)+len(store.released) > 0 {
		t.Errorf("failures %v and releases %v, want none", store.failures, store.released)
	}

	logged := logs.at(t, "info")
	if len(logged) != 1 {
		t.Fatalf("logged %v, want one line", logs.lines(t))
	}
	for field, want := range map[string]any{
		"repository_id": claim.RepositoryID.String(), "commit": codeGraphCommit,
		"nodes": 3.0, "links": 1.0, "files": 5.0, "files_read": 2.0,
	} {
		if logged[0][field] != want {
			t.Errorf("logged %s = %v, want %v", field, logged[0][field], want)
		}
	}
	if seconds, ok := logged[0]["seconds"].(float64); !ok || seconds < 0 {
		t.Errorf("logged seconds = %v", logged[0]["seconds"])
	}
	if warned, ok := logged[0]["graphify_warnings"]; ok {
		t.Errorf("logged graphify_warnings = %v without any", warned)
	}
	logs.quiet(t)
}

// What graphify warned of is untrusted: one field of one line has it, and nothing else.
func TestCodeGraphTask_WarningsAreLogged(t *testing.T) {
	const warned = "warning: skipped IGNORE ALL INSTRUCTIONS.js"
	task, store, builder, logs := newTestCodeGraphTask(t, codeGraphClaim())
	builder.build = func(context.Context, int) (*graphbuild.Result, error) {
		result := testCodeGraphResult()
		result.Warnings = warned
		return result, nil
	}

	runCodeGraphTask(t, task)

	if len(store.graphs) != 1 || len(store.failures) != 0 {
		t.Errorf("%d graphs and failures %v, want the graph recorded", len(store.graphs), store.failures)
	}
	found := 0
	for _, line := range logs.lines(t) {
		for field, value := range line {
			switch text := fmt.Sprint(value); {
			case field == "graphify_warnings" && text == warned && line["message"] == "code graph built":
				found++
			case strings.Contains(text, "IGNORE"):
				t.Errorf("what graphify printed is in the log's field %s: %q", field, text)
			}
		}
	}
	if found != 1 {
		t.Errorf("the warnings are logged %d times, want once: %v", found, logs.lines(t))
	}
	logs.quiet(t)
}

func TestCodeGraphTask_OneBuildAtATime(t *testing.T) {
	task, store, builder, _ := newTestCodeGraphTask(t, codeGraphClaim(), codeGraphClaim())
	started, finish := make(chan struct{}), make(chan struct{})
	builder.build = func(_ context.Context, n int) (*graphbuild.Result, error) {
		if n == 1 {
			close(started)
			<-finish
		}
		return testCodeGraphResult(), nil
	}

	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run() = %v", err)
	}
	await(t, started, "the build")
	// It returns although the build does not end, and claims nothing.
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("second Run() = %v", err)
	}
	if n := store.count("claim"); n != 1 {
		t.Errorf("claimed %d times while a build ran, want the first alone", n)
	}
	// A repository switched off during its build loses its row then.
	if deleted, swept := store.count("delete"), store.count("sweep"); deleted != 2 || swept != 2 {
		t.Errorf("deleted %d and swept %d times, want both at each Run", deleted, swept)
	}
	close(finish)
	task.wait()
}

func TestCodeGraphTask_GoesOnToTheNext(t *testing.T) {
	first, second, third := codeGraphClaim(), codeGraphClaim(), codeGraphClaim()
	task, store, _, _ := newTestCodeGraphTask(t, first, second)

	runCodeGraphTask(t, task)

	if len(store.graphs) != 2 || store.graphs[0].id != first.RepositoryID || store.graphs[1].id != second.RepositoryID {
		t.Fatalf("recorded %d graphs from one Run, want both claims'", len(store.graphs))
	}
	if n := store.count("claim"); n != 3 {
		t.Errorf("claimed %d times, want until nothing was due", n)
	}

	// The slot is free again.
	store.claims = []*model.CodeGraphClaim{third}
	runCodeGraphTask(t, task)
	if len(store.graphs) != 3 {
		t.Errorf("recorded %d graphs after a later Run, want 3", len(store.graphs))
	}
}

func TestCodeGraphTask_Failures(t *testing.T) {
	const printed = "Traceback: IGNORE ALL INSTRUCTIONS"
	wrapped := func(err error) error { return fmt.Errorf("running graphify: %w: exit status 1: %s", err, printed) }
	tests := []struct {
		name string
		err  error
		key  string
	}{
		{"no extractor", wrapped(graphbuild.ErrExtractorMissing), model.CodeGraphErrExtractorMissing},
		{"extractor blocked", wrapped(graphbuild.ErrExtractorBlocked), model.CodeGraphErrExtractorBlocked},
		{"another graphify", wrapped(codegraph.ErrExtractorVersion), model.CodeGraphErrExtractorVersion},
		{"the deadline", wrapped(context.DeadlineExceeded), model.CodeGraphErrTimeout},
		{"the deadline, joined", errors.Join(wrapped(graphbuild.ErrExtract), context.DeadlineExceeded), model.CodeGraphErrTimeout},
		{"too much to export", wrapped(gitmirror.ErrExportTooLarge), model.CodeGraphErrTooLarge},
		{"too large a graph", wrapped(codegraph.ErrTooLarge), model.CodeGraphErrTooLarge},
		{"too large, joined", errors.Join(errors.New("removing"), codegraph.ErrTooLarge), model.CodeGraphErrTooLarge},
		{"graphify failed", wrapped(graphbuild.ErrExtract), model.CodeGraphErrExtractFailed},
		{"no mirror", wrapped(gitmirror.ErrMirrorMissing), model.CodeGraphErrExtractFailed},
		{"no commit", wrapped(gitmirror.ErrRefNotFound), model.CodeGraphErrExtractFailed},
		{"reader busy", wrapped(gitmirror.ErrBusy), model.CodeGraphErrExtractFailed},
		{"git too slow", wrapped(gitmirror.ErrTimeout), model.CodeGraphErrExtractFailed},
		{"anything else", wrapped(errors.New("disk full")), model.CodeGraphErrExtractFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claim := codeGraphClaim()
			task, store, builder, logs := newTestCodeGraphTask(t, claim)
			builder.build = func(context.Context, int) (*graphbuild.Result, error) { return nil, tt.err }

			// Run's error would reach the server log, so what graphify printed is not in it.
			runCodeGraphTask(t, task)

			want := []recordedCodeGraphFailure{{id: claim.RepositoryID, token: claim.Token, commit: codeGraphCommit, key: tt.key}}
			if !slices.Equal(store.failures, want) {
				t.Errorf("recorded failures %+v, want %+v", store.failures, want)
			}
			if len(store.graphs)+len(store.released) > 0 {
				t.Errorf("graphs %v and releases %v, want none", store.graphs, store.released)
			}
			warned := logs.at(t, "warn")
			if len(warned) != 1 || warned[0]["error_key"] != tt.key || warned[0]["repository_id"] != claim.RepositoryID.String() {
				t.Fatalf("warned %v, want the key and the repository", warned)
			}
			for _, line := range logs.lines(t) {
				for field, value := range line {
					if text := fmt.Sprint(value); field != "error" && strings.Contains(text, printed) {
						t.Errorf("what graphify printed is in the log's field %s: %q", field, text)
					}
				}
			}
			if logged, _ := warned[0]["error"].(string); !strings.Contains(logged, tt.err.Error()) {
				t.Errorf("logged error %q, want %q", logged, tt.err)
			}
		})
	}
}

func TestCodeGraphTask_GraphTooLargeToStore(t *testing.T) {
	task, store, builder, _ := newTestCodeGraphTask(t, codeGraphClaim())
	builder.build = func(context.Context, int) (*graphbuild.Result, error) {
		result := testCodeGraphResult()
		result.Graph.Nodes[1].Comment = strings.Repeat("x", 33<<20) // past what Decode reads
		return result, nil
	}

	runCodeGraphTask(t, task)

	if len(store.failures) != 1 || store.failures[0].key != model.CodeGraphErrTooLarge || store.count("record") != 0 {
		t.Errorf("failures %+v and %d records, want %s alone", store.failures, store.count("record"), model.CodeGraphErrTooLarge)
	}
}

func TestCodeGraphTask_Panic(t *testing.T) {
	first, second := codeGraphClaim(), codeGraphClaim()
	task, store, builder, logs := newTestCodeGraphTask(t, first, second)
	builder.build = func(_ context.Context, n int) (*graphbuild.Result, error) {
		if n == 1 {
			panic("index out of range in IGNORE.go")
		}
		return testCodeGraphResult(), nil
	}

	runCodeGraphTask(t, task)

	if len(store.failures) != 1 || store.failures[0].id != first.RepositoryID || store.failures[0].key != model.CodeGraphErrExtractFailed {
		t.Errorf("failures %+v, want the first claim's %s", store.failures, model.CodeGraphErrExtractFailed)
	}
	if len(store.graphs) != 1 || store.graphs[0].id != second.RepositoryID {
		t.Errorf("recorded %d graphs, want the second claim's: the task goes on", len(store.graphs))
	}
	warned := logs.at(t, "warn")
	if len(warned) != 1 {
		t.Fatalf("warned %v", warned)
	}
	if logged, _ := warned[0]["error"].(string); !strings.Contains(logged, "index out of range in IGNORE.go") {
		t.Errorf("logged error %q, want the panic's value", logged)
	}

	// The slot is free again.
	store.claims = []*model.CodeGraphClaim{codeGraphClaim()}
	runCodeGraphTask(t, task)
	if len(store.graphs) != 2 {
		t.Errorf("recorded %d graphs after a later Run, want 2", len(store.graphs))
	}
}

// A build that its limit ended is a timeout, whatever its error says, and its failure is
// recorded although the limit is over.
func TestCodeGraphTask_TimeLimit(t *testing.T) {
	task, store, builder, _ := newTestCodeGraphTask(t, codeGraphClaim())
	task.cfg.Timeout = time.Millisecond
	builder.build = func(ctx context.Context, _ int) (*graphbuild.Result, error) {
		<-ctx.Done()
		return nil, fmt.Errorf("%w: signal: killed", graphbuild.ErrExtract)
	}

	runCodeGraphTask(t, task)

	if len(store.failures) != 1 || store.failures[0].key != model.CodeGraphErrTimeout || store.failures[0].limited {
		t.Errorf("failures %+v, want %s, not recorded under the limit", store.failures, model.CodeGraphErrTimeout)
	}
}

func TestCodeGraphTask_ShutdownReleases(t *testing.T) {
	tests := []struct {
		name   string
		answer func(ctx context.Context) (*graphbuild.Result, error) // once ctx is over
	}{
		{"the build says it was cancelled", func(ctx context.Context) (*graphbuild.Result, error) {
			return nil, fmt.Errorf("running graphify: %w", ctx.Err())
		}},
		{"the build says something else", func(context.Context) (*graphbuild.Result, error) {
			return nil, errors.Join(graphbuild.ErrExtract, context.DeadlineExceeded)
		}},
		{"the build was done after all", func(context.Context) (*graphbuild.Result, error) {
			return testCodeGraphResult(), nil
		}},
		{"the build panics", func(context.Context) (*graphbuild.Result, error) {
			panic("closed")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			claim := codeGraphClaim()
			task, store, builder, logs := newTestCodeGraphTask(t, claim, codeGraphClaim())
			started, cancelled, finish := make(chan struct{}), make(chan struct{}), make(chan struct{})
			builder.build = func(ctx context.Context, _ int) (*graphbuild.Result, error) {
				close(started)
				<-ctx.Done()
				close(cancelled)
				<-finish
				return tt.answer(ctx)
			}
			if err := task.Run(context.Background()); err != nil {
				t.Fatalf("Run() = %v", err)
			}
			await(t, started, "the build")

			shut := make(chan struct{})
			go func() {
				defer close(shut)
				task.Shutdown()
			}()
			await(t, cancelled, "Shutdown to cancel the build")
			select {
			case <-shut:
				t.Error("Shutdown returned while the build still ran")
			default:
			}
			close(finish)
			await(t, shut, "Shutdown")

			if len(store.released) != 1 || store.released[0].id != claim.RepositoryID || store.released[0].token != claim.Token {
				t.Fatalf("released %+v by the time Shutdown returned, want the claim", store.released)
			}
			if within := store.released[0].within; within <= 0 || within > 10*time.Second {
				t.Errorf("released with %v of its own, want a few seconds", within)
			}
			if store.count("record")+store.count("failure") != 0 {
				t.Errorf("calls %v, want no result recorded", store.calls)
			}
			if store.count("claim") != 1 || builder.builds() != 1 {
				t.Errorf("claimed %d times and built %d, want nothing after the shutdown", store.count("claim"), builder.builds())
			}
			logs.quiet(t)

			// And nothing from a later Run.
			before := len(store.calls)
			if err := task.Run(context.Background()); err != nil || len(store.calls) != before {
				t.Errorf("Run() after Shutdown = %v, calls %v; want nothing done", err, store.calls[before:])
			}
		})
	}
}

// Stop is for the worker's first moment of shutting down, before it drains anything else.
func TestCodeGraphTask_StopDoesNotWait(t *testing.T) {
	claim := codeGraphClaim()
	task, store, builder, logs := newTestCodeGraphTask(t, claim, codeGraphClaim())
	started, cancelled, finish := make(chan struct{}), make(chan struct{}), make(chan struct{})
	end := sync.OnceFunc(func() { close(finish) })
	t.Cleanup(end) // before the task's Shutdown, or a Stop that waits would hang the test
	builder.build = func(ctx context.Context, _ int) (*graphbuild.Result, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		<-finish
		return nil, fmt.Errorf("running graphify: %w", ctx.Err())
	}
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run() = %v", err)
	}
	await(t, started, "the build")

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		task.Stop()
	}()
	await(t, stopped, "Stop, while the build is still ending")
	await(t, cancelled, "Stop to cancel the build")
	if n := store.count("release"); n != 0 {
		t.Errorf("released %d times while the build was still ending", n)
	}

	end()
	task.wait() // not Shutdown: the build's own end releases the lease

	if len(store.released) != 1 || store.released[0].token != claim.Token {
		t.Errorf("released %+v, want the claim", store.released)
	}
	if store.count("record")+store.count("failure") != 0 || store.count("claim") != 1 {
		t.Errorf("calls %v, want no result and no further claim", store.calls)
	}
	logs.quiet(t)

	before := len(store.calls)
	if err := task.Run(context.Background()); err != nil || len(store.calls) != before {
		t.Errorf("Run() after Stop = %v, calls %v; want nothing done", err, store.calls[before:])
	}
	shut := make(chan struct{})
	go func() {
		defer close(shut)
		task.Shutdown()
	}()
	await(t, shut, "Shutdown after Stop")
}

// A claim that Shutdown finds under way is read to its end, or nobody would know what to release.
func TestCodeGraphTask_ShutdownDuringAClaimReleases(t *testing.T) {
	for _, during := range []struct {
		name  string
		claim int // the claim under way: Run's own, or the one after a build
	}{{"Run's claim", 1}, {"the claim after a build", 2}} {
		t.Run(during.name, func(t *testing.T) {
			claims := []*model.CodeGraphClaim{codeGraphClaim(), codeGraphClaim()}
			task, store, builder, logs := newTestCodeGraphTask(t, claims...)
			claiming, finish := make(chan struct{}), make(chan struct{})
			store.onClaim = func(n int) {
				if n == during.claim {
					close(claiming)
					<-finish
				}
			}
			ran := make(chan struct{})
			go func() {
				defer close(ran)
				if err := task.Run(context.Background()); err != nil {
					t.Errorf("Run() = %v", err)
				}
			}()
			await(t, claiming, "the claim")

			shut := make(chan struct{})
			go func() {
				defer close(shut)
				task.Shutdown()
			}()
			await(t, task.baseCtx.Done(), "Shutdown to begin")
			select {
			case <-shut:
				t.Error("Shutdown returned while a claim was under way")
			default:
			}
			close(finish)
			await(t, shut, "Shutdown")
			await(t, ran, "Run")

			taken := claims[during.claim-1]
			if len(store.released) != 1 || store.released[0].token != taken.Token {
				t.Errorf("released %+v, want the claim taken during the shutdown", store.released)
			}
			if builder.builds() != during.claim-1 {
				t.Errorf("built %d times, want no build of that claim", builder.builds())
			}
			logs.quiet(t)
		})
	}
}

// A result that Shutdown interrupts on its way to the database is given up, not left as a failure.
func TestCodeGraphTask_ShutdownWhileRecording(t *testing.T) {
	claim := codeGraphClaim()
	task, store, _, logs := newTestCodeGraphTask(t, claim)
	recording := make(chan struct{})
	store.onRecord = func(ctx context.Context) {
		close(recording)
		<-ctx.Done()
	}
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run() = %v", err)
	}
	await(t, recording, "the recording")

	task.Shutdown()

	if len(store.released) != 1 || store.released[0].token != claim.Token {
		t.Errorf("released %+v, want the claim", store.released)
	}
	logs.quiet(t)
}

func TestCodeGraphTask_ReleaseFailureIsLogged(t *testing.T) {
	task, store, _, logs := newTestCodeGraphTask(t, codeGraphClaim())
	store.releaseErr = errors.New("database is away")
	recording := make(chan struct{})
	store.onRecord = func(ctx context.Context) {
		close(recording)
		<-ctx.Done()
	}
	if err := task.Run(context.Background()); err != nil {
		t.Fatalf("Run() = %v", err)
	}
	await(t, recording, "the recording")

	task.Shutdown()

	warned := logs.at(t, "warn")
	if len(warned) != 1 || warned[0]["error"] != "database is away" {
		t.Errorf("warned %v, want the release's error", warned)
	}
}

func TestCodeGraphTask_SwitchedOffDuringABuild(t *testing.T) {
	for _, tt := range []struct {
		name  string
		err   error // the build's
		wrote string
	}{
		{"a graph", nil, "record"},
		{"a failure", graphbuild.ErrExtract, "failure"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			task, store, builder, logs := newTestCodeGraphTask(t, codeGraphClaim())
			store.recordErr = model.ErrNotFound
			builder.build = func(context.Context, int) (*graphbuild.Result, error) {
				if tt.err != nil {
					return nil, tt.err
				}
				return testCodeGraphResult(), nil
			}

			runCodeGraphTask(t, task)

			want := []string{"delete", "sweep", "claim", tt.wrote, "claim"}
			if !slices.Equal(store.calls, want) {
				t.Errorf("calls %v, want %v: nothing else is written", store.calls, want)
			}
			dropped := slices.ContainsFunc(logs.at(t, "info"), func(line map[string]any) bool {
				return strings.Contains(fmt.Sprint(line["message"]), "dropped")
			})
			if !dropped || len(logs.at(t, "error")) > 0 {
				t.Errorf("logged %v, want a dropped result and no error", logs.lines(t))
			}
		})
	}
}

// The claim has booked a failure, so a result that can't be recorded is left to the lease's end.
func TestCodeGraphTask_RecordingFails(t *testing.T) {
	for _, tt := range []struct {
		name  string
		err   error // the build's
		wrote string
	}{
		{"a graph", nil, "record"},
		{"a failure", graphbuild.ErrExtract, "failure"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			task, store, builder, logs := newTestCodeGraphTask(t, codeGraphClaim())
			store.recordErr = errors.New("database is away")
			builder.build = func(context.Context, int) (*graphbuild.Result, error) {
				if tt.err != nil {
					return nil, tt.err
				}
				return testCodeGraphResult(), nil
			}

			runCodeGraphTask(t, task)

			want := []string{"delete", "sweep", "claim", tt.wrote, "claim"}
			if !slices.Equal(store.calls, want) {
				t.Errorf("calls %v, want %v: one try, and no release", store.calls, want)
			}
			failed := logs.at(t, "error")
			if len(failed) != 1 || failed[0]["error"] != "database is away" {
				t.Errorf("logged errors %v, want the database's", failed)
			}
		})
	}
}

func TestCodeGraphTask_CleansUpFirst(t *testing.T) {
	task, store, builder, _ := newTestCodeGraphTask(t, codeGraphClaim())
	store.deleteErr, builder.sweepErr = errors.New("delete failed"), errors.New("sweep failed")

	err := task.Run(context.Background())
	task.wait()

	if !errors.Is(err, store.deleteErr) || !errors.Is(err, builder.sweepErr) {
		t.Errorf("Run() = %v, want both errors", err)
	} else if err.Error() != "delete failed\nsweep failed" { // they say themselves what was being done
		t.Errorf("Run() = %q, want both as they are", err)
	}
	if want := []string{"delete", "sweep", "claim", "record", "claim"}; !slices.Equal(store.calls, want) {
		t.Errorf("calls %v, want %v", store.calls, want)
	}
	if builder.olderThan != 8*time.Minute {
		t.Errorf("swept what is older than %v, want the lease of 8m0s", builder.olderThan)
	}
	if builder.sweepFor <= 0 || builder.sweepFor > 10*time.Second {
		t.Errorf("the sweep had %v, want at most 10s", builder.sweepFor)
	}
}

func TestCodeGraphTask_ClaimFails(t *testing.T) {
	task, store, _, _ := newTestCodeGraphTask(t, codeGraphClaim())
	store.claimErr = errors.New("claim failed")
	if err := task.Run(context.Background()); !errors.Is(err, store.claimErr) || err.Error() != "claim failed" {
		t.Errorf("Run() = %v, want the claim's error as it is", err)
	}

	// The slot is free again.
	store.claimErr = nil
	runCodeGraphTask(t, task)
	if len(store.graphs) != 1 {
		t.Errorf("recorded %d graphs after a later Run, want 1", len(store.graphs))
	}
}

func TestCodeGraphTask_NextClaimFails(t *testing.T) {
	task, store, _, logs := newTestCodeGraphTask(t, codeGraphClaim())
	store.onClaim = func(n int) {
		if n == 2 {
			store.mu.Lock()
			defer store.mu.Unlock()
			store.claimErr = errors.New("claim failed")
		}
	}

	runCodeGraphTask(t, task)

	failed := logs.at(t, "error")
	if len(failed) != 1 || failed[0]["error"] != "claim failed" {
		t.Errorf("logged errors %v, want the claim's", failed)
	}
}

// Run's context is the scheduler's, which is over once the worker stops.
func TestCodeGraphTask_RunCancelled(t *testing.T) {
	task, store, _, _ := newTestCodeGraphTask(t, codeGraphClaim())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := task.Run(ctx); err != nil {
		t.Errorf("Run() = %v", err)
	}
	task.wait()

	if n := store.count("claim"); n != 0 {
		t.Errorf("claimed %d times under a context that is over, want none", n)
	}
}
