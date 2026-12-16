package service

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// agentFeedTiming bounds the feed's upstream: how long it stays open with no
// subscriber, how fast it reconnects, and how often an unknown loom ID may
// re-read the active rows.
type agentFeedTiming struct {
	// linger is how long the stream stays open after the last subscriber
	// leaves, so switching items doesn't reopen it.
	linger time.Duration
	// retryMin and retryMax bound the reconnect after a drop or a bye: the
	// wait starts at retryMin and doubles to retryMax, and a stream that
	// stayed open for stable resets it.
	retryMin, retryMax time.Duration
	// retryRefused is the wait after a 404 or a 401: loom can be upgraded or
	// re-tokened under a running Weaver, but not every second.
	retryRefused time.Duration
	// refreshEvery is the least time between two re-reads of the active rows
	// for a loom ID the mapping lacks; an event that comes sooner waits for
	// the next re-read instead of being dropped.
	refreshEvery time.Duration
	// stable is how long a stream must stay open to count as healthy, so
	// the next reconnect's wait starts over at retryMin.
	stable time.Duration
}

func defaultAgentFeedTiming() agentFeedTiming {
	return agentFeedTiming{
		linger:       30 * time.Second,
		retryMin:     time.Second,
		retryMax:     30 * time.Second,
		retryRefused: 5 * time.Minute,
		refreshEvery: time.Second,
		stable:       30 * time.Second,
	}
}

// AgentFeedPending is what changed for a subscribed item since the last Take.
// Live is the stream's state at the Take; LiveChanged says it changed since
// the last one. Session says the item's session view may have changed, and
// Turns that its conversation grew.
type AgentFeedPending struct {
	LiveChanged, Live, Session, Turns bool
}

// AgentFeedSubscription is one listener on one work item's changes. Its
// signals coalesce: each kind is a flag, set until the next Take.
type AgentFeedSubscription struct {
	feed *agentFeed
	item uuid.UUID
	wake chan struct{}

	// Guarded by feed.mu.
	pending AgentFeedPending
	closed  bool
}

// Live reports whether loom's stream is connected now.
func (s *AgentFeedSubscription) Live() bool {
	s.feed.mu.Lock()
	defer s.feed.mu.Unlock()
	return s.feed.live
}

// Wake fires when a flag is set; it holds at most one wake, so a reader that
// falls behind gets one for many signals and reads them all with Take.
func (s *AgentFeedSubscription) Wake() <-chan struct{} { return s.wake }

// Done is closed when the feed stops.
func (s *AgentFeedSubscription) Done() <-chan struct{} { return s.feed.done }

// Take returns the flags set since the last Take and clears them.
func (s *AgentFeedSubscription) Take() AgentFeedPending {
	s.feed.mu.Lock()
	defer s.feed.mu.Unlock()
	p := s.pending
	p.Live = s.feed.live
	s.pending = AgentFeedPending{}
	return p
}

// Close unsubscribes. Closing twice is a no-op.
func (s *AgentFeedSubscription) Close() {
	s.feed.mu.Lock()
	if s.closed {
		s.feed.mu.Unlock()
		return
	}
	s.closed = true
	subs := s.feed.subs[s.item]
	delete(subs, s)
	if len(subs) == 0 {
		delete(s.feed.subs, s.item)
	}
	s.feed.count--
	s.feed.mu.Unlock()
	s.feed.countChanged()
}

// notify wakes the subscriber without blocking. The caller holds feed.mu.
func (s *AgentFeedSubscription) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// agentFeed holds one connection to loom's integration stream for every
// subscriber. It stores each session's state as it arrives, then wakes the
// subscriptions of that session's work item, so what they read next already
// holds it. It ends nothing: a gone session is ended by the next session read.
type agentFeed struct {
	stream     LoomStreamer
	listActive func(ctx context.Context) ([]model.LoomSession, error)
	// store writes st on row and reports whether the state was stored.
	store  func(ctx context.Context, row *model.LoomSession, st loom.SessionState) bool
	now    func() time.Time
	timing agentFeedTiming

	// changed holds one token when the subscriber count changed; one
	// goroutine at a time waits on it (the run loop, or its linger watcher
	// while the stream is open).
	changed chan struct{}
	done    chan struct{}

	mu    sync.Mutex
	subs  map[uuid.UUID]map[*AgentFeedSubscription]struct{}
	count int
	live  bool

	// Owned by the run goroutine, which handles every event and the
	// deferred re-read.
	rows        map[int64]*model.LoomSession
	lastStored  map[int64]loom.SessionState
	lastRefresh time.Time
	refreshes   int // re-reads so far, so handle can tell one happened
	// deferred holds the loom IDs whose events came too soon after a re-read
	// for one of their own, and deferredState the latest state their session
	// events carried; deferTimer fires at the next allowed re-read.
	deferred      map[int64]struct{}
	deferredState map[int64]loom.SessionState
	deferTimer    *time.Timer

	// started is set by the first run call, so a second one is refused.
	started atomic.Bool
}

