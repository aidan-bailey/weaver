package serverlog

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

// waitFor is how long a test waits for the pipeline's goroutine; generous so a
// loaded machine under -race does not flake.
const waitFor = 10 * time.Second

// fakeSink keeps every batch it is given. block makes Write hang until it is
// closed or the write's context ends; fail makes it return an error.
type fakeSink struct {
	mu      sync.Mutex
	batches [][]model.ServerLogEntry
	calls   int
	block   chan struct{}
	fail    error
	wrote   chan struct{} // one send per successful Write, when non-nil
}

func (s *fakeSink) Write(ctx context.Context, entries []model.ServerLogEntry) error {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	if s.block != nil {
		select {
		case <-s.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if s.fail != nil {
		return s.fail
	}
	s.mu.Lock()
	s.batches = append(s.batches, append([]model.ServerLogEntry(nil), entries...))
	s.mu.Unlock()
	if s.wrote != nil {
		s.wrote <- struct{}{}
	}
	return nil
}

func (s *fakeSink) snapshot() [][]model.ServerLogEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]model.ServerLogEntry(nil), s.batches...)
}

func (s *fakeSink) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *fakeSink) total() int {
	n := 0
	for _, b := range s.snapshot() {
		n += len(b)
	}
	return n
}

// startPipeline runs p and returns a function that waits for Run to return
// after Shutdown has been called.
func startPipeline(p *Pipeline) (wait func()) {
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		p.Run(context.Background())
	}()
	return func() {
		select {
		case <-ran:
		case <-time.After(waitFor):
			panic("Run did not return after Shutdown")
		}
	}
}

func shutdown(t *testing.T, p *Pipeline) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), waitFor)
	defer cancel()
	p.Shutdown(ctx)
}

// Record neither waits on the sink nor makes a lookup: a sink and a resolver
// that never return leave it as fast, and the full buffer drops.
func TestPipeline_RecordNeverBlocks(t *testing.T) {
	sink := &fakeSink{block: make(chan struct{})} // Write never returns
	unblockResolver := make(chan struct{})
	resolver := resolverFunc(func(context.Context, []model.ServerLogEntry) { <-unblockResolver })
	var dropped atomic.Int64
	p := NewPipeline(Options{Source: "api", Sink: sink, Resolver: resolver, BufferSize: 16,
		OnDrop: func(reason string, n int) {
			if reason == DropBufferFull {
				dropped.Add(int64(n))
			}
		}})
	wait := startPipeline(p)
	// Release the stuck resolve and write, and stop the goroutine, on every
	// way out: a Record that waited is freed to finish too.
	defer func() {
		close(unblockResolver)
		close(sink.block)
		shutdown(t, p)
		wait()
	}()
	start := time.Now()
	recorded := make(chan struct{})
	go func() {
		defer close(recorded)
		for i := 0; i < 10000; i++ {
			p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "x"})
		}
	}()
	select {
	case <-recorded:
	case <-time.After(waitFor):
		t.Fatal("Record blocked on the sink or the resolver")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("10000 Records took %v with a blocked sink and resolver", d)
	}
	if dropped.Load() < 9000 {
		t.Fatalf("dropped = %d, want most of 10000", dropped.Load())
	}
}

