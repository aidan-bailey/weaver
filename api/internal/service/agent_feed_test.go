package service

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// feedWait bounds every wait of the feed tests.
const feedWait = 2 * time.Second

// --- fakes ---

// feedStreamer is a LoomStreamer the test drives: each Stream call records
// itself, then hands the events the test sends to onEvent, acknowledging each
// once onEvent returns, until the test sends a result or ctx ends.
type feedStreamer struct {
	mu      sync.Mutex
	starts  []time.Time
	returns []time.Time
	ctxs    []context.Context

	// immediate, when set, replaces the driven call: Stream runs it and
	// returns what it returns, without signalling opened.
	immediate func(onEvent func(loom.StreamEvent)) error

	opened  chan struct{}
	events  chan loom.StreamEvent
	acks    chan struct{}
	results chan error
}

func newFeedStreamer() *feedStreamer {
	return &feedStreamer{opened: make(chan struct{}, 100), events: make(chan loom.StreamEvent), acks: make(chan struct{}), results: make(chan error)}
}

func (f *feedStreamer) Stream(ctx context.Context, onEvent func(loom.StreamEvent)) error {
	f.mu.Lock()
	f.starts = append(f.starts, time.Now())
	f.ctxs = append(f.ctxs, ctx)
	immediate := f.immediate
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.returns = append(f.returns, time.Now())
		f.mu.Unlock()
	}()
	if immediate != nil {
		return immediate(onEvent)
	}
	f.opened <- struct{}{}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev := <-f.events:
			onEvent(ev)
			select {
			case f.acks <- struct{}{}:
			case <-ctx.Done():
				return ctx.Err()
			}
		case err := <-f.results:
			return err
		}
	}
}

func (f *feedStreamer) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.starts)
}

// waitOpen waits for the next Stream call.
func (f *feedStreamer) waitOpen(t *testing.T) {
	t.Helper()
	select {
	case <-f.opened:
	case <-time.After(feedWait):
		t.Fatal("the feed never opened loom's stream")
	}
}

// send hands ev to the open stream and waits until onEvent has handled it.
func (f *feedStreamer) send(t *testing.T, ev loom.StreamEvent) {
	t.Helper()
	select {
	case f.events <- ev:
	case <-time.After(feedWait):
		t.Fatalf("no open stream took the %s event", ev.Kind)
	}
	select {
	case <-f.acks:
	case <-time.After(feedWait):
		t.Fatalf("the %s event was never handled", ev.Kind)
	}
}

// end makes the open Stream call return err.
func (f *feedStreamer) end(t *testing.T, err error) {
	t.Helper()
	select {
	case f.results <- err:
	case <-time.After(feedWait):
		t.Fatal("no open stream to end")
	}
}

// feedSessions guards the package's fake repository for the feed's goroutine
// and records what the feed asks of it.
type feedSessions struct {
	*asFakeSessions
	mu        sync.Mutex
	listCalls int
	stored    []feedStore
	endCalls  int
	onStore   func() // called in UpdateState, before the store
	// failStores is how many of the next UpdateState calls fail, each with
	// errStoreRefused before it changes the row.
	failStores int
}

var errStoreRefused = errors.New("the store refused the write")

type feedStore struct {
	row    uuid.UUID
	status string
}

func (f *feedSessions) ListActive(ctx context.Context) ([]model.LoomSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listCalls++
	return f.asFakeSessions.ListActive(ctx)
}

func (f *feedSessions) UpdateState(ctx context.Context, id uuid.UUID, st model.LoomSessionState, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.onStore != nil {
		f.onStore()
	}
	f.stored = append(f.stored, feedStore{row: id, status: st.Status})
	if f.failStores > 0 {
		f.failStores--
		return errStoreRefused
	}
	return f.asFakeSessions.UpdateState(ctx, id, st, at)
}

func (f *feedSessions) SetUsage(ctx context.Context, id uuid.UUID, u *model.LoomSessionUsage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asFakeSessions.SetUsage(ctx, id, u)
}

func (f *feedSessions) SetBranch(ctx context.Context, id uuid.UUID, branch string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asFakeSessions.SetBranch(ctx, id, branch)
}

func (f *feedSessions) SetWhereabouts(ctx context.Context, id uuid.UUID, w model.LoomWhereaboutsRead, at time.Time) (*model.LoomSessionWhereabouts, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asFakeSessions.SetWhereabouts(ctx, id, w, at)
}

func (f *feedSessions) End(ctx context.Context, id uuid.UUID, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.endCalls++
	return f.asFakeSessions.End(ctx, id, at)
}

func (f *feedSessions) EndGone(ctx context.Context, id uuid.UUID, at time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.endCalls++
	return f.asFakeSessions.EndGone(ctx, id, at)
}

