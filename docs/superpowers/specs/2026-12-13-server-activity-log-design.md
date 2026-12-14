---
status: approved
item: ADEVT-940
---

# Server activity log

## Intent

Today the only record of what Weaver did is `docker logs` on the server: one stderr line per
request with no caller, and scattered lines from the worker. The owner wants every API call and
every action Weaver takes on its own (agent sessions, transition actions, assistant runs, worker
jobs) stored where Weaver can query it, and shown on a **Logs** page: system admins see
everything, namespace owners and admins see their own namespace's entries.

It is a diagnostic log, not an audit trail. It may lose entries under pressure, and it must never
slow down or fail the request or task it records.

## Goals

- One entry per API request, except `/healthz`, `/readyz`, `/metrics` and the log's own read
  endpoints, with request ID, method, route, status, duration, namespace and caller.
- A call made with an agent session's or assistant conversation's key names that session or
  conversation and its work item.
- One entry per transition action run, agent session lifecycle step, assistant run step, worker
  task delivery and periodic task run, with its trigger, namespace, item or session where there is
  one, and its outcome.
- Entries reach Postgres through a sink interface. A new destination is a new sink, with no change
  to capture.
- Retention by age and by size, both changeable by an admin without a restart.
- A system Logs page and a namespace Logs tab over one shared table, with filters kept in the URL.

## Non-goals

- An external sink (Loki, OTLP, a file). The interface leaves room; nothing ships.
- Request or response bodies, headers other than the user agent, or query strings.
- A live tail over SSE. The page has an auto-refresh toggle instead.
- A `/metrics` endpoint on the worker.
- Recording the API server's health probes (Ollama, Graphiti) or `loomWeaver.Run`. They are
  neither API calls nor actions on anyone's behalf.
- An off switch. The limits bound the cost.
- Partitioning the table. A later migration can partition the same columns.
- Changing the existing stderr logging. `Logging` keeps writing the line it writes today.

## Anti-goals

- **A request or task that waits on the log.** No database query, NATS round trip or blocking
  channel send on the request path or inside a task.
- **A credential in the log.** No body, `Authorization` or cookie header, API key, query string,
  or secret path parameter (an invite code) is ever stored.
- **A namespace admin who sees another namespace's entry, or an entry with no namespace.** When
  the namespace of an entry cannot be established, the entry has none and only system admins see
  it.
- **A log that records its own writing.** Writing a batch of entries must not produce an entry.

## Constraints

- Layering: `handler → service → repository`, interfaces declared by the consumer, dependencies
  through constructors, no globals (`api/CLAUDE.md`).
- Prometheus labels take bounded values only.
- Client addresses come from `clientIP` (`api/internal/middleware/ratelimit.go`) with
  `cfg.TrustedProxies`, never from `X-Forwarded-For`.
- Times are stored and served in UTC; the web app converts.
- Cursor paging by the last row's ID; UUIDv7 for time-ordered rows.
- A `PeriodicTask`'s `Fn` must not block on slow work; work with a time budget gets its own task.
- `NATS_URL` is optional. Without it the server publishes to `NoopPublisher` today.
- Web: every string in all nine locale files, with real translations; unit tests cover pure
  modules only; filters in the URL follow `docs/claude/url-default-filter-ready.md`.

## Approaches

Three ways to get entries from capture into a table were considered.

1. **In-process buffer, plain table.** Each process buffers entries in memory and batch-inserts
   them. Simple, and independent of NATS and the worker. A Postgres stall of more than a few
   seconds drops entries, and a killed process loses its unflushed batch.
2. **In-process buffer, table partitioned by day.** As 1, but age-based deletes become partition
   drops that return disk space. Needs a task that creates partitions ahead of time, a fallback
   partition, and still row deletes for the size limit.
3. **NATS between capture and Postgres.** Both processes publish entries to a JetStream stream on
   disk; the worker consumes them in batches and inserts. Entries survive a Postgres stall and
   most API restarts, and only one process writes. The log then depends on NATS and the worker
   being up, and a write can lag behind capture.