func TestPipeline_FillsIDTimeSourceAndRequestID(t *testing.T) {
	const reqID = "0197d1b2-3c4d-7e5f-8a6b-7c8d9e0f1a2b"
	sink := &fakeSink{}
	zone := time.FixedZone("plus5", 5*3600)
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, zone)
	p := NewPipeline(Options{Source: model.ServerLogSourceAPI, Sink: sink,
		RequestID: func(context.Context) string { return reqID },
		Now:       func() time.Time { return now }})
	wait := startPipeline(p)

	presetID := model.NewServerLogID(now) // stamped with the entry's Time, so kept
	p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "empty"})
	p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "preset", ID: presetID, RequestID: reqID})
	shutdown(t, p)
	wait()

	var got []model.ServerLogEntry
	for _, b := range sink.snapshot() {
		got = append(got, b...)
	}
	if len(got) != 2 {
		t.Fatalf("sink got %d entries, want 2", len(got))
	}
	filled, preset := got[0], got[1]
	if filled.ID == uuid.Nil || filled.ID.Version() != 7 {
		t.Errorf("ID = %v, want a v7 UUID", filled.ID)
	}
	if !filled.Time.Equal(now) || filled.Time.Location() != time.UTC {
		t.Errorf("Time = %v (%v), want %v in UTC", filled.Time, filled.Time.Location(), now.UTC())
	}
	if filled.Source != "api" {
		t.Errorf("Source = %q, want api", filled.Source)
	}
	if filled.RequestID != reqID {
		t.Errorf("RequestID = %q, want %s", filled.RequestID, reqID)
	}
	if preset.ID != presetID {
		t.Errorf("preset ID = %v, want it kept as %v", preset.ID, presetID)
	}
	if preset.RequestID != reqID {
		t.Errorf("preset RequestID = %q, want it kept as %s", preset.RequestID, reqID)
	}
}

// Whatever a capture site or a client put in the request ID, an entry leaves
// Record with a UUID in canonical form, or with none.
func TestPipeline_RequestIDIsAUUIDOrEmpty(t *testing.T) {
	const canonical = "0197d1b2-3c4d-7e5f-8a6b-7c8d9e0f1a2b"
	for _, tc := range []struct{ name, in, want string }{
		{"canonical", canonical, canonical},
		{"upper case", strings.ToUpper(canonical), canonical},
		{"braces", "{" + canonical + "}", canonical},
		{"urn", "urn:uuid:" + canonical, canonical},
		{"no hyphens", strings.ReplaceAll(canonical, "-", ""), canonical},
		{"not a uuid", "SECRETRID", ""},
		{"a token", "Bearer abc.def.ghi", ""},
		{"uuid and more", canonical + "-extra", ""},
		{"padded", " " + canonical, ""},
		{"empty", "", ""},
	} {
		for _, via := range []string{"capture site", "request id func"} {
			t.Run(tc.name+"/"+via, func(t *testing.T) {
				sink := &fakeSink{}
				o := Options{Source: "api", Sink: sink}
				e := model.ServerLogEntry{Kind: "api", Name: "x"}
				if via == "capture site" {
					e.RequestID = tc.in
				} else {
					o.RequestID = func(context.Context) string { return tc.in }
				}
				p := NewPipeline(o)
				wait := startPipeline(p)
				p.Record(context.Background(), e)
				shutdown(t, p)
				wait()
				got := sink.snapshot()
				if len(got) != 1 || len(got[0]) != 1 {
					t.Fatalf("sink got %v", got)
				}
				if got[0][0].RequestID != tc.want {
					t.Errorf("RequestID = %q, want %q", got[0][0].RequestID, tc.want)
				}
			})
		}
	}
}

// The log's list narrows a time range by ID bound, which holds only while an
// entry's ID and Time are one instant: Record mints the ID from the Time,
// whether Record took the Time from the clock or the capture site set it, and
// mints again over a preset ID stamped with another time.
func TestPipeline_IDIsStampedWithTheEntryTime(t *testing.T) {
	const margin = time.Second // the list's slack either side of a bound
	sink := &fakeSink{}
	p := NewPipeline(Options{Source: "api", Sink: sink})
	wait := startPipeline(p)
	preset := time.Date(2026, 1, 2, 3, 4, 5, 678_000_000, time.UTC)
	otherTimeID := model.NewServerLogID(preset.Add(-time.Hour))
	inMarginID := model.NewServerLogID(preset.Add(-500 * time.Millisecond))
	before := time.Now()
	p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "clock"})
	p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "preset", Time: preset})
	p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "preset id of another time", Time: preset, ID: otherTimeID})
	p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "preset id in margin", Time: preset, ID: inMarginID})
	shutdown(t, p)
	wait()

	var got []model.ServerLogEntry
	for _, b := range sink.snapshot() {
		got = append(got, b...)
	}
	if len(got) != 4 {
		t.Fatalf("sink got %d entries, want 4", len(got))
	}
	if got[2].ID == otherTimeID {
		t.Errorf("a preset ID stamped an hour before the entry's Time was kept")
	}
	if got[3].ID != inMarginID {
		t.Errorf("preset ID %s within the margin of its Time = %s, want it kept", inMarginID, got[3].ID)
	}
	for _, e := range got {
		if e.ID.Version() != 7 {
			t.Errorf("%s: ID %s is not a v7 UUID", e.Name, e.ID)
		}
		if d := e.Time.Sub(model.ServerLogIDTime(e.ID)); d < 0 || d > margin {
			t.Errorf("%s: Time %s is %v after its ID's timestamp %s, want within %v", e.Name, e.Time, d, model.ServerLogIDTime(e.ID), margin)
		}
	}
	if got[0].Time.Before(before.Add(-margin)) {
		t.Errorf("clock entry Time %s is not the wall clock (before %s)", got[0].Time, before)
	}
	if !got[1].Time.Equal(preset) {
		t.Errorf("preset Time = %s, want it kept as %s", got[1].Time, preset)
	}
}