func (f *feedSessions) addRow(loomID int64, item uuid.UUID, created time.Time) uuid.UUID {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := uuid.New()
	f.rows[id] = &model.LoomSession{ID: id, WorkItemID: item, LoomSessionID: &loomID, Status: "Working", CreatedAt: created}
	return id
}

// addUnmapped adds an active row loom has not yet given an ID, as Start
// leaves it until loom's Create answers.
func (f *feedSessions) addUnmapped(item uuid.UUID, created time.Time) uuid.UUID {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := uuid.New()
	f.rows[id] = &model.LoomSession{ID: id, WorkItemID: item, Status: "Starting", CreatedAt: created}
	return id
}

func (f *feedSessions) setLoomID(ctx context.Context, row uuid.UUID, loomID int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_ = f.asFakeSessions.SetLoomSessionID(ctx, row, loomID)
}

// waitLists waits until ListActive has been called n times.
func (f *feedSessions) waitLists(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(feedWait)
	for f.lists() < n {
		if time.Now().After(deadline) {
			t.Fatalf("ListActive calls = %d after %v, want %d", f.lists(), feedWait, n)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func (f *feedSessions) lists() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.listCalls
}

func (f *feedSessions) stores() []feedStore {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]feedStore(nil), f.stored...)
}

// feedClock is the service's clock, which the tests move by hand.
type feedClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *feedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *feedClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// --- env ---

var feedTestTiming = agentFeedTiming{
	linger:       50 * time.Millisecond,
	retryMin:     10 * time.Millisecond,
	retryMax:     10 * time.Millisecond,
	retryRefused: 10 * time.Millisecond,
	refreshEvery: 20 * time.Millisecond,
	stable:       time.Hour,
}

// feedDeferTiming is feedTestTiming with a refreshEvery long enough that a
// test's sends and checks finish inside a deferral's real-time wait (the
// test clock stands still, so the deferral timer runs the whole refreshEvery)
// on a loaded host under -race.
var feedDeferTiming = func() agentFeedTiming {
	t := feedTestTiming
	t.refreshEvery = 200 * time.Millisecond
	return t
}()

// feedEnv is a service with a feed over a driven streamer. Items A and B hold
// active rows for loom sessions 42 and 43.
type feedEnv struct {
	*asEnv
	svc          *AgentSessionService
	rows         *feedSessions
	stream       *feedStreamer
	clock        *feedClock
	itemA, itemB uuid.UUID
	rowA, rowB   uuid.UUID
	cancel       context.CancelFunc
}

func newFeedEnv(t *testing.T) *feedEnv {
	t.Helper()
	return newFeedEnvTimed(t, feedTestTiming)
}

// newFeedEnvTimed is newFeedEnv with the feed's timing set to timing.
func newFeedEnvTimed(t *testing.T, timing agentFeedTiming) *feedEnv {
	t.Helper()
	e := &feedEnv{asEnv: newASEnv(t), stream: newFeedStreamer(), itemA: uuid.New(), itemB: uuid.New()}
	e.clock = &feedClock{t: e.now}
	e.rows = &feedSessions{asFakeSessions: e.sessions}
	e.rowA = e.rows.addRow(42, e.itemA, e.now)
	e.rowB = e.rows.addRow(43, e.itemB, e.now.Add(time.Second))
	d := e.deps(e.loom)
	d.Sessions, d.Stream, d.Now = e.rows, e.stream, e.clock.Now
	e.svc = NewAgentSessionService(d)
	e.svc.feed.timing = timing

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		e.svc.RunFeed(ctx)
		close(done)
	}()
	e.cancel = cancel
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(feedWait):
			t.Error("RunFeed did not return after its context ended")
		}
	})
	return e
}

func (e *feedEnv) subscribe(t *testing.T, item uuid.UUID) *AgentFeedSubscription {
	t.Helper()
	sub := e.svc.feed.subscribe(item)
	t.Cleanup(sub.Close)
	return sub
}

// waitWake waits for sub's wake.
func waitWake(t *testing.T, sub *AgentFeedSubscription) {
	t.Helper()
	select {
	case <-sub.Wake():
	case <-time.After(feedWait):
		t.Fatal("the subscription was never woken")
	}
}

// noWake fails if sub has a wake pending.
func noWake(t *testing.T, sub *AgentFeedSubscription) {
	t.Helper()
	select {
	case <-sub.Wake():
		t.Fatalf("woken with %+v", sub.Take())
	default:
	}
}

