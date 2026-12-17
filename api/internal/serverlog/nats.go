package serverlog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	// StreamName is the log's own stream: the WEAVER stream owns weaver.>, and
	// JetStream refuses two streams with overlapping subjects.
	StreamName = "WEAVER_LOGS"
	// Subject is outside the weaver. prefix for the same reason.
	Subject = "weaverlog.entries"
	// ConsumerName is the durable pull consumer the worker reads the stream with.
	ConsumerName = "server-logs"
)

const (
	defaultConsumerBatch        = 500
	defaultConsumerMaxWait      = time.Second
	defaultMaxDeliver           = 5
	defaultRetryDelay           = time.Second
	defaultConsumerWriteTimeout = 10 * time.Second
	maxRetryDelay               = 30 * time.Second
	// fetchRetryWait is how long Run waits after a failed subscribe or fetch.
	fetchRetryWait = 2 * time.Second
	// maxSuspects caps the consumer's memory of entries that failed as poison.
	maxSuspects = 10000
	// setupTimeout bounds creating the stream and the consumer.
	setupTimeout = 10 * time.Second
)

// StreamLimits are the log stream's caps.
type StreamLimits struct {
	MaxBytes int64         // from SERVER_LOG_QUEUE_MAX_MB
	MaxAge   time.Duration // 24h
}

func streamConfig(l StreamLimits) *nats.StreamConfig {
	return &nats.StreamConfig{
		Name:      StreamName,
		Subjects:  []string{Subject},
		Storage:   nats.FileStorage,
		Retention: nats.WorkQueuePolicy,
		Discard:   nats.DiscardOld,
		MaxBytes:  l.MaxBytes,
		MaxAge:    l.MaxAge,
	}
}

// EnsureStream creates or updates the log stream: file storage, work-queue
// retention, the limits, discarding the oldest message when full. A stream
// that exists with other limits is updated, so a changed queue cap takes
// effect at the next start.
func EnsureStream(js nats.JetStreamContext, l StreamLimits) error {
	return ensureStream(context.Background(), js, l)
}

func ensureStream(ctx context.Context, js nats.JetStreamContext, l StreamLimits) error {
	want := streamConfig(l)
	// Two processes may create the stream at once: the one that loses finds it
	// there and updates it.
	for attempt := 0; attempt < 2; attempt++ {
		info, err := js.StreamInfo(StreamName, nats.Context(ctx))
		switch {
		case err == nil:
			if info.Config.MaxBytes == want.MaxBytes && info.Config.MaxAge == want.MaxAge {
				return nil
			}
			if _, err := js.UpdateStream(want, nats.Context(ctx)); err != nil {
				return fmt.Errorf("updating stream %s: %w", StreamName, err)
			}
			return nil
		case errors.Is(err, nats.ErrStreamNotFound):
			_, err := js.AddStream(want, nats.Context(ctx))
			if err == nil {
				return nil
			}
			if !errors.Is(err, nats.ErrStreamNameAlreadyInUse) || attempt == 1 {
				return fmt.Errorf("creating stream %s: %w", StreamName, err)
			}
		default:
			return fmt.Errorf("looking up stream %s: %w", StreamName, err)
		}
	}
	return fmt.Errorf("creating stream %s: gave up", StreamName)
}

// NATSSink is a LogSink that publishes entries to the log stream, where the
// worker's Consumer picks them up.
//
// The JetStream context should be made with nats.PublishAsyncTimeout, so an
// ack that never arrives (a server that restarted mid-publish) does not stay
// registered on the context forever.
type NATSSink struct {
	js     nats.JetStreamContext
	nc     *nats.Conn                 // when set, Write refuses while it is not connected
	onDrop func(reason string, n int) // when set, counts the entries Write skips
	limits StreamLimits
	logger zerolog.Logger

	mu      sync.Mutex // guards ensured, and is held while the stream is ensured
	ensured bool
}

func NewNATSSink(js nats.JetStreamContext, l StreamLimits, logger zerolog.Logger) *NATSSink {
	return &NATSSink{js: js, limits: l, logger: logger}
}

// WithConnection gives the sink the connection its JetStream context was made
// from. While that connection is down, Write refuses at once and publishes
// nothing: the connection would hold each publish in its reconnect buffer,
// which the event publisher shares, and a log that retries through an outage
// could fill it and make the event publisher's own publishes fail.
func (s *NATSSink) WithConnection(nc *nats.Conn) *NATSSink {
	s.nc = nc
	return s
}

