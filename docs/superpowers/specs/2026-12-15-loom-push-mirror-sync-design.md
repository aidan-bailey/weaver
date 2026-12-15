---
status: approved
item: ADEVT-1168
---

# Request a mirror sync when loom reports a push (ADEVT-1168)

Sub-item of ADEVT-1146 (decision 6). Short design: a small change.

## Intent

Loom pushes a session's branch after every commit and reports it on the session
(ADEVT-1161): `push: {auto, head, at, error, error_at}`. Weaver's mirror has no
webhooks and fetches only once its last attempt is older than
`MIRROR_SYNC_INTERVAL` (15 min by default), so a pushed commit can take 15
minutes to reach a pull request's diff. Weaver should ask for a mirror fetch as
soon as it sees a new pushed head, and keep the pushed head and push error on
the session row for after the session closes.

## Goals

- A new pushed head requests a mirror-only sync of the session's repository: no
  GitHub metadata sync and no namespace-role check.
- The `loom_sessions` row keeps loom's pushed head and push error, each with its time.
- The lag becomes up to one loom read (30 s for `loom.sync`, sooner from the
  live feed) plus `MIRROR_POLL_INTERVAL` (1 min by default).

## Non-goals

- No UI or API payload change. The Agents workspace's push status (ADEVT-1169)
  and any rework of the where-the-work-went line (ADEVT-688) read these columns later.
- No sync after a land (that belongs to "Weaver: the land queue", ADEVT-1170).
- The Push action (`POST …/push`) and its `pushed_at`/`pushed_head` record stay as they are.

## Anti-goals

- A sync on loom's `head` alone: it moves before the push finishes, so the fetch can come too early.
- Ending a session, or failing a read, over anything in the `push` block.
- Wiping a stored pushed head or error when loom's daemon restarts and forgets them.

## Approaches

- **A, picked by the owner: separate columns.** `loom_push_head`,
  `loom_push_at`, `loom_push_error`, `loom_push_error_at`, beside ADEVT-688's
  columns. The meaning of `pushed_at`/`pushed_head` doesn't change: they record
  Weaver's own Push. Cost: until ADEVT-1169 or the ADEVT-688 rework reads the
  new columns, a closed session that loom pushed automatically can still say
  "Not landed or pushed… commits went with the branch". That is already true
  today.
- **B: loom's push also fills `pushed_head`/`pushed_at`.** The line would be
  right at once, but this mixes Weaver's Push record with loom's, replaces
  ADEVT-688's settle logic and takes on part of ADEVT-1169. Rejected.
- **The repository Sync route (`SyncNamespaceRepo`)** needs namespace owner or
  admin and also queues a metadata sync. Ruled out by the item.

## Design

1. **Decode** (`api/internal/loom/client.go`, `decodeSessionState`): read
   `push.head`, `push.at`, `push.error` and `push.error_at` into a new
   `model.LoomPushRead` on `LoomWhereaboutsRead.Push`. It is nil when loom sent
   no block (an older loom). The times are RFC 3339. An unreadable one becomes
   nil and is logged, and never fails the decode. `auto` is not stored. The
   stream's snapshot and events share this decoder, so the live feed gets the
   block too.
2. **Store**: a new migration adds the four nullable columns. Loom's push block
   is written by the same statement as the whereabouts (`setWhereaboutsQuery`),
   under the same rules: active rows only, and frozen once the row ends.
   - A non-empty `head` replaces the stored head, and its `at` replaces the
     stored time (null if unreadable).
   - A non-empty `error` replaces the stored error and its time.
   - An empty `error` with a non-empty `head` clears the stored error and its
     time: loom empties `error` once a push succeeds.
   - Anything else keeps what is stored: no block, or an empty head and error
     after a daemon restart.

   `RETURNING`, the row scan and its column list carry the four columns.
3. **Request the sync** (`AgentSessionService.storeWhereabouts`, reached from
   `applyState`, so from `loom.sync`, the live feed, the item view's read and
   the close's reads). If the stored head after the store is non-null and
   differs from the head the in-memory row held before, the service calls the
   new optional dependency `Mirrors` (`RequestSync(ctx, repoID) (bool, error)`,
   implemented by `repository.RepoMirrorRepository` and its `requestSyncQuery`).
   - The call is skipped when `Mirrors` is nil or the row has no repository.
   - A `false` answer (the repository isn't mirrored) is logged at debug.
   - An error is logged and never fails the read. It isn't retried: the next
     pushed head requests again, and `MIRROR_SYNC_INTERVAL` is the backstop.
   - Two reads can race (the API's feed and the worker's `loom.sync`) and both
     request. That is harmless: the request only stamps `sync_requested_at`.
4. **Wiring**: `api/cmd/worker/main.go` and `api/cmd/server/main.go` pass
   `Mirrors: repository.NewRepoMirrorRepository(db)` only when
   `mirrorCfg.Enabled()`.
5. **Web types**: `web/src/api/loomTypes.ts` gains loom's
   `Push {auto, head, at, error, error_at}` and `push?: Push` on `Session`,
   absent from an older loom.
6. **Loom stub** (`test/e2e/stubs/loom/server.mjs`):
   - The session object always carries `push`. The default is loom's empty
     block (`auto: false` and empty strings).
   - `PUT /__stub/sessions/{id}/branch` takes an optional `push` (any of its
     fields, the rest defaulting), and DELETE clears it with the other branch
     facts.
   - A 200 push-now that moves the stub's head also sets `push.head` to that
     head and `push.at` to now, and clears `push.error`, as loom does.
   - `test/e2e/lib/loom.ts`'s `StubWhereabouts` gains `push`.

## Tests

- Loom decode: a full block, no block, an error-only block, an unreadable time.
- The repository query: its text is pinned. It is run against Postgres
  (`scripts/pg-scratch.sh`, `PREPARE`), and a `make test-db` test covers the
  keep, replace and clear rules and the ended-row freeze.
- Service: a new pushed head requests exactly one sync, for the row's
  repository. An unchanged or empty head requests none, and neither does a row
  without a repository or `Mirrors` set to nil. A failed request leaves the read
  stored. `Sync` is the worker's entry point, so it is tested through `Sync`.
- E2E: a mirrored fixture repository (`setUpMergedAgentItem`) and a running
  session. After the first fetch, the stub reports a new pushed head, and the
  repository's `mirror.last_attempt_at` moves within about 60 s, where it would
  otherwise wait 15 minutes. This is the only check of the worker's wiring.

## Left to the builder

- The migration's number (the next free one, `000105` today; renumber on a collision at merge).
- Log wording and levels beyond the rules above.
- Whether the E2E sits in a new spec or beside `graph-merged.spec.ts`'s set-up.
- `docs/ARCHITECTURE.md`: name this trigger where it lists what requests a mirror sync.