**The owner chose 3.** The table is the plain one from 1, trimmed in batches (the author's call:
with every polling `GET` stored, the size limit is the one that bites, and that path is row
deletes with or without partitions).

Two consequences of 3 are settled here (the author's calls):

- **Without `NATS_URL`, capture writes straight to Postgres.** The batching Postgres sink exists
  anyway for the worker's side, so the fallback is wiring. The log works on every install.
- **Lookups happen on the capturing side**, before an entry is published, off the request path.
  `loom_sessions.api_key_id` is cleared when a session ends, so a lookup done at write time, after
  a backlog, would lose the session.

## Design

### The entry

One struct, `serverlog.Entry` (a new package `api/internal/serverlog`), JSON-serialisable and
stable: it is what crosses NATS and what a later sink receives.

| Field | Meaning |
|---|---|
| `id` | UUIDv7 minted at capture. Primary key, sort order, cursor, and the dedupe key for redelivery |
| `time` | UTC, when the request or action finished |
| `kind` | `api`, `action` or `task` |
| `source` | `api` or `worker`: the process that captured it |
| `name` | `api`: the chi route pattern, or `unmatched`. `action`: a dotted name such as `transition.start_session` or `session.close.copying`. `task`: the task's name, such as `notification.assignment` or `sla.monitor` |
| `trigger` | What caused it: `request`, `transition`, `queued_start`, `schedule`, `event`, `startup` |
| `outcome` | `ok` or `error`. For `api`, `ok` below status 400 |
| `error_key` | The stable error key when there is one |
| `duration_ms` | |
| `request_id` | The request's ID. Also set on actions that ran inside a request |
| `method`, `path`, `status`, `remote_addr`, `user_agent` | `api` only. `path` is the route pattern with secret parameters redacted and no query string; a request no route matches stores `/…` (ruling R15: a mistyped URL can hold a token) |
| `attempt` | `task` from NATS only: the delivery number |
| `actor_type` | `user`, `api_key`, `system_key`, `agent_session`, `assistant`, `system` (worker and scheduler) or `anonymous` |
| `user_id`, `user_email`, `key_type`, `key_id`, `key_name` | The caller |
| `namespace_id`, `namespace_slug` | Empty when the entry belongs to no namespace |
| `project_id`, `work_item_id`, `item_display_id` | The item, with its display ID (`ADEVT-940`) |
| `session_id`, `conversation_id` | The agent session row or assistant conversation |
| `metadata` | A small JSON object of extras: transition from and to, action number, run ID, close step, queue reason |

Names are stored beside IDs (email, key name, namespace slug, display ID) and the table has no
foreign keys, so an entry outlives the rows it names. Every string is capped in length (path 512,
user agent 256, the rest 255) so a client cannot write an oversized row.

### Capture: API calls

`middleware.Logging` records the entry after the handler returns, which also covers SSE and
streaming endpoints: one entry when the stream ends.

- **Route and path.** The route pattern and the URL parameters are read from chi's route context
  after the handler returns, as `Metrics` does. Requests whose pattern is `/healthz`, `/readyz` or
  `/metrics` are skipped, and so are the log's own read endpoints (the list, detail and stats
  routes under `/admin/logs` and `/namespaces/{slug}/logs`): an open Logs page refetches every
  few seconds and would otherwise fill the log with itself. The skip list is matched on route
  patterns, in one place.
- **Caller.** `Logging` puts a holder in the request context; `Auth` stores the `AuthInfo` in it.
  A request that fails authentication has actor `anonymous`.