// takeUntil waits for sub's wakes and takes its flags, as a reader does,
// until their union holds every flag want sets; Live is the last Take's. It
// fails on a flag want lacks.
func takeUntil(t *testing.T, sub *AgentFeedSubscription, want AgentFeedPending) AgentFeedPending {
	t.Helper()
	var got AgentFeedPending
	deadline := time.After(feedWait)
	for {
		select {
		case <-sub.Wake():
		case <-deadline:
			t.Fatalf("flags %+v, want %+v", got, want)
		}
		p := sub.Take()
		got.LiveChanged = got.LiveChanged || p.LiveChanged
		got.Session = got.Session || p.Session
		got.Turns = got.Turns || p.Turns
		got.Live = p.Live
		if (got.LiveChanged || !want.LiveChanged) && (got.Session || !want.Session) && (got.Turns || !want.Turns) && got.Live == want.Live {
			break
		}
	}
	if got != want {
		t.Fatalf("flags %+v, want %+v", got, want)
	}
	return got
}

func sessionEvent(id int64, status string) loom.StreamEvent {
	return loom.StreamEvent{Kind: loom.StreamSessionChanged, Sessions: []loom.StreamSession{{ID: id, State: loom.SessionState{Status: status}}}}
}

// --- tests ---

func TestAgentFeed_StoresStateBeforeSignalling(t *testing.T) {
	e := newFeedEnv(t)
	sub := e.subscribe(t, e.itemA)
	e.stream.waitOpen(t)

	wokenAtStore := -1
	e.rows.mu.Lock()
	e.rows.onStore = func() { wokenAtStore = len(sub.Wake()) }
	e.rows.mu.Unlock()
	e.stream.send(t, sessionEvent(42, "Ready"))
	e.rows.mu.Lock()
	woken := wokenAtStore
	e.rows.mu.Unlock()
	if woken != 0 {
		t.Fatalf("wakes pending when the state was stored = %d, want 0 (store, then signal)", woken)
	}
	waitWake(t, sub)
	stored := e.rows.stores()
	if len(stored) != 1 || stored[0] != (feedStore{row: e.rowA, status: "Ready"}) {
		t.Fatalf("stored %+v, want Ready for row A", stored)
	}
	if p := sub.Take(); p != (AgentFeedPending{Session: true}) {
		t.Fatalf("Take() = %+v, want Session", p)
	}
}

func TestAgentFeed_TurnsSignalsOnlyThatItem(t *testing.T) {
	e := newFeedEnv(t)
	a, b := e.subscribe(t, e.itemA), e.subscribe(t, e.itemB)
	e.stream.waitOpen(t)

	e.stream.send(t, loom.StreamEvent{Kind: loom.StreamTurns, Session: 42})
	waitWake(t, a)
	if p := a.Take(); p != (AgentFeedPending{Turns: true}) {
		t.Fatalf("A Take() = %+v, want Turns", p)
	}
	noWake(t, b)
	if len(e.rows.stores()) != 0 {
		t.Fatalf("a turns event stored state: %+v", e.rows.stores())
	}

	// Session 0 is a malformed frame: ignored.
	e.stream.send(t, loom.StreamEvent{Kind: loom.StreamTurns})
	noWake(t, a)
	noWake(t, b)
}

func TestAgentFeed_UnknownSessionRefreshesMappingOnce(t *testing.T) {
	e := newFeedEnvTimed(t, feedDeferTiming)
	itemC := uuid.New()
	a, c := e.subscribe(t, e.itemA), e.subscribe(t, itemC)
	e.stream.waitOpen(t)
	e.stream.send(t, loom.StreamEvent{Kind: loom.StreamSnapshot, Sessions: []loom.StreamSession{{ID: 42, State: loom.SessionState{Status: "Working"}}}})
	takeUntil(t, a, AgentFeedPending{LiveChanged: true, Live: true, Session: true, Turns: true})
	takeUntil(t, c, AgentFeedPending{LiveChanged: true, Live: true, Session: true, Turns: true})
	base := e.rows.lists()

	e.clock.advance(feedDeferTiming.refreshEvery + 5*time.Millisecond)
	e.stream.send(t, sessionEvent(99, "Ready"))
	if got := e.rows.lists(); got != base+1 {
		t.Fatalf("ListActive calls after an unknown ID = %d, want %d", got, base+1)
	}
	e.stream.send(t, sessionEvent(99, "Ready"))
	if got := e.rows.lists(); got != base+1 {
		t.Fatalf("ListActive calls after a second unknown ID within refreshEvery = %d, want %d", got, base+1)
	}
	e.rows.waitLists(t, base+2) // the deferred re-read, which still lacks 99
	noWake(t, a)
	noWake(t, c)

	rowC := e.rows.addRow(99, itemC, e.now.Add(2*time.Second))
	e.clock.advance(feedDeferTiming.refreshEvery + 5*time.Millisecond)
	e.stream.send(t, sessionEvent(99, "Ready"))
	waitWake(t, c)
	if p := c.Take(); p != (AgentFeedPending{Live: true, Session: true}) {
		t.Fatalf("C Take() = %+v, want Session", p)
	}
	if stored := e.rows.stores(); stored[len(stored)-1] != (feedStore{row: rowC, status: "Ready"}) {
		t.Fatalf("stored %+v, want Ready for row C last", stored)
	}
	noWake(t, a)
}