func TestPipeline_BatchesBySizeAndInterval(t *testing.T) {
	sink := &fakeSink{wrote: make(chan struct{}, 10)}
	p := NewPipeline(Options{Source: "api", Sink: sink, BatchSize: 3, FlushInterval: 500 * time.Millisecond})
	wait := startPipeline(p)
	for i := 0; i < 7; i++ {
		p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "x"})
	}
	for i := 0; i < 3; i++ {
		select {
		case <-sink.wrote:
		case <-time.After(waitFor):
			t.Fatalf("only %d batches written, want 3", i)
		}
	}
	var sizes []int
	for _, b := range sink.snapshot() {
		sizes = append(sizes, len(b))
	}
	if len(sizes) != 3 || sizes[0] != 3 || sizes[1] != 3 || sizes[2] != 1 {
		t.Fatalf("batch sizes = %v, want [3 3 1]", sizes)
	}
	shutdown(t, p)
	wait()
}

type resolverFunc func(ctx context.Context, entries []model.ServerLogEntry)

func (f resolverFunc) Resolve(ctx context.Context, entries []model.ServerLogEntry) { f(ctx, entries) }

func TestPipeline_ResolverRunsBeforeSink(t *testing.T) {
	sink := &fakeSink{}
	p := NewPipeline(Options{Source: "api", Sink: sink,
		Resolver: resolverFunc(func(_ context.Context, entries []model.ServerLogEntry) {
			for i := range entries {
				entries[i].NamespaceSlug = "acme"
			}
		})})
	wait := startPipeline(p)
	p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "x"})
	shutdown(t, p)
	wait()

	batches := sink.snapshot()
	if len(batches) != 1 || len(batches[0]) != 1 {
		t.Fatalf("batches = %v, want one batch of one entry", batches)
	}
	if got := batches[0][0].NamespaceSlug; got != "acme" {
		t.Errorf("NamespaceSlug = %q, want acme", got)
	}
}