- **Namespace**, in this order:
  1. the `{namespace}` or `{slug}` URL parameter of the matched route (the default slug means the
     default namespace);
  2. else the namespace of the calling agent session's or assistant conversation's work item;
  3. else none.
  Nothing else is looked up: a person's call to a route that names no namespace
  (`/repositories/{repoId}/…`, `/user/…`, `/labels`, `/assistant/…`, `/admin/…`, the
  cross-namespace lists) has no namespace, whatever IDs its path carries, and only system admins
  see it.
  The URL's namespace is used whatever the request's result: a call that was refused (401, 403,
  404) is still filed under the namespace it was aimed at, so that namespace's admins see who
  tried, with the caller's email and client address when there is one. A slug that names no
  namespace gives none.
  The holder is not used for the namespace: `/namespaces/{slug}/…` routes resolve it inside
  services, in several places, so there is no one place to fill it.
- **Session behind a key.** When the caller's key belongs to an agent session
  (`loom_sessions.api_key_id` or `pending_key_ids`) or an assistant conversation
  (`assistant_conversations.api_key_id`), the entry gets the session or conversation, its item,
  and actor type `agent_session` or `assistant`.
- **Secrets.** The query string is dropped whole. In `path`, a URL parameter keeps its value only
  when its name is on a safe list (`namespace`, `projectKey`, `itemNumber` and the other IDs);
  any other parameter is replaced with `…`. The invite code (`{code}`) is off the list, and so is
  every parameter a later route adds until someone classifies it, so a new route with a secret in
  its path is redacted by default. (The router is built inside `main`, out of a test's reach, so
  the default does the work a route-walking test would have.)
- **Address.** `remote_addr` is `clientIP(r, cfg.TrustedProxies)`.

The stderr line `Logging` writes today is unchanged.

### Capture: autonomous actions

Services and the worker record through one small interface, `Recorder`, declared where it is
consumed and injected by constructor. A nil-safe no-op recorder serves tests.

| What | Where it is recorded | Process |
|---|---|---|
| Transition action outcome: `start_session`, `prompt_session`, `end_session`, `run_assistant_skill`, including `queued`, `noop` and refusals | Beside every `createTransitionActionEvent` call (`transition_trigger.go`, `agent_session_queued_start.go`) and `recordFailureEvent` (`assistant_run.go`) | API, worker |
| Session start, prompt, answer, close request | `AgentSessionService.Start`, `Send`, `Answer`, `Close`, `promptRow`, `PromptQueued`, `requestTransitionClose` | API, worker |
| Queued start: queued, retrying, confirmed, given up, stale, swept | `QueuedStartService` and `ConfirmStart` | worker |
| Each close step, close finished, close failed, gone, stale start abandoned, ended with its item | `moveTo`, `endClose`, `closeFail`, `closeGone`, `Sync`, `EndForItem` | worker, API |
| Transition output comments posted or failed | `TransitionOutputService.Advance` | worker |
| Assistant run: started, requeued, finished (`done`, `failed`, `cancelled`, `timeout`, `interrupted`), tool call refused | `startQueued`, `RunTurnEnded`, `endOverdue`, `Recover`, `RunCallRefused` | API |
| Every NATS task delivery: name, attempt, duration, result | `Dispatcher.messageHandler`, around `task.Execute` | worker |
| Every periodic task run: name, duration, result | `Scheduler.execute` | worker |

- **Namespace of an action** comes from its work item or project.
- **Namespace of a NATS task delivery** comes from the event. The dispatcher reads `project_id`
  and `work_item_id` from the payload's top level when they are there and puts them on the entry;
  the resolver then looks up the item's project and the project's namespace, as it does for any
  entry. A delivery whose event carries neither (invites, on-call, a whole-index backfill) has no
  namespace. No event gains a field for this.
- **Periodic task runs have no namespace.** Every task scans all namespaces in one run. The
  per-item steps inside a run (close steps, queued starts) are separate `action` entries that do.
- **A transition's actions carry the request ID** of the update that ran them, so filtering by a
  request ID shows the `PATCH` and what it set off.
- The work item events `createTransitionActionEvent` writes stay as they are.

### Pipeline

```
Recorder.Record(entry)        non-blocking: a send on a buffered channel, or a counted drop
      │
  resolver goroutine          fills in session, item, namespace and names; small caches
      │
  LogSink.Write(ctx, []Entry)
      ├─ NATS sink            NATS_URL set: publish to the log stream
      └─ Postgres sink        NATS_URL unset: batch insert

worker: log stream ── pull consumer, batches ──▶ Postgres sink
```