// Loom answers Create only once the session runs, so its first events can
// come before the row holds the ID; the event that first maps it also says
// the view changed, whatever its kind.
func TestAgentFeed_NewlyMappedSessionSignalsSession(t *testing.T) {
	e := newFeedEnv(t)
	itemC := uuid.New()
	rowC := e.rows.addUnmapped(itemC, e.now.Add(2*time.Second))
	c := e.subscribe(t, itemC)
	e.stream.waitOpen(t)

	e.stream.send(t, sessionEvent(99, "Working"))
	noWake(t, c)

	e.rows.setLoomID(context.Background(), rowC, 99)
	e.clock.advance(feedTestTiming.refreshEvery + 5*time.Millisecond)
	e.stream.send(t, loom.StreamEvent{Kind: loom.StreamTurns, Session: 99})
	waitWake(t, c)
	if p := c.Take(); p != (AgentFeedPending{Session: true, Turns: true}) {
		t.Fatalf("Take() after the turns that mapped the ID = %+v, want Session and Turns", p)
	}

	e.stream.send(t, loom.StreamEvent{Kind: loom.StreamTurns, Session: 99})
	waitWake(t, c)
	if p := c.Take(); p != (AgentFeedPending{Turns: true}) {
		t.Fatalf("Take() after a turns for a mapped ID = %+v, want Turns", p)
	}
}

// An event for an ID the mapping lacks, within refreshEvery of the last
// re-read, waits for the next one instead of being dropped: loom sends each
// turn's event once, and a waiting session's turns are never polled.
func TestAgentFeed_DefersAnEventTheRefreshLimitHolds(t *testing.T) {
	e := newFeedEnvTimed(t, feedDeferTiming)
	itemC := uuid.New()
	rowC := e.rows.addUnmapped(itemC, e.now.Add(2*time.Second))
	a, c := e.subscribe(t, e.itemA), e.subscribe(t, itemC)
	e.stream.waitOpen(t)

	e.stream.send(t, sessionEvent(98, "Working")) // an unknown ID: its re-read uses up the refresh
	base := e.rows.lists()
	e.rows.setLoomID(context.Background(), rowC, 99)
	wokenAtStore := -1
	e.rows.mu.Lock()
	e.rows.onStore = func() { wokenAtStore = len(c.Wake()) }
	e.rows.mu.Unlock()
	e.stream.send(t, sessionEvent(99, "Working"))
	e.stream.send(t, sessionEvent(99, "Running")) // the deferred state kept is the latest
	e.stream.send(t, loom.StreamEvent{Kind: loom.StreamTurns, Session: 99})
	e.stream.send(t, loom.StreamEvent{Kind: loom.StreamTurns, Session: 555}) // an ID no row ever holds
	noWake(t, c)
	if got := e.rows.lists(); got != base {
		t.Fatalf("ListActive calls within refreshEvery = %d, want %d", got, base)
	}

	waitWake(t, c)
	if p := c.Take(); p != (AgentFeedPending{Session: true, Turns: true}) {
		t.Fatalf("Take() after the deferred re-read = %+v, want Session and Turns", p)
	}
	// The list reads the row, not loom: the deferred state is stored, then signalled.
	stored := e.rows.stores()
	if len(stored) != 1 || stored[0] != (feedStore{row: rowC, status: "Running"}) {
		t.Fatalf("stored %+v, want Running for row C alone", stored)
	}
	e.rows.mu.Lock()
	woken := wokenAtStore
	e.rows.mu.Unlock()
	if woken != 0 {
		t.Fatalf("wakes pending when the deferred state was stored = %d, want 0 (store, then signal)", woken)
	}
	if got := e.rows.lists(); got != base+1 {
		t.Fatalf("ListActive calls after the deferred re-read = %d, want %d (one for both IDs)", got, base+1)
	}
	time.Sleep(3 * feedDeferTiming.refreshEvery)
	if got := e.rows.lists(); got != base+1 {
		t.Fatalf("ListActive calls after an unmapped deferred ID = %d, want %d (it is discarded)", got, base+1)
	}
	noWake(t, a)
	noWake(t, c)
}

