package serverlog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"strconv"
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
	d.drops = append(d.drops, reason+":"+strconv.Itoa(n))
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

// An entry that cannot be encoded (Normalize makes one impossible, so the
// test calls Write directly) is skipped without failing the entry beside it,
// and counted as a publish failure.
func TestNATSSink_UnencodableEntryIsCountedAndSkipped(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	drops := &dropLog{}
	sink := NewNATSSink(js, testLimits, zerolog.Nop()).WithOnDrop(drops.onDrop)

	bad := natsEntry("bad")
	bad.Metadata = map[string]any{"ch": make(chan int)}
	good := natsEntry("good")
	if err := sink.Write(context.Background(), []model.ServerLogEntry{bad, good}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if d := drops.snapshot(); len(d) != 1 || d[0] != DropPublishFailed+":1" {
		t.Errorf("drops = %v, want [%s:1]", d, DropPublishFailed)
	}
	msg, err := js.GetLastMsg(StreamName, Subject)
	if err != nil {
		t.Fatalf("reading the stream: %v", err)
	}
	var stored model.ServerLogEntry
	if err := json.Unmarshal(msg.Data, &stored); err != nil {
		t.Fatalf("decoding the stored entry: %v", err)
	}
	if msg.Sequence != 1 || stored.ID != good.ID {
		t.Errorf("stream's last message is #%d %s, want #1, the good entry %s", msg.Sequence, stored.ID, good.ID)
	}

	// Without a drop hook the entry is skipped all the same.
	if err := NewNATSSink(js, testLimits, zerolog.Nop()).Write(context.Background(), []model.ServerLogEntry{bad}); err != nil {
		t.Errorf("Write of only an unencodable entry without a drop hook: %v", err)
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

// restartTestNATS starts a server on the port and store of one that was shut
// down, so a client that is reconnecting finds it.
func restartTestNATS(t *testing.T, port int, storeDir string) *server.Server {
	t.Helper()
	srv, err := server.NewServer(&server.Options{
		Host: "127.0.0.1", Port: port, JetStream: true, StoreDir: storeDir, NoLog: true,
	})
	if err != nil {
		t.Fatalf("restarting nats server: %v", err)
	}
	srv.Start()
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("restarted nats server not ready")
	}
	t.Cleanup(srv.Shutdown)
	return srv
}

// With NATS down the connection holds what is published in its reconnect
// buffer, which the event publisher shares: a log entry must not take that
// room, so Write refuses at once while the connection is down, publishing
// nothing, and the pipeline's retries and drop count handle it. When NATS is
// back the same sink writes again, with no restart.
func TestNATSSink_WriteRefusesWithoutPublishingWhileDisconnected(t *testing.T) {
	storeDir := t.TempDir()
	srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: storeDir, NoLog: true})
	if err != nil {
		t.Fatal(err)
	}
	srv.Start()
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats server not ready")
	}
	t.Cleanup(srv.Shutdown)

	port := srv.Addr().(*net.TCPAddr).Port
	nc, err := nats.Connect(srv.ClientURL(), nats.MaxReconnects(-1), nats.ReconnectWait(50*time.Millisecond))
	if err != nil {
		t.Fatalf("connecting to nats: %v", err)
	}
	t.Cleanup(nc.Close)
	js, err := nc.JetStream(nats.PublishAsyncTimeout(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	sink := NewNATSSink(js, testLimits, zerolog.Nop()).WithConnection(nc)

	if err := sink.Write(context.Background(), natsEntries(1)); err != nil {
		t.Fatalf("Write while connected: %v", err)
	}
	srv.Shutdown()
	srv.WaitForShutdown()
	eventually(t, "the connection to notice NATS is gone", func() bool { return !nc.IsConnected() })

	// A pipeline in front of the sink: two attempts, then counted as dropped.
	var dropped atomic.Int64
	p := NewPipeline(Options{Source: "api", Sink: sink, SinkDropReason: DropPublishFailed, WriteAttempts: 2,
		OnDrop: func(reason string, n int) {
			if reason == DropPublishFailed {
				dropped.Add(int64(n))
			}
		}})
	p.retryGap = 10 * time.Millisecond
	wait := startPipeline(p)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	err = sink.Write(ctx, natsEntries(50))
	if err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("Write while disconnected = %v, want a not connected error", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("Write took %s while disconnected, want it to refuse at once", took)
	}
	if n, err := nc.Buffered(); err != nil || n != 0 {
		t.Errorf("reconnect buffer holds %d bytes (err %v), want the log to have put none", n, err)
	}

	p.Record(context.Background(), natsEntry("while down"))
	eventually(t, "the entry to be counted as dropped", func() bool { return dropped.Load() == 1 })
	if n, _ := nc.Buffered(); n != 0 {
		t.Errorf("after the pipeline's retries the reconnect buffer holds %d bytes, want 0", n)
	}

	restartTestNATS(t, port, storeDir)
	eventually(t, "the connection to reconnect", nc.IsConnected)
	p.Record(context.Background(), natsEntry("after restart"))
	shutdown(t, p)
	wait()
	if dropped.Load() != 1 {
		t.Errorf("dropped = %d, want only the entry recorded while NATS was down", dropped.Load())
	}
	info, err := js.StreamInfo(StreamName)
	if err != nil {
		t.Fatalf("StreamInfo: %v", err)
	}
	// The first entry, written while connected, and the one after the restart.
	if info.State.Msgs != 2 {
		t.Errorf("stream holds %d messages, want 2", info.State.Msgs)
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

// holdsPoison reports whether batch holds an entry named "poison".
func holdsPoison(batch []model.ServerLogEntry) bool {
	for _, e := range batch {
		if e.Name == "poison" {
			return true
		}
	}
	return false
}

func TestConsumer_PoisonEntryDoesNotBlockBatch(t *testing.T) {
	t.Run("poison in the middle is dropped", func(t *testing.T) {
		_, url := startTestNATS(t)
		js := newTestJS(t, url)
		entries := natsEntries(5)
		entries[2].Name = "poison"
		if err := NewNATSSink(js, testLimits, zerolog.Nop()).Write(context.Background(), entries); err != nil {
			t.Fatalf("Write: %v", err)
		}

		got := &recordingSink{refuse: func(_ int, batch []model.ServerLogEntry) bool { return holdsPoison(batch) }}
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
	})

	// A pass that wrote entries proves the sink is up, so a poison entry last
	// in it, with no evidence against it yet, is sent back with its nak delay
	// and the consumer fetches again without waiting out an outage.
	t.Run("poison last does not wait out an outage", func(t *testing.T) {
		_, url := startTestNATS(t)
		js := newTestJS(t, url)
		entries := natsEntries(5)
		entries[4].Name = "poison"
		if err := NewNATSSink(js, testLimits, zerolog.Nop()).Write(context.Background(), entries); err != nil {
			t.Fatalf("Write: %v", err)
		}

		var calledAt []time.Time // guarded by got.mu, which Write holds while it calls refuse
		got := &recordingSink{}
		got.refuse = func(_ int, batch []model.ServerLogEntry) bool {
			calledAt = append(calledAt, time.Now())
			return holdsPoison(batch)
		}
		o := outageOptions(&dropLog{})
		o.outageWait = 30 * time.Second
		startConsumer(t, js, got, o)

		// The first pass is the batch of 5 and its 5 singles; the poison entry,
		// sent back with a 20 ms delay, is the next pass's first write.
		eventually(t, "the poison entry to be written again", func() bool { return got.callCount() >= 7 })
		got.mu.Lock()
		gap := calledAt[6].Sub(calledAt[5])
		got.mu.Unlock()
		if gap > time.Second {
			t.Errorf("the next pass came %s after a pass that wrote 4 entries, want well under the 30 s outage wait", gap)
		}
		if n := len(got.ids()); n != 4 {
			t.Errorf("sink holds %d entries, want the 4 good ones", n)
		}
	})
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

// passMsgs wraps entries as the messages a fetch returns, for tests that drive
// Consumer.process directly. Such a message has no reply subject, so its Ack,
// Nak and Term fail (and are logged); process's decisions do not depend on them.
func passMsgs(t *testing.T, entries ...model.ServerLogEntry) []*nats.Msg {
	t.Helper()
	msgs := make([]*nats.Msg, len(entries))
	for i, e := range entries {
		body, err := json.Marshal(e)
		if err != nil {
			t.Fatalf("encoding entry: %v", err)
		}
		msgs[i] = &nats.Msg{Subject: Subject, Data: body}
	}
	return msgs
}

func (c *Consumer) suspectCount(id uuid.UUID) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.suspects[id]
}

func TestConsumer_SuspectWrittenLaterLeavesTheSuspects(t *testing.T) {
	entries := natsEntries(3)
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
	c := NewConsumer(nil, got, testLimits, o)

	// The middle entry fails alone while the one after it is written.
	if outage := c.process(context.Background(), passMsgs(t, entries...)); outage {
		t.Error("a pass that wrote entries was reported as an outage")
	}
	if n := c.suspectCount(entries[1].ID); n != 1 {
		t.Fatalf("suspect count = %d, want 1", n)
	}
	if n := len(got.ids()); n != 2 {
		t.Fatalf("sink holds %d entries after pass 1, want the 2 good ones", n)
	}

	release.Store(true)
	c.process(context.Background(), passMsgs(t, entries[1]))
	if n := c.suspectCount(entries[1].ID); n != 0 {
		t.Errorf("suspect count after it was written = %d, want 0", n)
	}
	if n := len(got.ids()); n != 3 {
		t.Errorf("sink holds %d entries, want 3", n)
	}
	if d := drops.snapshot(); len(d) != 0 {
		t.Errorf("drops = %v, want none", d)
	}
}

func TestConsumer_SuspectInOutagePassIsNotCounted(t *testing.T) {
	poison := natsEntry("poison")
	fresh := natsEntries(2)
	var down atomic.Bool
	got := &recordingSink{refuse: func(_ int, batch []model.ServerLogEntry) bool {
		if down.Load() {
			return true
		}
		for _, e := range batch {
			if e.Name == "poison" {
				return true
			}
		}
		return false
	}}
	drops := &dropLog{}
	o := outageOptions(drops)
	o.MaxDeliver = 3
	c := NewConsumer(nil, got, testLimits, o)
	ctx := context.Background()

	// Pass 1: the poison entry fails alone and a later entry is written.
	good := natsEntry("good")
	c.process(ctx, passMsgs(t, poison, good))
	if n := c.suspectCount(poison.ID); n != 1 {
		t.Fatalf("suspect count after pass 1 = %d, want 1", n)
	}

	// Pass 2: an outage; the suspect is redelivered beside fresh entries.
	down.Store(true)
	if outage := c.process(ctx, passMsgs(t, poison, fresh[0], fresh[1])); !outage {
		t.Error("a pass that wrote nothing beside fresh entries was not reported as an outage")
	}
	if n := c.suspectCount(poison.ID); n != 1 {
		t.Errorf("suspect count after the outage pass = %d, want it unchanged at 1", n)
	}
	for _, e := range fresh {
		if n := c.suspectCount(e.ID); n != 0 {
			t.Errorf("a fresh entry became a suspect (%d) in an outage pass", n)
		}
	}
	if d := drops.snapshot(); len(d) != 0 {
		t.Fatalf("drops = %v after an outage pass, want none", d)
	}

	// The sink recovers: the fresh entries are written and, written after the
	// suspect, are the evidence its second failure needs.
	down.Store(false)
	c.process(ctx, passMsgs(t, poison, fresh[0], fresh[1]))
	if n := c.suspectCount(poison.ID); n != 2 {
		t.Errorf("suspect count after recovery = %d, want 2", n)
	}
	if n := len(got.ids()); n != 3 { // good, fresh[0], fresh[1]
		t.Errorf("sink holds %d entries, want 3", n)
	}
	if d := drops.snapshot(); len(d) != 0 {
		t.Errorf("drops = %v, want none before the third poison failure", d)
	}
	// Alone, still failing: the third failure earns the drop.
	c.process(ctx, passMsgs(t, poison))
	if d := drops.snapshot(); len(d) != 1 || d[0] != DropWriteFailed+":1" {
		t.Errorf("drops = %v, want [%s:1]", d, DropWriteFailed)
	}
}

func TestConsumer_OutageStartingMidPassDropsNothing(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	entries := natsEntries(5)
	if err := NewNATSSink(js, testLimits, zerolog.Nop()).Write(context.Background(), entries); err != nil {
		t.Fatalf("Write: %v", err)
	}

	// The batch is refused and the first two singles are written; then the
	// sink goes away until the test brings it back.
	var recovered atomic.Bool
	got := &recordingSink{refuse: func(call int, _ []model.ServerLogEntry) bool {
		switch call {
		case 1:
			return true
		case 2, 3:
			return false
		}
		return !recovered.Load()
	}}
	drops := &dropLog{}
	startConsumer(t, js, got, outageOptions(drops))

	// Every later pass is 1 batch of 3 and 3 singles: five passes is far more
	// than MaxDeliver (2) deliveries of each of the 3 entries.
	eventually(t, "the consumer to meet the outage in many passes", func() bool { return got.callCount() >= 3+5*4 })
	recovered.Store(true)

	eventually(t, "every entry to be written", func() bool { return len(got.ids()) >= 5 })
	eventually(t, "the stream to drain", pendingIs(NewQueue(js), 0))
	if d := drops.snapshot(); len(d) != 0 {
		t.Errorf("drops = %v, want none: the outage began partway through a pass", d)
	}
	want := idSet(entries)
	ids := got.ids()
	if len(ids) != 5 {
		t.Fatalf("sink holds %d entries, want 5", len(ids))
	}
	for _, id := range ids {
		if !want[id] {
			t.Errorf("unexpected or repeated ID %s", id)
		}
		delete(want, id)
	}
}

// hangSink records the IDs of every Write. While hang is set, a Write for
// which hangs returns true blocks until its context ends; otherwise it
// returns an error when refuse says so.
type hangSink struct {
	mu      sync.Mutex
	calls   [][]uuid.UUID
	written []uuid.UUID
	hang    atomic.Bool
	hangs   func(n int) bool // does a write of n entries hang
}

func (s *hangSink) Write(ctx context.Context, entries []model.ServerLogEntry) error {
	ids := make([]uuid.UUID, len(entries))
	for i, e := range entries {
		ids[i] = e.ID
	}
	s.mu.Lock()
	s.calls = append(s.calls, ids)
	s.mu.Unlock()
	if s.hang.Load() {
		if s.hangs(len(entries)) {
			<-ctx.Done()
			return ctx.Err()
		}
		return errors.New("sink refused the write")
	}
	s.mu.Lock()
	s.written = append(s.written, ids...)
	s.mu.Unlock()
	return nil
}

func (s *hangSink) snapshot() (calls [][]uuid.UUID, written []uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]uuid.UUID(nil), s.calls...), append([]uuid.UUID(nil), s.written...)
}

// checkNoSecondSingle fails the test when a pass went on after the write that
// hung: a call for a lone entry of the batch before it, followed by a call
// for another lone entry of that same batch.
func checkNoSecondSingle(t *testing.T, calls [][]uuid.UUID, singlesAllowed int) {
	t.Helper()
	for i, batch := range calls {
		if len(batch) < 2 {
			continue
		}
		in := make(map[uuid.UUID]bool, len(batch))
		for _, id := range batch {
			in[id] = true
		}
		singles := 0
		for _, next := range calls[i+1:] {
			if len(next) != 1 || !in[next[0]] {
				break
			}
			singles++
		}
		if singles > singlesAllowed {
			t.Errorf("after a hung write of %d entries the pass went on with %d single writes, want at most %d", len(batch), singles, singlesAllowed)
			return
		}
	}
}

// hungOptions time writes out after 50 ms. The outage wait outlasts the nak
// delays of the first few deliveries, so a pass's messages come back together
// in one fetch, as one batch, rather than trickling in a few at a time.
func hungOptions(drops *dropLog) ConsumerOptions {
	o := outageOptions(drops)
	o.WriteTimeout = 50 * time.Millisecond
	o.outageWait = 300 * time.Millisecond
	return o
}

func TestConsumer_HungSinkEndsThePass(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	entries := natsEntries(5)
	if err := NewNATSSink(js, testLimits, zerolog.Nop()).Write(context.Background(), entries); err != nil {
		t.Fatalf("Write: %v", err)
	}

	// Every write hangs: a timed-out batch skips the singles.
	sink := &hangSink{hangs: func(int) bool { return true }}
	sink.hang.Store(true)
	drops := &dropLog{}
	startConsumer(t, js, sink, hungOptions(drops))

	eventually(t, "the consumer to meet the hung sink in several passes", func() bool {
		calls, _ := sink.snapshot()
		return len(calls) >= 4
	})
	hungCalls, _ := sink.snapshot()
	sink.hang.Store(false)
	eventually(t, "every entry to be written", func() bool { _, w := sink.snapshot(); return len(w) >= 5 })
	eventually(t, "the stream to drain", pendingIs(NewQueue(js), 0))

	_, written := sink.snapshot()
	checkNoSecondSingle(t, hungCalls, 0)
	if len(written) != 5 {
		t.Errorf("sink holds %d entries, want 5", len(written))
	}
	if d := drops.snapshot(); len(d) != 0 {
		t.Errorf("drops = %v, want none: a timed-out write is an outage", d)
	}
}

func TestConsumer_HungSingleEndsThePass(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	entries := natsEntries(5)
	if err := NewNATSSink(js, testLimits, zerolog.Nop()).Write(context.Background(), entries); err != nil {
		t.Fatalf("Write: %v", err)
	}

	// A batch is refused at once and the first single then hangs.
	sink := &hangSink{hangs: func(n int) bool { return n == 1 }}
	sink.hang.Store(true)
	drops := &dropLog{}
	startConsumer(t, js, sink, hungOptions(drops))

	eventually(t, "the consumer to meet the hung sink in several passes", func() bool {
		calls, _ := sink.snapshot()
		return len(calls) >= 6
	})
	hungCalls, _ := sink.snapshot()
	sink.hang.Store(false)
	eventually(t, "every entry to be written", func() bool { _, w := sink.snapshot(); return len(w) >= 5 })
	eventually(t, "the stream to drain", pendingIs(NewQueue(js), 0))

	_, written := sink.snapshot()
	checkNoSecondSingle(t, hungCalls, 1)
	if len(written) != 5 {
		t.Errorf("sink holds %d entries, want 5", len(written))
	}
	if d := drops.snapshot(); len(d) != 0 {
		t.Errorf("drops = %v, want none: a timed-out write is an outage", d)
	}
}

// A run context that ends while a write is in flight ends the pass at once:
// nothing is dropped or suspected, no write follows, and the messages stay in
// the stream to come back after their ack wait.
func TestConsumer_RunContextEndingMidPassDropsNothing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		hangs func(n int) bool
		calls int // the write that hangs is this pass's last
	}{
		{"during the batch write", func(int) bool { return true }, 1},
		{"during a single write", func(n int) bool { return n == 1 }, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, url := startTestNATS(t)
			js := newTestJS(t, url)
			if err := NewNATSSink(js, testLimits, zerolog.Nop()).Write(context.Background(), natsEntries(3)); err != nil {
				t.Fatalf("Write: %v", err)
			}

			sink := &hangSink{hangs: tc.hangs}
			sink.hang.Store(true)
			drops := &dropLog{}
			o := outageOptions(drops)
			o.WriteTimeout = time.Minute // only the run context ends the hung write
			c := NewConsumer(js, sink, testLimits, o)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				c.Run(ctx)
			}()

			eventually(t, "the write to hang", func() bool { calls, _ := sink.snapshot(); return len(calls) >= tc.calls })
			cancel()
			select {
			case <-done:
			case <-time.After(waitFor):
				t.Fatal("Run did not return after its context ended mid-pass")
			}

			if calls, _ := sink.snapshot(); len(calls) != tc.calls {
				t.Errorf("sink saw %d writes, want %d: the pass went on after its context ended", len(calls), tc.calls)
			}
			if d := drops.snapshot(); len(d) != 0 {
				t.Errorf("drops = %v, want none", d)
			}
			c.mu.Lock()
			suspects := len(c.suspects)
			c.mu.Unlock()
			if suspects != 0 {
				t.Errorf("%d entries became suspects, want none", suspects)
			}
			if n, err := NewQueue(js).Pending(context.Background()); err != nil || n != 3 {
				t.Errorf("stream holds %d entries (err %v), want the 3 unacknowledged ones", n, err)
			}
		})
	}
}

