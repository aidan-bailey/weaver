# Agent chat live updates Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The open agent chat shows a new turn, a status change and an opened ask within about a second, by relaying loom's integration stream through one shared API connection to the browser over SSE, with today's polling as the fallback.

**Architecture:**
- `loom.Client.Stream` reads loom's `GET /api/v1/integration/stream`.
- A feed inside `AgentSessionService` holds that one connection while any browser listens. It stores each session's state (`applyState`), then wakes per-item subscriptions with coalesced "read again" flags.
- `GET …/agent-session/stream` checks access as the session view does and writes those flags as SSE.
- The web keeps one stream per item per tab, through a ref-counted registry. A signal invalidates the session view and the agents lists, or reloads the turns. The 5 s polls slow to 30 s while the relay says loom's stream is live.

**Tech Stack:** Go (net/http, chi, zerolog), React + TanStack Query, Vitest, Playwright, the Node loom stub.

**Spec:** `docs/superpowers/specs/2026-12-14-agent-chat-live-updates-design.md`

## Global Constraints

- **One upstream.** One loom stream per Weaver API process; loom allows 4 per token and 16 in all, and ends the oldest when a fifth opens.
- **The stream ends nothing.** Nothing the stream says or answers ends a session row: not a 404 for the stream path, not a `gone` event, not a 401. Only the existing reads end a row (`endGone`).
- **Signals only.** Relay signals carry no session data: `session` and `turns` carry `{namespace, project_key, item_number}`, and `ready`/`live` carry `{live}`.
- **Same access as the session view.** Access is `itemFor(…, agentReadRoles)`. With loom off the answer is the existing `loom_not_configured` (503).
- **No new UI strings or error keys.** A stream failure shows nothing to the user.
- **Timings, from the spec:**
  - relay ping every 15 s
  - feed linger 30 s
  - feed retry 1 s doubling to 30 s, and 5 min after a 404 or 401
  - mapping refresh at most once per 1 s
  - loom stream silence watchdog 70 s
  - web silence watchdog 45 s
  - web retry 2 s doubling to 30 s
  - web reconnect after a stable stream (open at least 30 s): 250 ms
  - while live, the 5 s polls (`AGENT_POLL_OPEN_MS`) become 30 s (`AGENT_POLL_IDLE_MS`)
- **Repo rules:**
  - `handler → service → repository`.
  - Wrap errors with `%w`.
  - Log with `log.Ctx(ctx)`, and never log the token or a body.
  - Handler tests go through a chi router wired like `main.go`.
  - Every request and query key of a pane uses `paneNamespace`.
  - Pure web modules must not import `@/api/client`.