// A session event that maps a deferred ID itself carries a newer state than
// the deferred one, which must not be stored over it.
func TestAgentFeed_ALaterStateWinsOverADeferredOne(t *testing.T) {
	e := newFeedEnvTimed(t, feedDeferTiming)
	itemC := uuid.New()
	rowC := e.rows.addUnmapped(itemC, e.now.Add(2*time.Second))
	c := e.subscribe(t, itemC)
	e.stream.waitOpen(t)

	e.stream.send(t, sessionEvent(98, "Working"))
	e.rows.setLoomID(context.Background(), rowC, 99)
	e.stream.send(t, sessionEvent(99, "Waiting")) // deferred
	e.clock.advance(feedDeferTiming.refreshEvery + 5*time.Millisecond)
	e.stream.send(t, sessionEvent(99, "Running")) // maps 99 itself
	takeUntil(t, c, AgentFeedPending{Session: true, Turns: true})
	stored := e.rows.stores()
	if len(stored) == 0 || stored[len(stored)-1] != (feedStore{row: rowC, status: "Running"}) {
		t.Fatalf("stored %+v, want Running for row C last", stored)
	}
}

// A connection that ends drops what it deferred: the next one's snapshot
// re-reads the mapping and signals every item.
func TestAgentFeed_StreamEndDropsDeferredEvents(t *testing.T) {
	timing := feedTestTiming
	timing.refreshEvery = 200 * time.Millisecond
	e := newFeedEnvTimed(t, timing)
	itemC := uuid.New()
	rowC := e.rows.addUnmapped(itemC, e.now.Add(2*time.Second))
	c := e.subscribe(t, itemC)
	e.stream.waitOpen(t)

	e.stream.send(t, sessionEvent(98, "Working"))
	base := e.rows.lists()
	e.rows.setLoomID(context.Background(), rowC, 99)
	e.stream.send(t, loom.StreamEvent{Kind: loom.StreamTurns, Session: 99})
	e.stream.end(t, errors.New("connection reset"))
	e.stream.waitOpen(t)

	time.Sleep(timing.refreshEvery + 100*time.Millisecond)
	noWake(t, c)
	if got := e.rows.lists(); got != base {
		t.Fatalf("ListActive calls after the stream that deferred ended = %d, want %d", got, base)
	}
}

func TestAgentFeed_SnapshotSignalsEverySubscribedItem(t *testing.T) {
	e := newFeedEnv(t)
	a, b := e.subscribe(t, e.itemA), e.subscribe(t, e.itemB)
	e.stream.waitOpen(t)

	e.stream.send(t, loom.StreamEvent{Kind: loom.StreamSnapshot, Sessions: []loom.StreamSession{
		{ID: 42, State: loom.SessionState{Status: "Ready"}},
		{ID: 43, State: loom.SessionState{Status: "Waiting"}},
		{ID: 77, State: loom.SessionState{Status: "Ready"}}, // a session Weaver holds no row for
	}})
	all := AgentFeedPending{LiveChanged: true, Live: true, Session: true, Turns: true}
	takeUntil(t, a, all)
	takeUntil(t, b, all)
	if !a.Live() {
		t.Fatal("Live() = false after a snapshot")
	}
	got := map[uuid.UUID]string{}
	for _, s := range e.rows.stores() {
		got[s.row] = s.status
	}
	if len(got) != 2 || got[e.rowA] != "Ready" || got[e.rowB] != "Waiting" {
		t.Fatalf("stored %+v, want A Ready and B Waiting", got)
	}
}

func TestAgentFeed_SlowSubscriberCoalesces(t *testing.T) {
	e := newFeedEnv(t)
	sub := e.subscribe(t, e.itemA)
	e.stream.waitOpen(t)

	for _, status := range []string{"Working", "Waiting", "Ready"} {
		e.stream.send(t, sessionEvent(42, status))
		e.stream.send(t, loom.StreamEvent{Kind: loom.StreamTurns, Session: 42})
	}
	e.stream.send(t, loom.StreamEvent{Kind: loom.StreamTurns, Session: 42})
	if n := len(sub.Wake()); n != 1 {
		t.Fatalf("wakes held after six signals = %d, want 1", n)
	}
	<-sub.Wake()
	if p := sub.Take(); p != (AgentFeedPending{Session: true, Turns: true}) {
		t.Fatalf("Take() = %+v, want Session and Turns", p)
	}
	if p := sub.Take(); p != (AgentFeedPending{}) {
		t.Fatalf("second Take() = %+v, want nothing", p)
	}

	e.stream.send(t, loom.StreamEvent{Kind: loom.StreamTurns, Session: 42})
	waitWake(t, sub)
	if p := sub.Take(); p != (AgentFeedPending{Turns: true}) {
		t.Fatalf("Take() after a new turns = %+v, want Turns", p)
	}
}

