package serverlog

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

// dropRecorder keeps the entries a DropReporter records.
type dropRecorder struct {
	mu      sync.Mutex
	entries []model.ServerLogEntry
	arrived chan struct{}
}

func newDropRecorder() *dropRecorder { return &dropRecorder{arrived: make(chan struct{}, 16)} }

func (r *dropRecorder) record(_ context.Context, e model.ServerLogEntry) {
	r.mu.Lock()
	r.entries = append(r.entries, e)
	r.mu.Unlock()
	r.arrived <- struct{}{}
}

func (r *dropRecorder) snapshot() []model.ServerLogEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]model.ServerLogEntry(nil), r.entries...)
}

func TestDropReporter_ReportsOnceThenResets(t *testing.T) {
	rec := newDropRecorder()
	d := NewDropReporter(rec.record, zerolog.Nop())
	d.OnDrop("buffer_full", 3)
	d.OnDrop("write_failed", 2)

	ctx, cancel := context.WithCancel(context.Background())
	ticks := make(chan time.Time)
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.run(ctx, ticks)
	}()

	ticks <- time.Now()
	select {
	case <-rec.arrived:
	case <-time.After(waitFor):
		t.Fatal("no entry was recorded for the drops")
	}

	got := rec.snapshot()
	if len(got) != 1 {
		t.Fatalf("recorded %d entries, want 1: %+v", len(got), got)
	}
	e := got[0]
	if e.Name != "serverlog.dropped" || e.Kind != model.ServerLogKindTask || e.Trigger != model.ServerLogTriggerSchedule ||
		e.ActorType != model.ServerLogActorSystem || e.Outcome != model.ServerLogOutcomeError {
		t.Errorf("entry = %+v, want a serverlog.dropped task, schedule, system, error", e)
	}
	if e.Metadata["count"] != 5 {
		t.Errorf("count = %v, want 5", e.Metadata["count"])
	}
	reasons, _ := e.Metadata["reasons"].(map[string]int)
	if len(reasons) != 2 || reasons["buffer_full"] != 3 || reasons["write_failed"] != 2 {
		t.Errorf("reasons = %v, want buffer_full 3, write_failed 2", e.Metadata["reasons"])
	}

	// A second tick with nothing new to report records nothing. The tick
	// channel is unbuffered, so the loop takes the third send only after it
	// has finished handling the second tick.
	ticks <- time.Now()
	ticks <- time.Now()
	cancel()
	<-done
	if got := rec.snapshot(); len(got) != 1 {
		t.Errorf("recorded %d entries after an idle tick, want still 1", len(got))
	}
}

func TestDropReporter_CountsGrowAgainAfterAReport(t *testing.T) {
	rec := newDropRecorder()
	d := NewDropReporter(rec.record, zerolog.Nop())
	ctx, cancel := context.WithCancel(context.Background())
	ticks := make(chan time.Time)
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.run(ctx, ticks)
	}()

	d.OnDrop("buffer_full", 1)
	ticks <- time.Now()
	<-rec.arrived
	d.OnDrop("buffer_full", 4)
	ticks <- time.Now()
	<-rec.arrived
	cancel()
	<-done

	got := rec.snapshot()
	if len(got) != 2 || got[1].Metadata["count"] != 4 {
		t.Errorf("entries = %+v, want a second one with count 4 (counts reset after a report)", got)
	}
}

func TestDropReporter_RunReturnsWhenContextEnds(t *testing.T) {
	d := NewDropReporter(newDropRecorder().record, zerolog.Nop())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		d.Run(ctx, time.Hour)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(waitFor):
		t.Fatal("Run did not return after its context ended")
	}
}

func TestDropReporter_RunTicksOnItsOwn(t *testing.T) {
	rec := newDropRecorder()
	d := NewDropReporter(rec.record, zerolog.Nop())
	d.OnDrop("buffer_full", 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go d.Run(ctx, 5*time.Millisecond)
	select {
	case <-rec.arrived:
	case <-time.After(waitFor):
		t.Fatal("Run recorded nothing on its own ticker")
	}
}
