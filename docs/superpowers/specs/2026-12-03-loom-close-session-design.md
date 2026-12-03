---
status: draft
item: ADEVT-40
parent: ADEVT-34
depends_on: ADEVT-39 (loom close and export endpoints, loom main 0fa638e1)
---

# Close a Loom session from Weaver and archive its chats

## 1. Intent

A work item's agent session runs in a loom worktree. Today Weaver can start one and relay its
conversation, but nothing ends it: the session lingers in loom, and once loom kills it the worktree
and chats are gone, so the Agent tab shows only "this session has ended". This feature adds a
**Close session** action that runs loom's close sequence (pause, copy the chats, kill) and keeps the
chats in Weaver, linked to the work item, readable in the Agent tab like the live conversation, with
loom's raw zip as a download.

Builds on `docs/superpowers/specs/2026-11-30-loom-integration-design.md`, whose section 11 listed
"Archive chats" and "Pause, resume, kill" as later work.

## 2. Goals, non-goals, anti-goals

**Goals**
- A work item with an active session has a Close session action (owner, admin, member).
- Closing pauses the session in loom, copies every conversation and subagent transcript, fetches
  loom's chat zip, stores both in Weaver, then kills the session and ends the row.
- After closing, the Agent tab shows the archived conversations read-only (rendered with the same
  `TurnList` as the live view) and offers the zip as a download, for this and every earlier closed
  session of the item.
- A close survives worker restarts and loom outages: it resumes from the step it reached.

**Non-goals (v1)**
- Closing automatically when the item is completed or cancelled.
- Pause or resume as separate user actions; cancelling a close once requested.
- A "close without archive" (kill anyway) action. A close that fails for good leaves a paused
  session that the user resumes or kills from loom's own UI ("Open in Loom"); Weaver's sync then
  sees it running again, or gone, as it does today.
- Archiving a session that ended without Close (loom already killed it; nothing to copy).
- Deleting archives, retention limits, or cleaning blobs when a work item is hard-deleted.
- An MCP tool for closing.
- Resuming a partial zip download with `Range`/`If-Range` (a retry refetches the whole zip).

**Anti-goals** (failures even if it "works")
- Killing the session before the copy and the zip are stored. Never.
- A close that stops silently: every stuck or failed close shows its reason in the tab.
- Closing that blocks the web request for the length of the sequence.

## 3. Constraints

- Loom's contract (ADEVT-39, all on the integration listener with Weaver's token; any other
  session's ID is 404):
  - `POST /api/v1/sessions/{id}/pause`; 409 on `Recoverable`; 503 while still pausing.
  - `GET /api/v1/sessions/{id}` has `status` and `jobs[]` (`state` ∈ held, queued, running, done,
    failed, cancelled, lost; the first three are live).
  - `GET …/chats` → `{conversations[]: {id, entrypoint, current, started, updated, bytes},
    agents[]: {id, conversation, type, description, teammate, state, started, missing, bytes}}`;
    409 when the chat folder can't be read; 200 with empty lists when there are none.
  - `GET …/turns?of=<conv>[&agent=<agent>][&before=<n>]` → loom's `Turns`
    (`turns`, `earlier: number|null`, …); page with `before=<earlier>` until `earlier` is null.
    400 when `of` isn't a lowercase UUID, 409 for no such conversation.
  - `GET …/chats/archive` → `application/zip`; 504 means retry after ≥30 s; 409 means loom couldn't export the archive (it answers 409 for any export failure, so it does not mean "no chats").
  - `POST …/kill`. Every step is idempotent.
- Pause does not stop loom jobs or flow agents already running; they can write `sdk-cli`
  conversations after the copy. Weaver waits for the session's live jobs to end before copying,
  unless the user presses *Copy now*. A job queued after the wait ends is an accepted gap: loom's
  own zip, written at kill, still holds what it writes.
- Loom's 503 on a lifecycle route (pause, kill) means only "the request did not finish in time"
  (`internal/web/routes.go`), and loom also answers 503 when it can't take requests. Weaver treats
  every 503 as "retry next tick". Session `status` values (loom `SessionStatus`): `Running`, `Ready`,
  `Loading`, `Paused`, `Prompting`, `Deleting`, `Recoverable`.
- Repo rules: handler → service → repository; consumer-side interfaces; keyed errors with
  `errors.<key>` in every locale; times in UTC; items addressed by project key and number; 80%
  coverage per package; a handler test for every HTTP-triggerable path; E2E for the UI flow.
- The worker container already receives `STORAGE_*` (both compose files). The production compose is
  vendored separately (`modules/weaver.nix`) and must be checked by hand for the worker's storage env.