- **`Record` never blocks.** A full buffer drops the entry and increments
  `weaver_server_log_dropped_total{reason}` (reasons from a fixed set: `buffer_full`,
  `publish_failed`, `write_failed`).
- **The resolver** runs in the capturing process, off the request path. It does its lookups in
  batches with a short timeout and caches them: a key's session never changes, so a hit is kept;
  a miss is kept briefly. If a lookup fails or times out, the entry goes on without it, and so
  without a namespace it could not establish.
- **`LogSink`** is the one interface between capture and destinations:
  `Write(ctx context.Context, entries []Entry) error`. A second destination is a second
  implementation, composed beside the first.
- **The log stream** is its own JetStream stream on disk, on a subject outside `weaver.>` (the
  `WEAVER` stream owns that prefix). It is capped by size and age and discards its oldest
  messages when full. A message is removed once written.
- **The worker's consumer** is a pull consumer run by its own loop, not a `Task` on the
  `Dispatcher`, so writing entries records nothing. It fetches a batch, inserts it in one
  statement with `ON CONFLICT (id) DO NOTHING`, and acknowledges after the commit. A failed batch
  is redelivered; a message that keeps failing is terminated and counted as `write_failed`.
- **NATS configured but unreachable** means entries wait in the buffer and are dropped when it
  fills. There is no switch to direct Postgres writes at run time: the sink is chosen once, at
  startup, by whether `NATS_URL` is set. If the stream cannot be created at startup, the process
  starts anyway, retries in the background, and drops entries until it succeeds.
- **The worker's own entries** take the same path as the API's: published, then consumed.
- **Shutdown** flushes the buffer in both processes, within the existing shutdown timeouts.
- **Drops in the worker**, which serves no `/metrics`: a stderr warning with the count, at most
  once a minute, and a `task` entry named `serverlog.dropped` carrying the count once entries
  flow again.

### Storage

A migration adds `server_logs`: one typed column per entry field, `metadata jsonb`, and
`size_bytes integer`, the length of the entry's JSON encoding, set by the Postgres sink.

Indexes: the primary key on `id`; `(namespace_id, id)`; and partial or plain indexes on
`request_id`, `work_item_id`, `session_id` and `key_id`. Other filters scan the time-ordered
primary key.

### Retention

- A system setting `server_log_retention`: `{"max_age_days": 30, "max_size_mb": 1024}`.
  Defaults come from `SERVER_LOG_MAX_AGE_DAYS` and `SERVER_LOG_MAX_SIZE_MB`. A reader modelled on
  `IssueSyncSettingsReader` returns the saved value, or the defaults when none is saved or the
  saved one is invalid.
- `GET`, `PUT` and `DELETE /api/v1/admin/settings/server_log_retention`, modelled on
  `github_issue_sync`. `PUT` validates: age 1 to 3650 days, size 16 to 1,048,576 MB.
- A worker periodic task, `serverlog.retention`, every five minutes, with its own time budget. It
  reads the setting on every run, then:
  1. deletes entries older than `max_age_days`, oldest first, a few thousand per statement;
  2. while `SUM(size_bytes)` is over `max_size_mb`, deletes the oldest few thousand.
  It stops at the budget and carries on at the next run.
- The trim itself is a service both processes can call. The worker cannot start without
  `NATS_URL`, so on an install without it the API server, which then writes entries directly,
  also runs the trim on its own five-minute ticker and records each run as a `task` entry.
- Size is always the sum of `size_bytes`, never the table's size on disk.
- The NATS stream's cap is separate: `SERVER_LOG_QUEUE_MAX_MB`, default 256, and a 24-hour age.

### API

All four read endpoints go through a new service that owns the access rules.

