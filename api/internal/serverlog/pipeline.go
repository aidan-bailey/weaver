package serverlog

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	defaultBufferSize    = 8192
	defaultBatchSize     = 500
	defaultFlushInterval = time.Second
	defaultWriteTimeout  = 5 * time.Second
	defaultWriteAttempts = 3
	defaultRetryGap      = time.Second
	resolveTimeout       = 2 * time.Second
)

// Options configures a Pipeline. Zero values take the defaults noted.
type Options struct {
	Source         string                       // model.ServerLogSourceAPI or …Worker
	Sink           LogSink                      // required
	Resolver       EntryResolver                // nil: no lookups
	RequestID      func(context.Context) string // nil: none
	OnDrop         func(reason string, n int)   // nil: drops are not counted
	SinkDropReason string                       // reason for a batch the sink refused, one of the Drop* reasons; default (and for any other value) DropWriteFailed
	BufferSize     int                          // default 8192
	BatchSize      int                          // default 500
	FlushInterval  time.Duration                // default 1s
	WriteTimeout   time.Duration                // default 5s, per attempt
	WriteAttempts  int                          // default 3, 1s apart
	Now            func() time.Time             // default time.Now
	Logger         zerolog.Logger
}

// Pipeline takes entries from capture sites without ever blocking them, and
// writes them to a sink in batches from one goroutine.
type Pipeline struct {
	o        Options
	retryGap time.Duration // the pause between write attempts; tests shorten it

	ch chan model.ServerLogEntry

	mu      sync.RWMutex // guards closed and the close of ch against sends on it
	closed  bool
	stopCtx context.Context // Shutdown's context; set before ch is closed

	// abort ends when the context that closed intake does: from then on no
	// write starts and the one in flight is cancelled.
	abort       context.Context
	cancelAbort context.CancelFunc

	started atomic.Bool   // set by whichever of Run and Shutdown drives the loop
	done    chan struct{} // closed when the loop has returned
}