## 4. Approaches (decided)

**Viewing.** Picked: *read it in the Agent tab, plus the zip as a download*. Rejected: zip download
only (cheapest, but nothing readable in Weaver); rendered turns only (loses tool outputs and raw
subagent transcripts that the turn view doesn't show).

**What runs the close.** Picked: *a step machine on the worker's 30 s `loom.close` tick* (its own periodic task beside `loom.sync`,
so a slow copy never delays the refresh). Close only marks the row; each tick advances it one or more steps and records the step reached.
Survives restarts, every step is retry-safe as loom's contract allows, and the zip's "retry after
30 s" falls out of the tick. Costs ~1–3 minutes per close. Rejected: an event-driven worker task
(events fire once, so a mid-way failure needs its own retry path); a goroutine in the API server
(lost on restart, and work outliving its request breaks a repo rule).

**Where the archive lives.** Picked: *object storage for content, Postgres for the index*. Turn
JSON and the zip go to the existing bucket; a table indexes each conversation and subagent.
Rejected: turns as `jsonb` rows (multi-MB blobs in the database and its backups).

## 5. Design

### 5.1 Data model (migration `000070_loom_session_close`)

`loom_sessions` gains:

| Column | Type | Meaning |
|---|---|---|
| `close_requested_at` | `TIMESTAMPTZ NULL` | Set by Close, cleared when a close fails for good. Non-null with `ended_at IS NULL` means closing, and is the only condition under which the step machine runs. |
| `close_requested_by` | `UUID NULL REFERENCES users ON DELETE SET NULL` | Who closed it. |
| `close_step` | `TEXT NULL` | `wrapping_up` (see [the wrap-up design](2026-12-03-agent-session-wrap-up-design.md)), `pausing`, `waiting_jobs`, `copying`, `archiving`, `killing`, `closed`, or `failed`. |
| `close_error` | `TEXT NULL` | Error key of the last failed attempt (transient or terminal). |
| `close_skip_jobs` | `BOOLEAN NOT NULL DEFAULT false` | Set by *Copy now*: `waiting_jobs` stops waiting. Cleared by Close/Retry. |
| `archive_zip_key` | `TEXT NULL` | Object key of the zip; null when loom had no chats or none was fetched. |
| `archive_zip_bytes` | `BIGINT NULL` | Its size. |
| `archived_at` | `TIMESTAMPTZ NULL` | When the copy and zip were stored (before the kill). |

New table `loom_session_chats` (one row per archived conversation or subagent):