func newAgentFeed(stream LoomStreamer, listActive func(context.Context) ([]model.LoomSession, error),
	store func(context.Context, *model.LoomSession, loom.SessionState) bool, now func() time.Time) *agentFeed {
	return &agentFeed{
		stream: stream, listActive: listActive, store: store, now: now, timing: defaultAgentFeedTiming(),
		changed: make(chan struct{}, 1), done: make(chan struct{}),
		subs: map[uuid.UUID]map[*AgentFeedSubscription]struct{}{},
		rows: map[int64]*model.LoomSession{}, lastStored: map[int64]loom.SessionState{},
		deferred: map[int64]struct{}{}, deferredState: map[int64]loom.SessionState{},
	}
}

// subscribe adds a listener on item's changes.
func (f *agentFeed) subscribe(item uuid.UUID) *AgentFeedSubscription {
	sub := &AgentFeedSubscription{feed: f, item: item, wake: make(chan struct{}, 1)}
	f.mu.Lock()
	subs := f.subs[item]
	if subs == nil {
		subs = map[*AgentFeedSubscription]struct{}{}
		f.subs[item] = subs
	}
	subs[sub] = struct{}{}
	f.count++
	f.mu.Unlock()
	f.countChanged()
	return sub
}

func (f *agentFeed) countChanged() {
	select {
	case f.changed <- struct{}{}:
	default:
	}
}

func (f *agentFeed) subscribers() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.count
}

// run holds the stream open while anyone is subscribed, until ctx ends. It
// runs once: a second call would loop over the same state and close done
// again, so it logs and returns, leaving the first running.
func (f *agentFeed) run(ctx context.Context) {
	if !f.started.CompareAndSwap(false, true) {
		log.Ctx(ctx).Error().Msg("agent feed run called twice; the second call is ignored")
		return
	}
	defer f.stop()
	var retryAt time.Time
	backoff := f.timing.retryMin
	failure := "" // the failure last logged, so each is logged once per change
	for {
		if !f.waitToOpen(ctx, retryAt) {
			return
		}
		connCtx, cancel := context.WithCancel(ctx)
		lingered := make(chan struct{})
		watched := make(chan struct{})
		go func() {
			defer close(watched)
			f.closeAfterLinger(connCtx, cancel, lingered)
		}()
		openedAt := time.Now()
		err := f.serve(connCtx, func() {
			if failure != "" {
				log.Ctx(ctx).Info().Msg("loom integration stream connected")
				failure = ""
			}
		})
		cancel()
		<-watched
		f.dropDeferred()
		f.setLive(false)
		if ctx.Err() != nil {
			return
		}
		select {
		case <-lingered:
			retryAt = time.Time{}
			continue
		default:
		}
		// A stream cut soon after its snapshot (loom dropping a token's
		// oldest stream, or a lagging one) is not healthy, so only time open
		// resets the backoff.
		if time.Since(openedAt) >= f.timing.stable {
			backoff = f.timing.retryMin
		}
		var wait time.Duration
		state, msg := "", ""
		switch {
		case errors.Is(err, loom.ErrStreamUnsupported):
			wait, state, msg = f.timing.retryRefused, "unsupported", "loom serves no integration stream; the agent chat polls"
		case errors.Is(err, loom.ErrUnauthorized):
			wait, state, msg = f.timing.retryRefused, "unauthorized", "loom refused Weaver's integration token on its stream; the agent chat polls"
		default:
			wait, backoff = backoff, min(backoff*2, f.timing.retryMax)
			state, msg = "dropped", "loom integration stream dropped; reconnecting"
			if err == nil {
				state, msg = "ended", "loom closed its integration stream; reconnecting"
			}
		}
		if state != failure {
			failure = state
			if err == nil {
				log.Ctx(ctx).Info().Msg(msg)
			} else {
				log.Ctx(ctx).Warn().Err(err).Msg(msg)
			}
		}
		retryAt = time.Now().Add(wait)
	}
}