func TestAgentFeed_UnchangedStateIsNotStoredAgain(t *testing.T) {
	e := newFeedEnv(t)
	sub := e.subscribe(t, e.itemA)
	e.stream.waitOpen(t)

	for i := 0; i < 2; i++ {
		e.stream.send(t, sessionEvent(42, "Ready"))
		waitWake(t, sub)
		if p := sub.Take(); p != (AgentFeedPending{Session: true}) {
			t.Fatalf("event %d: Take() = %+v, want Session", i, p)
		}
	}
	if stored := e.rows.stores(); len(stored) != 1 {
		t.Fatalf("UpdateState calls = %d (%+v), want 1", len(stored), stored)
	}
}

// A store that failed leaves the row stale, so the same state arriving again
// (a reconnect's snapshot, a repeated event) must be stored, not skipped as
// already stored.
func TestAgentFeed_StateWhoseStoreFailedIsStoredWhenItArrivesAgain(t *testing.T) {
	e := newFeedEnv(t)
	sub := e.subscribe(t, e.itemA)
	e.stream.waitOpen(t)
	e.rows.mu.Lock()
	e.rows.failStores = 1
	e.rows.mu.Unlock()

	e.stream.send(t, sessionEvent(42, "Ready"))
	waitWake(t, sub)
	sub.Take()
	e.stream.send(t, sessionEvent(42, "Ready"))
	waitWake(t, sub)
	sub.Take()
	if stored := e.rows.stores(); len(stored) != 2 {
		t.Fatalf("UpdateState calls = %d (%+v), want 2: the failed store, then the retry", len(stored), stored)
	}
	e.rows.mu.Lock()
	status := e.rows.rows[e.rowA].Status
	e.rows.mu.Unlock()
	if status != "Ready" {
		t.Fatalf("row status = %q, want Ready after the retry", status)
	}

	// Once stored, the same state is skipped again.
	e.stream.send(t, sessionEvent(42, "Ready"))
	waitWake(t, sub)
	sub.Take()
	if stored := e.rows.stores(); len(stored) != 2 {
		t.Fatalf("UpdateState calls = %d after the stored state arrived again, want 2", len(stored))
	}
}

// A second RunFeed call would run a second loop over the same state and close
// the feed's done channel twice, so it logs and returns while the first keeps
// running.
func TestAgentFeed_SecondRunFeedLogsAndReturns(t *testing.T) {
	e := newFeedEnv(t)
	sub := e.subscribe(t, e.itemA)
	e.stream.waitOpen(t)

	var logs bytes.Buffer
	ctx, cancel := context.WithCancel(zerolog.New(&logs).WithContext(context.Background()))
	defer cancel()
	returned := make(chan struct{})
	go func() {
		e.svc.RunFeed(ctx)
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(feedWait):
		t.Fatal("a second RunFeed call kept running")
	}
	if !bytes.Contains(logs.Bytes(), []byte(`"level":"error"`)) {
		t.Fatalf("the second call logged %q, want an error", logs.String())
	}

	e.stream.send(t, sessionEvent(42, "Ready"))
	waitWake(t, sub)
	if p := sub.Take(); p != (AgentFeedPending{Session: true}) {
		t.Fatalf("after the second call: Take() = %+v, want Session: the first feed stopped serving", p)
	}
	select {
	case <-sub.Done():
		t.Fatal("the first feed stopped after the second call")
	default:
	}
}

func TestAgentFeed_UnsupportedAndGoneEndNothing(t *testing.T) {
	e := newFeedEnv(t)
	sub := e.subscribe(t, e.itemA)
	e.stream.waitOpen(t)
	// Live first, so the check after the 404 can fail.
	e.stream.send(t, loom.StreamEvent{Kind: loom.StreamSnapshot, Sessions: []loom.StreamSession{{ID: 42, State: loom.SessionState{Status: "Ready"}}}})
	takeUntil(t, sub, AgentFeedPending{LiveChanged: true, Live: true, Session: true, Turns: true})
	if !sub.Live() {
		t.Fatal("Live() = false after a snapshot")
	}

	e.stream.end(t, loom.ErrStreamUnsupported)
	takeUntil(t, sub, AgentFeedPending{LiveChanged: true})
	e.stream.waitOpen(t)
	if sub.Live() {
		t.Fatal("Live() = true after a 404")
	}
	e.stream.send(t, loom.StreamEvent{Kind: loom.StreamGone, Session: 42})
	waitWake(t, sub)
	if p := sub.Take(); p != (AgentFeedPending{Session: true}) {
		t.Fatalf("gone: Take() = %+v, want Session", p)
	}
	e.stream.end(t, loom.ErrUnauthorized)
	e.stream.waitOpen(t)

	e.stream.mu.Lock()
	for i := 1; i < len(e.stream.starts); i++ {
		if wait := e.stream.starts[i].Sub(e.stream.returns[i-1]); wait < feedTestTiming.retryRefused {
			t.Errorf("stream %d reopened %v after a refusal, want at least %v", i+1, wait, feedTestTiming.retryRefused)
		}
	}
	e.stream.mu.Unlock()

	e.rows.mu.Lock()
	defer e.rows.mu.Unlock()
	if e.rows.endCalls != 0 {
		t.Fatalf("End/EndGone calls = %d, want 0", e.rows.endCalls)
	}
	for id, r := range e.rows.rows {
		if r.EndedAt != nil {
			t.Fatalf("row %s ended", id)
		}
	}
}

