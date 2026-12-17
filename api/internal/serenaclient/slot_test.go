package serenaclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

// callOverview asks for an overview of the shapes file, as the tests' one call.
func callOverview(c *Client, ctx context.Context, id uuid.UUID) error {
	_, err := c.Overview(ctx, id, shapesPath)
	return err
}

// answersWithin polls until a call on id succeeds, or fails the test.
func answersWithin(t *testing.T, c *Client, id uuid.UUID, d time.Duration) {
	t.Helper()
	var err error
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if err = callOverview(c, context.Background(), id); err == nil {
			return
		}
	}
	t.Fatalf("no call succeeded within %v; the last error: %v", d, err)
}

func TestClient_HoldGivesWarming(t *testing.T) {
	f := newFakeSupervisor(t)
	f.block = make(chan struct{})
	var unblock sync.Once
	lift := func() { unblock.Do(func() { close(f.block) }) }
	t.Cleanup(lift)
	c := New(Options{URL: f.URL, Token: fakeToken, Deadline: 200 * time.Millisecond})
	id := uuid.New()

	start := time.Now()
	errorIs(t, callOverview(c, context.Background(), id), ErrWarming)
	isTrue(t, time.Since(start) >= 150*time.Millisecond, "the first call waited for its deadline")

	start = time.Now()
	errorIs(t, callOverview(c, context.Background(), id), ErrWarming)
	isTrue(t, time.Since(start) < 150*time.Millisecond, "the second call was answered at once, not at its deadline")
	equal(t, 1, f.initializations(id))
	equal(t, 1, f.toolCallCount())
	// The held call's session stays open while Serena works on it: a DELETE sent
	// at the deadline would have reached the fake by now.
	time.Sleep(100 * time.Millisecond)
	equal(t, 0, f.deleteCount(id))

	lift()
	for deadline := time.Now().Add(2 * time.Second); f.deleteCount(id) == 0 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	equal(t, 1, f.deleteCount(id))
	answersWithin(t, c, id, 2*time.Second)
}

func TestClient_WaiterLearnsOfTheHold(t *testing.T) {
	f := newFakeSupervisor(t)
	f.block = make(chan struct{})
	t.Cleanup(func() { close(f.block) })
	c := New(Options{URL: f.URL, Token: fakeToken, Deadline: 2 * time.Second})
	id := uuid.New()

	// A's caller gives up at 200 ms; B's own deadline is 2 s.
	aCtx, cancelA := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancelA()
	aDone := make(chan error, 1)
	go func() { aDone <- callOverview(c, aCtx, id) }()
	time.Sleep(50 * time.Millisecond)

	start := time.Now()
	errorIs(t, callOverview(c, context.Background(), id), ErrWarming)
	isTrue(t, time.Since(start) < time.Second, "B learnt of the hold when A gave up, not at its own deadline")
	errorIs(t, <-aDone, ErrWarming)
}

func TestClient_WaitingBehindALiveCallIsBusy(t *testing.T) {
	f := newFakeSupervisor(t)
	f.block = make(chan struct{})
	c := New(Options{URL: f.URL, Token: fakeToken, Deadline: 5 * time.Second})
	id := uuid.New()

	aDone := make(chan error, 1)
	go func() { aDone <- callOverview(c, context.Background(), id) }()
	for end := time.Now().Add(2 * time.Second); f.toolCallCount() == 0 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	equal(t, 1, f.toolCallCount())

	bCtx, cancelB := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancelB()
	errorIs(t, callOverview(c, bCtx, id), ErrBusy)
	// B waited for the slot and sent nothing: A's session and tool call are the only ones.
	equal(t, 1, f.toolCallCount())
	equal(t, 1, f.initializations(id))

	close(f.block)
	noErr(t, <-aDone)
}

func TestClient_HoldBound(t *testing.T) {
	f := newFakeSupervisor(t)
	// The first tool call never answers, and nothing lifts it: only the bound
	// ends it. Later calls answer.
	f.hangFirst, f.firstEnded = true, make(chan struct{})
	c := New(Options{URL: f.URL, Token: fakeToken, Deadline: 100 * time.Millisecond, HoldBound: 300 * time.Millisecond})
	id := uuid.New()

	errorIs(t, callOverview(c, context.Background(), id), ErrWarming)
	errorIs(t, callOverview(c, context.Background(), id), ErrWarming)

	// The bound cancels the held call's request, which frees the slot.
	select {
	case <-f.firstEnded:
	case <-time.After(2 * time.Second):
		t.Fatal("the held call's request was never cancelled")
	}
	answersWithin(t, c, id, 2*time.Second)
}

func TestClient_HoldIsPerRepository(t *testing.T) {
	f := newFakeSupervisor(t)
	held, other := uuid.New(), uuid.New()
	hold := make(chan struct{})
	f.blockRepos = map[uuid.UUID]chan struct{}{held: hold}
	t.Cleanup(func() { close(hold) })
	c := New(Options{URL: f.URL, Token: fakeToken, Deadline: 300 * time.Millisecond})

	errorIs(t, callOverview(c, context.Background(), held), ErrWarming)
	start := time.Now()
	noErr(t, callOverview(c, context.Background(), other))
	isTrue(t, time.Since(start) < 250*time.Millisecond, "the other repository answered at once")
	errorIs(t, callOverview(c, context.Background(), held), ErrWarming)
}

func TestClient_RedirectKeepsTheToken(t *testing.T) {
	var sawToken atomic.Bool
	var reached atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		if r.Header.Get("Authorization") != "" {
			sawToken.Store(true)
		}
	}))
	t.Cleanup(elsewhere.Close)

	f := newFakeSupervisor(t)
	f.hook = func(w http.ResponseWriter, r *http.Request) bool {
		http.Redirect(w, r, elsewhere.URL+"/mcp", http.StatusTemporaryRedirect)
		return true
	}
	err := callOverview(newClientFor(f), context.Background(), uuid.New())
	errorIs(t, err, ErrUnavailable)
	isTrue(t, !sawToken.Load(), "the redirect target saw no token")
	equal(t, int32(0), reached.Load())
}