func TestPipeline_SinkFailureRetriesThenDrops(t *testing.T) {
	sink := &fakeSink{fail: errors.New("boom")}
	type drop struct {
		reason string
		n      int
	}
	var mu sync.Mutex
	var drops []drop
	p := NewPipeline(Options{Source: "api", Sink: sink, WriteAttempts: 2, SinkDropReason: DropPublishFailed,
		OnDrop: func(reason string, n int) {
			mu.Lock()
			drops = append(drops, drop{reason, n})
			mu.Unlock()
		}})
	p.retryGap = time.Millisecond
	wait := startPipeline(p)
	p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "a"})
	p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "b"})
	shutdown(t, p)
	wait()

	if got := sink.callCount(); got != 2 {
		t.Errorf("Write called %d times, want 2", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(drops) != 1 || drops[0] != (drop{DropPublishFailed, 2}) {
		t.Errorf("drops = %v, want one {%s 2}", drops, DropPublishFailed)
	}
}

func TestPipeline_SinkFailureDefaultReasonAndRecovery(t *testing.T) {
	// A sink that fails once and then works: the batch is written on the retry
	// and nothing is counted as dropped. The drop reason defaults to write_failed.
	var calls atomic.Int32
	var wrote atomic.Int64
	sink := sinkFunc(func(_ context.Context, entries []model.ServerLogEntry) error {
		if calls.Add(1) == 1 {
			return errors.New("first attempt fails")
		}
		wrote.Add(int64(len(entries)))
		return nil
	})
	var dropReasons []string
	var mu sync.Mutex
	p := NewPipeline(Options{Source: "api", Sink: sink,
		OnDrop: func(reason string, _ int) { mu.Lock(); dropReasons = append(dropReasons, reason); mu.Unlock() }})
	p.retryGap = time.Millisecond
	wait := startPipeline(p)
	p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "a"})
	shutdown(t, p)
	wait()
	if wrote.Load() != 1 {
		t.Errorf("wrote %d entries, want 1 after the retry", wrote.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(dropReasons) != 0 {
		t.Errorf("drops = %v, want none", dropReasons)
	}

	// The default reason, when every attempt fails.
	mu2 := sync.Mutex{}
	var reasons []string
	p2 := NewPipeline(Options{Source: "api", WriteAttempts: 1,
		Sink:   sinkFunc(func(context.Context, []model.ServerLogEntry) error { return errors.New("down") }),
		OnDrop: func(reason string, _ int) { mu2.Lock(); reasons = append(reasons, reason); mu2.Unlock() }})
	wait2 := startPipeline(p2)
	p2.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "a"})
	shutdown(t, p2)
	wait2()
	mu2.Lock()
	defer mu2.Unlock()
	if len(reasons) != 1 || reasons[0] != DropWriteFailed {
		t.Errorf("reasons = %v, want [%s]", reasons, DropWriteFailed)
	}
}

// A drop reason is a Prometheus label value, so one outside the fixed set is
// reported as write_failed and the set stays bounded.
func TestPipeline_UnknownSinkDropReasonReportsWriteFailed(t *testing.T) {
	for _, tc := range []struct{ given, want string }{
		{"bogus", DropWriteFailed},
		{DropWriteFailed, DropWriteFailed},
		{DropPublishFailed, DropPublishFailed},
		{DropBufferFull, DropBufferFull},
	} {
		t.Run(tc.given, func(t *testing.T) {
			var mu sync.Mutex
			var reasons []string
			p := NewPipeline(Options{Source: "api", WriteAttempts: 1, SinkDropReason: tc.given,
				Sink:   sinkFunc(func(context.Context, []model.ServerLogEntry) error { return errors.New("down") }),
				OnDrop: func(reason string, _ int) { mu.Lock(); reasons = append(reasons, reason); mu.Unlock() }})
			wait := startPipeline(p)
			p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "a"})
			shutdown(t, p)
			wait()
			mu.Lock()
			defer mu.Unlock()
			if len(reasons) != 1 || reasons[0] != tc.want {
				t.Errorf("reasons = %v, want [%s]", reasons, tc.want)
			}
		})
	}
}

type sinkFunc func(ctx context.Context, entries []model.ServerLogEntry) error

func (f sinkFunc) Write(ctx context.Context, entries []model.ServerLogEntry) error {
	return f(ctx, entries)
}

func TestPipeline_ShutdownFlushes(t *testing.T) {
	sink := &fakeSink{}
	// A long interval and a large batch: only Shutdown can flush these.
	p := NewPipeline(Options{Source: "api", Sink: sink, BatchSize: 100, FlushInterval: time.Hour})
	wait := startPipeline(p)
	for i := 0; i < 5; i++ {
		p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "x"})
	}
	shutdown(t, p)
	wait()
	if got := sink.total(); got != 5 {
		t.Fatalf("sink has %d entries, want 5", got)
	}
}

