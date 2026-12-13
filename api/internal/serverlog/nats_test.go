package serverlog

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

// startTestNATS starts an in-process NATS server with JetStream enabled, its
// store under the test's temp dir.
func startTestNATS(t *testing.T) (*server.Server, string) {
	t.Helper()
	srv, err := server.NewServer(&server.Options{
		Host:      "127.0.0.1",
		Port:      -1, // random port
		JetStream: true,
		StoreDir:  t.TempDir(),
		NoLog:     true,
	})
	if err != nil {
		t.Fatalf("creating nats server: %v", err)
	}
	srv.Start()
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats server not ready")
	}
	t.Cleanup(srv.Shutdown)
	return srv, srv.ClientURL()
}

// newTestJS connects to url and returns its JetStream context.
func newTestJS(t *testing.T, url string, opts ...nats.Option) nats.JetStreamContext {
	t.Helper()
	nc, err := nats.Connect(url, opts...)
	if err != nil {
		t.Fatalf("connecting to nats: %v", err)
	}
	t.Cleanup(nc.Close)
	js, err := nc.JetStream()
	if err != nil {
		t.Fatalf("jetstream context: %v", err)
	}
	return js
}

var testLimits = StreamLimits{MaxBytes: 16 << 20, MaxAge: 24 * time.Hour}

func natsEntry(name string) model.ServerLogEntry {
	return model.ServerLogEntry{
		ID:        uuid.Must(uuid.NewV7()),
		Time:      time.Now().UTC(),
		Kind:      model.ServerLogKindAPI,
		Source:    model.ServerLogSourceAPI,
		Name:      name,
		Outcome:   model.ServerLogOutcomeOK,
		ActorType: model.ServerLogActorSystem,
	}
}

func natsEntries(n int) []model.ServerLogEntry {
	out := make([]model.ServerLogEntry, n)
	for i := range out {
		out[i] = natsEntry("entry")
	}
	return out
}

// recordingSink is the consumer's sink in tests. refuse decides, per Write,
// whether to fail it; every entry of a Write that succeeds is recorded.
type recordingSink struct {
	mu      sync.Mutex
	written []model.ServerLogEntry
	calls   int
	refuse  func(call int, entries []model.ServerLogEntry) bool
}

func (s *recordingSink) Write(_ context.Context, entries []model.ServerLogEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.refuse != nil && s.refuse(s.calls, entries) {
		return errors.New("sink refused the write")
	}
	s.written = append(s.written, entries...)
	return nil
}

func (s *recordingSink) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *recordingSink) ids() []uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]uuid.UUID, len(s.written))
	for i, e := range s.written {
		out[i] = e.ID
	}
	return out
}

func idSet(entries []model.ServerLogEntry) map[uuid.UUID]bool {
	out := make(map[uuid.UUID]bool, len(entries))
	for _, e := range entries {
		out[e.ID] = true
	}
	return out
}

// dropLog records OnDrop calls.
type dropLog struct {
	mu    sync.Mutex
	drops []string // "reason:n"
}

func (d *dropLog) onDrop(reason string, n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.drops = append(d.drops, reason+":"+string(rune('0'+n)))
}

func (d *dropLog) snapshot() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.drops...)
}

// syncBuffer is a log destination safe for the consumer's goroutine and the
// test to share.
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

// startConsumer runs a consumer and returns a stop that cancels it and waits
// for Run to return. The test's cleanup calls stop too.
func startConsumer(t *testing.T, js nats.JetStreamContext, sink LogSink, o ConsumerOptions) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	c := NewConsumer(js, sink, testLimits, o)
	go func() {
		defer close(done)
		c.Run(ctx)
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(waitFor):
				t.Error("Consumer.Run did not return after its context ended")
			}
		})
	}
	t.Cleanup(stop)
	return stop
}

// eventually polls cond until it holds or waitFor passes.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitFor)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func pendingIs(q *Queue, want int64) func() bool {
	return func() bool {
		n, err := q.Pending(context.Background())
		return err == nil && n == want
	}
}