- `GET /api/v1/admin/logs` and `GET /api/v1/admin/logs/{id}`, behind `RequireAdmin`.
- `GET /api/v1/admin/logs/stats`: total `size_bytes`, entry count, oldest entry's time, and the
  number of entries waiting in the queue (absent without NATS).
- `GET /api/v1/namespaces/{slug}/logs` and `GET /api/v1/namespaces/{slug}/logs/{id}`, for the
  namespace's owners and admins, and system admins. Every query is filtered by that namespace's
  ID. A member without the role gets 403; an entry of another namespace, or with none, is 404.

List parameters, the same on both:

| Parameter | Filter |
|---|---|
| `from`, `to` | Time range, RFC 3339 |
| `kind` | `api`, `action`, `task`; comma-separated for several |
| `actor_type` | As in the entry; comma-separated |
| `user` | A user ID |
| `key_id` | An API key ID |
| `method` | |
| `status_class` | `2xx`, `3xx`, `4xx`, `5xx`; comma-separated |
| `q` | Text contained in `name` or `path` |
| `request_id` | |
| `item` | A display ID (`ADEVT-940`) |
| `session_id` | An agent session or assistant conversation |
| `outcome` | `ok` or `error` |
| `namespace` | System endpoint only: a slug, or `none` for entries without one |
| `cursor`, `limit` | Newest first; the cursor is the last entry's ID |

The response is the existing list envelope, `{data, meta: {has_more, cursor}}`. List rows carry
every field but `metadata`; the detail endpoint adds it. An unknown value in an enumerated
parameter is a 400.

### Pages

One shared component draws the filter bar, the table, "load more" and the detail panel. It takes
the endpoint's scope (system or a namespace slug) and whether to show the namespace filter.

```
Logs                                                    [ Auto-refresh ○ ]
┌ Retention (system page only) ──────────────────────────────────────────┐
│ Keep for [ 30 ] days   Up to [ 1024 ] MB   Now: 412 MB, 1.9M entries   │
│ Oldest entry 12 Nov · 0 waiting to be written          [Reset] [Save]  │
└────────────────────────────────────────────────────────────────────────┘
[Last hour ▾] [Kind ▾] [Actor ▾] [Method ▾] [Status ▾] [Outcome ▾] [Namespace ▾]
[ Search route, path or action…        ]  request: 7f3a… ✕   item: ADEVT-940 ✕

Time      Kind    Actor              What                                 Result  Took
14:02:11  api     aidan@…            PATCH /{namespace}/projects/…/items  200     38 ms
14:02:11  action  aidan@…            transition.start_session  ADEVT-940  ok      1.2 s
14:02:09  api     loom ADEVT-940     GET /{namespace}/projects/…/items    200     9 ms
14:02:00  task    system             loom.close                           ok      4 ms
14:01:58  task    system             notification.assignment (try 2)      error   310 ms
                               [ Load more ]
```

- **System Settings → Logs** at `/admin/logs` (`SystemLogsPage.tsx`): the retention card, the
  namespace filter and the table. Added to `systemSettingsNavItems` (`sidebarNav.ts`), the mobile
  `navItems` in `SystemSettingsPage.tsx`, the command palette with the system-admin gate, and the
  routes in `App.tsx`.
- **Namespace Settings → Logs**: a `logs` tab in `NamespaceSettingsPage.tsx`, shown when
  `canManage`, with the table only.
- **Time** is shown in the user's timezone. The range filter offers presets (last 15 minutes,
  hour, 24 hours, 7 days) and a custom from and to.
- **Filters live in the URL**, parsed and written by a pure module with unit tests, on the model
  of `web/src/utils/githubIssues.ts`.
- **Detail** opens in a side panel on the right (a `complementary` region with a label): every
  field, the metadata, and links to the item and the namespace. Clicking the request ID, the item
  or the session there sets that filter.
- **Auto-refresh** is a toggle, off by default, that refetches the newest page every five
  seconds.
- **Retention card** follows `IssueSyncSettingsCard`: a dirty guard, a green check on save, and
  Reset to return to the environment's defaults.