- **Commits.** Commit messages start with `[ADEVT-620]` and carry no `Co-Authored-By` trailer (the hook that rejects it isn't installed in loom worktrees). Stage by path only.
- **Edits.** Edit only under this worktree: `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-620-agent-chat-live-up_18f129d9b91c2bb1`.
- **Heavy commands** go through `loom job run` in the foreground, with the pinned toolchain through `nix develop -c`:
  - Go package tests take `--mem 3`.
  - Web tests take `--mem 3`.
  - E2E takes `--lock weaver-e2e --mem 4`, and a targeted Playwright run takes `--workers=2`.

## Review Focus

1. **Many open chats.** Twenty tabs on twenty items must still hold one loom stream. Test: `TestAgentFeed_ManySubscribersShareOneStream` (Task 2).
2. **Loom or the API restarting under an open chat.** A `bye` or a dropped stream must reconnect and resynchronise without a reload: live goes false, then true, and the snapshot signals every subscribed item. Test: `TestAgentFeed_ByeReconnectsAndResyncs` (Task 2).
3. **A burst of turn signals during a long agent turn.** Loom sends `turns` up to 4 times a second. Reads must never overlap, and the last growth must never be dropped. Test: the `createLoadGate` cases in `web/src/utils/agentLive.test.ts` (Task 4), used by `useAgentTurns` (Task 5).
4. **API shutdown with streams open.** `srv.Shutdown` waits for active connections, so ending the feed must end every relay. Tests: `TestAgentFeed_RunEndClosesSubscriptions` (Task 2) and `TestAgentSessionHandler_Stream_EndsWhenFeedStops` (Task 3).
5. **A user who loses access mid-stream.** They must learn only timing. Test: `TestAgentSessionHandler_Stream_SignalsCarryNoSessionData` (Task 3) pins the exact data of each frame.

---

### Task 1: loom client reads the integration stream

**Files:**
- Create: `api/internal/loom/stream.go`
- Modify: `api/internal/loom/client.go` (factor the decode out of `Session`, lines 303–339; add the stream's `http.Client` to `Client` and `New`)
- Test: `api/internal/loom/stream_test.go`

**Interfaces:**
- Produces:
  - `const (StreamSnapshot = "snapshot"; StreamSessionChanged = "session"; StreamTurns = "turns"; StreamGone = "gone"; StreamPing = "ping"; StreamBye = "bye")`
  - `type StreamSession struct { ID int64; State SessionState }`
  - `type StreamEvent struct { Kind string; Sessions []StreamSession; Session int64 }`
    - `Sessions` holds every session for a snapshot, or the one session for a `session` event.
    - `Session` is the ID for `turns` and `gone`.
  - `var ErrStreamUnsupported = errors.New("loom serves no integration stream")`
  - `const StreamHeaderTimeout = 15 * time.Second`, `const StreamIdleTimeout = 70 * time.Second`
  - `func (c *Client) Stream(ctx context.Context, onEvent func(StreamEvent)) error`
  - `func decodeSessionState(ctx context.Context, data []byte) (int64, SessionState, error)`: the body of today's `Session` decode, plus the session's `id`. `Session` then calls it.

- [ ] **Step 1: Write the failing tests** in `api/internal/loom/stream_test.go`, each against an `httptest.Server` that writes `event:`/`data:` frames and flushes:
  - `TestStream_DecodesEvents`
    - The server sends:
      - `snapshot {"build":"x","sessions":[{"session":{"id":7,"status":"Running","group":"working","wait":{"reason":""}},"turns":{"conversation":"c","end":10}}]}`
      - then `session {"session":{"id":7,"status":"Ready","group":"your_turn"},"turns":null}`
      - then `turns {"session":7,"conversation":"c","end":20}`
      - then `gone {"session":7}`
      - then `ping {}`
      - then `bye {}`
    - Assert the events, in order: `{Kind:"snapshot", Sessions:[{ID:7, State.Status:"Running", State.Group:"working"}]}`, `{Kind:"session", Sessions:[{ID:7, State.Status:"Ready"}]}`, `{Kind:"turns", Session:7}`, `{Kind:"gone", Session:7}`, `{Kind:"ping"}`, `{Kind:"bye"}`.
    - Assert `Stream` returns nil after `bye`.
    - Assert the request carried `Authorization: Bearer secret` and `Accept: text/event-stream`.
  - `TestStream_StatusMapping`: 404 → `errors.Is(err, ErrStreamUnsupported)` and **not** `ErrNotFound`; 401 → `ErrUnauthorized`; 503 → `ErrUnreachable`.
  - `TestStream_EOFIsNil`: the server sends a snapshot and closes; `Stream` returns nil.
  - `TestStream_ContextCancelReturnsCtxErr`: cancel after the snapshot; `errors.Is(err, context.Canceled)`.
  - `TestStream_OutlivesDefaultTimeout`: the client's `streamIdle` is the default. The server sends `ping` every 200 ms for `DefaultTimeout`+1 s, then `bye`; it must return nil. Mark it slow in the comment (`-short` skips it).
  - `TestStream_SilenceIsUnreachable`: the client's `streamIdle` is set to 300 ms. The server sends the headers, then nothing; `Stream` returns `ErrUnreachable` within 2 s.
  - `TestStream_UndecodableDataIsSkipped`: a `session` whose data is `not json`, then `bye`. Only `bye` reaches `onEvent`, and the return is nil.

- [ ] **Step 2: Run and see them fail**
  Run: `loom job run -d "loom stream tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/loom/ -race -run TestStream'`
  Expected: FAIL, `c.Stream undefined`.

- [ ] **Step 3: Implement**
  - Factor `decodeSessionState` out of `Session`, decoding `id` too. `TestSession*` must stay green unchanged.
  - Add to `Client`:
    - `streamHTTP`: `&http.Client{Transport: t}`, where `t` is `http.DefaultTransport.(*http.Transport).Clone()` with `ResponseHeaderTimeout = StreamHeaderTimeout`, and no `Timeout`
    - `streamIdle time.Duration`, set to `StreamIdleTimeout` in `New`
  - `Stream` builds the request like `do`, with the same `/api/v1` base and `GET /integration/stream`.
    - A non-2xx answer maps through: 404 → `ErrStreamUnsupported`; anything else through `statusError`.
    - A dial failure wraps `ErrUnreachable`.
  - Parse frames line by line with `bufio.Reader` on the body, collecting `event:` and `data:` until a blank line.
  - A watchdog (`time.AfterFunc(c.streamIdle, cancel)`) cancels the request's own context; it is reset on every successful `Read` of the body. A cancel by the watchdog returns `fmt.Errorf("%w: loom's stream went silent", ErrUnreachable)`, and a cancel of the caller's `ctx` returns `ctx.Err()`.
  - `onEvent` runs on the reading goroutine.
  - An unknown event name is skipped. Data that won't decode is skipped with `log.Ctx(ctx).Warn()`, naming the event and not the data.

- [ ] **Step 4: Run and see them pass**
  Run: `loom job run -d "loom package tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/loom/ -race'`
  Expected: PASS (all `TestStream_*` and the existing `TestSession*`).

- [ ] **Step 5: Commit**
  `git add api/internal/loom/stream.go api/internal/loom/stream_test.go api/internal/loom/client.go && git commit -m "[ADEVT-620] loom client reads the integration stream" -- api/internal/loom/stream.go api/internal/loom/stream_test.go api/internal/loom/client.go`

---

### Task 2: the feed — one upstream, store-then-signal, per-item subscriptions

**Files:**
- Create: `api/internal/service/agent_feed.go`
- Modify: `api/internal/service/agent_session.go` (the `LoomStreamer` interface beside `LoomClient` at line 125, `AgentSessionDeps.Stream`, `AgentSessionService.feed`, building it in `NewAgentSessionService`, `RunFeed`, `Subscribe`)
- Test: `api/internal/service/agent_feed_test.go`

**Interfaces:**
- Consumes: Task 1's `loom.StreamEvent`, `loom.StreamSession`, the `loom.Stream*` kinds, `loom.ErrStreamUnsupported`, `loom.ErrUnauthorized`.
- Produces:
  - `type LoomStreamer interface { Stream(ctx context.Context, onEvent func(loom.StreamEvent)) error }`
  - `AgentSessionDeps.Stream LoomStreamer`: optional. The server sets it; when it is unset (the worker, and most tests), `Subscribe` answers `errLoomNotConfigured()`.
  - `type AgentFeedPending struct { LiveChanged, Live, Session, Turns bool }`
  - `type AgentFeedSubscription struct` with:
    - `Live() bool`: whether loom's stream is connected now
    - `Wake() <-chan struct{}`: buffered 1, sent to without blocking whenever a flag is set
    - `Done() <-chan struct{}`: closed when the feed stops
    - `Take() AgentFeedPending`: returns and clears the flags; `Live` is the current value
    - `Close()`: idempotent; unsubscribes
  - `func (s *AgentSessionService) RunFeed(ctx context.Context)`: blocks until `ctx` ends and returns at once with no feed.
  - `func (s *AgentSessionService) Subscribe(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (*AgentFeedSubscription, error)`
- Internals, by decision:
  - `type agentFeed struct`, built in `NewAgentSessionService` when `d.Stream != nil`, holding the streamer, `s.sessions.ListActive`, `s.applyState` and `s.now`.
  - `agentFeedTiming{linger, retryMin, retryMax, retryRefused, refreshEvery}`, defaults 30 s, 1 s, 30 s, 5 min, 1 s. Service tests set it in-package.
  - The subscribers are a `map[uuid.UUID]map[*AgentFeedSubscription]struct{}` keyed by work item ID.
  - The mapping is `map[int64]*model.LoomSession` from `ListActive`, by `*LoomSessionID`.
  - `lastStored map[int64]loom.SessionState`.

- [ ] **Step 1: Write the failing tests** in `agent_feed_test.go`.
  - The fake streamer's `Stream` records each call, then reads `loom.StreamEvent`s from a channel the test feeds and calls `onEvent`. It returns the error the test sends on a second channel, or `ctx.Err()` when cancelled.
  - The fake sessions repository returns active rows with `LoomSessionID` set and counts `ListActive` calls. Reuse the package's existing fake repository if one fits, and add `UpdateState` recording.
  - The tests run `RunFeed` in a goroutine with short timings (linger 50 ms, retries 10 ms, refused 10 ms, refreshEvery 20 ms), cancelled in `t.Cleanup`, and assert with a bounded wait of at most 2 s.
  - The tests:
    - `TestAgentFeed_StoresStateBeforeSignalling`. A `session` event for loom ID 42 (item A) with status `Ready`. When `Wake` fires, `UpdateState` has already recorded `Ready` for that row, and `Take()` is `{Session:true}`.
    - `TestAgentFeed_TurnsSignalsOnlyThatItem`. A `turns` event for item A's session gives A `{Turns:true}`; the subscriber of item B gets no wake.
    - `TestAgentFeed_UnknownSessionRefreshesMappingOnce`. A `session` for loom ID 99, which no row holds, makes exactly one extra `ListActive` call. A second unknown event within `refreshEvery` makes none.
      - Then a row for 99 is added to the fake, and an event for it after `refreshEvery` signals that row's item.
    - `TestAgentFeed_SnapshotSignalsEverySubscribedItem`. The snapshot holds both sessions. After it, A and B each get `{LiveChanged:true, Live:true, Session:true, Turns:true}` (possibly over two `Take`s; assert the union).
    - `TestAgentFeed_UnchangedStateIsNotStoredAgain`. Two `session` events with an identical `State` give one `UpdateState` call and two signals.
    - `TestAgentFeed_UnsupportedAndGoneEndNothing`:
      - the streamer first returns `loom.ErrStreamUnsupported`; then a `gone` for item A's session and a `loom.ErrUnauthorized`
      - every row's `EndedAt` stays nil, and no `End`/`EndGone` is called
      - `gone` gives A `{Session:true}`
      - after the 404, `Live()` is false and the next `Stream` call waits at least `retryRefused`
    - `TestAgentFeed_ManySubscribersShareOneStream`. Twenty subscriptions on twenty items make the streamer record exactly one open call.
    - `TestAgentFeed_ByeReconnectsAndResyncs`. A snapshot, then `Stream` returns nil (a `bye`). The subscriber sees `LiveChanged` with `Live:false`, then a second `Stream` call, then `LiveChanged` with `Live:true` and `Session`, `Turns` after the second snapshot.
    - `TestAgentFeed_LingersThenCloses`. The last `Close()` cancels the stream's context after `linger`, not before (assert it is still open at linger/2). A new subscription opens a new call.
    - `TestAgentFeed_RunEndClosesSubscriptions`. Cancelling `RunFeed`'s context closes `Done()` on every open subscription.
    - `TestAgentSessionService_Subscribe_Access`:
      - no `Stream` dep → `loom_not_configured`
      - a non-member → `model.ErrNotFound`
      - a customer → `model.ErrForbidden`
      - a viewer → a subscription
      - an item with no session → a subscription, not `agent_session_not_found`

- [ ] **Step 2: Run and see them fail**
  Run: `loom job run -d "agent feed tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race -run "TestAgentFeed|TestAgentSessionService_Subscribe"'`
  Expected: FAIL, `undefined: AgentFeedSubscription`.

- [ ] **Step 3: Implement**
  - **Run loop:**
    - wait until some item has a subscriber
    - open `Stream` on a child context
    - while it runs, a watcher cancels that context once the subscribers have been zero for `linger`
    - when `Stream` returns:
      - set live false and wake everyone with `LiveChanged`
      - if `ctx` has ended, close every `Done` and return
      - if the linger cancelled it, go back to waiting
      - otherwise wait out the backoff, then reopen (dropping to waiting if the subscribers reach zero meanwhile)
  - **Backoff:**
    - `retryRefused` after `ErrStreamUnsupported` or `ErrUnauthorized`
    - otherwise `retryMin`, doubling to `retryMax`, and reset to `retryMin` once a snapshot has arrived on the connection
    - log each failure once per state change with `log.Ctx(ctx).Warn()` (a 404 logs "loom serves no integration stream; the agent chat polls")
  - **`onEvent`:**
    - **snapshot:** refresh the mapping from `ListActive`, store each mapped session, set live true, then flag `Session` and `Turns` for every subscribed item
    - **session:** map (refreshing at most once per `refreshEvery`), store, then flag `Session`
    - **turns:** map, then flag `Turns`
    - **gone:** map, then flag `Session` only
  - **"Store"** means `s.applyState(ctx, row, st)` when `st` differs (`reflect.DeepEqual`) from `lastStored[id]`. Never call `end`, `endGone` or any close step from the feed.
  - **Locking.** Hold the feed's mutex only around the maps and the flags, never around `ListActive`, `applyState` or `Stream`.
  - **`Subscribe`:** `errLoomNotConfigured()` when `!s.Enabled()` or `s.feed == nil`. Then `s.itemFor(ctx, info, projectKey, itemNumber, agentReadRoles)`, then subscribe by `item.ID`.

- [ ] **Step 4: Run and see them pass**
  Run: `loom job run -d "service tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race'`
  Expected: PASS, the existing service tests included.

- [ ] **Step 5: Commit**
  `git commit -m "[ADEVT-620] Agent feed: one loom stream, state stored before each item's signal" -- api/internal/service/agent_feed.go api/internal/service/agent_feed_test.go api/internal/service/agent_session.go` (after `git add` of the same paths).

---

### Task 3: the relay route and its wiring

**Files:**
- Modify: `api/internal/handler/agent_session.go`
  - add `heartbeat time.Duration` to `AgentSessionHandler`, set to `agentStreamHeartbeat = 15 * time.Second` in `NewAgentSessionHandler`
  - add the `Stream` handler and `agentStreamItem`
- Modify: `api/cmd/server/main.go`
  - `agentDeps.Stream = loomClient` inside the `if loomCfg != nil` block at line 459 (server only; the worker never sets it)
  - `r.Get("/stream", agentSessions.Stream)` in the `PathAgentSession` route group at line 1237
  - `go agentSessionService.RunFeed(ctx)` beside the `loomWeaver` goroutine at line 1426
- Test: `api/internal/handler/agent_session_test.go` (add `r.Get("/stream", e.h.Stream)` to `ashEnv.serve`'s route group, and a fake `service.LoomStreamer`)

**Interfaces:**
- Consumes: Task 2's `Subscribe`, `RunFeed`, `AgentFeedSubscription`, `AgentFeedPending`, `LoomStreamer`.
- Produces: `func (h *AgentSessionHandler) Stream(w http.ResponseWriter, r *http.Request)`, serving `GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session/stream`.
  - Frames, exactly:
    - `event: ready\ndata: {"live":<bool>}\n\n` first
    - `event: live\ndata: {"live":<bool>}\n\n`
    - `event: session\ndata: {"namespace":"<route namespace>","project_key":"<key>","item_number":<n>}\n\n`
    - `event: turns\ndata: <same>\n\n`
    - `: ping\n\n` every `h.heartbeat`
  - Within one `Take`, the order is `live`, then `session`, then `turns`.

- [ ] **Step 1: Write the failing tests.**
  - Streaming tests use `httptest.NewServer` around the router that `ashEnv.serve` builds (factor the router build into `func (e *ashEnv) router(info *model.AuthInfo) http.Handler`), because a `ResponseRecorder` cannot stream.
  - An env built with a fake streamer has `RunFeed` started on a context cancelled in `t.Cleanup`.
  - The tests:
    - `TestAgentSessionHandler_Stream_Access`, with `e.serve`:
      - no auth → 401
      - a customer → 403
      - a non-member → 404
      - a bad item number → 400
      - loom off → 503 with `loom_not_configured`
    - `TestAgentSessionHandler_Stream_RelaysSignals`:
      - a viewer opens the stream, and the first frame is `ready` with `{"live":false}`
      - the fake streamer sends a snapshot for the item's session → frames `live {"live":true}`, then `session`, then `turns`
      - then a `turns` event → one `turns` frame
      - the response's `Content-Type` is `text/event-stream`, and it carries `X-Accel-Buffering: no`
    - `TestAgentSessionHandler_Stream_SignalsCarryNoSessionData`: the `session` and `turns` frames' data equal exactly `{"namespace":"acme","project_key":"PROJ","item_number":23}`, and no frame contains `status`.
    - `TestAgentSessionHandler_Stream_Pings`: with `e.h.heartbeat = 50 * time.Millisecond`, a `: ping` line arrives within 1 s.
    - `TestAgentSessionHandler_Stream_EndsWhenFeedStops`: cancelling `RunFeed`'s context ends the response body (EOF) within 1 s.
    - `TestAgentSessionHandler_Stream_EndsWhenClientLeaves`: serve one request through `e.router(viewer)` into an `httptest.NewRecorder()` on a goroutine, with a cancellable request context. Cancelling it makes `ServeHTTP` return within 1 s. Only the return is asserted: the recorder's body is not read concurrently, and the deferred `Close` is covered by `TestAgentFeed_LingersThenCloses`.

- [ ] **Step 2: Run and see them fail**
  Run: `loom job run -d "agent session handler tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -race -run TestAgentSessionHandler_Stream'`
  Expected: FAIL, `e.h.Stream undefined`.

- [ ] **Step 3: Implement `Stream`**
  - Start with `agentRequest`, then `h.svc.Subscribe` (errors through `handleAgentSessionError`), then `defer sub.Close()`.
  - Then follow the assistant's `stream` (`api/internal/handler/assistant.go:307-375`):
    - `http.NewResponseController(w).SetWriteDeadline(time.Time{})`, tolerating `http.ErrNotSupported`
    - headers `Content-Type: text/event-stream`, `Cache-Control: no-cache`, `Connection: keep-alive`, `X-Accel-Buffering: no`
    - write `ready` and flush
    - loop over `r.Context().Done()`, `sub.Done()`, `sub.Wake()` and the ping ticker, flushing after each write, and returning on any write or flush error
  - Wire `main.go` as listed under Files.

- [ ] **Step 4: Run and see them pass, and build the server**
  Run: `loom job run -d "handler tests and server build" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -race && go build ./cmd/...'`
  Expected: PASS and a clean build.

- [ ] **Step 5: Commit**
  `git commit -m "[ADEVT-620] Relay each item's loom signals to the browser as SSE" -- api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/cmd/server/main.go` (after `git add` of the same paths).

---

### Task 4: web pure modules — frames, registry, load gate, poll rates

**Files:**
- Create: `web/src/utils/agentLive.ts`, `web/src/utils/agentLive.test.ts`
- Modify: `web/src/utils/agentSession.ts` (add `agentStreamPollMs` beside `agentPollMs`, line 129), `web/src/utils/agentSession.test.ts`

**Interfaces:**
- Consumes: `SSEFrame` from `web/src/utils/sseParser.ts`. Nothing may import `@/api/client`.
- Produces (`agentLive.ts`):
  - `export type AgentLiveSignal = { kind: 'ready' | 'live'; live: boolean } | { kind: 'session' } | { kind: 'turns' }`
  - `export function parseAgentLiveFrame(frame: SSEFrame): AgentLiveSignal | null`
  - `export const AGENT_STREAM_IDLE_MS = 45000`, `AGENT_STREAM_STABLE_MS = 30000`, `AGENT_STREAM_RECONNECT_MS = 250`, `AGENT_STREAM_RETRY_MS = 2000`, `AGENT_STREAM_RETRY_MAX_MS = 30000`
  - `export function agentStreamDelay(failures: number): number`
  - `export function agentLiveKey(projectKey: string, itemNumber: number, namespace?: string): string`
  - `export interface AgentLiveState { live: boolean; turns: number }`
  - `export const NO_AGENT_LIVE: AgentLiveState`: frozen `{ live: false, turns: 0 }`
  - `export interface AgentLiveRegistry { acquire(key: string, start: () => () => void): () => void; get(key: string): AgentLiveState; setLive(key: string, live: boolean): void; bumpTurns(key: string): void; subscribe(listener: () => void): () => void }`
  - `export function createAgentLiveRegistry(): AgentLiveRegistry`
  - `export interface LoadGate { begin(follow: boolean): boolean; end(): boolean }`
  - `export function createLoadGate(): LoadGate`
- Produces (`agentSession.ts`): `export function agentStreamPollMs(ms: number | false, streamLive: boolean): number | false`

- [ ] **Step 1: Write the failing tests.**
  - `parseAgentLiveFrame`:
    - `{event:'ready', data:'{"live":true}'}` → `{kind:'ready', live:true}`
    - `live` with `{"live":false}` → `{kind:'live', live:false}`
    - `session` and `turns` with item data → `{kind:'session'}` / `{kind:'turns'}`
    - `ready` with data `nope` → null
    - an unknown event → null
  - `agentStreamDelay`: 0 → 250, 1 → 2000, 2 → 4000, 3 → 8000, 5 → 30000, 9 → 30000.
  - `agentLiveKey('PROJ', 3)` → `'/PROJ/3'`, and `agentLiveKey('PROJ', 3, 'acme')` → `'acme/PROJ/3'`.
  - The registry:
    - `acquire` twice on one key calls `start` once
    - the first release leaves it running, and the second calls the stop function once
    - calling a release twice is a no-op
    - `get` of an unknown key is `NO_AGENT_LIVE` (same identity)
    - `get` returns the same object until `setLive` changes the value or `bumpTurns` runs
    - `setLive(k, true)` on a held key notifies a listener once, and the same value again doesn't
    - `bumpTurns` increments and notifies
    - after the last release, `get(k)` is `NO_AGENT_LIVE`, and `setLive` and `bumpTurns` on it do nothing and notify no one
  - `createLoadGate`:
    - `begin(false)` → true
    - `begin(true)` while in flight → false, and then `end()` → true (a follow-up is owed)
    - `begin(true)` → true, then `end()` → false
    - `begin(false)` while in flight → false, then `end()` → false
  - `agentStreamPollMs`:
    - `(5000, true)` → 30000
    - `(5000, false)` → 5000
    - `(false, true)` → false
    - `(30000, true)` → 30000
    - `(60000, true)` → 60000

- [ ] **Step 2: Run and see them fail**
  Run: `loom job run -d "web unit tests (agentLive)" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentLive.test.ts src/utils/agentSession.test.ts'`
  Expected: FAIL, the module is not found.

- [ ] **Step 3: Implement.**
  - `agentStreamDelay(n)` is 250 for 0, else `min(2000·2^(n−1), 30000)`.
  - `agentStreamPollMs` returns `max(ms, AGENT_POLL_IDLE_MS)` when live and `ms` is a number, else `ms`.
  - Registry states are immutable objects, replaced on change, so `useSyncExternalStore` sees stable snapshots.

- [ ] **Step 4: Run and see them pass**
  Same command. Expected: PASS.

- [ ] **Step 5: Commit**
  `git commit -m "[ADEVT-620] Web: live-stream frames, registry, load gate and poll rates" -- web/src/utils/agentLive.ts web/src/utils/agentLive.test.ts web/src/utils/agentSession.ts web/src/utils/agentSession.test.ts`

---

### Task 5: web stream client, hooks and wiring

**Files:**
- Modify: `web/src/api/agentSessions.ts` (add `AgentStreamError` and `streamAgentSession`, beside `getAgentTurns` at line 338)
- Create: `web/src/hooks/agentLiveStore.ts` (the tab's registry and `useAgentLiveState`), `web/src/hooks/useAgentLive.ts` (`useAgentLiveStream` and the loop)
- Modify:
  - `web/src/hooks/useAgentSession.ts`: `useAgentSession`'s `refetchInterval` (line 65), and `useAgentTurns` (lines 426–468)
  - `web/src/components/agent/AgentSessionPane.tsx`: acquire the stream (line ~47)
  - `web/src/hooks/useRefreshStaleAgentRows.ts`: acquire the stream for the dock's shown item

**Interfaces:**
- Consumes: Task 4's `parseAgentLiveFrame`, `agentStreamDelay`, `AGENT_STREAM_*`, `agentLiveKey`, `createAgentLiveRegistry`, `AgentLiveState`, `createLoadGate`, `agentStreamPollMs`; Task 3's route and frames.
- Produces:
  - `export class AgentStreamError extends Error { status: number }`, where 0 means it went silent or the network failed
  - `export async function streamAgentSession(projectKey: string, itemNumber: number, namespace: string | undefined, onFrame: (f: SSEFrame) => void, signal: AbortSignal): Promise<void>`
  - `export const agentLive: AgentLiveRegistry` and `export function useAgentLiveState(projectKey: string, itemNumber: number, namespace?: string): AgentLiveState` (in `agentLiveStore.ts`, which must not import `useAgentSession.ts`)
  - `export function useAgentLiveStream(item: { projectKey: string; itemNumber: number; namespace?: string } | null): void` (in `useAgentLive.ts`)

- [ ] **Step 1: Implement `streamAgentSession`.**
  - Model it on `streamAssistantEvents` (`web/src/api/assistant.ts:148-177`): `fetch` of `/api/v1${sessionPath(...)}/stream` with `Authorization: Bearer ${getToken()}` and `Accept: text/event-stream`.
  - `!res.ok` throws `AgentStreamError(res.status)`.
  - Feed `createSSEParser(onFrame)`.
  - The read loop owns an `AbortController` chained to `signal`. A timer of `AGENT_STREAM_IDLE_MS`, reset on every chunk (pings included), aborts it and throws `AgentStreamError(0)`.
  - A clean end returns.

- [ ] **Step 2: Implement the hooks.**
  - **`useAgentLiveState`** is `useSyncExternalStore(agentLive.subscribe, () => agentLive.get(key))`.
  - **`useAgentLiveStream(item)`**: an effect on `[key, qc]` (key from `agentLiveKey`; a null item does nothing) calls `agentLive.acquire(key, start)` and returns the release. `start` runs a loop with an `AbortController` and returns its abort.
  - **The loop's signals:**
    - `ready`/`live` → `agentLive.setLive(key, live)`
    - `session` → `qc.invalidateQueries({ queryKey: agentSessionQueryKey(projectKey, itemNumber, namespace), exact: true })`, then `MY_AGENTS_KEY` and `NEEDS_YOU_KEY`. The `exact` matters: the view's key prefixes the documents, archives and launch-options keys, which must not refetch on each signal.
    - `turns` → `agentLive.bumpTurns(key)`
  - **The loop's end of a stream:**
    - `setLive(key, false)`
    - a 4xx `AgentStreamError` stops the loop until remount
    - otherwise `failures = openedFor >= AGENT_STREAM_STABLE_MS ? 0 : failures + 1`, and wait `agentStreamDelay(failures)` before reconnecting
    - nothing is shown or logged to the user
  - **`useAgentSession`:** `refetchInterval: (q) => agentStreamPollMs(opts.refetchMs ?? agentPollMs(q.state.data, opts.tabOpen), live)`, with `live` from `useAgentLiveState(projectKey, itemNumber, opts.namespace)`. This also slows `DockPin`'s fixed `refetchMs`.
  - **`useAgentTurns`:**
    - replace `inFlight` with a `createLoadGate()` held in a ref; `load(kind)` calls `gate.begin(kind === 'refresh')`
    - in `finally`, `if (gate.end()) load('refresh')`
    - read `const { live: streamLive, turns } = useAgentLiveState(projectKey, itemNumber, namespace)`
    - the interval runs, as today, only while the hook's own `live` parameter (the session is Running) is true, now at `agentStreamPollMs(AGENT_POLL_OPEN_MS, streamLive)`
    - an effect on `turns` calls `load('refresh')` whenever it changes after mount (skip the first value with a ref, as the `signature` effect in `AgentConversation.tsx:55-61` does)
  - **Acquiring:**
    - `AgentSessionPane` calls `useAgentLiveStream(loomEnabled ? { projectKey, itemNumber, namespace: ns } : null)`, `ns` being its `paneNamespace` value.
    - `useRefreshStaleAgentRows` calls `useAgentLiveStream(item ? { projectKey: item.projectKey, itemNumber: item.itemNumber, namespace: paneNamespace(item.namespace, activeNamespace?.slug) } : null)`. Both hold the same key, so the dock opens one stream.

- [ ] **Step 3: Lint, typecheck and unit-test the web**
  Run: `loom job run -d "web lint typecheck vitest" --mem 3 -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`
  Expected: PASS.

- [ ] **Step 4: Commit**
  `git commit -m "[ADEVT-620] Web: the open agent chat listens to its item's stream" -- web/src/api/agentSessions.ts web/src/hooks/agentLiveStore.ts web/src/hooks/useAgentLive.ts web/src/hooks/useAgentSession.ts web/src/components/agent/AgentSessionPane.tsx web/src/hooks/useRefreshStaleAgentRows.ts` (after `git add` of the same paths).

---

### Task 6: the loom stub's stream and the E2E specs

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs`
  - the header comment (lines 1–83) gains the stream and the two hooks
  - add the stream route and its flush loop
  - add `POST /__stub/sessions/{id}/turns` and `PUT /__stub/sessions/{id}/state`
- Modify: `test/e2e/lib/loom.ts` (add `pushStubTurn` and `setStubState` beside `appendStubJobLog`, line 303)
- Create: `test/e2e/tests/workitems/agents-dock-live.spec.ts` (the `chromium` project)
- Modify: `test/e2e/tests/workitems/agents-dock-namespace.spec.ts` (the `namespace` project)

**Interfaces:**
- Consumes: Task 3's route and Task 5's UI behaviour; `setUpAgentItem`, `startAgentAndWait`, `sendAgentReply`, `loomSessionId` from `test/e2e/lib/loom.ts`; the dock-opening steps the existing `agents-dock.spec.ts` uses.
- Produces:
  - `export async function pushStubTurn(request: APIRequestContext, id: number, text: string): Promise<void>`, which POSTs `{text}`
  - `export async function setStubState(request: APIRequestContext, id: number, state: { status?: string; group?: string; verdict?: string; ask?: boolean }): Promise<void>`, which PUTs the state

- [ ] **Step 1: Extend the stub.**
  - **The stream route.** `GET /api/v1/integration/stream`, behind the existing bearer check:
    - headers `Content-Type: text/event-stream`, `Cache-Control: no-store`
    - write `snapshot {build:'stub', sessions:[{session: view(s), turns: {conversation:`conv-${s.id}`, end: s.turns.length}}]}` for every session in `sessions`
    - hold the response in a `streams` set, removed on `close`
  - **A 100 ms `setInterval` flush**, while any stream is open, sends to every stream:
    - `session {session: view(s), turns: {...}}` when `JSON.stringify(view(s))` differs from what it last sent for that ID
    - `turns {session, conversation, end}` when `s.turns.length` differs
    - `gone {session}` for an ID it sent that `sessions` no longer holds
    - `ping {}` every 20 s
  - **Turns hook.** `POST /__stub/sessions/{id}/turns {text}` calls `addTurn(s, text, `Pushed: ${text}`)` and changes nothing else (not `status`, `lastMessage` or `since`).
  - **State hook.** `PUT /__stub/sessions/{id}/state` sets whichever of `status`, `group` and `verdict` it is given; `ask: true` reopens `ask-1` with `QUESTION`, and `ask: false` clears the asks.
  - **Errors.** An unknown session answers 404; a body that won't parse answers 400.

- [ ] **Step 2: Write `agents-dock-live.spec.ts`.**
  - Each test sets `test.setTimeout(60_000)`, starts the item's agent with `startAgentAndWait`, opens the item's agent chat in the dock as `agents-dock.spec.ts` does, and arms `page.waitForResponse((r) => r.url().includes('/agent-session/stream'))` before the `goto`.
  - The tests:
    - `a pushed turn shows in the open chat without a poll`:
      - the session is left waiting on its question (status `Prompting`, never Running, so `useAgentTurns` never polls)
      - `pushStubTurn(id, 'from the stream')`
      - expect `page.getByText('Pushed: from the stream')` visible with `timeout: 3000`
    - `a status change reaches the chat and the dock list`:
      - `sendAgentReply(..., 'hello')` (Ready, `your_turn`), then open the chat
      - `setStubState(id, { status: 'Running', group: 'working' })`
      - within 3 s, the pane's status badge and the item's row in the dock's agents list read the `agent.status.working` text
      - `your_turn` → `working` leaves `isWaitingOnUser` unchanged, so only the stream refreshes the list inside its 30 s poll
    - `an opened ask shows in the needs-you box`:
      - after a reply (no open ask), `setStubState(id, { ask: true, status: 'Prompting', group: 'needs_you', verdict: 'needs_you' })`
      - expect the question text `Which approach should I take?` visible within 3 s
    - `with the relay down, or loom without a stream, the chat polls and says nothing`. Two cases in a loop, each routed before the `goto` with `page.route('**/agent-session/stream', …)`:
      - fulfil 503 with JSON `{"error":{"code":"unavailable","message":"x"}}`
      - fulfil 200 with `contentType: 'text/event-stream'` and body `event: ready\ndata: {"live":false}\n\n`
      - in each: `sendAgentReply(..., '[e2e] busy')` (Running), open the chat, await the routed response, then `pushStubTurn`, and expect the pushed text visible within 12 s (the 5 s poll)
      - expect the dock to hold no `getByRole('alert')` and no `agent.turns.loadFailed` text

- [ ] **Step 3: Add the namespace case** to `agents-dock-namespace.spec.ts`.
  - The test is `a pane of another namespace's item streams that item`, built from the existing test's setup.
  - Arm `page.waitForRequest((r) => r.url().includes(`/api/v1/${slug}/projects/${project.key}/items/${item.item_number}/agent-session/stream`))`, with `slug` being the item's namespace slug, before opening the pane. Await it.
  - Then `pushStubTurn(id, 'other namespace')`, and expect `Pushed: other namespace` within 3 s.

- [ ] **Step 4: Run the new specs in a stack of your own** (procedure `docs/claude/e2e-one-spec-docker.md`; the namespace spec runs under `--project=namespace`, not `chromium`).
  Run: `loom job run -d "E2E agents-dock-live" --lock weaver-e2e --mem 4 -- sh -c '<the guide procedure for tests/workitems/agents-dock-live.spec.ts and tests/workitems/agents-dock-namespace.spec.ts, with --workers=2>'`
  Expected: every test passes. Then check the pushed-turn test fails against the old stub (no stream route); the guide's stub-restart trick does this cheaply.

- [ ] **Step 5: Commit**
  `git commit -m "[ADEVT-620] Loom stub streams; E2E for pushed turns, state, asks and the polling fallback" -- test/e2e/stubs/loom/server.mjs test/e2e/lib/loom.ts test/e2e/tests/workitems/agents-dock-live.spec.ts test/e2e/tests/workitems/agents-dock-namespace.spec.ts` (after `git add` of the same paths).

---

### Task 7: docs, the rule, and the full gates

**Files:**
- Modify:
  - `docs/ARCHITECTURE.md`: a bullet in "Loom agent sessions", after the relay bullet at line 670
  - `CLAUDE.md`: a rule in "Always / Never". `api/CLAUDE.md` and `web/CLAUDE.md` have under 20 bytes of budget left.

- [ ] **Step 1: Write the `ARCHITECTURE.md` bullet**, covering:
  - `…/agent-session/stream` (`AgentSessionHandler.Stream`) and its frames
  - the feed in `api/internal/service/agent_feed.go`:
    - one loom stream per API process, opened while a browser listens and kept 30 s after
    - state stored before each signal
    - a 404 means an older loom, after which the chat polls and the feed retries every 5 min
    - nothing ends a row
  - the web registry in `web/src/hooks/agentLiveStore.ts`, with one stream per item per tab and the polls slowed to 30 s while live

- [ ] **Step 2: Add the root rule.**
  > **Read loom's integration stream only through the API's feed (`AgentSessionService.RunFeed`), one connection per Weaver, never per request or per browser; and end no session row on anything it says or answers.** Loom allows 4 streams per token and ends the oldest when a fifth opens, and a 404 there is an older loom. **Enforced** by `TestAgentFeed_ManySubscribersShareOneStream` and `TestAgentFeed_UnsupportedAndGoneEndNothing`.

  Keep the root file under 150 lines and 16,000 bytes.

- [ ] **Step 3: Docs lint**
  Run: `loom job run -d "lint-docs" --mem 3 -- nix develop -c make lint-docs`
  Expected: PASS, and both test names resolve.

- [ ] **Step 4: Full unit gates**
  Run: `loom job run -d "make test" --mem 4 -- nix develop -c sh -c 'GOFLAGS=-p=2 make test'`
  Expected: PASS.

- [ ] **Step 5: Full E2E**
  Run: `loom job run -d "make test-e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`
  Expected: PASS. Every existing spec now runs with the stub's stream live, so a spec that leaned on a 5 s poll for a change the stub never streams would show here.

- [ ] **Step 6: Commit**
  `git commit -m "[ADEVT-620] Docs: the agent live stream and its one-upstream rule" -- docs/ARCHITECTURE.md CLAUDE.md`