func TestPipeline_ShutdownWithoutRunWritesQueueAndIsIdempotent(t *testing.T) {
	sink := &fakeSink{}
	p := NewPipeline(Options{Source: "api", Sink: sink})
	for i := 0; i < 4; i++ {
		p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "x"})
	}
	shutdown(t, p)
	shutdown(t, p)
	if got := sink.total(); got != 4 {
		t.Fatalf("sink has %d entries, want 4", got)
	}
	// A Run started after Shutdown has nothing to do and returns.
	ran := make(chan struct{})
	go func() { p.Run(context.Background()); close(ran) }()
	select {
	case <-ran:
	case <-time.After(waitFor):
		t.Fatal("Run did not return after Shutdown")
	}
}

func TestPipeline_ShutdownGivesUpWhenContextEnds(t *testing.T) {
	// A sink that ignores its context, so only Shutdown's own wait on its
	// deadline can return it while the write hangs.
	release := make(chan struct{})
	writing := make(chan struct{}, 1)
	sink := sinkFunc(func(context.Context, []model.ServerLogEntry) error {
		writing <- struct{}{}
		<-release
		return nil
	})
	p := NewPipeline(Options{Source: "api", Sink: sink, WriteAttempts: 1, WriteTimeout: time.Minute,
		FlushInterval: time.Millisecond})
	wait := startPipeline(p)
	defer func() { close(release); wait() }()
	p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "x"})
	// Run's write is in flight: Shutdown can only wait on it, not drive the
	// loop itself.
	select {
	case <-writing:
	case <-time.After(waitFor):
		t.Fatal("the sink was never written to")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	returned := make(chan struct{})
	go func() { p.Shutdown(ctx); close(returned) }()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatalf("Shutdown had not returned %v after its 100ms context", time.Since(start))
	}
}

func TestPipeline_RunContextEndWritesQueue(t *testing.T) {
	sink := &fakeSink{}
	p := NewPipeline(Options{Source: "api", Sink: sink, BatchSize: 100, FlushInterval: time.Hour})
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() { p.Run(ctx); close(ran) }()
	for i := 0; i < 3; i++ {
		p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "x"})
	}
	cancel()
	select {
	case <-ran:
	case <-time.After(waitFor):
		t.Fatal("Run did not return after its context ended")
	}
	if got := sink.total(); got != 3 {
		t.Fatalf("sink has %d entries, want 3", got)
	}
	// Intake is closed behind it.
	var dropped atomic.Int64
	p.o.OnDrop = func(_ string, n int) { dropped.Add(int64(n)) }
	p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "late"})
	if dropped.Load() != 1 {
		t.Errorf("a Record after Run ended dropped %d, want 1", dropped.Load())
	}
}

func TestPipeline_RecordAfterShutdownIsDropped(t *testing.T) {
	sink := &fakeSink{}
	var dropped atomic.Int64
	p := NewPipeline(Options{Source: "api", Sink: sink,
		OnDrop: func(_ string, n int) { dropped.Add(int64(n)) }})
	wait := startPipeline(p)
	shutdown(t, p)
	wait()
	p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "late"}) // must not panic
	if got := sink.total(); got != 0 {
		t.Errorf("sink has %d entries, want none", got)
	}
	if dropped.Load() != 1 {
		t.Errorf("dropped = %d, want 1", dropped.Load())
	}
}

func TestPipeline_RecordRacingShutdownDoesNotPanic(t *testing.T) {
	sink := &fakeSink{}
	p := NewPipeline(Options{Source: "api", Sink: sink, BufferSize: 64})
	wait := startPipeline(p)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "x"})
			}
		}()
	}
	shutdown(t, p)
	wg.Wait()
	wait()
}

func TestPipeline_NormalizesEntries(t *testing.T) {
	sink := &fakeSink{}
	p := NewPipeline(Options{Source: "api", Sink: sink})
	wait := startPipeline(p)
	p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "x", Path: strings.Repeat("é", 600)})
	shutdown(t, p)
	wait()
	batches := sink.snapshot()
	if len(batches) != 1 || len(batches[0]) != 1 {
		t.Fatalf("batches = %v, want one entry", batches)
	}
	if got := len([]rune(batches[0][0].Path)); got != 512 {
		t.Errorf("Path has %d runes, want 512", got)
	}
}