- New i18n keys (`admin.sidebar.logs` and the page's own) in all nine locales.

### Tests

- Handler tests: 403 for a non-admin on `/admin/logs`; 403 for a namespace member without the
  role; the namespace endpoint never returns another namespace's entry or one without a
  namespace, in the list or by ID; each filter; cursor paging; the retention setting's `GET`,
  `PUT`, `DELETE` and validation.
- Middleware tests: an entry per request with the caller and namespace; skipped health and
  metrics routes and skipped log read routes; a refused request filed under its URL's namespace;
  one entry for an SSE stream; a request carrying a secret in its `Authorization`
  header, cookie, query string, body and invite-code path, whose serialised entry contains none
  of them; a parameter that is not on the safe list is redacted.
- Pipeline tests: `Record` returns at once with a blocked sink and counts the drop; the NATS sink
  and consumer against the embedded NATS server the worker tests already use; redelivery inserts
  once.
- Capture tests for each row of the autonomous-action table, at the service or worker entry that
  records it.
- Retention: a `TestDB_*` test for the age pass and the size pass.
- Every new query run through `scripts/pg-scratch.sh`.
- Web: unit tests for the URL filter module and the retention form's validation.
- E2E: a spec under `test/e2e/tests/admin/` for the system page (list, filter, detail, retention,
  and a non-admin who cannot open it) and one in the `namespace` project for the tab (a namespace
  admin sees only that namespace's entries; a plain member has no tab).

### Docs

- `docs/ARCHITECTURE.md` gains a "Server activity log" section: the table, the entry, the sink
  interface and pipeline, what is captured and what is left out, how an entry gets its namespace,
  retention and both APIs.
- Rules with their enforcing tests go in the package `CLAUDE.md` files: never put a body, header
  or query value in an entry; add a URL parameter to the safe list only when it can never hold a
  secret; never run the log consumer as a `Task`; record a new autonomous action through
  `Recorder`.
- A guide in `docs/claude/` for adding a capture point, listed in `docs/claude/INDEX.md`.
- `.env.template` and `README.md` gain the three new variables.

## Decided by the owner

- Every API call is stored, polling `GET`s included; every periodic task run is stored.
- Retention has both an age and a size limit.
- System admins see everything; namespace owners and admins see their namespace's entries.
- Capture writes through a sink interface; no external sink now.
- When the URL names no namespace, an agent's or assistant's call takes the namespace of its
  session's item, and a worker task delivery takes the namespace of the project or item in its
  event.
- Entries travel through NATS to Postgres.
- A refused or anonymous request is filed under the namespace its URL names.
- The log's own read endpoints are not recorded.

## The author's calls

Each is open to correction.

- A plain table, trimmed in batches, not partitions.
- Direct-to-Postgres fallback when `NATS_URL` is unset, with the API server running the trim
  there; no fallback when NATS is configured but down.
- Lookups on the capturing side, by a background resolver with caches.
- The worker's entries also travel through NATS.
- Defaults of 30 days and 1024 MB, and a 256 MB cap on the queue.
- Query strings dropped whole; a path parameter keeps its value only when its name is on a safe
  list.
- `outcome` set on `api` entries too, so "errors only" works across kinds.
- Namespace admins see the same fields as system admins, including other members' email and
  client address.
- Worker drops reported on stderr and as a `serverlog.dropped` entry, not through a metrics port.
- Detail in a new side panel; presets and custom range in place of a date-range picker;
  auto-refresh in place of a live tail.
- Health probes and `loomWeaver.Run` are not recorded.

## Left to the builder

- Package layout inside `api/internal/serverlog`, names of types and files, buffer and batch
  sizes, cache sizes and lifetimes.
- The NATS client calls for the non-blocking publish and the batch fetch, and the stream's
  retention policy, within the rules above.
- The exact set of `action` names and `metadata` keys, kept stable once chosen.
- How `stats` computes its figures.
- Component breakdown and styling of the pages, within `web/CLAUDE.md`.