// WithOnDrop gives the sink the drop counter its pipeline uses (Options.OnDrop),
// which counts an entry Write skips because it cannot be encoded: the
// pipeline never sees that entry fail, so nothing else counts it.
func (s *NATSSink) WithOnDrop(onDrop func(reason string, n int)) *NATSSink {
	s.onDrop = onDrop
	return s
}

// Write publishes one message per entry and waits for the acks until ctx ends.
// It ensures the stream on first use and again after a failure. It encodes
// every entry before it returns and keeps neither entries nor their backing
// array, as LogSink requires.
//
// A Write that ctx ends leaves the publishes it has not seen acked behind, and
// the pipeline counts the batch as failed even if the server stores some of
// them later: once the deadline has passed nothing tells which, so the count
// cannot be exact. Each message carries its entry's ID as nats.MsgId, so the
// stream ignores the copy a retry publishes within its duplicate window.
func (s *NATSSink) Write(ctx context.Context, entries []model.ServerLogEntry) error {
	if len(entries) == 0 {
		return nil
	}
	if s.nc != nil && !s.nc.IsConnected() {
		return s.failed(errors.New("publishing server log entries: not connected to NATS"))
	}
	if err := s.ensure(ctx); err != nil {
		return err
	}

	futures := make([]nats.PubAckFuture, 0, len(entries))
	skipped := 0
	for i := range entries {
		body, err := json.Marshal(&entries[i])
		if err != nil {
			// Normalize makes this unreachable; an entry that cannot be
			// encoded must not fail the batch it travels with, on every retry.
			s.logger.Error().Err(err).Str("entry_id", entries[i].ID.String()).Msg("server log entry cannot be encoded, skipping it")
			skipped++
			continue
		}
		f, err := s.js.PublishAsync(Subject, body, nats.MsgId(entries[i].ID.String()))
		if err != nil {
			return s.failed(fmt.Errorf("publishing server log entry: %w", err))
		}
		futures = append(futures, f)
	}

	for _, f := range futures {
		select {
		case <-f.Ok():
		case err := <-f.Err():
			return s.failed(fmt.Errorf("publishing server log entry: %w", err))
		case <-ctx.Done():
			return s.failed(fmt.Errorf("waiting for server log acks: %w", ctx.Err()))
		}
	}
	// Counted only when the batch is stored: a Write that fails is retried,
	// skipping the entry again, and a batch the pipeline gives up on is
	// counted whole, this entry included.
	if skipped > 0 && s.onDrop != nil {
		s.onDrop(DropPublishFailed, skipped)
	}
	return nil
}

// ensure makes sure the stream exists the first time, and after a failure.
func (s *NATSSink) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ensured {
		return nil
	}
	if err := ensureStream(ctx, s.js, s.limits); err != nil {
		return err
	}
	s.ensured = true
	return nil
}

// failed marks the stream to be ensured again before the next write.
func (s *NATSSink) failed(err error) error {
	s.mu.Lock()
	s.ensured = false
	s.mu.Unlock()
	return err
}

// ConsumerOptions tune a Consumer; the zero value of each field is its default.
type ConsumerOptions struct {
	BatchSize int           // default 500
	MaxWait   time.Duration // default 1s: how long a fetch waits for messages
	// MaxDeliver is how many poison failures an entry may have before it is
	// terminated and counted as dropped; default 5. It is not a cap on
	// deliveries: the server delivers a message until it is acknowledged,
	// terminated or aged out, however many times an outage sends it back. See
	// Consumer for what counts as a poison failure.
	MaxDeliver int
	// RetryDelay is how long a refused entry waits before it is delivered
	// again, doubling with each delivery up to 30 s. Default 1s.
	RetryDelay time.Duration
	OnDrop     func(reason string, n int)
	Logger     zerolog.Logger

	// WriteTimeout bounds each Write to the sink, the batch and each entry on
	// its own; default 10s. A write that ends because it ran out of time is
	// never evidence of poison and ends the pass; the pass waits out an outage
	// before the next fetch only when it wrote nothing.
	WriteTimeout time.Duration

	outageWait time.Duration // tests only: how long a pass that wrote nothing waits; default fetchRetryWait
}