func TestAgentFeed_ManySubscribersShareOneStream(t *testing.T) {
	e := newFeedEnv(t)
	for i := 0; i < 20; i++ {
		e.subscribe(t, uuid.New())
	}
	e.stream.waitOpen(t)
	time.Sleep(3 * feedTestTiming.retryMin)
	if n := e.stream.calls(); n != 1 {
		t.Fatalf("Stream calls = %d, want 1", n)
	}
}

func TestAgentFeed_ByeReconnectsAndResyncs(t *testing.T) {
	e := newFeedEnv(t)
	sub := e.subscribe(t, e.itemA)
	e.stream.waitOpen(t)
	snapshot := loom.StreamEvent{Kind: loom.StreamSnapshot, Sessions: []loom.StreamSession{{ID: 42, State: loom.SessionState{Status: "Ready"}}}}
	e.stream.send(t, snapshot)
	takeUntil(t, sub, AgentFeedPending{LiveChanged: true, Live: true, Session: true, Turns: true})

	e.stream.end(t, nil)
	takeUntil(t, sub, AgentFeedPending{LiveChanged: true})
	e.stream.waitOpen(t)
	if n := e.stream.calls(); n != 2 {
		t.Fatalf("Stream calls = %d, want 2", n)
	}
	e.stream.send(t, snapshot)
	takeUntil(t, sub, AgentFeedPending{LiveChanged: true, Live: true, Session: true, Turns: true})
}

