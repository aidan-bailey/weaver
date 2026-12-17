package workers

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestScheduler_RunsImmediately(t *testing.T) {
	s := NewScheduler(zerolog.Nop())

	var called atomic.Int32

	s.Add(PeriodicTask{
		Name:     "test",
		Interval: time.Hour, // long interval — only immediate run matters
		Fn: func(_ context.Context) error {
			called.Add(1)
			return nil
		},
	})

	s.Start(context.Background())
	time.Sleep(100 * time.Millisecond)
	s.Shutdown()

	if c := called.Load(); c < 1 {
		t.Errorf("task called %d times, want >= 1", c)
	}
}

func TestScheduler_RunsPeriodically(t *testing.T) {
	s := NewScheduler(zerolog.Nop())

	var called atomic.Int32

	s.Add(PeriodicTask{
		Name:     "test",
		Interval: 20 * time.Millisecond,
		Fn: func(_ context.Context) error {
			called.Add(1)
			return nil
		},
	})

	s.Start(context.Background())
	time.Sleep(150 * time.Millisecond)
	s.Shutdown()

	// Should have run at least 3 times: immediate + ~6 ticks
	if c := called.Load(); c < 3 {
		t.Errorf("task called %d times, want >= 3", c)
	}
}

func TestScheduler_ShutdownStopsTasks(t *testing.T) {
	s := NewScheduler(zerolog.Nop())

	var called atomic.Int32

	s.Add(PeriodicTask{
		Name:     "test",
		Interval: 10 * time.Millisecond,
		Fn: func(_ context.Context) error {
			called.Add(1)
			return nil
		},
	})

	s.Start(context.Background())
	time.Sleep(50 * time.Millisecond)
	s.Shutdown()

	countAfterShutdown := called.Load()
	time.Sleep(50 * time.Millisecond)
	countLater := called.Load()

	if countLater != countAfterShutdown {
		t.Errorf("task still running after shutdown: %d -> %d", countAfterShutdown, countLater)
	}
}

func TestScheduler_ErrorDoesNotStop(t *testing.T) {
	s := NewScheduler(zerolog.Nop())

	var called atomic.Int32

	s.Add(PeriodicTask{
		Name:     "failing",
		Interval: 20 * time.Millisecond,
		Fn: func(_ context.Context) error {
			called.Add(1)
			return fmt.Errorf("intentional error")
		},
	})

	s.Start(context.Background())
	time.Sleep(100 * time.Millisecond)
	s.Shutdown()

	if c := called.Load(); c < 3 {
		t.Errorf("task called %d times, want >= 3 (errors should not stop the loop)", c)
	}
}

func TestScheduler_RecordsEveryRun(t *testing.T) {
	s := NewScheduler(zerolog.Nop())
	rec := newActivityLog()
	s.SetRecorder(rec)

	var runs atomic.Int32
	s.Add(PeriodicTask{
		Name:     "test.tick",
		Interval: 10 * time.Millisecond,
		Fn: func(_ context.Context) error {
			time.Sleep(20 * time.Millisecond)
			if runs.Add(1) == 2 {
				return fmt.Errorf("second run fails: %w", model.ErrUnavailable)
			}
			return nil
		},
	})

	s.Start(context.Background())
	got := rec.waitFor(t, 3)
	s.Shutdown()

	for i, e := range got[:3] {
		wantOutcome := model.ServerLogOutcomeOK
		if i == 1 {
			wantOutcome = model.ServerLogOutcomeError
		}
		if e.Outcome != wantOutcome {
			t.Errorf("entry %d outcome = %q, want %q", i, e.Outcome, wantOutcome)
		}
		if e.Name != "test.tick" || e.Kind != model.ServerLogKindTask || e.Trigger != model.ServerLogTriggerSchedule {
			t.Errorf("entry %d = name %q kind %q trigger %q, want test.tick task schedule", i, e.Name, e.Kind, e.Trigger)
		}
		if e.ActorType != model.ServerLogActorSystem {
			t.Errorf("entry %d actor = %q, want system", i, e.ActorType)
		}
		if e.NamespaceID != nil || e.NamespaceSlug != "" || e.ProjectID != nil || e.WorkItemID != nil {
			t.Errorf("entry %d carries a namespace, project or item: %+v", i, e)
		}
		if e.ErrorKey != "" || e.Attempt != 0 || e.DurationMS < 20 {
			t.Errorf("entry %d error_key %q attempt %d duration %d, want none, 0, >= 20 (the run's sleep)", i, e.ErrorKey, e.Attempt, e.DurationMS)
		}
	}
}

// A run that the shutdown cancels is not a failure: it records no entry and
// logs no error.
func TestScheduler_ShutdownCancelRecordsNothing(t *testing.T) {
	var logs bytes.Buffer
	// The loop's goroutine and Start both log, so the buffer needs a lock.
	s := NewScheduler(zerolog.New(zerolog.SyncWriter(&logs)))
	rec := newActivityLog()
	s.SetRecorder(rec)

	started := make(chan struct{})
	s.Add(PeriodicTask{
		Name:     "test.blocks",
		Interval: time.Hour,
		Fn: func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			return fmt.Errorf("waiting for work: %w", ctx.Err())
		},
	})

	s.Start(context.Background())
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("the task did not start within 3s")
	}
	s.Shutdown()

	rec.mu.Lock()
	got := append([]model.ServerLogEntry(nil), rec.entries...)
	rec.mu.Unlock()
	if len(got) != 0 {
		t.Errorf("recorded %+v, want nothing for a run the shutdown cancelled", got)
	}
	if strings.Contains(logs.String(), `"level":"error"`) {
		t.Errorf("log = %s, want no error line", logs.String())
	}
}