func TestNATSSink_WriteThenConsumerWritesToSink(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	entries := natsEntries(20)
	sink := NewNATSSink(js, testLimits, zerolog.Nop())
	if err := sink.Write(context.Background(), entries); err != nil {
		t.Fatalf("Write: %v", err)
	}

	got := &recordingSink{}
	startConsumer(t, js, got, ConsumerOptions{MaxWait: 100 * time.Millisecond})

	want := idSet(entries)
	eventually(t, "the consumer's sink to hold all 20 entries", func() bool { return len(got.ids()) >= len(want) })
	if ids := got.ids(); len(ids) != len(want) {
		t.Fatalf("sink holds %d entries, want %d", len(ids), len(want))
	}
	for _, id := range got.ids() {
		if !want[id] {
			t.Errorf("sink holds an entry that was never published: %s", id)
		}
		delete(want, id)
	}
	if len(want) != 0 {
		t.Errorf("entries missing from the sink: %v", want)
	}
	eventually(t, "the stream to drain", pendingIs(NewQueue(js), 0))
}

func TestNATSSink_EncodesEntryBeforeWriteReturns(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	sink := NewNATSSink(js, testLimits, zerolog.Nop())

	entries := []model.ServerLogEntry{natsEntry("first")}
	id := entries[0].ID
	if err := sink.Write(context.Background(), entries); err != nil {
		t.Fatalf("Write: %v", err)
	}
	// The pipeline reuses the batch's array once Write returns.
	entries[0] = natsEntry("overwritten")

	got := &recordingSink{}
	startConsumer(t, js, got, ConsumerOptions{MaxWait: 100 * time.Millisecond})
	eventually(t, "the entry to arrive", func() bool { return len(got.ids()) == 1 })
	got.mu.Lock()
	defer got.mu.Unlock()
	if got.written[0].ID != id || got.written[0].Name != "first" {
		t.Errorf("consumer got %s %q, want the original entry %s %q", got.written[0].ID, got.written[0].Name, id, "first")
	}
}