| Column | Type |
|---|---|
| `id` | `UUID PK DEFAULT gen_random_uuid()` |
| `loom_session_row_id` | `UUID NOT NULL REFERENCES loom_sessions(id) ON DELETE CASCADE` |
| `kind` | `TEXT NOT NULL` (`conversation` or `agent`) |
| `loom_chat_id` | `TEXT NOT NULL` (conversation UUID, or agent ID) |
| `conversation_id` | `TEXT NOT NULL` (itself for a conversation; the parent for an agent) |
| `entrypoint`, `agent_type`, `description` | `TEXT NULL` |
| `is_current` | `BOOLEAN NOT NULL DEFAULT false` |
| `started_at`, `updated_at_loom` | `TIMESTAMPTZ NULL` |
| `loom_bytes` | `BIGINT NOT NULL DEFAULT 0` (loom's reported size) |
| `turn_count` | `INT NOT NULL` |
| `storage_key` | `TEXT NOT NULL` |
| `created_at` | `TIMESTAMPTZ NOT NULL DEFAULT now()` |

`UNIQUE (loom_session_row_id, kind, loom_chat_id)`; a re-copy upserts.

Object keys: `loom-archives/<loom_sessions.id>/conversations/<conv>.json`,
`…/agents/<conv>/<agent>.json`, `…/chats.zip`, and `…/session.json` (loom's Session object as read
at the end of `waiting_jobs`, kept for its `remote_url`, branch and title). A conversation file is
`{"conversation": "<id>", "agent": "<id>|null", "turns": [ …loom Turn objects, oldest first ]}`:
every page concatenated, loom's objects unchanged.

### 5.2 Loom client (`api/internal/loom/client.go`)

Add, each mapping errors like the existing calls:

- `Pause(ctx, id) error` and the existing `Kill`: a 503 maps to a new `ErrNotFinished` (not
  `ErrUnreachable`); 409 stays `RejectedError`. Both are "retry next tick" to the step machine.
- `Session` additionally returns the count of live jobs (`held`/`queued`/`running`) in
  `SessionState.LiveJobs`.
- `Chats(ctx, id) (Chats, error)`: the typed index above.
- `ChatTurns(ctx, id, of, agent string, before string) (json.RawMessage, *int64 earlier, error)`, or
  an equivalent that returns the page and its `earlier`.
- `ChatsArchive(ctx, id) (io.ReadCloser, size int64, error)`: streams the body (not through the 8 MB
  `maxBody` cap), with its own longer timeout; 504 maps to a new `ErrArchiveBusy`. Size is -1 when
  loom sends no `Content-Length`; the service then spools the body to a temp file to learn the size
  before `Put` (my call: `storage.Put` takes a size).

### 5.3 Service (`AgentSessionService`)

**`Close(ctx, info, projectKey, itemNumber)`**: write roles. Requires the integration on and an
active row with a loom ID. Sets `close_requested_at`, `close_requested_by`, `close_step = wrapping_up`
(the first step; [the wrap-up design](2026-12-03-agent-session-wrap-up-design.md) adds it, and it hands on to `pausing`),
clears `close_error` and `close_skip_jobs`. Idempotent: a row already closing returns as-is. A row
whose last close `failed` is an ordinary active row again, so Close on it is the Retry. Returns the
view, like `Get`.

**`CopyNow(ctx, info, projectKey, itemNumber)`**: write roles. On a row in `waiting_jobs`, sets
`close_skip_jobs`; a row in any other closing step returns as-is; a row not closing is
`agent_session_not_closing` (409).

**Step machine (`advanceClose(ctx, row)`)**, called by `Sync` for every row with
`close_requested_at` set and `ended_at IS NULL`, after the state refresh of all rows. Each call runs
steps until one must wait, then stores the step reached:

0. **wrapping_up**: asks the agent to record its rulings and deferred minors, then hands on to `pausing`;
   the steps below are numbered as before (see [the wrap-up design](2026-12-03-agent-session-wrap-up-design.md)).
1. **pausing**: if `status` is `Paused` or `Recoverable` → `waiting_jobs`. Else `Pause`. Success,
   `ErrNotFinished`, or any 409 → stay; the next tick re-reads the status. (A 409 here is a session
   still `Loading`, `Prompting` or otherwise not pausable *yet*; loom's status, not the 409, decides.
   My call: no pause 409 is terminal.)
2. **waiting_jobs**: if `LiveJobs > 0` and not `close_skip_jobs` → stay (the tab shows "waiting for
   N running jobs" and *Copy now*). Else store `session.json` → `copying`.
3. **copying**: `Chats`. For each conversation, and each agent (with `agent=`), skip it if a
   `loom_session_chats` row already exists for it with the same `loom_bytes` (resume at chat
   granularity after a transient failure); else page turns to the start, write the file, upsert its
   row. 409 on `Chats` → terminal `loom_chats_unreadable`. All chats stored → `archiving`.
4. **archiving**: `ChatsArchive` into storage as `chats.zip`, then set `archive_zip_key`/`bytes`.
   `ErrArchiveBusy` → stay (the next tick is ≥30 s later). 409 (loom couldn't export) → no zip only when this close stored no chats; with chats stored it
   is `loom_archive_unreadable`: stay and retry, never kill. Set `archived_at` → `killing`.
5. **killing**: `Kill`; `ErrNotFound` counts as done; `ErrNotFinished` → stay. Then `end(row)`
   (revokes the key, sets `ended_at`) and `close_step = closed`.

**Transient errors** (`ErrUnreachable`, `ErrUnauthorized`, `ErrNotFinished`, `ErrArchiveBusy`, a
storage or database error): store the key in `close_error`, keep the step, retry next tick. `AdvanceCloses`
stops on an unreachable or unauthorized loom the same way `Sync` does.

**Terminal failure** (`loom_chats_unreadable`): `close_step = failed`, `close_error` set,
`close_requested_at` cleared. The row is an ordinary active session again (paused in loom): sync
refreshes it, the tab shows the error and *Retry close*, and the user may resume or kill it from
loom's UI. Chats already copied stay in storage and are overwritten by a retry's upserts.

**A 404 from loom on a closing row**, wherever it is seen (the step machine, `Sync`'s refresh, or
`Get`/relays on the web path): those callers route a closing row to one function instead of plain
`end()`. If `archived_at` is set (the kill landed, or someone killed it in loom after the copy) →
`end`, `close_step = closed`. Else → `end`, `close_step = failed`, `close_error =
agent_session_gone`; chats copied so far are kept and shown.

**Deleting the work item mid-close**: `EndForItem` (called only on item delete) leaves a closing row
alone, so the close finishes and kills the loom session; the archive stays under the deleted item.
(My call: neither block the delete nor orphan a paused loom session.)

**Sync budget** (my call): `Sync` refreshes every active row's state first, then advances closing
rows one at a time, with a per-run time budget (about 2 minutes) after which it stops and the next
tick continues. Chat-granularity resume makes stopping mid-copy safe.

Rows being closed are excluded from the "needs you" feed, and `Send`/`Answer` on a closing row
answer `agent_session_closing` (409).

**Archive reads** (read roles): `ListArchives(item)` returns the item's ended sessions that have
`archived_at` set or at least one archived chat, newest first, each with its chat index and zip
presence; `ArchivedChat(item, sessionRowID, chatID)` streams one conversation file; `ArchiveZip(item,
sessionRowID)` streams the zip. Each checks that the session row and chat belong to the item
(`agent_archive_not_found` otherwise).

**Dependencies.** `AgentSessionDeps` gains `Storage` (the consumer-side interface over
`storage.Storage`'s Put/Get) and `Chats` (the `loom_session_chats` repository). The worker opens the
bucket from `STORAGE_*` as the server does, and wires `Storage` and `Chats` into its
`AgentSessionService`.

### 5.4 API

Under the item's existing `agent-session` route
(`/{ns}/projects/{projectKey}/items/{itemNumber}/agent-session`):

| Method | Path | Roles | Answer |
|---|---|---|---|
| `POST` | `/close` | owner, admin, member | 202 with the session view (also Retry) |
| `POST` | `/close/copy-now` | owner, admin, member | 202 with the session view |
| `GET` | `/archives` | owner…viewer | `[{session, chats: [...], zip: {bytes} \| null}]` |
| `GET` | `/archives/{sessionId}/chats/{chatId}` | owner…viewer | the conversation file (JSON) |
| `GET` | `/archives/{sessionId}/zip` | owner…viewer | `application/zip`, `Content-Disposition: attachment` |

The session response gains `close_requested_at`, `close_step`, `close_error`, `archived_at`. New
error keys (in every locale): `loom_chats_unreadable`, `agent_session_closing` (a send or answer to a
closing session is refused with 409), `agent_session_not_closing`, `agent_archive_not_found`.

### 5.5 Frontend (Agent tab)

- **Live session**: a *Close session* button (users who can start). A confirm dialog says what
  happens: the agent is paused, its chats are copied to Weaver, then the loom session and its
  worktree are deleted, so unpushed work is lost.
- **Closing**: the status badge reads *Closing*, with the step ("pausing", "waiting for 2 running
  jobs", "copying chats", "fetching the archive", "deleting the loom session") and any
  `close_error`. In `waiting_jobs` it lists the count and offers *Copy now* (confirm: chats those
  jobs write later stay only in loom's own zip). Reply box and asks are disabled. A failed close
  shows the error and *Retry close*, and points to *Open in Loom* to resume or kill it there.
  The tab polls at the live interval while closing.
- **Archived chats** (every closed session of the item, newest first; a selector when there is more
  than one): a list of conversations (the `current` one first and selected), each with its
  subagents nested under it; choosing one renders it read-only with `TurnList` (`live = false`,
  `remote` from `session.json`); a *Download zip* link when there is a zip.
- All new strings in `en.json` and every other locale.

## 6. Testing

- **Loom client**: `httptest` per new call, including 503 → `ErrPausing`, 504 → `ErrArchiveBusy`,
  paging until `earlier` is null, the zip streamed past 8 MB.
- **Service**: each step's transitions; pause 409/503 retried; transient errors keep the step;
  `loom_chats_unreadable` fails and clears `close_requested_at`; never `Kill` before `archived_at`;
  Copy now; resume skips stored chats; idempotent Close and Retry; a 404 on a closing row from the
  step machine, `Sync` and `Get`, before and after `archived_at`; `EndForItem` leaves a closing row;
  the budget stops mid-copy and the next run resumes; archive reads refuse a session row from
  another item; roles.
- **Handlers**: each new route's roles (a viewer reads archives but cannot close), 202 on close,
  zip headers, and errors.
- **Repository**: the migration and upsert against the test database, like the existing
  `loom_session` tests.
- **E2E**: extend `test/e2e/stubs/loom/server.mjs` with pause, chats, `turns?of=`, archive, and kill;
  a spec closes a session from the Agent tab, sees Closing, then reads the archived conversation and
  sees the zip link.

## 7. Left to the builder

- The exact per-run budget, and how the scheduler avoids overlapping runs if one exceeds the tick.
- The exact shapes of the new client methods and repository interfaces.
- Frontend component split and the archived-view layout details within the above.
