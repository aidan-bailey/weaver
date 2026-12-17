package main

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// blockingSettings is a system setting repository whose read waits for the
// caller's context and fails with its error, like a query cut short.
type blockingSettings struct {
	service.SystemSettingRepositoryInterface // only Get is called
	reading                                  chan struct{}
	once                                     sync.Once
	err                                      error // returned when set, instead of waiting
}

func (b *blockingSettings) Get(ctx context.Context, _ string) (*model.SystemSetting, error) {
	b.once.Do(func() { close(b.reading) })
	if b.err != nil {
		return nil, b.err
	}
	<-ctx.Done()
	return nil, ctx.Err()
}

type recordedEntries struct {
	mu      sync.Mutex
	entries []model.ServerLogEntry
}

func (r *recordedEntries) Record(_ context.Context, e model.ServerLogEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, e)
}

// captureLog sends the global logger's output to a buffer for the test.
func captureLog(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	old := log.Logger
	log.Logger = zerolog.New(buf)
	t.Cleanup(func() { log.Logger = old })
	return buf
}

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

func runTrim(t *testing.T, settings *blockingSettings, rec service.ActivityRecorder, interval time.Duration) (cancel context.CancelFunc, done <-chan struct{}) {
	t.Helper()
	reader := service.NewServerLogRetentionReader(settings, model.ServerLogRetention{MaxAgeDays: 30, MaxSizeMB: 1024}, zerolog.Nop())
	trimmer := service.NewServerLogTrimmer(nil, reader, time.Now, time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		runServerLogTrim(ctx, trimmer, rec, interval)
	}()
	return cancel, finished
}

func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// A trim cut short by the shutdown's cancel is not a failure: it logs nothing
// at error level and records no entry.
func TestRunServerLogTrim_ShutdownCancelIsNotLoggedAsAFailure(t *testing.T) {
	buf := captureLog(t)
	settings := &blockingSettings{reading: make(chan struct{})}
	rec := &recordedEntries{}
	cancel, done := runTrim(t, settings, rec, 5*time.Millisecond)

	waitClosed(t, settings.reading, "the trim to start reading")
	cancel()
	waitClosed(t, done, "runServerLogTrim to return")

	if out := buf.String(); out != "" {
		t.Errorf("a shutdown cancel was logged: %s", out)
	}
	if len(rec.entries) != 0 {
		t.Errorf("recorded %d entries for a cancelled run, want none", len(rec.entries))
	}
}

// A real failure still logs and is recorded as an error entry.
func TestRunServerLogTrim_FailureIsLoggedAndRecorded(t *testing.T) {
	buf := captureLog(t)
	settings := &blockingSettings{reading: make(chan struct{}), err: errors.New("connection refused")}
	rec := &recordedEntries{}
	cancel, done := runTrim(t, settings, rec, 5*time.Millisecond)
	defer func() { cancel(); waitClosed(t, done, "runServerLogTrim to return") }()

	waitClosed(t, settings.reading, "the trim to start reading")
	deadline := time.Now().Add(10 * time.Second)
	for {
		rec.mu.Lock()
		n := len(rec.entries)
		rec.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no entry recorded for a failed trim")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !bytes.Contains([]byte(buf.String()), []byte("server log trim failed")) {
		t.Errorf("failure not logged: %q", buf.String())
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.entries[0].Outcome != model.ServerLogOutcomeError {
		t.Errorf("outcome = %q, want error", rec.entries[0].Outcome)
	}
}

// The first trim runs at start, not an interval later: a process that
// restarts more often than the interval would otherwise never trim.
func TestRunServerLogTrim_TrimsAtStart(t *testing.T) {
	captureLog(t)
	settings := &blockingSettings{reading: make(chan struct{}), err: errors.New("connection refused")}
	rec := &recordedEntries{}
	cancel, done := runTrim(t, settings, rec, time.Hour)
	defer func() { cancel(); waitClosed(t, done, "runServerLogTrim to return") }()

	waitClosed(t, settings.reading, "the first trim to start")
	deadline := time.Now().Add(10 * time.Second)
	for {
		rec.mu.Lock()
		n := len(rec.entries)
		rec.mu.Unlock()
		if n == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("recorded %d entries an hour's interval in, want the start's trim", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