func TestNATSSink_EnsuresStreamOnFirstWrite(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	if _, err := js.StreamInfo(StreamName); err == nil {
		t.Fatal("the stream exists before any Write")
	}

	sink := NewNATSSink(js, testLimits, zerolog.Nop())
	if err := sink.Write(context.Background(), natsEntries(1)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	info, err := js.StreamInfo(StreamName)
	if err != nil {
		t.Fatalf("StreamInfo after Write: %v", err)
	}
	if info.Config.Retention != nats.WorkQueuePolicy || info.Config.Storage != nats.FileStorage ||
		info.Config.Discard != nats.DiscardOld || info.Config.MaxBytes != testLimits.MaxBytes ||
		info.Config.MaxAge != testLimits.MaxAge {
		t.Errorf("stream config = %+v, want file storage, work-queue retention, discard old and the limits", info.Config)
	}
	if len(info.Config.Subjects) != 1 || info.Config.Subjects[0] != Subject {
		t.Errorf("stream subjects = %v, want [%s]", info.Config.Subjects, Subject)
	}
}

func TestNATSSink_RecreatesStreamDeletedUnderIt(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	sink := NewNATSSink(js, testLimits, zerolog.Nop())
	if err := sink.Write(context.Background(), natsEntries(1)); err != nil {
		t.Fatalf("first Write: %v", err)
	}
	if err := js.DeleteStream(StreamName); err != nil {
		t.Fatalf("deleting the stream: %v", err)
	}

	// The write that finds the stream gone fails; the pipeline's retry
	// succeeds because the sink ensured the stream again after the failure.
	if err := sink.Write(context.Background(), natsEntries(1)); err == nil {
		t.Fatal("Write into a deleted stream succeeded")
	}
	if err := sink.Write(context.Background(), natsEntries(1)); err != nil {
		t.Fatalf("Write after the failure: %v", err)
	}
	if _, err := js.StreamInfo(StreamName); err != nil {
		t.Errorf("the stream was not recreated: %v", err)
	}
}

func TestNATSSink_WriteFailsWhenServerIsDown(t *testing.T) {
	srv, url := startTestNATS(t)
	js := newTestJS(t, url)
	sink := NewNATSSink(js, testLimits, zerolog.Nop())
	if err := sink.Write(context.Background(), natsEntries(1)); err != nil {
		t.Fatalf("Write while the server is up: %v", err)
	}
	srv.Shutdown()
	srv.WaitForShutdown()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start := time.Now()
	if err := sink.Write(ctx, natsEntries(3)); err == nil {
		t.Fatal("Write with the server down returned nil")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("Write took %s with a 1s context", took)
	}
}

func TestEnsureStream_DoesNotOverlapWeaverStream(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	// The stream the dispatcher creates (api/internal/workers/dispatcher.go).
	if _, err := js.AddStream(&nats.StreamConfig{
		Name:      "WEAVER",
		Subjects:  []string{"weaver.>"},
		Retention: nats.WorkQueuePolicy,
	}); err != nil {
		t.Fatalf("creating the WEAVER stream: %v", err)
	}
	if err := EnsureStream(js, testLimits); err != nil {
		t.Fatalf("EnsureStream beside the WEAVER stream: %v", err)
	}
}

func TestEnsureStream_UpdatesLimitsOfExistingStream(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	if err := EnsureStream(js, testLimits); err != nil {
		t.Fatalf("EnsureStream: %v", err)
	}
	bigger := StreamLimits{MaxBytes: 64 << 20, MaxAge: 48 * time.Hour}
	if err := EnsureStream(js, bigger); err != nil {
		t.Fatalf("EnsureStream with new limits: %v", err)
	}
	info, err := js.StreamInfo(StreamName)
	if err != nil {
		t.Fatalf("StreamInfo: %v", err)
	}
	if info.Config.MaxBytes != bigger.MaxBytes || info.Config.MaxAge != bigger.MaxAge {
		t.Errorf("limits = %d bytes, %s; want %d bytes, %s", info.Config.MaxBytes, info.Config.MaxAge, bigger.MaxBytes, bigger.MaxAge)
	}
}

func TestConsumer_RedeliveryWritesOnce(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	entries := natsEntries(3)
	if err := NewNATSSink(js, testLimits, zerolog.Nop()).Write(context.Background(), entries); err != nil {
		t.Fatalf("Write: %v", err)
	}

	// The first four Writes fail: the batch of 3 and then each of the 3 on its
	// own, so every message is negatively acknowledged and delivered again.
	got := &recordingSink{refuse: func(call int, _ []model.ServerLogEntry) bool { return call <= 4 }}
	startConsumer(t, js, got, ConsumerOptions{MaxWait: 100 * time.Millisecond, RetryDelay: 20 * time.Millisecond})

	eventually(t, "the redelivered entries to be written", func() bool { return len(got.ids()) >= 3 })
	eventually(t, "the stream to drain", pendingIs(NewQueue(js), 0))

	ids := got.ids()
	if len(ids) != 3 {
		t.Fatalf("sink holds %d writes, want 3", len(ids))
	}
	want := idSet(entries)
	for _, id := range ids {
		if !want[id] {
			t.Errorf("unexpected or repeated ID %s", id)
		}
		delete(want, id)
	}
	if n := got.callCount(); n <= 4 {
		t.Errorf("sink saw %d Writes, want more than the 4 refused", n)
	}
}

func TestConsumer_PoisonEntryDoesNotBlockBatch(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	entries := natsEntries(5)
	entries[2].Name = "poison"
	if err := NewNATSSink(js, testLimits, zerolog.Nop()).Write(context.Background(), entries); err != nil {
		t.Fatalf("Write: %v", err)
	}

	got := &recordingSink{refuse: func(_ int, batch []model.ServerLogEntry) bool {
		for _, e := range batch {
			if e.Name == "poison" {
				return true
			}
		}
		return false
	}}
	drops := &dropLog{}
	startConsumer(t, js, got, ConsumerOptions{
		MaxWait:    100 * time.Millisecond,
		MaxDeliver: 2,
		RetryDelay: 20 * time.Millisecond,
		OnDrop:     drops.onDrop,
	})

	eventually(t, "the poison entry to be dropped", func() bool { return len(drops.snapshot()) >= 1 })
	eventually(t, "the stream to drain", pendingIs(NewQueue(js), 0))

	if d := drops.snapshot(); len(d) != 1 || d[0] != DropWriteFailed+":1" {
		t.Errorf("drops = %v, want [%s:1]", d, DropWriteFailed)
	}
	want := idSet(append(append([]model.ServerLogEntry(nil), entries[:2]...), entries[3:]...))
	ids := got.ids()
	if len(ids) != 4 {
		t.Fatalf("sink holds %d entries, want the 4 good ones", len(ids))
	}
	for _, id := range ids {
		if !want[id] {
			t.Errorf("sink holds %s, which is not one of the 4 good entries (or twice)", id)
		}
		delete(want, id)
	}
}

// outageOptions make a consumer retry fast: MaxDeliver 2 is what the old
// delivery-count rule would have dropped an entry at after two refusals.
func outageOptions(drops *dropLog) ConsumerOptions {
	return ConsumerOptions{
		MaxWait:    100 * time.Millisecond,
		MaxDeliver: 2,
		RetryDelay: 20 * time.Millisecond,
		outageWait: 20 * time.Millisecond,
		OnDrop:     drops.onDrop,
	}
}

// downSink refuses every Write while down is set.
func downSink(down *atomic.Bool) *recordingSink {
	return &recordingSink{refuse: func(int, []model.ServerLogEntry) bool { return down.Load() }}
}

func TestConsumer_OutageDropsNothing(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	entries := natsEntries(3)
	if err := NewNATSSink(js, testLimits, zerolog.Nop()).Write(context.Background(), entries); err != nil {
		t.Fatalf("Write: %v", err)
	}

	var down atomic.Bool
	down.Store(true)
	got := downSink(&down)
	drops := &dropLog{}
	startConsumer(t, js, got, outageOptions(drops))

	// Each pass makes 4 Writes (the batch, then each entry): 5 passes are
	// well over MaxDeliver deliveries of every entry.
	eventually(t, "the consumer to meet the outage in many passes", func() bool { return got.callCount() >= 20 })
	down.Store(false)

	eventually(t, "every entry to be written once the sink recovers", func() bool { return len(got.ids()) >= 3 })
	eventually(t, "the stream to drain", pendingIs(NewQueue(js), 0))
	if d := drops.snapshot(); len(d) != 0 {
		t.Errorf("drops = %v, want none: an outage is not poison", d)
	}
	want := idSet(entries)
	ids := got.ids()
	if len(ids) != 3 {
		t.Fatalf("sink holds %d entries, want 3", len(ids))
	}
	for _, id := range ids {
		if !want[id] {
			t.Errorf("unexpected or repeated ID %s", id)
		}
		delete(want, id)
	}
}

func TestConsumer_OutageBatchOfOneIsNotPoison(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	entries := natsEntries(1)
	if err := NewNATSSink(js, testLimits, zerolog.Nop()).Write(context.Background(), entries); err != nil {
		t.Fatalf("Write: %v", err)
	}

	var down atomic.Bool
	down.Store(true)
	got := downSink(&down)
	drops := &dropLog{}
	startConsumer(t, js, got, outageOptions(drops))

	eventually(t, "the consumer to meet the outage in several passes", func() bool { return got.callCount() >= 5 })
	down.Store(false)

	eventually(t, "the entry to be written", func() bool { return len(got.ids()) == 1 })
	eventually(t, "the stream to drain", pendingIs(NewQueue(js), 0))
	if got.ids()[0] != entries[0].ID {
		t.Errorf("sink got %s, want %s", got.ids()[0], entries[0].ID)
	}
	if d := drops.snapshot(); len(d) != 0 {
		t.Errorf("drops = %v, want none", d)
	}
}

func TestConsumer_SuspectWrittenLaterLeavesTheSuspects(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	entries := natsEntries(3)
	if err := NewNATSSink(js, testLimits, zerolog.Nop()).Write(context.Background(), entries); err != nil {
		t.Fatalf("Write: %v", err)
	}

	// The middle entry is refused until released: it fails alone in a pass
	// where the others are written, so it becomes a suspect with one failure.
	var release atomic.Bool
	got := &recordingSink{refuse: func(_ int, batch []model.ServerLogEntry) bool {
		for _, e := range batch {
			if e.ID == entries[1].ID && !release.Load() {
				return true
			}
		}
		return false
	}}
	drops := &dropLog{}
	o := outageOptions(drops)
	o.MaxDeliver = 3
	c := NewConsumer(js, got, testLimits, o)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); c.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	eventually(t, "the refused entry to become a suspect", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.suspects[entries[1].ID] >= 1
	})
	release.Store(true)
	eventually(t, "the suspect to be written", func() bool { return len(got.ids()) == 3 })
	eventually(t, "the suspect to leave the map", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.suspects) == 0
	})
	if d := drops.snapshot(); len(d) != 0 {
		t.Errorf("drops = %v, want none", d)
	}
}

