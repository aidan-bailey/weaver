package workers

import (
	"context"
	"fmt"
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

// startTestNATS starts an in-process NATS server with JetStream enabled.
func startTestNATS(t *testing.T) (*server.Server, string) {
	t.Helper()
	opts := &server.Options{
		Host:      "127.0.0.1",
		Port:      -1, // random port
		JetStream: true,
		StoreDir:  t.TempDir(),
		NoLog:     true,
	}
	srv, err := server.NewServer(opts)
	if err != nil {
		t.Fatalf("creating nats server: %v", err)
	}
	srv.Start()
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("nats server not ready")
	}
	return srv, srv.ClientURL()
}

// testTask records the payload it ran with and then signals done. Signalling
// last means a test that has received from done can read payload: the send
// happens after the store, so the store is visible to the receiver.
type testTask struct {
	name    string
	payload atomic.Value
	done    chan struct{}
	err     error
}

func newTestTask(name string) *testTask {
	return &testTask{name: name, done: make(chan struct{}, 1)}
}

func (t *testTask) Name() string { return t.name }
func (t *testTask) Execute(_ context.Context, payload []byte) error {
	t.payload.Store(payload)
	select {
	case t.done <- struct{}{}:
	default: // a signal is already pending, e.g. from a redelivery
	}
	return t.err
}

// waitExecuted blocks until task has finished an execution, or fails the test.
func waitExecuted(t *testing.T, task *testTask) {
	t.Helper()
	select {
	case <-task.done:
	case <-time.After(3 * time.Second):
		t.Fatal("task was not executed within timeout")
	}
}

func TestDispatcher_RegisterAndProcess(t *testing.T) {
	srv, url := startTestNATS(t)
	defer srv.Shutdown()

	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatalf("connecting to nats: %v", err)
	}
	defer nc.Close()

	pool := NewPool(2)
	dispatcher, err := NewDispatcher(nc, pool, zerolog.Nop())
	if err != nil {
		t.Fatalf("creating dispatcher: %v", err)
	}

	task := newTestTask("test.echo")
	dispatcher.Register(task)

	if err := dispatcher.Start(context.Background()); err != nil {
		t.Fatalf("starting dispatcher: %v", err)
	}

	// Publish a message
	js, _ := nc.JetStream()
	_, err = js.Publish("weaver.test.echo", []byte("hello"))
	if err != nil {
		t.Fatalf("publishing message: %v", err)
	}

	// Wait for processing
	waitExecuted(t, task)

	got, ok := task.payload.Load().([]byte)
	if !ok {
		t.Fatalf("payload = %v, want []byte", task.payload.Load())
	}
	if string(got) != "hello" {
		t.Errorf("payload = %q, want %q", string(got), "hello")
	}

	dispatcher.Shutdown(context.Background())
}

func TestDispatcher_AckOnSuccess(t *testing.T) {
	srv, url := startTestNATS(t)
	defer srv.Shutdown()

	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatalf("connecting to nats: %v", err)
	}
	defer nc.Close()

	pool := NewPool(2)
	dispatcher, err := NewDispatcher(nc, pool, zerolog.Nop())
	if err != nil {
		t.Fatalf("creating dispatcher: %v", err)
	}

	task := newTestTask("test.ack")
	dispatcher.Register(task)

	if err := dispatcher.Start(context.Background()); err != nil {
		t.Fatalf("starting dispatcher: %v", err)
	}

	js, _ := nc.JetStream()
	_, err = js.Publish("weaver.test.ack", []byte("data"))
	if err != nil {
		t.Fatalf("publishing message: %v", err)
	}

	// Wait for processing
	waitExecuted(t, task)

	// Give time for ack to propagate
	time.Sleep(100 * time.Millisecond)

	// Check stream info — pending should be 0 after successful ack
	info, err := js.StreamInfo(streamName)
	if err != nil {
		t.Fatalf("getting stream info: %v", err)
	}
	// With WorkQueue policy, acked messages are removed from the stream
	if info.State.Msgs != 0 {
		t.Errorf("stream messages = %d, want 0 (message should be acked and removed)", info.State.Msgs)
	}

	dispatcher.Shutdown(context.Background())
}

func TestDispatcher_Shutdown(t *testing.T) {
	srv, url := startTestNATS(t)
	defer srv.Shutdown()

	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatalf("connecting to nats: %v", err)
	}
	defer nc.Close()

	pool := NewPool(2)
	dispatcher, err := NewDispatcher(nc, pool, zerolog.Nop())
	if err != nil {
		t.Fatalf("creating dispatcher: %v", err)
	}

	task := newTestTask("test.shutdown")
	dispatcher.Register(task)

	if err := dispatcher.Start(context.Background()); err != nil {
		t.Fatalf("starting dispatcher: %v", err)
	}

	// Shutdown should complete without hanging
	done := make(chan struct{})
	go func() {
		dispatcher.Shutdown(context.Background())
		close(done)
	}()

	select {
	case <-done:
		// Expected
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown timed out")
	}
}

// activityLog is an ActivityRecorder that keeps what it is given and tells a
// test as each entry arrives.
type activityLog struct {
	mu      sync.Mutex
	entries []model.ServerLogEntry
	arrived chan struct{}
}

func newActivityLog() *activityLog {
	return &activityLog{arrived: make(chan struct{}, 64)}
}

func (a *activityLog) Record(_ context.Context, e model.ServerLogEntry) {
	a.mu.Lock()
	a.entries = append(a.entries, e)
	a.mu.Unlock()
	select {
	case a.arrived <- struct{}{}:
	default:
	}
}