// A stream cut just after its snapshot (loom dropping a token's oldest
// stream, or a lagging one) is not healthy: the waits keep growing.
func TestAgentFeed_BackoffGrowsAcrossShortStreams(t *testing.T) {
	timing := feedTestTiming
	timing.retryMin, timing.retryMax = 20*time.Millisecond, 80*time.Millisecond
	e := newFeedEnvTimed(t, timing)
	snapshot := loom.StreamEvent{Kind: loom.StreamSnapshot, Sessions: []loom.StreamSession{{ID: 42, State: loom.SessionState{Status: "Ready"}}}}
	e.stream.mu.Lock()
	e.stream.immediate = func(onEvent func(loom.StreamEvent)) error {
		onEvent(snapshot)
		return nil
	}
	e.stream.mu.Unlock()
	e.subscribe(t, e.itemA)

	want := []time.Duration{20 * time.Millisecond, 40 * time.Millisecond, 80 * time.Millisecond, 80 * time.Millisecond, 80 * time.Millisecond}
	deadline := time.Now().Add(feedWait)
	for e.stream.calls() <= len(want) {
		if time.Now().After(deadline) {
			t.Fatalf("Stream calls = %d after %v, want %d", e.stream.calls(), feedWait, len(want)+1)
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.stream.mu.Lock()
	defer e.stream.mu.Unlock()
	for i, w := range want {
		wait := e.stream.starts[i+1].Sub(e.stream.returns[i])
		if wait < w {
			t.Errorf("wait before stream %d = %v, want at least %v", i+2, wait, w)
		}
		if w == timing.retryMax && wait >= 2*timing.retryMax {
			t.Errorf("wait before stream %d = %v, want under %v (capped at retryMax)", i+2, wait, 2*timing.retryMax)
		}
	}
}

// A stream that stayed open for stable was healthy: the next wait starts
// over at retryMin.
func TestAgentFeed_StableStreamResetsBackoff(t *testing.T) {
	timing := feedTestTiming
	timing.retryMin, timing.retryMax, timing.stable = 10*time.Millisecond, 200*time.Millisecond, 60*time.Millisecond
	e := newFeedEnvTimed(t, timing)
	e.subscribe(t, e.itemA)
	cut := errors.New("connection reset")
	for i := 0; i < 5; i++ { // waits 10, 20, 40, 80, 160 ms; the next would be 200 ms
		e.stream.waitOpen(t)
		e.stream.end(t, cut)
	}
	e.stream.waitOpen(t)
	time.Sleep(timing.stable + 20*time.Millisecond)
	e.stream.end(t, cut)
	e.stream.waitOpen(t)

	e.stream.mu.Lock()
	defer e.stream.mu.Unlock()
	n := len(e.stream.starts)
	wait := e.stream.starts[n-1].Sub(e.stream.returns[n-2])
	if wait < timing.retryMin || wait >= timing.retryMax/2 {
		t.Fatalf("wait after a stream open past stable = %v, want retryMin (%v), not the grown backoff", wait, timing.retryMin)
	}
}

func TestAgentFeed_LingersThenCloses(t *testing.T) {
	e := newFeedEnv(t)
	sub := e.svc.feed.subscribe(e.itemA)
	e.stream.waitOpen(t)
	e.stream.mu.Lock()
	streamCtx := e.stream.ctxs[0]
	e.stream.mu.Unlock()

	closed := time.Now()
	sub.Close()
	sub.Close() // idempotent
	time.Sleep(feedTestTiming.linger / 2)
	if time.Since(closed) < feedTestTiming.linger && streamCtx.Err() != nil {
		t.Fatal("the stream closed before the linger")
	}
	select {
	case <-streamCtx.Done():
	case <-time.After(feedWait):
		t.Fatal("the stream never closed after the last subscriber left")
	}
	if held := time.Since(closed); held < feedTestTiming.linger {
		t.Fatalf("the stream closed %v after the last subscriber left, want at least %v", held, feedTestTiming.linger)
	}

	e.subscribe(t, e.itemB)
	e.stream.waitOpen(t)
	if n := e.stream.calls(); n != 2 {
		t.Fatalf("Stream calls = %d, want 2", n)
	}
}

func TestAgentFeed_RunEndClosesSubscriptions(t *testing.T) {
	e := newFeedEnv(t)
	subs := []*AgentFeedSubscription{e.subscribe(t, e.itemA), e.subscribe(t, e.itemB)}
	e.stream.waitOpen(t)
	e.cancel()
	for i, sub := range subs {
		select {
		case <-sub.Done():
		case <-time.After(feedWait):
			t.Fatalf("subscription %d: Done() not closed after RunFeed's context ended", i)
		}
	}
}

func TestAgentFeed_RunFeedWithoutAFeedReturnsWhenCancelled(t *testing.T) {
	e := newASEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		e.svc.RunFeed(ctx)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(feedWait):
		t.Fatal("RunFeed with no feed did not return after its context ended")
	}
}

func TestAgentSessionService_Subscribe_Access(t *testing.T) {
	ctx := context.Background()

	t.Run("no stream dep", func(t *testing.T) {
		e := newASEnv(t)
		if _, err := e.svc.Subscribe(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23); !errors.Is(err, model.ErrUnavailable) || asKey(err) != "loom_not_configured" {
			t.Fatalf("err = %v, want loom_not_configured", err)
		}
	})
	t.Run("loom off", func(t *testing.T) {
		e := newASEnv(t)
		d := e.deps(nil)
		d.Stream = newFeedStreamer()
		if _, err := NewAgentSessionService(d).Subscribe(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23); asKey(err) != "loom_not_configured" {
			t.Fatalf("err = %v, want loom_not_configured", err)
		}
	})

	newSvc := func(t *testing.T) (*asEnv, *AgentSessionService) {
		e := newASEnv(t)
		d := e.deps(e.loom)
		d.Stream = newFeedStreamer()
		return e, NewAgentSessionService(d)
	}
	t.Run("non-member", func(t *testing.T) {
		e, svc := newSvc(t)
		if _, err := svc.Subscribe(ctx, e.user(""), "PROJ", 23); !errors.Is(err, model.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})
	t.Run("customer", func(t *testing.T) {
		e, svc := newSvc(t)
		if _, err := svc.Subscribe(ctx, e.user(model.ProjectRoleCustomer), "PROJ", 23); !errors.Is(err, model.ErrForbidden) {
			t.Fatalf("err = %v, want ErrForbidden", err)
		}
	})
	t.Run("viewer", func(t *testing.T) {
		e, svc := newSvc(t)
		e.sessions.rows[uuid.New()] = &model.LoomSession{WorkItemID: e.item.ID, Status: "Working", CreatedAt: e.now}
		sub, err := svc.Subscribe(ctx, e.user(model.ProjectRoleViewer), "PROJ", 23)
		if err != nil {
			t.Fatalf("Subscribe: %v", err)
		}
		defer sub.Close()
		if sub.item != e.item.ID {
			t.Fatalf("subscribed to %s, want the item %s", sub.item, e.item.ID)
		}
	})
	t.Run("item with no session", func(t *testing.T) {
		e, svc := newSvc(t)
		sub, err := svc.Subscribe(ctx, e.user(model.ProjectRoleMember), "PROJ", 23)
		if err != nil {
			t.Fatalf("Subscribe: %v, want a subscription", err)
		}
		sub.Close()
	})
}