func TestConsumer_UndecodableMessageIsTerminated(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	if err := EnsureStream(js, testLimits); err != nil {
		t.Fatalf("EnsureStream: %v", err)
	}
	if _, err := js.Publish(Subject, []byte("{")); err != nil {
		t.Fatalf("publishing garbage: %v", err)
	}

	got := &recordingSink{}
	drops := &dropLog{}
	startConsumer(t, js, got, ConsumerOptions{MaxWait: 100 * time.Millisecond, OnDrop: drops.onDrop})

	eventually(t, "the undecodable message to be dropped", func() bool { return len(drops.snapshot()) >= 1 })
	eventually(t, "the stream to drain", pendingIs(NewQueue(js), 0))
	if d := drops.snapshot(); len(d) != 1 || d[0] != DropWriteFailed+":1" {
		t.Errorf("drops = %v, want [%s:1]", d, DropWriteFailed)
	}

	next := natsEntry("after")
	if err := NewNATSSink(js, testLimits, zerolog.Nop()).Write(context.Background(), []model.ServerLogEntry{next}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	eventually(t, "the next good entry to arrive", func() bool { return len(got.ids()) == 1 })
	if got.ids()[0] != next.ID {
		t.Errorf("sink got %s, want %s", got.ids()[0], next.ID)
	}
	if d := drops.snapshot(); len(d) != 1 {
		t.Errorf("drops = %v, want only the undecodable message", d)
	}
}

func TestConsumer_RunReturnsPromptlyWhileWaitingInFetch(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	// A fetch that would last 30 s: only the context can end it.
	stop := startConsumer(t, js, &recordingSink{}, ConsumerOptions{MaxWait: 30 * time.Second})
	eventually(t, "the consumer to wait for messages", func() bool {
		info, err := js.ConsumerInfo(StreamName, ConsumerName)
		return err == nil && info.NumWaiting >= 1
	})

	start := time.Now()
	stop()
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("Run took %s to return after its context ended", took)
	}
}