// serve runs one connection to loom's stream until it ends, and returns its
// error. The stream reads on its own goroutine and hands each event here,
// waiting until it is handled, so this goroutine alone owns the mapping and
// can also run the deferred re-read when its timer fires. onSnapshot runs
// before each snapshot is handled.
func (f *agentFeed) serve(ctx context.Context, onSnapshot func()) error {
	events := make(chan loom.StreamEvent)
	handled := make(chan struct{})
	ended := make(chan error, 1)
	go func() {
		ended <- f.stream.Stream(ctx, func(ev loom.StreamEvent) {
			select {
			case events <- ev:
			case <-ctx.Done():
				return
			}
			select {
			case <-handled:
			case <-ctx.Done():
			}
		})
	}()
	for {
		var fire <-chan time.Time
		if f.deferTimer != nil {
			fire = f.deferTimer.C
		}
		select {
		case ev := <-events:
			if ev.Kind == loom.StreamSnapshot {
				onSnapshot()
			}
			f.handle(ctx, ev)
			select {
			case handled <- struct{}{}:
			case <-ctx.Done():
			}
		case <-fire:
			f.deferTimer = nil
			f.refresh(ctx)
			f.settleDeferred(ctx, true)
		case err := <-ended:
			return err
		}
	}
}

// waitToOpen waits until some item has a subscriber and retryAt has passed.
// The wait for retryAt runs only while someone is subscribed, and survives the
// count dropping to zero and rising again. It returns false when ctx ends.
func (f *agentFeed) waitToOpen(ctx context.Context, retryAt time.Time) bool {
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		var fire <-chan time.Time
		if f.subscribers() > 0 {
			wait := time.Until(retryAt)
			if wait <= 0 {
				return true
			}
			if timer == nil {
				timer = time.NewTimer(wait)
			}
			fire = timer.C
		} else if timer != nil {
			timer.Stop()
			timer = nil
		}
		select {
		case <-ctx.Done():
			return false
		case <-f.changed:
		case <-fire:
			timer = nil
		}
	}
}

// closeAfterLinger cancels the open stream, closing lingered first, once the
// subscribers have been zero for the linger. It returns when ctx ends.
func (f *agentFeed) closeAfterLinger(ctx context.Context, cancel context.CancelFunc, lingered chan<- struct{}) {
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		var fire <-chan time.Time
		if f.subscribers() == 0 {
			if timer == nil {
				timer = time.NewTimer(f.timing.linger)
			}
			fire = timer.C
		} else if timer != nil {
			timer.Stop()
			timer = nil
		}
		select {
		case <-ctx.Done():
			return
		case <-f.changed:
		case <-fire:
			close(lingered)
			cancel()
			return
		}
	}
}

// stop marks the feed not live and closes every subscription's Done.
func (f *agentFeed) stop() {
	f.setLive(false)
	close(f.done)
}

// handle applies one stream event: it stores state first, then signals. A
// re-read of the mapping during it settles the deferred IDs after the event's
// own signal; a snapshot has already signalled every item.
func (f *agentFeed) handle(ctx context.Context, ev loom.StreamEvent) {
	refreshes := f.refreshes
	defer func() {
		if f.refreshes != refreshes {
			f.settleDeferred(ctx, ev.Kind != loom.StreamSnapshot)
		}
	}()
	switch ev.Kind {
	case loom.StreamSnapshot:
		f.refresh(ctx)
		for _, ss := range ev.Sessions {
			if row := f.rows[ss.ID]; row != nil {
				f.storeState(ctx, row, ss.ID, ss.State)
			}
		}
		f.mu.Lock()
		f.setLiveLocked(true)
		for _, subs := range f.subs {
			for sub := range subs {
				sub.pending.Session, sub.pending.Turns = true, true
				sub.notify()
			}
		}
		f.mu.Unlock()
	case loom.StreamSessionChanged:
		for _, ss := range ev.Sessions {
			row, _ := f.rowFor(ctx, ss.ID)
			if row == nil {
				if _, ok := f.deferred[ss.ID]; ok {
					f.deferredState[ss.ID] = ss.State
				}
				continue
			}
			delete(f.deferredState, ss.ID) // this state is newer
			f.storeState(ctx, row, ss.ID, ss.State)
			f.signal(row.WorkItemID, true, false)
		}
	case loom.StreamTurns:
		// A newly mapped session's earlier session events were dropped,
		// so the view may be stale too.
		if row, mapped := f.rowFor(ctx, ev.Session); row != nil {
			f.signal(row.WorkItemID, mapped, true)
		}
	case loom.StreamGone:
		if row, _ := f.rowFor(ctx, ev.Session); row != nil {
			f.signal(row.WorkItemID, true, false)
		}
	}
}