// A consumer that has met maxSuspects poison entries forgets them all rather
// than grow, and keeps counting the one in hand.
func TestConsumer_SuspectsResetAtTheirCap(t *testing.T) {
	_, url := startTestNATS(t)
	js := newTestJS(t, url)
	poison := natsEntry("poison")
	if err := NewNATSSink(js, testLimits, zerolog.Nop()).Write(context.Background(), []model.ServerLogEntry{poison}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	c := NewConsumer(js, &recordingSink{}, testLimits, ConsumerOptions{MaxWait: 5 * time.Second})
	sub, cancel, err := c.subscribe(context.Background())
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer func() {
		_ = sub.Unsubscribe()
		cancel()
	}()
	msgs, err := c.fetch(context.Background(), sub)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("fetch = %d messages, %v; want the 1 published", len(msgs), err)
	}

	c.mu.Lock()
	for len(c.suspects) < maxSuspects {
		c.suspects[uuid.New()] = 1
	}
	c.mu.Unlock()
	c.poisonFailure(msgs[0], poison.ID, errors.New("sink refused the write"))

	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.suspects) != 1 || c.suspects[poison.ID] != 1 {
		t.Errorf("suspects hold %d entries (%d for the poison entry), want only the poison entry at 1", len(c.suspects), c.suspects[poison.ID])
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

// A refused batch's pass can take the batch's write timeout and then a
// single's: a message the server redelivers within that time would be written
// twice and its poison count raised twice in one pass.
func TestConsumer_AckWaitOutlastsAPass(t *testing.T) {
	for _, tc := range []struct {
		name         string
		writeTimeout time.Duration
		want         time.Duration
	}{
		// Over half the server's default 30 s ack wait: three write timeouts.
		{"long write timeout", 20 * time.Second, 60 * time.Second},
		// A short write timeout keeps the 30 s floor, so a loaded host's
		// fetch-to-ack gap does not redeliver what a pass is still writing.
		{"short write timeout", 50 * time.Millisecond, 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, url := startTestNATS(t)
			js := newTestJS(t, url)
			startConsumer(t, js, &recordingSink{}, ConsumerOptions{MaxWait: 100 * time.Millisecond, WriteTimeout: tc.writeTimeout})

			var info *nats.ConsumerInfo
			eventually(t, "the consumer to be created", func() bool {
				var err error
				info, err = js.ConsumerInfo(StreamName, ConsumerName)
				return err == nil
			})
			if info.Config.AckWait != tc.want {
				t.Errorf("ack wait = %s, want %s (the larger of three write timeouts and 30 s)", info.Config.AckWait, tc.want)
			}
		})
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
