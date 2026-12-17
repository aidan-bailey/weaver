package serverlog

import (
	"context"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

// droppedEntryName names the entry a DropReporter records.
const droppedEntryName = "serverlog.dropped"

// DropReporter is how a process without /metrics reports drops: a stderr
// warning, and an entry once entries flow again.
type DropReporter struct {
	rec    func(ctx context.Context, e model.ServerLogEntry)
	logger zerolog.Logger

	mu     sync.Mutex
	counts map[string]int
}

// NewDropReporter returns a reporter that records its entry through rec, the
// pipeline's Record.
func NewDropReporter(rec func(ctx context.Context, e model.ServerLogEntry), logger zerolog.Logger) *DropReporter {
	return &DropReporter{rec: rec, logger: logger, counts: make(map[string]int)}
}

// OnDrop counts n entries dropped for reason. It has the signature of
// Options.OnDrop, is safe from any goroutine and never blocks on anything but
// a short critical section.
func (d *DropReporter) OnDrop(reason string, n int) {
	if n <= 0 {
		return
	}
	d.mu.Lock()
	d.counts[reason] += n
	d.mu.Unlock()
}

// Run reports every interval until ctx ends: a tick with drops counted logs
// one warning and records one entry, then starts counting again.
func (d *DropReporter) Run(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	d.run(ctx, ticker.C)
}

func (d *DropReporter) run(ctx context.Context, ticks <-chan time.Time) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks:
			d.report(ctx)
		}
	}
}

func (d *DropReporter) report(ctx context.Context) {
	counts, total := d.warn()
	if total == 0 {
		return
	}
	d.rec(ctx, model.ServerLogEntry{
		Kind:      model.ServerLogKindTask,
		Name:      droppedEntryName,
		Trigger:   model.ServerLogTriggerSchedule,
		Outcome:   model.ServerLogOutcomeError,
		ActorType: model.ServerLogActorSystem,
		Metadata:  map[string]any{"count": total, "reasons": counts},
	})
}

// FinalReport logs one warning for the drops counted since the last report,
// and records no entry: it runs once the pipeline has shut, which would drop
// the entry. It is for the drops of the final flush and the consumer's stop,
// after Run's context has ended.
func (d *DropReporter) FinalReport() {
	d.warn()
}

// warn takes the counts, starting new ones, and logs one warning when they
// hold any drops.
func (d *DropReporter) warn() (counts map[string]int, total int) {
	// Reset before recording: rec may drop the entry and call OnDrop again
	// from this goroutine, which adds to the fresh counts for the next tick.
	d.mu.Lock()
	counts = d.counts
	d.counts = make(map[string]int)
	d.mu.Unlock()

	for _, n := range counts {
		total += n
	}
	if total == 0 {
		return counts, 0
	}

	reasons := zerolog.Dict()
	for reason, n := range counts {
		reasons.Int(reason, n)
	}
	d.logger.Warn().Int("count", total).Dict("reasons", reasons).Msg("server log entries were dropped")
	return counts, total
}
