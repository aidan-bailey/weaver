package serverlog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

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
	defaultConsumerBatch   = 500
	defaultConsumerMaxWait = time.Second
	defaultMaxDeliver      = 5
	defaultRetryDelay      = time.Second
	maxRetryDelay          = 30 * time.Second
	// fetchRetryWait is how long Run waits after a failed subscribe or fetch.
	fetchRetryWait = 2 * time.Second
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
	limits StreamLimits
	logger zerolog.Logger

	mu      sync.Mutex // guards ensured, and is held while the stream is ensured
	ensured bool
}

func NewNATSSink(js nats.JetStreamContext, l StreamLimits, logger zerolog.Logger) *NATSSink {
	return &NATSSink{js: js, limits: l, logger: logger}
}

// Write publishes one message per entry and waits for the acks until ctx ends.
// It ensures the stream on first use and again after a failure. It encodes
// every entry before it returns and keeps neither entries nor their backing
// array, as LogSink requires.
func (s *NATSSink) Write(ctx context.Context, entries []model.ServerLogEntry) error {
	if len(entries) == 0 {
		return nil
	}
	if err := s.ensure(ctx); err != nil {
		return err
	}

	futures := make([]nats.PubAckFuture, 0, len(entries))
	for i := range entries {
		body, err := json.Marshal(&entries[i])
		if err != nil {
			// Normalize makes this unreachable; an entry that cannot be
			// encoded must not fail the batch it travels with, on every retry.
			s.logger.Error().Err(err).Str("entry_id", entries[i].ID.String()).Msg("server log entry cannot be encoded, skipping it")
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
	BatchSize  int           // default 500
	MaxWait    time.Duration // default 1s: how long a fetch waits for messages
	MaxDeliver int           // default 5: deliveries before an entry that will not write is dropped
	// RetryDelay is how long a refused entry waits before it is delivered
	// again, doubling with each delivery up to 30 s. Default 1s.
	RetryDelay time.Duration
	OnDrop     func(reason string, n int)
	Logger     zerolog.Logger
}

// Consumer reads the log stream and writes what it reads to a LogSink. It is
// the only writer to Postgres when NATS is configured.
type Consumer struct {
	js     nats.JetStreamContext
	sink   LogSink
	limits StreamLimits
	o      ConsumerOptions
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
	if o.RetryDelay <= 0 {
		o.RetryDelay = defaultRetryDelay
	}
	return &Consumer{js: js, sink: sink, limits: l, o: o}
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
		c.process(ctx, msgs)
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
	// The server delivers one more time than the consumer acts on, so a
	// message whose last delivery was cut short by a crash is delivered once
	// more and dropped by process rather than left in the stream for good.
	maxAckPending := 2 * c.o.BatchSize
	if maxAckPending < 1000 {
		maxAckPending = 1000
	}
	if _, err := c.js.UpdateConsumer(StreamName, &nats.ConsumerConfig{
		Durable:       ConsumerName,
		FilterSubject: Subject,
		AckPolicy:     nats.AckExplicitPolicy,
		MaxDeliver:    c.o.MaxDeliver + 1,
		MaxAckPending: maxAckPending,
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
	t := time.NewTimer(fetchRetryWait)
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

// process writes one fetched batch. A batch the sink refuses is retried entry
// by entry, so one entry that will not write does not hold up the rest.
// Messages are acknowledged after the write returns; a write that happens
// twice is harmless because the store ignores an ID it already holds.
func (c *Consumer) process(ctx context.Context, msgs []*nats.Msg) {
	entries := make([]model.ServerLogEntry, 0, len(msgs))
	live := make([]*nats.Msg, 0, len(msgs))
	for _, m := range msgs {
		if delivered(m) > c.o.MaxDeliver {
			c.terminate(m, "server log entry delivered too often, dropping it", errors.New("delivery limit reached"))
			continue
		}
		var e model.ServerLogEntry
		if err := json.Unmarshal(m.Data, &e); err != nil {
			c.terminate(m, "server log message does not decode, dropping it", err)
			continue
		}
		entries = append(entries, e)
		live = append(live, m)
	}
	if len(live) == 0 {
		return
	}

	err := c.sink.Write(ctx, entries)
	if err == nil {
		c.ackAll(live)
		return
	}
	if ctx.Err() != nil {
		return // shutting down: the messages come back after their ack wait
	}
	if len(live) == 1 {
		c.refused(live[0], err)
		return
	}
	c.o.Logger.Warn().Err(err).Int("entries", len(live)).Msg("server log batch refused, writing its entries one by one")
	for i, m := range live {
		one := entries[i : i+1]
		if err := c.sink.Write(ctx, one); err != nil {
			if ctx.Err() != nil {
				return
			}
			c.refused(m, err)
			continue
		}
		c.ack(m)
	}
}

func (c *Consumer) ackAll(msgs []*nats.Msg) {
	for _, m := range msgs {
		c.ack(m)
	}
}

func (c *Consumer) ack(m *nats.Msg) {
	if err := m.Ack(); err != nil {
		// The message is delivered again and written again, which is harmless.
		c.o.Logger.Warn().Err(err).Msg("acknowledging a server log message")
	}
}

// refused handles an entry the sink would not write: delivered again after a
// delay, or dropped once it has had its MaxDeliver deliveries.
func (c *Consumer) refused(m *nats.Msg, err error) {
	n := delivered(m)
	if n >= c.o.MaxDeliver {
		c.terminate(m, "server log entry cannot be written, dropping it", err)
		return
	}
	delay := c.o.RetryDelay
	for i := 1; i < n && delay < maxRetryDelay; i++ {
		delay *= 2
	}
	if delay > maxRetryDelay {
		delay = maxRetryDelay
	}
	if nakErr := m.NakWithDelay(delay); nakErr != nil {
		c.o.Logger.Warn().Err(nakErr).Msg("negatively acknowledging a server log message")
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
