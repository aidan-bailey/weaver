# Agent chat: live updates from loom's stream (ADEVT-620)

Short design. Status: approved by the owner in the session on 2026-12-14.

## Intent

The agent chat learns what its session is doing by polling. `useAgentTurns` reads the turns every 5 s while the session is Running, the session view is read every 5 s while the dock shows it (`AGENT_POLL_OPEN_MS`), and the worker reads every session's state from loom every 30 s. An agent's reply, its question and the end of its turn all arrive late, while the assistant panel beside it streams. Loom now pushes changes on its integration stream (ADEVT-619). Weaver should relay them to the open chat, so a turn, a status change or an opened ask shows within about a second. Polling stays as a slow fallback, and as the only path against a loom without the stream.

## Goals

- A new agent turn shows in the open chat within about a second, without waiting for a poll.
- A status change and an opened ask update the chat, the dock's badge and the needs-you box as quickly.
- With the stream down, or loom too old, the chat falls back to today's polling and says nothing alarming.
- A pane of another namespace's item streams that item (`paneNamespace`).
- The signals are shaped so ADEVT-522's later per-user stream can carry them unchanged.

## Non-goals

- A per-user stream for the whole app, NATS, web push or a service worker (ADEVT-522).
- Retiring the worker's 30 s state sync (`AgentSessionService.Sync`). It stays as it is.
- Live updates for any surface but the open agent chat: the Board, the List, the Feed page and the Inbox keep their polls.
- Showing a sent message at once (ADEVT-610), or loom's undelivered message list (ADEVT-616).

## Anti-goals

- More than one loom stream per Weaver install. Loom allows 4 per token and 16 in all, and ends the oldest when a fifth opens, so a stream per browser tab would cut other tabs off.
- Ending a session's row because of anything the stream says or answers: a 404 for the stream path (an older loom), a `gone` event, or a token refusal. Only the existing reads end a row, through `endGone`.
- A user who can't read the item getting anything from the relay, or a user who loses access mid-stream getting more than timing.
- A warning, error line or toast when the stream is unavailable.

## Constraints

- Loom's stream (`GET /api/v1/integration/stream` on the integration listener, bearer only): the first event is `snapshot {build, sessions: [{session, turns}]}`. After it come `session {session, turns}` (the session appeared, or its status, group, wait or asks changed), `turns {session, conversation, end}` (the transcript grew, or a new conversation began), `gone {session}`, `ping {}` every 20 s and `bye {}` when loom stops. The `session` object has the same shape as loom's session route answer. Frames are `event:`/`data:` with no `id`, and nothing is replayed, so a reconnect compares the new snapshot with what it holds. Types: `FeedSnapshot`, `FeedSession`, `FeedTurns`, `FeedGone` in loom's `docs/specs/web-api.md`.
- An older loom answers 404 for the path (its integration mux has no such route). A loom whose stream limits are full, or that is stopping, answers 503. A refused token is 401.
- `loom.Client`'s `http.Client`s have a total `Timeout` (15 s by default), which would cut a long-lived stream. The stream needs a client with no total timeout, bounded instead by a connect/header timeout and a silence watchdog.
- Weaver runs one API process per install. The assistant's hub is already in memory on that assumption, and this relay's hub is too.
- The browser authenticates with a bearer token from `localStorage`, so the stream is read with `fetch`, as `streamAssistantEvents` (`web/src/api/assistant.ts`) does, never `EventSource`. Under HTTP/1.1 a browser holds 6 connections per origin, so a tab opens at most one agent stream.
- `CLAUDE.md` rules that apply: `handler → service → repository` layering; access through `itemFor(…, agentReadRoles)`; `paneNamespace` for every request and key of a pane that can show another namespace's item; the root rule never to end a session's row on a 404 from a loom route older looms lack.

## Approaches

1. **One shared upstream in the API process, store-then-signal, per-item relay (picked).** The API holds one connection to loom's stream, opened while any chat listens. It stores each session's state as it arrives and relays per-item "read again" signals to each browser over SSE. This fits loom's cap, keeps every read behind its access check, and makes the agents and needs-you lists fresh before the browser refetches them.
2. **A loom stream per browser tab, proxied.** Ruled out by loom's cap: a fifth open chat ends the oldest stream.
3. **The worker holds the stream and fans out through NATS.** This is ADEVT-522's machinery. It adds a hop and a broker dependency for one surface, with no gain over approach 1 until a per-user stream exists.

Within approach 1, the relay could send data (the session JSON) or bare signals. **Signals were picked.** Every read still goes through the session view's access check, the browser has one way to update (refetch), and the signal's shape (which item, which kind) is what ADEVT-522's stream needs.

## Design

### API: the loom stream client (`api/internal/loom`)

- A method on `loom.Client` opens `GET /api/v1/integration/stream` with the bearer token and `Accept: text/event-stream`, and yields decoded events until the stream ends, the context is cancelled or the stream goes silent.
- It maps the answers: 404 to a new sentinel for "loom has no stream" (too old), 401 to `ErrUnauthorized`, 503 and dial failures to `ErrUnreachable`.
- It never logs the token or a body.
- The session object of `snapshot` and `session` decodes through the same code as `Client.Session`, factored out, so the stream and the session read store the same `SessionState`.

### API: the feed (service layer)