// waitFor blocks until n entries were recorded and returns a copy of them.
func (a *activityLog) waitFor(t *testing.T, n int) []model.ServerLogEntry {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		a.mu.Lock()
		got := append([]model.ServerLogEntry(nil), a.entries...)
		a.mu.Unlock()
		if len(got) >= n {
			return got
		}
		select {
		case <-a.arrived:
		case <-deadline:
			t.Fatalf("recorded %d entries within 10s, want %d", len(got), n)
		}
	}
}

// flakyTask fails its first run and succeeds afterwards.
type flakyTask struct {
	name string
	runs atomic.Int32
}

func (f *flakyTask) Name() string { return f.name }
func (f *flakyTask) Execute(_ context.Context, _ []byte) error {
	if f.runs.Add(1) == 1 {
		return model.NewKeyedError(model.ErrUnavailable, "mail_down", "smtp host mail.internal refused", nil)
	}
	return nil
}

// startRecordingDispatcher starts a dispatcher with rec for task and returns
// a publish function for the task's subject.
func startRecordingDispatcher(t *testing.T, task Task, rec ActivityRecorder) func(payload []byte) {
	t.Helper()
	srv, url := startTestNATS(t)
	t.Cleanup(srv.Shutdown)
	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatalf("connecting to nats: %v", err)
	}
	t.Cleanup(nc.Close)

	d, err := NewDispatcher(nc, NewPool(2), zerolog.Nop())
	if err != nil {
		t.Fatalf("creating dispatcher: %v", err)
	}
	if rec != nil {
		d.SetRecorder(rec)
	}
	d.Register(task)
	if err := d.Start(context.Background()); err != nil {
		t.Fatalf("starting dispatcher: %v", err)
	}
	t.Cleanup(func() { d.Shutdown(context.Background()) })

	js, _ := nc.JetStream()
	return func(payload []byte) {
		t.Helper()
		if _, err := js.Publish(subjectPrefix+task.Name(), payload); err != nil {
			t.Fatalf("publishing message: %v", err)
		}
	}
}

func TestDispatcher_RecordsEachDelivery(t *testing.T) {
	rec := newActivityLog()
	task := &flakyTask{name: "test.flaky"}
	publish := startRecordingDispatcher(t, task, rec)

	projectID, itemID := uuid.New(), uuid.New()
	publish([]byte(fmt.Sprintf(`{"project_id":%q,"work_item_id":%q,"title":"secret title"}`, projectID, itemID)))

	got := rec.waitFor(t, 2)
	if len(got) != 2 {
		t.Fatalf("recorded %d entries, want 2: %+v", len(got), got)
	}
	want := []struct {
		attempt  int
		outcome  string
		errorKey string
	}{
		{1, model.ServerLogOutcomeError, "mail_down"},
		{2, model.ServerLogOutcomeOK, ""},
	}
	for i, e := range got {
		w := want[i]
		if e.Name != "test.flaky" || e.Kind != model.ServerLogKindTask || e.Trigger != model.ServerLogTriggerEvent {
			t.Errorf("entry %d = name %q kind %q trigger %q, want test.flaky task event", i, e.Name, e.Kind, e.Trigger)
		}
		if e.ActorType != model.ServerLogActorSystem {
			t.Errorf("entry %d actor = %q, want system", i, e.ActorType)
		}
		if e.Attempt != w.attempt || e.Outcome != w.outcome || e.ErrorKey != w.errorKey {
			t.Errorf("entry %d = attempt %d outcome %q error_key %q, want %d %q %q",
				i, e.Attempt, e.Outcome, e.ErrorKey, w.attempt, w.outcome, w.errorKey)
		}
		if e.ProjectID == nil || *e.ProjectID != projectID || e.WorkItemID == nil || *e.WorkItemID != itemID {
			t.Errorf("entry %d ids = %v %v, want %v %v", i, e.ProjectID, e.WorkItemID, projectID, itemID)
		}
		if e.NamespaceID != nil || e.NamespaceSlug != "" {
			t.Errorf("entry %d carries a namespace: %v %q", i, e.NamespaceID, e.NamespaceSlug)
		}
		if e.DurationMS < 0 {
			t.Errorf("entry %d duration = %d, want >= 0", i, e.DurationMS)
		}
		if e.Metadata != nil || e.Path != "" {
			t.Errorf("entry %d carries payload-derived data: metadata %v path %q", i, e.Metadata, e.Path)
		}
	}
}

func TestDispatcher_PayloadWithoutIDs(t *testing.T) {
	rec := newActivityLog()
	task := newTestTask("test.array")
	publish := startRecordingDispatcher(t, task, rec)

	publish([]byte(`[1,2]`))

	got := rec.waitFor(t, 1)
	if len(got) != 1 {
		t.Fatalf("recorded %d entries, want 1", len(got))
	}
	if got[0].ProjectID != nil || got[0].WorkItemID != nil {
		t.Errorf("ids = %v %v, want none", got[0].ProjectID, got[0].WorkItemID)
	}
	if got[0].Outcome != model.ServerLogOutcomeOK {
		t.Errorf("outcome = %q, want ok", got[0].Outcome)
	}
}

// Without a recorder a failing task still runs and is nak'd: the message is
// delivered again and the second run succeeds.
func TestDispatcher_NoRecorderStillRuns(t *testing.T) {
	task := &flakyTask{name: "test.norecorder"}
	publish := startRecordingDispatcher(t, task, nil)

	publish([]byte(`{}`))

	deadline := time.Now().Add(10 * time.Second)
	for task.runs.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("task ran %d times within 10s, want 2 (the nak's redelivery)", task.runs.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
}