// NewPipeline returns a Pipeline that queues entries until Run starts. It
// panics on options with no Sink: that is a wiring mistake, and found here it
// stops the process at startup, not on the flush goroutine's first batch.
func NewPipeline(o Options) *Pipeline {
	if o.Sink == nil {
		panic("serverlog: NewPipeline needs a Sink")
	}
	if o.BufferSize <= 0 {
		o.BufferSize = defaultBufferSize
	}
	if o.BatchSize <= 0 {
		o.BatchSize = defaultBatchSize
	}
	if o.FlushInterval <= 0 {
		o.FlushInterval = defaultFlushInterval
	}
	if o.WriteTimeout <= 0 {
		o.WriteTimeout = defaultWriteTimeout
	}
	if o.WriteAttempts <= 0 {
		o.WriteAttempts = defaultWriteAttempts
	}
	switch o.SinkDropReason {
	case DropWriteFailed, DropPublishFailed, DropBufferFull:
	default:
		// The reason becomes a Prometheus label value, which must come from
		// the fixed set.
		o.SinkDropReason = DropWriteFailed
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	abort, cancelAbort := context.WithCancel(context.Background())
	return &Pipeline{
		abort:       abort,
		cancelAbort: cancelAbort,
		o:           o,
		retryGap:    defaultRetryGap,
		ch:          make(chan model.ServerLogEntry, o.BufferSize),
		done:        make(chan struct{}),
	}
}

// Record never blocks. It sets ID, Time, Source and RequestID when empty,
// normalises the entry and queues it; a full buffer drops it, and so does a
// pipeline after Shutdown, which counts the entry under DropBufferFull too:
// in both cases the buffer takes no more.
//
// The ID is a UUIDv7 stamped with the entry's Time, which is what lets the
// list narrow a time range by ID bound; nothing outside Record sets either,
// and a preset ID stamped more than idTimeMargin from the Time is minted again.
// Whatever reaches RequestID, from a capture site or from Options.RequestID
// (which returns a client's X-Request-ID as sent), leaves as a UUID in
// canonical form or as nothing: a header is not the log's to keep.
func (p *Pipeline) Record(ctx context.Context, e model.ServerLogEntry) {
	if e.Time.IsZero() {
		e.Time = p.o.Now()
	}
	if e.ID == uuid.Nil || !stampedNear(e.ID, e.Time) {
		e.ID = model.NewServerLogID(e.Time)
	}
	if e.Source == "" {
		e.Source = p.o.Source
	}
	if e.RequestID == "" && p.o.RequestID != nil {
		e.RequestID = p.o.RequestID(ctx)
	}
	e.RequestID = canonicalRequestID(e.RequestID)
	e.Normalize()

	queued := false
	p.mu.RLock()
	if !p.closed {
		select {
		case p.ch <- e:
			queued = true
		default:
		}
	}
	p.mu.RUnlock()

	if !queued {
		p.drop(DropBufferFull, 1)
	}
}

// idTimeMargin is the slack ServerLogRepository.List leaves around a time
// bound when it narrows by ID: an ID stamped further from its entry's Time
// than this can fall outside the range the entry belongs in.
const idTimeMargin = time.Second

// stampedNear reports whether id's timestamp is within idTimeMargin of t.
func stampedNear(id uuid.UUID, t time.Time) bool {
	d := t.Sub(model.ServerLogIDTime(id))
	return d > -idTimeMargin && d < idTimeMargin
}

// canonicalRequestID returns id as a UUID in its canonical spelling, or "" when
// it is not one.
func canonicalRequestID(id string) string {
	if id == "" {
		return ""
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return ""
	}
	return parsed.String()
}

// Run batches and writes until Shutdown; start it with go. When ctx ends first
// it stops intake and writes what is queued, giving the writes one WriteTimeout.
func (p *Pipeline) Run(ctx context.Context) {
	if !p.started.CompareAndSwap(false, true) {
		return
	}
	p.loop(ctx)
}

// Shutdown stops intake, writes what is queued and returns, or gives up when
// ctx ends. It is safe to call twice and when Run was never started, in which
// case it writes the queue itself.
func (p *Pipeline) Shutdown(ctx context.Context) {
	p.stopIntake(ctx)
	if p.started.CompareAndSwap(false, true) {
		p.loop(ctx)
		return
	}
	select {
	case <-p.done:
	case <-ctx.Done():
	}
}

// stopIntake refuses further entries and closes the queue so the loop drains
// it. Only the first call's ctx is kept: the loop's final writes run under it.
// Every call's ctx aborts the drain when it ends, so the shortest deadline of
// Run's drain and any Shutdown bounds it.
func (p *Pipeline) stopIntake(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()
	context.AfterFunc(ctx, p.cancelAbort)
	if p.closed {
		return
	}
	p.closed = true
	p.stopCtx = ctx
	close(p.ch)
}

// stopContext returns the context of the call that closed intake.
func (p *Pipeline) stopContext() context.Context {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.stopCtx
}

// loop reads the queue into batches until it is closed and empty. A batch
// goes out when it is full or FlushInterval after its first entry.
func (p *Pipeline) loop(ctx context.Context) {
	defer close(p.done)

	writeCtx := ctx // replaced by Shutdown's context once intake is closed
	batch := make([]model.ServerLogEntry, 0, p.o.BatchSize)
	var timer *time.Timer
	var timerC <-chan time.Time
	flush := func() {
		if timer != nil {
			timer.Stop()
			timer, timerC = nil, nil
		}
		if len(batch) == 0 {
			return
		}
		// Once intake is closed every write, not only the last, runs under
		// the context that closed it.
		if c := p.stopContext(); c != nil {
			writeCtx = c
		}
		p.write(writeCtx, batch)
		batch = batch[:0]
	}
	runDone := ctx.Done()

	for {
		select {
		case e, ok := <-p.ch:
			if !ok {
				writeCtx = p.stopContext()
				flush()
				return
			}
			batch = append(batch, e)
			if len(batch) >= p.o.BatchSize {
				flush()
			} else if timer == nil {
				timer = time.NewTimer(p.o.FlushInterval)
				timerC = timer.C
			}
		case <-timerC:
			timer, timerC = nil, nil
			flush()
		case <-runDone:
			// Run's context ended before Shutdown: drain under a bounded
			// context that outlives it, then the closed channel ends the loop.
			sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), p.o.WriteTimeout)
			defer cancel()
			p.stopIntake(sctx)
			writeCtx = p.stopContext()
			runDone = nil
		}
	}
}

// write resolves a batch and hands it to the sink, retrying a failure, and
// counts the batch as dropped when every attempt fails or the deadline that
// closed intake has passed.
func (p *Pipeline) write(ctx context.Context, batch []model.ServerLogEntry) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(p.abort, cancel)()

	if p.o.Resolver != nil && ctx.Err() == nil {
		rctx, rcancel := context.WithTimeout(ctx, resolveTimeout)
		p.o.Resolver.Resolve(rctx, batch)
		rcancel()
	}

	err := ctx.Err()
	for attempt := 1; attempt <= p.o.WriteAttempts && ctx.Err() == nil; attempt++ {
		wctx, wcancel := context.WithTimeout(ctx, p.o.WriteTimeout)
		err = p.o.Sink.Write(wctx, batch)
		wcancel()
		if err == nil {
			return
		}
		if ctx.Err() != nil {
			// The run or its drain ended under the write: not a failed
			// attempt worth a warning, and the drop below says what was lost.
			break
		}
		p.o.Logger.Warn().Err(err).Int("attempt", attempt).Int("entries", len(batch)).Msg("server log: writing batch failed")
		if attempt == p.o.WriteAttempts || !pause(ctx, p.retryGap) {
			break
		}
	}
	p.o.Logger.Error().Err(err).Int("entries", len(batch)).Msg("server log: dropped batch")
	p.drop(p.o.SinkDropReason, len(batch))
}

// pause waits d and reports true, or reports false when ctx ends first.
func pause(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func (p *Pipeline) drop(reason string, n int) {
	if p.o.OnDrop != nil {
		p.o.OnDrop(reason, n)
	}
}