- **Hub.** It keeps subscribers by work item ID. A subscription is a buffered channel of signals. A slow subscriber's signals coalesce: a pending signal of the same kind is never queued twice, and a signal is never dropped while a newer one of its kind is unsent.
- **Lazy upstream.** The first subscriber opens the loom stream. It closes about 30 s after the last subscriber leaves, so switching items doesn't churn it. While anyone is subscribed it reconnects with backoff: quick after a drop or a `bye`, slow (minutes) after a 404 or a 401, since loom can be upgraded or re-tokened under a running Weaver.
- **Watchdog.** No bytes for about three of loom's ping intervals counts as a drop.
- **`live`.** The feed tracks whether loom's stream is connected and tells every subscriber when that changes.
- **Mapping.** It maps a loom session ID to its Weaver row (work item ID, row ID) from the active rows (`ListActive`, as `Sync` reads them), refreshed when an unknown loom ID arrives, at most once per few seconds. An event for a loom ID the mapping lacks is deferred to the next mapping re-read (at most one per second), and signals its item if the re-read maps it.
- **On `snapshot`.** For each session Weaver holds, store its state (`applyState`), then signal `session` and `turns` to every subscribed item. Anything may have changed while the feed was disconnected.
- **On `session`.** Store the state, then signal `session` to that item. The store comes first, so the lists the browser refetches already hold the new state.
- **On `turns`.** Signal `turns` to that item.
- **On `gone`.** Signal `session` to that item. The next session read ends the row through `endGone`; the feed ends nothing.
- **Subscribing.** The service method takes the caller and the item (`projectKey`, `itemNumber`, the namespace from the route) and runs `itemFor(…, agentReadRoles)`, the session view's check. It requires no active session, so a session started while the chat is open is picked up by its first `session` event. With loom off it returns the existing `loom_not_configured` error.

### API: the relay route

- `GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session/stream`, beside the other agent-session routes, served by `AgentSessionHandler`.
- After the access check, it clears the write deadline and sets the SSE headers, as the assistant's `stream` does (`text/event-stream`, `no-cache`, `X-Accel-Buffering: no`).
- Events:
  - `ready {live}` comes first.
  - `session` and `turns`, each with data `{namespace, project_key, item_number}` and no session data.
  - `live {live}` when loom's stream connects or drops.
  - A `: ping` comment every 15 s, the assistant's heartbeat. This keeps nginx's `proxy_read_timeout` (120 s) from closing an idle stream.
- Errors before the stream starts go through `handleAgentSessionError`, so a non-member gets the same answer as for the session view.

### Web

- **The hook.** A hook opens the item's stream with `fetch` and the shared SSE parser (`createSSEParser`), and reconnects with backoff while mounted. It takes the namespace through `paneNamespace`. It is mounted once per tab: by the dock for its shown agent chat (also covering the pin that reads the same view), and by the Agents workspace page's pane. It returns whether the stream is live, meaning connected and the last `ready`/`live` said `live: true`.
- **On `turns`.** The open conversation reads `turns?after=` at once. `useAgentTurns` today drops a load while one is in flight. A signal that arrives then must be kept and read once the current read ends, so the last growth of a turn is never missed.
- **On `session`.** Invalidate the item's session view (`agentSessionQueryKey` with the pane's namespace), then `MY_AGENTS_KEY` and `NEEDS_YOU_KEY`, so the dock's badge and the needs-you count follow.
- **Polling.** While the stream is live, the chat's 5 s polls (the session view's open rate and `useAgentTurns`' interval) slow to 30 s (`AGENT_POLL_IDLE_MS`). While it isn't (loom too old, down, refused, or the relay unreachable), every interval stays as it is today.
- **Failures.** A failed or dropped stream is silent. The hook logs nothing to the user and shows nothing, and the chat goes on polling.

## Tests

- **Handler (`api/internal/handler`)**, through a chi router as the real route mounts it:
  - an unauthenticated request is 401
  - a non-member gets the session view's answer
  - a viewer gets `ready`, then a relayed signal
  - loom off is the existing `loom_not_configured` answer
  - the stream ends when the request's context does
- **Feed (service tests with in-package mocks):**
  - the state is stored before the signal
  - an unknown loom ID's event is deferred to the next mapping re-read (at most one per second), and signals its item if the re-read maps it
  - a snapshot signals every subscribed item
  - a 404 marks the feed not live and never ends a row
  - `gone` signals and ends nothing
  - the upstream opens on the first subscriber and closes after the linger
  - a slow subscriber's signals coalesce
- **Loom client:** parsing the stream against an `httptest` SSE server, the status mapping, and that a stream outlives `DefaultTimeout`.
- **Web (Vitest, pure modules):** the poll interval for each stream state, and the coalescing of a signal that arrives during a read, if those live in pure helpers.
- **E2E against the loom stub** (`test/e2e/stubs/loom/server.mjs`). The stub gains the stream (a snapshot, then events), a hook that appends a turn to a session and pushes `turns`, a hook that changes a session's state and pushes `session`, and a switch that makes the stream path answer 404. The specs check that:
  - a pushed turn shows in the open chat well inside the 5 s poll
  - a pushed status change updates the dock badge
  - with the stream at 404 the chat still updates by polling and shows no error
  - a pane of another namespace's item streams that item

## Left to the builder

- The names of the feed's types and of the new methods, the new loom sentinel and the web hook.
- Where the feed's code lives within the service layer (beside `AgentSessionService` or its own type that holds it), as long as the access check and `applyState` are the service's.
- The exact backoff steps, linger, watchdog and mapping-refresh bounds, within the figures above.
- How the dock passes the stream's state to the observers that set the poll intervals (a prop, a context field under the dock's narrowest-context rule, or a small store).
- Whether `docs/ARCHITECTURE.md` and a `docs/claude/` guide get a paragraph on the relay. A future session would want to know the one-upstream rule and why.