// Consumer reads the log stream and writes what it reads to a LogSink. It is
// the only writer to Postgres when NATS is configured.
//
// The stream exists so entries wait out an outage of the sink, so a refusal
// is not a reason to drop anything. When the sink refuses a batch the consumer
// writes its entries one at a time, in order, and an entry that fails alone
// has evidence of being poison only when
//   - an entry later in the same pass was written (a tail that fails at the
//     start of an outage is not evidence), or
//   - it is already a suspect (it had such a failure before) and the pass
//     either wrote something or failed nothing but suspects, so a suspect
//     redelivered alone is counted, and one caught in an outage pass beside
//     fresh entries is not.
//
// An entry with evidence has its poison count raised, becoming a suspect on
// the first; at ConsumerOptions.MaxDeliver it is terminated and counted as
// DropWriteFailed. Every other refused entry is negatively acknowledged with a
// delay and nothing is counted, and a pass that wrote nothing and holds such an
// entry (an outage) waits before it fetches again. Each write has its own
// timeout (WriteTimeout), and one that runs out is never poison: a batch that
// times out skips the single writes, and a single that times out ends the
// pass, leaving it and the entries after it unattempted; that pass waits out an
// outage only when it wrote nothing.
// Suspects are kept in memory, so a restart forgives them. A poison entry that
// only ever arrives alone, never beside an entry that is written, is never
// suspected: it stays in the stream until the stream's age limit removes it.
type Consumer struct {
	js     nats.JetStreamContext
	sink   LogSink
	limits StreamLimits
	o      ConsumerOptions

	mu       sync.Mutex        // guards suspects
	suspects map[uuid.UUID]int // entry ID -> poison failures, capped at maxSuspects
}

func NewConsumer(js nats.JetStreamContext, sink LogSink, l StreamLimits, o ConsumerOptions) *Consumer {
	if o.BatchSize <= 0 {
		o.BatchSize = defaultConsumerBatch
	}
	if o.MaxWait <= 0 {
		o.MaxWait = defaultConsumerMaxWait
	}
	if o.MaxDeliver <= 0 {
		o.MaxDeliver = defaultMaxDeliver
	}
	if o.WriteTimeout <= 0 {
		o.WriteTimeout = defaultConsumerWriteTimeout
	}
	if o.RetryDelay <= 0 {
		o.RetryDelay = defaultRetryDelay
	}
	return &Consumer{js: js, sink: sink, limits: l, o: o, suspects: map[uuid.UUID]int{}}
}

// Run fetches batches and writes them until ctx ends. It is not a workers.Task.
// It never returns before ctx ends: when NATS is away it waits and tries again.
func (c *Consumer) Run(ctx context.Context) {
	var (
		sub       *nats.Subscription
		subCancel context.CancelFunc
	)
	release := func() {
		if sub != nil {
			_ = sub.Unsubscribe()
			subCancel()
			sub, subCancel = nil, nil
		}
	}
	defer release()

	for ctx.Err() == nil {
		if sub == nil {
			s, cancel, err := c.subscribe(ctx)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				c.retryLater(ctx, err)
				continue
			}
			sub, subCancel = s, cancel
		}

		msgs, err := c.fetch(ctx, sub)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if isFetchTimeout(err) {
				continue
			}
			release()
			c.retryLater(ctx, err)
			continue
		}
		if c.process(ctx, msgs) {
			wait := c.o.outageWait
			if wait <= 0 {
				wait = fetchRetryWait
			}
			sleepCtx(ctx, wait)
		}
	}
}