func TestConsumer_RunReturnsPromptlyWhileWaitingAfterFailedFetch(t *testing.T) {
	srv, url := startTestNATS(t)
	// A closed connection makes every fetch and subscribe fail at once.
	js := newTestJS(t, url, nats.NoReconnect())
	logs := &syncBuffer{}
	stop := startConsumer(t, js, &recordingSink{}, ConsumerOptions{
		MaxWait: 50 * time.Millisecond,
		Logger:  zerolog.New(logs),
	})
	eventually(t, "the consumer to subscribe", func() bool {
		_, err := js.ConsumerInfo(StreamName, ConsumerName)
		return err == nil
	})

	srv.Shutdown()
	srv.WaitForShutdown()
	eventually(t, "the consumer to log a failure and enter its wait", func() bool {
		return strings.Contains(logs.String(), "retrying")
	})

	start := time.Now()
	stop()
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Errorf("Run took %s to return from its 2s wait", took)
	}
}

func TestQueue_PendingCountsUnconsumedEntries(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	q := NewQueue(js)
	if n, err := q.Pending(context.Background()); err != nil || n != 0 {
		t.Fatalf("Pending before the stream exists = %d, %v; want 0, nil", n, err)
	}
	if err := NewNATSSink(js, testLimits, zerolog.Nop()).Write(context.Background(), natsEntries(7)); err != nil {
		t.Fatalf("Write: %v", err)
	}
	n, err := q.Pending(context.Background())
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if n != 7 {
		t.Errorf("Pending = %d, want 7", n)
	}
}