// rowFor maps a loom session ID to its active row, re-reading the active rows
// for an ID the mapping lacks at most once per refreshEvery. It is nil for 0
// (a malformed frame), for an ID no active row holds, and for an ID that came
// too soon after the last re-read, which it defers to the next. mapped says this
// call's re-read found an ID an earlier read lacked: loom answers Create only
// once the session runs, so events for it may have been dropped before the
// row held the ID.
func (f *agentFeed) rowFor(ctx context.Context, id int64) (row *model.LoomSession, mapped bool) {
	if id == 0 {
		return nil, false
	}
	if row := f.rows[id]; row != nil {
		return row, false
	}
	if since := f.now().Sub(f.lastRefresh); since < f.timing.refreshEvery {
		f.deferred[id] = struct{}{}
		if f.deferTimer == nil {
			f.deferTimer = time.NewTimer(f.timing.refreshEvery - since)
		}
		return nil, false
	}
	readBefore := !f.lastRefresh.IsZero()
	f.refresh(ctx)
	row = f.rows[id]
	return row, row != nil && readBefore
}

// refresh re-reads the mapping from the active rows. A failed read keeps the
// old mapping; it still counts as a refresh, so an unreadable database is not
// asked again on every event.
func (f *agentFeed) refresh(ctx context.Context) {
	f.lastRefresh = f.now()
	f.refreshes++
	rows, err := f.listActive(ctx)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("listing active agent sessions for loom's stream")
		return
	}
	mapped := make(map[int64]*model.LoomSession, len(rows))
	for i := range rows {
		if id := rows[i].LoomSessionID; id != nil {
			mapped[*id] = &rows[i]
		}
	}
	for id := range f.lastStored {
		if mapped[id] == nil {
			delete(f.lastStored, id)
		}
	}
	f.rows = mapped
}

// settleDeferred ends the wait of the deferred IDs after a re-read. With
// signal set, each one the mapping now holds stores the latest state its
// session events carried, then signals its item's session and turns, since
// what its turns events said is gone; the others are discarded (a foreign
// session, or one already ended). A snapshot settles with signal unset: its
// own states are newer, and it has signalled every item.
func (f *agentFeed) settleDeferred(ctx context.Context, signal bool) {
	for id := range f.deferred {
		row := f.rows[id]
		if row == nil || !signal {
			continue
		}
		if st, ok := f.deferredState[id]; ok {
			f.storeState(ctx, row, id, st)
		}
		f.signal(row.WorkItemID, true, true)
	}
	f.dropDeferred()
}

// dropDeferred forgets the deferred IDs and stops their timer.
func (f *agentFeed) dropDeferred() {
	clear(f.deferred)
	clear(f.deferredState)
	if f.deferTimer != nil {
		f.deferTimer.Stop()
		f.deferTimer = nil
	}
}

// storeState stores st on row unless it is what the feed last stored for id.
// A failed store records nothing, so the same state arriving again is stored
// again instead of leaving the row stale.
func (f *agentFeed) storeState(ctx context.Context, row *model.LoomSession, id int64, st loom.SessionState) {
	if last, ok := f.lastStored[id]; ok && reflect.DeepEqual(last, st) {
		return
	}
	if f.store(ctx, row, st) {
		f.lastStored[id] = st
	}
}

// signal flags session or turns for every subscription of item.
func (f *agentFeed) signal(item uuid.UUID, session, turns bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for sub := range f.subs[item] {
		sub.pending.Session = sub.pending.Session || session
		sub.pending.Turns = sub.pending.Turns || turns
		sub.notify()
	}
}

func (f *agentFeed) setLive(live bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setLiveLocked(live)
}

// setLiveLocked records the stream's state and, when it changed, flags
// LiveChanged for every subscription. The caller holds f.mu.
func (f *agentFeed) setLiveLocked(live bool) {
	if f.live == live {
		return
	}
	f.live = live
	for _, subs := range f.subs {
		for sub := range subs {
			sub.pending.LiveChanged = true
			sub.notify()
		}
	}
}