// subscribe ensures the stream and the durable consumer and binds a pull
// subscription to it. cancel releases the subscription's context goroutine.
func (c *Consumer) subscribe(ctx context.Context) (*nats.Subscription, context.CancelFunc, error) {
	setupCtx, cancelSetup := context.WithTimeout(ctx, setupTimeout)
	defer cancelSetup()
	if err := ensureStream(setupCtx, c.js, c.limits); err != nil {
		return nil, nil, err
	}
	maxAckPending := 2 * c.o.BatchSize
	if maxAckPending < 1000 {
		maxAckPending = 1000
	}
	if _, err := c.js.UpdateConsumer(StreamName, &nats.ConsumerConfig{
		Durable:       ConsumerName,
		FilterSubject: Subject,
		AckPolicy:     nats.AckExplicitPolicy,
		MaxDeliver:    -1, // an outage may redeliver a good entry many times
		MaxAckPending: maxAckPending,
		// At least three write timeouts, and never under 30 s, so a pass's
		// batch and its first single writes are not delivered again while the
		// pass still writes them. A refused batch written one entry at a time
		// can outlast it; a redelivery is harmless, since the store ignores an
		// ID it already holds.
		AckWait: max(3*c.o.WriteTimeout, 30*time.Second),
	}, nats.Context(setupCtx)); err != nil {
		return nil, nil, fmt.Errorf("creating consumer %s: %w", ConsumerName, err)
	}

	// The subscription's context ends it when cancelled; Bind keeps a
	// consumer this subscription did not create from being deleted with it.
	subCtx, cancel := context.WithCancel(ctx)
	sub, err := c.js.PullSubscribe(Subject, ConsumerName, nats.Bind(StreamName, ConsumerName), nats.Context(subCtx))
	if err != nil {
		cancel()
		return nil, nil, fmt.Errorf("subscribing to %s: %w", Subject, err)
	}
	return sub, cancel, nil
}

func (c *Consumer) fetch(ctx context.Context, sub *nats.Subscription) ([]*nats.Msg, error) {
	fctx, cancel := context.WithTimeout(ctx, c.o.MaxWait)
	defer cancel()
	return sub.Fetch(c.o.BatchSize, nats.Context(fctx))
}

// isFetchTimeout reports whether err only says no message arrived in time.
func isFetchTimeout(err error) bool {
	return errors.Is(err, nats.ErrTimeout) || errors.Is(err, context.DeadlineExceeded)
}

// retryLater logs err and waits fetchRetryWait or until ctx ends.
func (c *Consumer) retryLater(ctx context.Context, err error) {
	c.o.Logger.Warn().Err(err).Dur("wait", fetchRetryWait).Msg("server log consumer failed, retrying")
	sleepCtx(ctx, fetchRetryWait)
}

// sleepCtx waits d or until ctx ends.
func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}

func (c *Consumer) drop(reason string, n int) {
	if c.o.OnDrop != nil {
		c.o.OnDrop(reason, n)
	}
}

// delivered is how many times the server has delivered m, this time included.
func delivered(m *nats.Msg) int {
	meta, err := m.Metadata()
	if err != nil || meta.NumDelivered == 0 {
		return 1
	}
	return int(meta.NumDelivered)
}

// terminate stops the server delivering m and counts it as dropped.
func (c *Consumer) terminate(m *nats.Msg, why string, err error) {
	if termErr := m.Term(); termErr != nil {
		c.o.Logger.Warn().Err(termErr).Msg("terminating a server log message")
	}
	c.o.Logger.Error().Err(err).Msg(why)
	c.drop(DropWriteFailed, 1)
}

// process writes one fetched batch and reports whether the pass was an outage
// (it wrote nothing and left an entry without evidence against it), so the
// caller waits before it fetches again. The rule for what is poison is on
// Consumer. Messages are acknowledged after the write returns; a write that
// happens twice is harmless because the store ignores an ID it already holds.
func (c *Consumer) process(ctx context.Context, msgs []*nats.Msg) (outage bool) {
	entries := make([]model.ServerLogEntry, 0, len(msgs))
	live := make([]*nats.Msg, 0, len(msgs))
	for _, m := range msgs {
		var e model.ServerLogEntry
		if err := json.Unmarshal(m.Data, &e); err != nil {
			c.terminate(m, "server log message does not decode, dropping it", err)
			continue
		}
		entries = append(entries, e)
		live = append(live, m)
	}
	if len(live) == 0 {
		return false
	}

	timedOut, err := c.write(ctx, entries)
	if err == nil {
		for i, m := range live {
			c.written(m, entries[i].ID)
		}
		return false
	}
	if ctx.Err() != nil {
		return false // shutting down: the messages come back after their ack wait
	}
	if timedOut {
		c.o.Logger.Warn().Err(err).Int("entries", len(live)).Msg("server log sink timed out, waiting for it to recover")
		for _, m := range live {
			c.nak(m)
		}
		return true
	}

	const (
		unattempted = iota // not written, and no verdict on it: it waits
		wrote
		failedAlone
	)
	status := make([]int, len(live))
	if len(live) == 1 {
		status[0] = failedAlone
	} else {
		c.o.Logger.Warn().Err(err).Int("entries", len(live)).Msg("server log batch refused, writing its entries one by one")
		for i, m := range live {
			timedOut, err := c.write(ctx, entries[i:i+1])
			if err == nil {
				c.written(m, entries[i].ID)
				status[i] = wrote
				continue
			}
			if ctx.Err() != nil {
				return false
			}
			if timedOut {
				break // this entry and the ones after it wait
			}
			status[i] = failedAlone
		}
	}

	lastWritten, anyWritten, onlySuspects := -1, false, true
	for i, st := range status {
		if st == wrote {
			lastWritten, anyWritten = i, true
		} else if !c.isSuspect(entries[i].ID) {
			onlySuspects = false
		}
	}
	for i, st := range status {
		if st == wrote {
			continue
		}
		id := entries[i].ID
		poison := st == failedAlone &&
			(lastWritten > i || (c.isSuspect(id) && (anyWritten || onlySuspects)))
		if poison {
			c.poisonFailure(live[i], id, err)
			continue
		}
		c.nak(live[i])
		// A pass that wrote something proves the sink is up: the nak's delay
		// paces this entry's return, and there is no outage to wait out.
		if !anyWritten {
			outage = true
		}
	}
	if outage {
		c.o.Logger.Warn().Err(err).Msg("server log sink is refusing entries, waiting for it to recover")
	}
	return outage
}