func TestPipeline_ShutdownDeadlineBoundsTheDrain(t *testing.T) {
	// A sink that hangs until its context ends. Run's context is Background and
	// the write timeout is long, so only Shutdown's deadline can stop a write.
	var calls atomic.Int32
	var mu sync.Mutex
	var writeCtxs []context.Context
	sink := sinkFunc(func(ctx context.Context, _ []model.ServerLogEntry) error {
		calls.Add(1)
		mu.Lock()
		writeCtxs = append(writeCtxs, ctx)
		mu.Unlock()
		<-ctx.Done()
		return ctx.Err()
	})
	var dropped atomic.Int64
	p := NewPipeline(Options{Source: "api", Sink: sink, BatchSize: 2, FlushInterval: time.Hour,
		WriteAttempts: 1, WriteTimeout: time.Minute,
		OnDrop: func(_ string, n int) { dropped.Add(int64(n)) }})
	for i := 0; i < 6; i++ {
		p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "x"})
	}
	ran := make(chan struct{})
	go func() { p.Run(context.Background()); close(ran) }()

	deadline := time.Now().Add(waitFor)
	for calls.Load() < 1 {
		if time.Now().After(deadline) {
			t.Fatal("the sink was never written to")
		}
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	p.Shutdown(ctx)

	select {
	case <-ran:
	case <-time.After(waitFor):
		t.Fatal("Run kept writing after Shutdown's context ended")
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("Write called %d times, want 1: no write may start once the deadline passed", got)
	}
	mu.Lock()
	first := writeCtxs[0]
	mu.Unlock()
	if first.Err() == nil {
		t.Error("the in-flight write's context is not done after Shutdown's context ended")
	}
	if got := dropped.Load(); got != 6 {
		t.Errorf("dropped = %d, want all 6 (none were written)", got)
	}
}

// Run's context ends first and starts the drain under one WriteTimeout; a
// Shutdown after it with a shorter deadline still bounds that drain, and the
// cancelled write is not logged as a failed attempt.
func TestPipeline_ShutdownAfterRunEndedBoundsTheDrain(t *testing.T) {
	var calls atomic.Int32
	sink := sinkFunc(func(ctx context.Context, _ []model.ServerLogEntry) error {
		calls.Add(1)
		<-ctx.Done()
		return ctx.Err()
	})
	var logs syncBuffer
	var dropped atomic.Int64
	p := NewPipeline(Options{Source: "api", Sink: sink, BatchSize: 100, FlushInterval: time.Hour,
		WriteAttempts: 1, WriteTimeout: time.Minute, Logger: zerolog.New(&logs),
		OnDrop: func(_ string, n int) { dropped.Add(int64(n)) }})
	p.Record(context.Background(), model.ServerLogEntry{Kind: "api", Name: "x"})
	runCtx, cancelRun := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() { p.Run(runCtx); close(ran) }()
	cancelRun()

	// The drain's write is in flight under Run's WriteTimeout before Shutdown.
	deadline := time.Now().Add(waitFor)
	for calls.Load() < 1 {
		if time.Now().After(deadline) {
			t.Fatal("the drain never wrote to the sink")
		}
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	p.Shutdown(ctx)
	select {
	case <-ran:
	case <-time.After(waitFor):
		t.Fatal("Run kept draining after Shutdown's context ended")
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("Run returned %v after Shutdown, want within about 1s", d)
	}
	if got := dropped.Load(); got != 1 {
		t.Errorf("dropped = %d, want 1", got)
	}
	if out := logs.String(); strings.Contains(out, "writing batch failed") || !strings.Contains(out, "dropped batch") {
		t.Errorf("logs = %q, want the drop and no failed-attempt warning", out)
	}
}

func TestNewPipeline_PanicsWithoutASink(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("NewPipeline with no Sink must panic at construction, not at the first flush")
		}
	}()
	NewPipeline(Options{Source: "api"})
}