// write calls the sink with the consumer's write timeout. timedOut is true
// when it failed because that timeout ran out, which the consumer reads as an
// outage; the run ctx ending is not a timeout.
func (c *Consumer) write(ctx context.Context, entries []model.ServerLogEntry) (timedOut bool, err error) {
	wctx, cancel := context.WithTimeout(ctx, c.o.WriteTimeout)
	defer cancel()
	err = c.sink.Write(wctx, entries)
	return err != nil && ctx.Err() == nil && wctx.Err() != nil, err
}

// written acknowledges m, whose entry the sink holds now, and clears any
// suspicion against it.
func (c *Consumer) written(m *nats.Msg, id uuid.UUID) {
	if err := m.Ack(); err != nil {
		// The message is delivered again and written again, which is harmless.
		c.o.Logger.Warn().Err(err).Msg("acknowledging a server log message")
	}
	c.mu.Lock()
	delete(c.suspects, id)
	c.mu.Unlock()
}

func (c *Consumer) isSuspect(id uuid.UUID) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.suspects[id] > 0
}

// poisonFailure records that the sink refused the entry on evidence that the
// entry is the cause, and terminates it once that has happened MaxDeliver times.
func (c *Consumer) poisonFailure(m *nats.Msg, id uuid.UUID, err error) {
	c.mu.Lock()
	if _, known := c.suspects[id]; !known && len(c.suspects) >= maxSuspects {
		c.suspects = make(map[uuid.UUID]int) // a flood of poison: forget rather than grow
	}
	c.suspects[id]++
	n := c.suspects[id]
	if n >= c.o.MaxDeliver {
		delete(c.suspects, id)
	}
	c.mu.Unlock()
	if n >= c.o.MaxDeliver {
		c.terminate(m, "server log entry cannot be written, dropping it", err)
		return
	}
	c.nak(m)
}

// nak has the server deliver m again after RetryDelay, doubled once for each
// delivery so far and capped.
func (c *Consumer) nak(m *nats.Msg) {
	delay := c.o.RetryDelay
	for i := 1; i < delivered(m) && delay < maxRetryDelay; i++ {
		delay *= 2
	}
	if delay > maxRetryDelay {
		delay = maxRetryDelay
	}
	if err := m.NakWithDelay(delay); err != nil {
		c.o.Logger.Warn().Err(err).Msg("negatively acknowledging a server log message")
	}
}

// Queue reports on the log stream.
type Queue struct {
	js nats.JetStreamContext
}

func NewQueue(js nats.JetStreamContext) *Queue { return &Queue{js: js} }

// Pending is the number of entries waiting in the stream. A stream that does
// not exist yet holds none.
func (q *Queue) Pending(ctx context.Context) (int64, error) {
	info, err := q.js.StreamInfo(StreamName, nats.Context(ctx))
	if errors.Is(err, nats.ErrStreamNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("reading stream %s: %w", StreamName, err)
	}
	return int64(info.State.Msgs), nil
}
