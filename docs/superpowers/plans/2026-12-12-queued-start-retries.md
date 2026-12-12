# Queued Start Retries Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A workflow start that fails because loom is unreachable is retried until it works or an hour passes, with no duplicate session, and a `start_session` that meets a paused or starting session is queued instead of failed.

**Architecture:** The loom client learns to tell a call that never connected from one that got no clear answer. A workflow start's session row carries its queued start's ID (the *mark*); after an unclear create the row and key are kept and the `loom.queued_starts` worker confirms with loom by title, adopts what it finds and creates again on the same row otherwise. The queued start row gains a backoff, a give-up time and a second waiting mode (`ready`) for a session to prompt once it can take one.

**Tech Stack:** Go (`api/`), PostgreSQL migrations, React + TypeScript + Vitest (`web/`), Playwright with a Node loom stub (`test/e2e/`).

**Spec:** `docs/superpowers/specs/2026-12-12-queued-start-retries-design.md`. Rule numbers below are that document's. Read it first: the plan names the code, the spec says why.

## Global Constraints

- Backoff after a failed try: `15s, 30s, 1m, 2m`, then `5m` each time. Give-up: `1h` after the first transient failure (a `ready` row: `1h` after the move), fixed once, never moved.
- Never kill a loom session to resolve a start. A session found is adopted (rule 3).
- A prompt is sent at most once. Only a send that never connected is repeated (rule 10).
- New error keys, exactly: `queued_start_retrying` (param `until`, RFC 3339 UTC). Existing keys keep their names: `loom_unreachable`, `loom_unauthorized`, `loom_rejected`, `agent_session_starting`, `agent_session_paused`, `agent_session_active`, `queued_start_interrupted`, `queued_start_close_failed`, `queued_start_item_moved`, `queued_start_mover_inactive`.
- Every new `errors.*` and UI key goes in `web/src/i18n/en.json` and all of `ar de es fr ja ko pt zh` (`i18n completeness` fails otherwise).
- Times are written and sent in UTC; the web converts.
- Hand starts (no queued start ID) and `prompt_session` actions behave exactly as today.
- Loom's create body gains no field.
- Wrap every returned error with context; user-facing errors are `model.NewKeyedError`; log with `log.Ctx(ctx)`.
- Commit messages start with `[ADEVT-867]`. No `Co-Authored-By` trailer (the commit hook rejects it). Stage by path.
- Edit only under this worktree: `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-867-queued-starts-retr_18f06f3c3a31bd1a`. Never the main checkout.

### Running commands on this machine

`mise` is not installed here: the pinned toolchain comes from `nix develop -c`. Anything that compiles or tests goes through loom's queue, in the foreground:

```bash
loom job run --mem 3 -d "<what>" -- nix develop -c sh -c '<command>'
```

So "Run: `cd api && go test ./internal/loom/ -run X -race`" means that command inside the wrapper. `make test` takes `--mem 4` and `GOFLAGS=-p=2`; E2E takes `--lock weaver-e2e --mem 4`. Database tests (`TestDB_*`) run through `scripts/db-test.sh`; a new or changed query is also run with `PREPARE` through `scripts/pg-scratch.sh` (`docs/claude/checking-sql-against-postgres.md`).

## Review Focus

1. **A pooled connection that died.** `GotConn` fires for a reused idle connection, so a request that fails on it must count as *no clear answer*, never as *never connected*. (Test in Task 1.)
2. **The item was retitled between attempts.** The lookup and the create-again must use the session row's stored title and workspace, not ones derived from the item now. (Test in Task 4.)
3. **The next try would land after the give-up time.** `next_attempt_at` is capped at `retry_until`, so the start fails on time instead of up to 5 minutes late. (Test in Task 7.)
4. **Loom answers 401 for the whole hour.** The start must fail at the limit with `loom_unauthorized`, not loop, and not be mistaken for a refusal that fails at once on a lookup. (Test in Task 7.)
5. **An old Activity event or warning without `until`.** `queued_start_retrying` must still render a sentence when `reason_params.until` is missing or unparsable. (Test in Task 10.)

---

### Task 1: Loom client — never connected, the lookup, resume

**Files:**
- Modify: `api/internal/loom/client.go`
- Test: `api/internal/loom/client_test.go`

**Interfaces:**
- Produces:
  - `var ErrNotSent` — `errors.Is(ErrNotSent, ErrUnreachable)` is true.
  - `var ErrLookupUnsupported error`
  - `type FoundSession struct { ID int64 \`json:"id"\`; CreatedAt time.Time \`json:"created_at"\` }`
  - `func (c *Client) FindSessions(ctx context.Context, workspace, title string) ([]FoundSession, error)`
  - `func (c *Client) Resume(ctx context.Context, id int64) error`

- [ ] **Step 1: Write the failing tests** in `client_test.go`:

| Test | Setup | Assert |
|---|---|---|
| `TestClient_NeverConnectedIsErrNotSent` | `httptest` server started then closed; `Create` | `errors.Is(err, ErrNotSent)` and `errors.Is(err, ErrUnreachable)` |
| `TestClient_DroppedAfterSendIsNotErrNotSent` | handler hijacks the connection and closes it; `Create` | `errors.Is(err, ErrUnreachable)`, not `ErrNotSent` |
| `TestClient_5xxIsNotErrNotSent` | handler answers 502; `Create` and `Send` | as above |
| `TestClient_TimeoutAfterSendIsNotErrNotSent` | handler sleeps past `c.createHTTP.Timeout` set to 50 ms | as above |
| `TestClient_DeadPooledConnectionIsNotErrNotSent` | one good `Session` call, then the server closes client connections (`srv.CloseClientConnections()`) and the handler hijack-closes the next; `Send` | not `ErrNotSent` |
| `TestClient_FindSessions` | handler asserts `GET /api/v1/sessions`, query `workspace=ws&title=[P-1] T`, answers `[{"id":7,"created_at":"2026-12-12T10:00:00.25Z"}]`; another answers `[]` | one `FoundSession{ID: 7}` with that instant; then an empty, non-nil slice |
| `TestClient_FindSessions_Unsupported` | 404, then 405 | `errors.Is(err, ErrLookupUnsupported)` both times; not `ErrNotFound`, not `ErrUnreachable` |
| `TestClient_Resume` | asserts `POST /api/v1/sessions/7/resume`; then 503; then 409 `{"error":"the session is not paused (Running)"}` | nil; `ErrNotFinished`; a `*RejectedError` with `Status == 409` |

- [ ] **Step 2: Run** `cd api && go test ./internal/loom/ -race`. Expected: compile failure on the undefined names.
- [ ] **Step 3: Implement.** In `do`, attach a `httptrace.ClientTrace{GotConn: ...}` to the request context and, when `hc.Do` fails, wrap `ErrNotSent` if no connection was obtained, else `ErrUnreachable` as today. Define `ErrNotSent = fmt.Errorf("%w: no connection was opened", ErrUnreachable)`. `FindSessions` uses a `callOption` that maps 404 and 405 to `ErrLookupUnsupported` (options run before `statusError`) and returns `[]FoundSession{}` for an empty list. `Resume` reuses `notFinishedOn503`.
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-867] Loom client: tell a call that never connected from one with no clear answer; lookup and resume`.

---

### Task 2: Storage — the mark, pending keys, backoff columns, `wait_for`

**Files:**
- Create: `api/internal/database/migrations/000094_queued_start_retries.up.sql`, `.down.sql` (`make migrate-new name=queued_start_retries`)
- Modify: `api/internal/model/loom_session.go`, `api/internal/repository/agent_queued_start.go`, `api/internal/repository/loom_session.go`, `api/internal/service/agent_session_queued_start.go` and `agent_session_transition.go` and `agent_session.go` (compile fixes only), their fakes in `api/internal/service/agent_session_test.go`
- Test: `api/internal/repository/agent_queued_start_test.go`, `agent_queued_start_db_test.go`, the loom session repository's test files

**Interfaces:**
- Produces (model):
  - `AgentQueuedStart.AfterSessionID *uuid.UUID` (was a value), `WaitFor string`, `Attempts int`, `NextAttemptAt, RetryUntil *time.Time`, `RetryError *string`
  - `const AgentQueuedStartWaitClosed = "closed"`, `AgentQueuedStartWaitReady = "ready"`
  - `LoomSession.QueuedStartID *uuid.UUID`, `LoomSession.PendingKeyIDs []uuid.UUID`
- Produces (`AgentQueuedStartRepository`, interface in `service`, implementation in `repository`):
  - `Upsert` also writes `wait_for` (empty means `closed`), `attempts`, `next_attempt_at`, `retry_until`, `retry_error` from `q`.
  - `ListDue(ctx context.Context, now, staleBefore time.Time, limit int) ([]model.AgentQueuedStart, error)` — queued rows with `next_attempt_at` null or `<= now`, and starting rows with `updated_at < staleBefore`.
  - `Retry(ctx context.Context, id uuid.UUID, key string, next, until, at time.Time) error` — `state = 'queued'`, `attempts + 1`, `next_attempt_at = next`, `retry_until = COALESCE(retry_until, until)`, `retry_error = key`; skips a failed row.
  - `Release(ctx context.Context, id uuid.UUID, at time.Time) error` — a `starting` row back to `queued`, nothing else changed.
- Produces (`AgentSessionRepository` / `QueuedStartSessions`):
  - `Create` writes `queued_start_id`.
  - `GetByQueuedStart(ctx context.Context, queuedStartID uuid.UUID) (*model.LoomSession, error)` — the newest row with that mark, ended or not; `model.ErrNotFound`.
  - `ListUnconfirmed(ctx context.Context, limit int) ([]model.LoomSession, error)` — marked, no loom ID, not ended, oldest first.
  - `AddPendingKey(ctx context.Context, id, keyID uuid.UUID) error`; `ClearPendingKeys(ctx context.Context, id uuid.UUID) error`
  - `End`, `EndGone` and `EndClose` also empty `pending_key_ids`.

- [ ] **Step 1: Write the migration.** Up:
  - `agent_session_queued_starts`: `after_session_id` drops `NOT NULL` and its foreign key becomes `ON DELETE SET NULL`; add `wait_for TEXT NOT NULL DEFAULT 'closed' CHECK (wait_for IN ('closed', 'ready'))`, `attempts INTEGER NOT NULL DEFAULT 0`, `next_attempt_at TIMESTAMPTZ`, `retry_until TIMESTAMPTZ`, `retry_error TEXT`.
  - `loom_sessions`: add `queued_start_id UUID` (no foreign key: the queued start may be replaced or deleted first), `pending_key_ids UUID[] NOT NULL DEFAULT '{}'`, and a partial index on `queued_start_id` where it is not null.
  - Down reverses it; before restoring `NOT NULL` it deletes queued starts whose `after_session_id` is null.
- [ ] **Step 2: Write the failing repository tests.** Query-text tests beside the existing ones, and in `agent_queued_start_db_test.go`:

| Test | Assert |
|---|---|
| `TestDB_AgentQueuedStart_NullAnchorAndWaitFor` | `Upsert` with a nil `AfterSessionID` and `WaitFor: "ready"` round-trips through `GetForItem`; an empty `WaitFor` reads back `closed` |
| `TestDB_AgentQueuedStart_DeletingTheSessionKeepsTheStart` | deleting the `loom_sessions` row leaves the queued start with a nil `AfterSessionID` |
| `TestDB_AgentQueuedStart_ListDueSkipsFutureAttempts` | a row with `next_attempt_at = now + 1m` is absent, one at `now - 1s` and one with null are present |
| `TestDB_AgentQueuedStart_Retry` | after `Claim` then `Retry(key "loom_unreachable", next, until)`: state `queued`, attempts 1, both times set; a second `Retry` with a later `until` keeps the first `retry_until` and counts attempts 2 |
| `TestDB_AgentQueuedStart_Release` | `starting` to `queued`, attempts unchanged; a `failed` row is untouched |
| `TestDB_FailClose_LeavesAReadyStartQueued` | `FailClose` fails a `closed` queued start on that session and leaves a `ready` one `queued` |
| `TestDB_LoomSession_MarkAndPendingKeys` | `Create` with a mark; `GetByQueuedStart` finds it; `ListUnconfirmed` lists it and drops it once it has a loom ID or is ended; `AddPendingKey` twice then a scan gives both IDs; `End` empties them |

- [ ] **Step 3: Run** `scripts/db-test.sh` and `cd api && go test ./internal/repository/ -race`. Expected: FAIL (missing methods and columns).
- [ ] **Step 4: Implement** the model fields, the queries (add both new `loom_sessions` columns to `loomSessionColumns` and `scanLoomSession`; check every query that selects those columns under a table alias still lists them), and `failCloseQuery` with `AND q.wait_for = 'closed'`. Then fix the compile in `service` without changing behaviour: dereference `AfterSessionID` where the code compares it (`queueStart` sets `&closingID`), pass `now` to `ListDue`, and add the new methods to `asFakeQueue` and `asFakeSessions` (the fakes return rows in the real queries' order).
- [ ] **Step 5: Run** `PREPARE` for each new or changed query through `scripts/pg-scratch.sh`, then `scripts/db-test.sh` and `cd api && go test ./internal/repository/ ./internal/service/ -race`. Expected: PASS, with every existing service test unchanged and green.
- [ ] **Step 6: Commit** `[ADEVT-867] Storage: the session mark, pending keys, and the queued start's backoff and wait_for`.

---

### Task 3: Start keeps an unclear create for a workflow start

**Files:**
- Modify: `api/internal/service/agent_session.go` (`LoomClient`, `StartAgentInput`, `Start`, `Sync`, `end`), `api/internal/service/agent_session_close.go` (the two `s.revoke(ctx, *row.APIKeyID)` sites)
- Test: `api/internal/service/agent_session_test.go`

**Interfaces:**
- Consumes: Task 1's `loom.ErrNotSent`; Task 2's `QueuedStartID`, `PendingKeyIDs`.
- Produces:
  - `LoomClient` gains `FindSessions` and `Resume` (Task 1's signatures); `asFakeLoom` implements them with fields `found []loom.FoundSession`, `findErr error`, `findCalls [][2]string` (workspace, title), `resumeErr error`, `resumed []int64`.
  - `StartAgentInput.QueuedStartID *uuid.UUID` — set only for a workflow start.
  - `var errStartNotSent`, `var errStartUnconfirmed` (package `service`) and `func isStartNotSent(err error) bool`, `func isStartUnconfirmed(err error) bool`. Both errors also carry the keyed `loom_unreachable` error (`fmt.Errorf("%w: %w", sentinel, loomError(err))`), so `model.ErrorKey` still answers `loom_unreachable`.
  - `func (s *AgentSessionService) revokeKeys(ctx context.Context, row *model.LoomSession)` — revokes `APIKeyID` and every `PendingKeyIDs` entry; `end` and both close sites call it.

- [ ] **Step 1: Write the failing tests:**

| Test | Setup | Assert |
|---|---|---|
| `TestStart_MarkedRowCarriesTheQueuedStartID` | `Start` with `QueuedStartID: &id`, loom answers | the stored row's `QueuedStartID == id` |
| `TestStart_NeverConnected_UndoesAndSaysSo` | `createErr = loom.ErrNotSent`, with and without a mark | `isStartNotSent(err)`, key `loom_unreachable`, no session row, the key revoked |
| `TestStart_Unconfirmed_KeepsRowAndKeyForAWorkflowStart` | marked; `createErr = loom.ErrUnreachable` | `isStartUnconfirmed(err)`, key `loom_unreachable`; the row is still there, open, no loom ID, `APIKeyID` set; `keys.deleted` is empty; no `Kill` |
| `TestStart_Unconfirmed_HandStartStillUndoes` | no mark; `createErr = loom.ErrUnreachable` | not `isStartUnconfirmed`; row deleted, key revoked (today's behaviour) |
| `TestStart_Refused_UndoesEvenWhenMarked` | marked; `createErr = &loom.RejectedError{Status: 409, Message: "x"}` | key `loom_rejected`; row deleted, key revoked |
| `TestSync_LeavesAMarkedStartingRowAlone` | two rows with no loom ID, created 6 min ago, one marked | the unmarked one is ended; the marked one is still open |
| `TestEnd_RevokesPendingKeys` | a row with `APIKeyID` and two `PendingKeyIDs`; end it through `EndForItem` | all three keys deleted |

- [ ] **Step 2: Run** `cd api && go test ./internal/service/ -run 'TestStart_|TestSync_LeavesAMarked|TestEnd_Revokes' -race`. Expected: FAIL.
- [ ] **Step 3: Implement.** In `Start`: set `row.QueuedStartID`; after `s.loom.Create` fails, classify in this order: `loom.ErrNotSent` → `undoStart`, return the `errStartNotSent` error; `loom.ErrUnreachable` and `in.QueuedStartID != nil` → keep everything, return the `errStartUnconfirmed` error; otherwise today's path. `Sync` skips a row with no loom ID and a non-nil `QueuedStartID`.
- [ ] **Step 4: Run** `cd api && go test ./internal/service/ -race`. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-867] Start: a workflow start keeps its row and key when loom gives no clear answer`.

---

### Task 4: Confirming a kept start with loom

**Files:**
- Create: `api/internal/service/agent_session_confirm.go`
- Modify: `api/internal/service/agent_session.go` (split `Start` so its checks-and-prompt half and its mint-and-create half are callable separately)
- Test: `api/internal/service/agent_session_confirm_test.go`

**Interfaces:**
- Consumes: Tasks 1 to 3.
- Produces:
  - `type ConfirmCreate struct { Info *model.AuthInfo; ProjectKey string; ItemNumber int; In StartAgentInput }`
  - `func (s *AgentSessionService) ConfirmStart(ctx context.Context, row *model.LoomSession, create *ConfirmCreate) (adopted bool, err error)`
  - `func (s *AgentSessionService) DiscardUnconfirmed(ctx context.Context, row *model.LoomSession)` — `revokeKeys`, then delete the row; failures are logged.
  - `var errLookupUnsupported` (package `service`), returned wrapped when loom answers `loom.ErrLookupUnsupported`.

`ConfirmStart` contract (rule 2). `row` is a marked row with no loom ID.

1. Look up `FindSessions(row.LoomWorkspace, row.Title)`. Keep candidates created at or after `row.CreatedAt` truncated to the second, whose ID no other session row holds (the builder adds the repository lookup this needs).
2. A candidate: store its ID on the row. If `row.PendingKeyIDs` is empty, nothing else. Otherwise leave every key as it is (they are revoked when the session ends). Return `true, nil`.
3. No candidate and `create == nil`: return `false, nil`.
4. No candidate and `create != nil`: run `Start`'s checks and render the prompt for `create`, but keep `row.Title` and `row.LoomWorkspace`. A failed check returns its keyed error. Mint a new key, then create:
   - answered: store the ID, make the new key the row's `APIKeyID`, revoke the old `APIKeyID` and every pending key, clear the pending list. Return `true, nil`.
   - `*loom.RejectedError` with 409: revoke the new key, look up once more; a candidate is adopted as in 2; none returns `loomError(err)` (key `loom_rejected`).
   - `loom.ErrNotSent`: revoke the new key; return the `errStartNotSent` error.
   - other `loom.ErrUnreachable`: `AddPendingKey(row.ID, newKey)`; return the `errStartUnconfirmed` error.
   - any other refusal: revoke the new key; return `loomError(err)`.
5. A lookup error: `loom.ErrLookupUnsupported` → `errLookupUnsupported`; anything else → `loomError(err)` (keys `loom_unreachable`, `loom_unauthorized`, `loom_rejected`).

- [ ] **Step 1: Write the failing tests** (`newASEnv`, a marked row created at `12:00:00.7`, key `k1`):

| Test | Loom | Assert |
|---|---|---|
| `TestConfirmStart_FoundIsAdopted` | lookup `[{9, 12:00:00}]` (loom truncated the time) | `true`; row has loom ID 9 and key `k1`; no create, no kill, nothing revoked |
| `TestConfirmStart_IgnoresOlderAndHeldSessions` | lookup `[{4, 11:59:58}, {5, 12:00:05}]`, another row already holds 5 | `false, nil` with `create == nil` |
| `TestConfirmStart_UsesTheRowsTitleAndWorkspace` | the item was retitled after the row was made; `create` set; lookup `[]` | `findCalls[0]` and `created[0]` both carry `row.Title` and `row.LoomWorkspace` |
| `TestConfirmStart_NotFoundCreatesAgainOnTheSameRow` | lookup `[]`, create answers 12 | `true`; same row ID, loom ID 12, a new `APIKeyID`; `k1` revoked; one session row for the item |
| `TestConfirmStart_NotWantedNeverCreates` | lookup `[]`, `create == nil` | `false, nil`; `len(loom.created) == 0` |
| `TestConfirmStart_409ThenFoundAdoptsTheFirst` | lookup `[]`, create 409, second lookup `[{9, 12:00:20}]` | `true`; loom ID 9; `APIKeyID == k1`; the new key revoked |
| `TestConfirmStart_409AndNothingFoundIsRejected` | lookup `[]`, create 409, lookup `[]` | key `loom_rejected`; new key revoked; row still there (the caller discards) |
| `TestConfirmStart_SecondUnclearCreateKeepsBothKeys` | lookup `[]`, `createErr = loom.ErrUnreachable` | `isStartUnconfirmed(err)`; `PendingKeyIDs` holds the new key; nothing revoked |
| `TestConfirmStart_AdoptAfterTwoUnclearKeepsEveryKey` | row with one pending key; lookup finds | `true`; nothing revoked; ending the session then revokes both |
| `TestConfirmStart_CreateNeverConnected` | lookup `[]`, `createErr = loom.ErrNotSent` | `isStartNotSent(err)`; new key revoked; `k1` kept |
| `TestConfirmStart_FailedCheckDoesNotCreate` | the mover is no longer the assignee | key `agent_not_assignee`; no create; no key minted |
| `TestConfirmStart_LookupErrors` | `findErr` = `ErrLookupUnsupported` / `ErrUnreachable` / `ErrUnauthorized` | `errors.Is(err, errLookupUnsupported)` / key `loom_unreachable` / key `loom_unauthorized` |
| `TestDiscardUnconfirmed` | a row with `k1` and one pending key | both revoked; row gone |

- [ ] **Step 2: Run** `cd api && go test ./internal/service/ -run 'TestConfirmStart|TestDiscardUnconfirmed' -race`. Expected: FAIL.
- [ ] **Step 3: Implement.** Split `Start` first, behaviour unchanged, and run the whole service suite before writing `ConfirmStart`.
- [ ] **Step 4: Run** `cd api && go test ./internal/service/ -race`. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-867] Confirm a kept start with loom: adopt what is found, create again on the same row`.

---

### Task 5: Prompting a session once it can take one

**Files:**
- Modify: `api/internal/service/agent_session_transition.go` (`promptRow`; new `PromptQueued`)
- Test: `api/internal/service/agent_session_transition_test.go`

**Interfaces:**
- Consumes: Task 1 (`ErrNotSent`, `Resume`).
- Produces:
  - `var errPromptNotSent` and `func isPromptNotSent(err error) bool` — the prompt provably was not delivered and the cause is transient. The error also carries the keyed loom error.
  - `promptRow` returns an `errPromptNotSent` error when the status read fails with `loom.ErrUnreachable` (either kind), or the send fails with `loom.ErrNotSent`. Everything else it returns is unchanged.
  - `func (s *AgentSessionService) PromptQueued(ctx context.Context, row *model.LoomSession, prompt string) (*SessionDispatch, error)` — `(nil, nil)` means "not yet". `prompt` is sent as given.

`PromptQueued` contract (rule 10, "each try"). `row` is open, not closing, with a loom ID. It reads the session from loom and stores the state, as `promptRow` does. Then by status:

| Loom says | Does | Returns |
|---|---|---|
| 404 | `endGone(row)` | `errAgentSessionGone()` |
| read fails with `ErrUnreachable` | | an `errPromptNotSent` error |
| `Loading`, `Recoverable` | nothing | `nil, nil` |
| `Paused` | `Resume` | `nil, nil` when it answers, is refused (`*RejectedError`) or is `ErrNotFinished`; an `errPromptNotSent` error when it fails with `ErrUnreachable` |
| anything else | `Send` | the `prompted` dispatch on success; `nil, nil` for a 409; an `errPromptNotSent` error for `ErrNotSent`; `relayError` for the rest (an unclear send is `loom_unreachable`) |

- [ ] **Step 1: Write the failing tests:** `TestPromptQueued` as a table over the rows above (each asserting the return and `len(loom.sent)`, `loom.resumed`), plus `TestPromptQueued_UnclearSendIsNotRetryable` (`sendErr = loom.ErrUnreachable` → key `loom_unreachable`, `!isPromptNotSent(err)`) and `TestPromptRow_ClassifiesNotSent` (status read `ErrUnreachable` → `isPromptNotSent`; send `ErrNotSent` → `isPromptNotSent`; send `ErrUnreachable` → not).
- [ ] **Step 2: Run** `cd api && go test ./internal/service/ -run 'TestPromptQueued|TestPromptRow_' -race`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `cd api && go test ./internal/service/ -race`. Expected: PASS (`TestApplyTransitionAction_LoomErrors` still sees `loom_unreachable`).
- [ ] **Step 5: Commit** `[ADEVT-867] Prompt a session once it can take one: resume a paused one, never send twice`.

---

### Task 6: The move queues what can be retried

**Files:**
- Modify: `api/internal/service/agent_session_transition.go` (`SessionDispatch`, `ApplyTransitionAction`, `queueStart`, `startForTransition`, `requestTransitionClose`), `api/internal/service/transition_trigger.go` (`reasonFor`, `recordRun`), `api/internal/service/agent_session_queued_start.go` (the retry constants)
- Test: `api/internal/service/agent_session_transition_test.go`, `transition_trigger_test.go`

**Interfaces:**
- Consumes: Tasks 2, 3, 5.
- Produces:
  - `var queuedStartBackoff = []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute}`, `const queuedStartRetryLimit = time.Hour`, `func queuedStartDelay(steps []time.Duration, attempts int) time.Duration` (`attempts` is the count of failed tries so far, 1-based; past the end it returns the last step).
  - `const reasonQueuedStartRetrying = "queued_start_retrying"` and `func errQueuedStartRetrying(until time.Time) error` — `model.ErrUnavailable`, params `{"until": until.UTC().Format(time.RFC3339)}`.
  - `SessionDispatch.QueuedFor string` — `"closed"` or `"ready"` when `Outcome` is `DispatchQueued`; the trigger's `recordRun` writes it to the run event as `waiting_for`.

Behaviour of `ApplyTransitionAction`, for a `start_session` action when the service has a queue (other actions: unchanged):

1. It makes the queued start's ID (UUIDv7) before any start and passes it as `StartAgentInput.QueuedStartID`.
2. A start that returns `isStartNotSent` or `isStartUnconfirmed`: upsert a queued start with that ID, `AfterSessionID` nil, `Attempts: 1`, `NextAttemptAt: now + 15s`, `RetryUntil: now + 1h`, `RetryError: "loom_unreachable"`, on `context.WithoutCancel(ctx)` with `agentCleanupTimeout`. Return `errQueuedStartRetrying(RetryUntil)`. If the upsert fails, log it and return the start's own error.
3. `reuse_or_new` on an open row, from `promptRow`:
   - `agent_session_starting` or `agent_session_paused`: upsert a queued start with `AfterSessionID: &row.ID`, `WaitFor: "ready"`, `RetryUntil: now + 1h`, no attempt fields; return `SessionDispatch{RowID: row.ID, Outcome: DispatchQueued, QueuedFor: "ready"}`.
   - `isPromptNotSent`: the same row plus `Attempts: 1`, `NextAttemptAt: now + 15s`, `RetryError` = the error's key; return `errQueuedStartRetrying`.
   - `agent_session_gone` still falls through to a start, now by 2.
4. The closing case sets `QueuedFor: "closed"`.
5. An upsert refused because the item's row is `starting` returns `errAgentSessionStarting()`, as today.

`requestTransitionClose` no longer refuses a row with no loom ID (rule 12). `reasonFor` returns the error's key and params first when the key is `queued_start_retrying`, before its timeout check.

- [ ] **Step 1: Write the failing tests:**

| Test | Assert |
|---|---|
| `TestQueuedStartDelay` | attempts 1..7 → `15s, 30s, 1m, 2m, 5m, 5m, 5m` |
| `TestApplyTransitionAction_StartNeverConnectedIsQueued` | `new`, no session, `createErr = loom.ErrNotSent`: key `queued_start_retrying` with `until = now + 1h`; a queued start with nil `AfterSessionID`, attempts 1, `NextAttemptAt = now + 15s`, `RetryError = loom_unreachable`, the trimmed prompt and the move's fields; no session row |
| `TestApplyTransitionAction_StartUnclearIsQueuedWithItsRow` | `createErr = loom.ErrUnreachable`: the same error; the kept session row's `QueuedStartID` equals the queued start's `ID` |
| `TestApplyTransitionAction_StartRefusedIsNotQueued` | 409 from loom: key `loom_rejected`, nothing queued |
| `TestApplyTransitionAction_QueueWriteFailsReportsThePlainFailure` | `upsertErr` set: key `loom_unreachable`, nothing queued |
| `TestApplyTransitionAction_PromptSessionIsNeverQueued` | a `prompt_session` `reuse_or_new` whose start never connects: key `loom_unreachable`, nothing queued, no marked row |
| `TestApplyTransitionAction_ReuseOrNewOnNotReadyQueues` | table: row with no loom ID; `Loading`; `Paused`; `Recoverable` → `DispatchQueued`, `QueuedFor "ready"`, queued start `WaitFor "ready"` on that row, `RetryUntil = now + 1h`, attempts 0; nothing sent |
| `TestApplyTransitionAction_ReuseOrNewLoomDownQueues` | status read `ErrUnreachable`, and separately send `ErrNotSent` → key `queued_start_retrying`; a `ready` row with attempts 1 |
| `TestApplyTransitionAction_ReuseOrNewUnclearSendFails` | send `ErrUnreachable` → key `loom_unreachable`; nothing queued |
| `TestApplyTransitionAction_NewOnPausedStillFails` | `new` on a paused and on a starting row → `transition_action_session_active` |
| `TestApplyTransitionAction_EndOnStartingRecordsTheClose` | `end_session` on a row with no loom ID → `DispatchCloseRequested`; then `start_session` `new` → `DispatchQueued`, `QueuedFor "closed"` |
| `TestTransitionTrigger_RetryingWinsOverTimeout` | the sessions fake returns `errQueuedStartRetrying(t)` after the action's deadline has passed → the warning's `reason` is `queued_start_retrying`, `ReasonParams["until"]` is `t`; the failed event carries both |
| `TestTransitionTrigger_QueuedRunRecordsWaitingFor` | a `queued` dispatch with `QueuedFor "ready"` → the run event's metadata has `waiting_for: "ready"` |

Update the cells of `TestApplyTransitionAction_PolicyTable` that these rules change, and say which in the commit body.

- [ ] **Step 2: Run** `cd api && go test ./internal/service/ -run 'TestQueuedStartDelay|TestApplyTransitionAction|TestTransitionTrigger' -race`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `cd api && go test ./internal/service/ -race`. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-867] The move queues a start that can be retried, and one whose session is not ready`.

---

### Task 7: Worker — retries, give-up, confirming, dead workers

**Files:**
- Modify: `api/internal/service/agent_session_queued_start.go`
- Test: `api/internal/service/agent_session_queued_start_test.go`

**Interfaces:**
- Consumes: Tasks 2 to 6.
- Produces:
  - `QueuedStarter` gains `ConfirmStart`, `DiscardUnconfirmed` and `PromptQueued` (Tasks 4 and 5's signatures); `qsStarter` implements them, recording calls and returning scripted results.
  - `QueuedStartSessions` gains `GetByQueuedStart` and `ListUnconfirmed`.
  - `QueuedStartDeps.Backoff []time.Duration` and `RetryLimit time.Duration`, defaulting to `queuedStartBackoff` and `queuedStartRetryLimit`.

`advanceOne`, in this order, for a row that is not `starting`:

1. **Give up** when `RetryUntil` is set and `now >= RetryUntil`: fail the row with `RetryError` if set, else for a `ready` row `agent_session_paused` when the session's stored status is Paused or Recoverable and `agent_session_starting` otherwise, else `loom_unreachable`; record the failed event; *then* `DiscardUnconfirmed` its own marked row if that row has no loom ID.
2. **Own row** `own := GetByQueuedStart(q.ID)`. If it has a loom ID: the start worked (someone adopted or finished it): delete the queued start, then record the run and the `started` event with `SentAt = own.CreatedAt`.
3. Today's waits and checks, with these changes:
   - a nil `AfterSessionID` waits on nothing;
   - a `ready` row is Task 8's;
   - "newer session" for a row with no session to compare (nil `AfterSessionID`): the item's latest row was created after `q.CreatedAt` and is not `own`;
   - a dropped or failed queued start leaves `own` alone (Task 8's sweep owns it).
4. **Claim**, then:
   - `own` exists (no loom ID): `ConfirmStart(own, create)`, with `create` nil when `own.Closing()`.
   - else `Start` with `QueuedStartID: &q.ID`.
5. **Outcomes:**
   - success (or `adopted`): delete the row, then record; if the delete fails, log and return without recording (step 2 records on a later run).
   - `false, nil` from `ConfirmStart`; `isStartNotSent`; `isStartUnconfirmed`; or a keyed `loom_unreachable` / `loom_unauthorized`: a failed try → `retry` with the error's key (`loom_unreachable` when there is no error).
   - `errLookupUnsupported`: fail with `loom_unreachable`, then `DiscardUnconfirmed(own)`.
   - `agent_session_active`: drop quietly, as today.
   - anything else: fail with its key; then `DiscardUnconfirmed(own)` only for `loom_rejected` (a failed check leaves `own` to the sweep, rule 2).

`retry(q, key)`: `until := q.RetryUntil` or `now + RetryLimit`; `next := min(now + queuedStartDelay(Backoff, q.Attempts+1), until)`; `Queue.Retry(q.ID, key, next, until, now)`. When `q.RetryError` was nil, also record a `transition_action_failed` event with reason `queued_start_retrying` and `reason_params.until`.

`resolveStale` (rule 7), replacing today's body:

| What the dead try left | Do |
|---|---|
| `own` with a loom ID | as step 2 |
| `own` without one | `Release` (the next run confirms it) |
| no `own`; a `ready` row whose session is open with a loom ID | fail with `queued_start_interrupted` |
| no `own`, otherwise | `Release` |

Remove `TestQueuedStart_LoomDownFailsOnceNoRetry`; its replacement is the first test below. Rewrite `TestQueuedStart_DeleteFailsAfterStartThenStaleRuleDeletes` to assert the event is recorded exactly once, by the later run.

- [ ] **Step 1: Write the failing tests** (`newQSTest`; `x.now` advances between `x.advance()` calls):

| Test | Assert |
|---|---|
| `TestQueuedStart_LoomDownRetriesUntilItWorks` | starter fails `errStartNotSent` three times then succeeds: tries happen at +0, +15s, +45s, +1m45s and not in between; the row is gone; events are `transition_action_failed:queued_start_retrying` once, then `transition_action_run:started` |
| `TestQueuedStart_GivesUpAfterAnHour` | starter always `errStartNotSent`: at `first failure + 1h` the row is `failed` with `loom_unreachable`, one final `transition_action_failed:loom_unreachable`, and no start after that |
| `TestQueuedStart_NextAttemptIsCappedAtTheLimit` | a row with `RetryUntil = now + 2m` and attempts 6 fails once more: `NextAttemptAt == RetryUntil`, not `now + 5m` |
| `TestQueuedStart_UnauthorizedForAnHourFailsWithIt` | `ConfirmStart` always returns the keyed `loom_unauthorized`: retried by the backoff, failed at the limit with `loom_unauthorized`, then discarded |
| `TestQueuedStart_UnclearThenAdopted` | first try `errStartUnconfirmed` (a marked row exists); next run `ConfirmStart` returns `true`: one `Start` call, one `ConfirmStart` call with a non-nil `create`, row gone, `started` recorded with `SentAt = own.CreatedAt` |
| `TestQueuedStart_ClosingOwnRowIsNeverCreatedAgain` | `own` is closing: `ConfirmStart` is called with a nil `create` |
| `TestQueuedStart_OlderLoomFailsThenDiscards` | `ConfirmStart` returns `errLookupUnsupported`: row `failed` `loom_unreachable`; `DiscardUnconfirmed` called after `Fail` |
| `TestQueuedStart_GiveUpFailsBeforeItDiscards` | call order at the limit: `Fail`, then `DiscardUnconfirmed` |
| `TestQueuedStart_RefusedAtCreateAgainDiscards` | `ConfirmStart` returns `loom_rejected`: failed with it, discarded |
| `TestQueuedStart_FailedCheckLeavesTheRowToTheSweep` | `ConfirmStart` returns `agent_not_assignee`: failed with it, `DiscardUnconfirmed` not called |
| `TestQueuedStart_ChecksRunBeforeEveryTry` | between two tries the item leaves `to_status`: no second `Start`; dropped with `queued_start_item_moved`. Same shape for an inactive mover and for a hand-started newer session (dropped quietly) |
| `TestQueuedStart_NullAnchorStartsWhenDue` | nil `AfterSessionID`, `NextAttemptAt` in the past: starts; in the future: `ListDue` never returns it |
| `TestQueuedStart_OwnRowWithALoomIDFinishesTheStart` | a queued (not starting) row whose `own` already has a loom ID: no loom call, row gone, `started` recorded once |
| `TestQueuedStart_Stale` | the four rows of the `resolveStale` table |
| `TestQueuedStart_ClaimLostDoesNothing` | with `qsClaimLost`: no `Start`, no `ConfirmStart` |

- [ ] **Step 2: Run** `cd api && go test ./internal/service/ -run TestQueuedStart -race`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `cd api && go test ./internal/service/ -race`. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-867] Queued starts retry with a backoff, confirm an unclear start and give up after an hour`.

---

### Task 8: Worker — the `ready` wait and the sweep of unwanted rows

**Files:**
- Modify: `api/internal/service/agent_session_queued_start.go`
- Test: `api/internal/service/agent_session_queued_start_test.go`

**Interfaces:**
- Consumes: Task 7; Task 5's `PromptQueued`; `postOutputNote`.
- Produces: nothing new.

**The `ready` row** (`WaitFor == "ready"`, session `S` = `AfterSessionID`), after Task 7's give-up and the item, status and mover checks:

| `S` | Do |
|---|---|
| gone (nil anchor) or ended | continue as a start (Task 7 from the "newer session" check on) |
| closing | return: wait for the close |
| no loom ID | return |
| otherwise | claim, then `PromptQueued(S, sent)` where `sent` is the stored prompt plus `postOutputNote("<KEY>-<n>")` for a post-output action |

`PromptQueued` outcomes: a dispatch → delete the row, record the run (`RecordRun` with the dispatch, for a post-output action) and a `transition_action_run` event with outcome `prompted` and `session_id`; `nil, nil` → `Release`; `isPromptNotSent` → `retry` with the error's key; `agent_session_gone` → `Release` (the next run starts a new session); anything else → fail with its key.

**The sweep** (rule 8), after the due rows, inside the same budget and `ctx` checks: for each row of `ListUnconfirmed(queuedStartBatch)`, load the item's queued start; skip the row when that queued start's ID equals the row's mark and it is not failed (Task 7 drives it). Otherwise: discard it when `now >= row.CreatedAt + RetryLimit`; else `ConfirmStart(row, nil)`, and discard on `errLookupUnsupported`. Any other error is logged; nothing is recorded on the item.

- [ ] **Step 1: Write the failing tests:**

| Test | Assert |
|---|---|
| `TestQueuedStart_Ready` | table over the `S` rows above and the `PromptQueued` outcomes: calls made, row state after, events |
| `TestQueuedStart_ReadySendsThePostOutputNoteOnce` | post-output action: the prompt passed is the stored one plus `postOutputNote("PROJ-1")`; `RecordRun` got a `prompted` dispatch; a second `advance` makes no call |
| `TestQueuedStart_ReadySessionEndedStartsANewOne` | `S` ended: `Start` is called with the stored prompt and `QueuedStartID` |
| `TestQueuedStart_ReadyGivesUpWithWhatItWaitedOn` | at move + 1h: `S` with stored status `Paused` → `agent_session_paused`; `starting` → `agent_session_starting`; a set `RetryError` wins |
| `TestQueuedStart_ReadyRetryRecordsTheRetryingEventOnce` | a `ready` row queued with no failure hits `isPromptNotSent` twice: one `queued_start_retrying` event |
| `TestQueuedStart_SweepAdoptsAnUnwantedRow` | a marked row with no loom ID and no queued start: `ConfirmStart(row, nil)` each run; no item event |
| `TestQueuedStart_SweepSkipsAWantedRow` | the item's queued start names the row and is queued or starting: no `ConfirmStart` from the sweep |
| `TestQueuedStart_SweepTakesOverAfterTheStartFailed` | the queued start is `failed`: the sweep confirms |
| `TestQueuedStart_SweepDiscardsAtTheLimitAndOnAnOlderLoom` | a row created 1h ago is discarded without a lookup; `errLookupUnsupported` discards |
| `TestQueuedStart_SweepRespectsTheBudget` | the deadline passed during the due rows: the sweep makes no call |

- [ ] **Step 2: Run** `cd api && go test ./internal/service/ -run TestQueuedStart -race`. Expected: FAIL.
- [ ] **Step 3: Implement.** No change to `api/cmd/worker/main.go` is needed if `*AgentSessionService` and `*repository.LoomSessionRepository` satisfy the grown interfaces; build the worker to confirm.
- [ ] **Step 4: Run** `cd api && go test ./internal/service/ -race && go build ./cmd/...`. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-867] Queued starts wait for a session to be ready, and unwanted kept rows are swept`.

---

### Task 9: The API shows a pending start

**Files:**
- Modify: `api/internal/service/agent_session.go` (`AgentSessionView`, `Get`, `queuedStartFor`), `api/internal/handler/agent_session.go`
- Test: `api/internal/service/agent_session_queued_start_test.go` (`TestAgentSessionGet_QueuedStartShown`), `api/internal/handler/agent_session_test.go`, the work item handler's test file that already asserts `transition_action_failed` warnings

**Interfaces:**
- Consumes: Task 2's fields.
- Produces:
  - `AgentSessionView.Session` may be nil; `AgentSessionView.QueuedWaitingFor string`.
  - Response: `"session"` is `null` when the item has no session row and a queued start to show. `queued_start` gains `"waiting_for"` (`"closed"`, `"ready"`, `"loom"`, `"confirm"`; absent for a failed start), `"reason"` (the `RetryError` key or null), `"next_attempt_at"` and `"retry_until"` (RFC 3339 UTC or null).

`waiting_for`, first match: the item's latest session is the queued start's own marked row with no loom ID → `confirm`; `NextAttemptAt` is in the future → `loom`; `AfterSessionID` set and `WaitFor` ready → `ready`; `AfterSessionID` set → `closed`; else `loom`.

A queued or starting row is shown when the item has no session; or the latest session is its `AfterSessionID`; or the latest session is its own marked row; or it has no `AfterSessionID` and the latest session was not created after it. A failed row: as today, and also when the item has no session and is still in `ToStatus`. With no session and nothing to show, `Get` returns `agent_session_not_found` (404), as today.

- [ ] **Step 1: Write the failing tests:** extend `TestAgentSessionGet_QueuedStartShown` with one case per `waiting_for` value and per show rule; `TestAgentSessionHandler_Get_NoSessionWithAPendingStart` (200, `"session": null`, `queued_start.waiting_for == "loom"`, both times present); `TestAgentSessionHandler_Get_NoSessionNoStartIs404`; and a status-move handler test, `TestWorkItemHandler_Update_TransientStartWarnsRetrying`, that sends the PATCH with a trigger whose session start returns `errQueuedStartRetrying` and asserts the warning's `params.reason == "queued_start_retrying"` and `reason_params.until`.
- [ ] **Step 2: Run** `cd api && go test ./internal/service/ ./internal/handler/ -run 'AgentSession|TransientStart' -race`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `cd api && go test ./internal/service/ ./internal/handler/ -race`. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-867] The agent-session view shows a pending start, with no session too`.

---

### Task 10: Web — the Agent tab lines, the toast and Activity

**Files:**
- Modify: `web/src/api/agentSessions.ts`, `web/src/utils/agentSession.ts`, `web/src/utils/transitionWarnings.ts`, `web/src/components/agent/AgentQueuedStart.tsx`, `web/src/components/agent/AgentSessionPane.tsx` and every other reader of `useAgentSession`'s `view.session`, `web/src/i18n/*.json` (nine files)
- Test: `web/src/utils/agentSession.test.ts`, `web/src/utils/transitionWarnings.test.ts`

**Interfaces:**
- Consumes: Task 9's response.
- Produces:
  - `AgentSessionView.session: AgentSession | null`; `AgentQueuedStart` gains `waiting_for?: 'closed' | 'ready' | 'loom' | 'confirm'`, `reason: string | null`, `next_attempt_at: string | null`, `retry_until: string | null`.
  - `export function queuedStartLine(q: AgentQueuedStart, live: boolean, formatTime: (iso: string) => string): { key: string; params: Record<string, string>; tone: 'attention' | 'error' }` in `agentSession.ts`; `AgentQueuedStart.tsx` only renders what it returns.

Copy, in `en.json` (translate for the other eight):

| Key | Text |
|---|---|
| `agent.queuedStart.waiting` (exists) | A new session starts once this one has closed. |
| `agent.queuedStart.ready` | The move's prompt is sent once this session is ready. |
| `agent.queuedStart.retrying` | Loom couldn't be reached. Weaver tries again at {{next}} and keeps trying until {{until}}. |
| `agent.queuedStart.confirming` | Loom didn't answer when this session was started. Weaver is checking whether it started, until {{until}}. |
| `errors.queued_start_retrying` | Loom couldn't be reached. Weaver keeps trying until {{until}}. |
| `errors.queued_start_retrying_no_time` | Loom couldn't be reached. Weaver keeps trying. |
| `activity.transitionActionQueuedReady` | queued action {{number}} ({{action}}) on {{from}} → {{to}}; its prompt is sent once the session is ready |

`queuedStartLine`: failed → `agent.queuedStart.failed` with the reason (today's logic, moved here); `confirm` → confirming; `loom` → retrying, or `agent.queuedStart.starting` when `next_attempt_at` is null (a try is due now); `ready` → ready; `closed` or absent → today's waiting/starting choice by `live`.

`reasonText` in `transitionWarnings.ts`: for `queued_start_retrying`, format `reason_params.until` with a time formatter passed in by the callers (the user's timezone); when it is missing or not a date, use `errors.queued_start_retrying_no_time`. A `transition_action_run` event with outcome `queued` and `waiting_for: 'ready'` uses `activity.transitionActionQueuedReady`.

`AgentSessionPane` with a null session: the `AgentQueuedStart` line above the Start control it shows today for an item with no session. `agentPollMs` keeps polling a view with a null session while its start is pending.

- [ ] **Step 1: Write the failing tests:** `queuedStartLine` for each `waiting_for`, for failed, and for `loom` with a null `next_attempt_at`; `agentPollMs` for a null session with a pending and with a failed start; `formatTransitionWarning` and `formatTransitionActionEvent` for `queued_start_retrying` with a good `until`, a missing one and `"not a date"`; the `ready` queued Activity text.
- [ ] **Step 2: Run** `cd web && npx vitest run src/utils/agentSession.test.ts src/utils/transitionWarnings.test.ts`. Expected: FAIL.
- [ ] **Step 3: Implement**, then fix every `view.session` reader `npm run typecheck` reports.
- [ ] **Step 4: Run** `cd web && npm run lint && npm run typecheck && npx vitest run`. Expected: PASS, `i18n completeness` included.
- [ ] **Step 5: Commit** `[ADEVT-867] Web: show what a pending start waits for, and until when Weaver keeps trying`.

---

### Task 11: E2E — the stub and the done-when cases

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs`, `test/e2e/tests/workitems/transition-actions-trigger.spec.ts`

**Interfaces:**
- Consumes: everything above, in the Docker E2E stack.
- Produces (stub, no auth, documented in the file's header comment):
  - `GET /api/v1/sessions?workspace=&title=` → `[{id, created_at}]` of live sessions with that title (RFC 3339 with milliseconds); 400 without both parameters. Each session records its creation time.
  - `POST /api/v1/sessions/{id}/resume` → a paused session becomes `Ready`; 409 `the session is not paused (<status>)` otherwise.
  - `PUT /__stub/create-faults` with `{"drop_before": n, "drop_after": m}`: the next `n` creates destroy the socket without creating; the `m` after those create the session, then destroy the socket without answering.
  - `GET /__stub/sessions` lists resumes and sends per session, as it lists what Weaver sent today.

- [ ] **Step 1: Write the three specs**, each with its own `test.setTimeout` as the end-and-start spec has, each awaiting the move's `PATCH` before navigating (`test/e2e/CLAUDE.md`):
  - `a start loom answered with a dropped connection is adopted, not started twice`: `drop_after: 1`; move the item; the toast names the retry; within the timeout the Agent tab shows a live session, and `/__stub/sessions` holds exactly one session with the item's title.
  - `a start is retried once loom is back`: `drop_before: 2`; move; the Agent tab shows the retry line; then a live session with no further move; exactly one session in the stub.
  - `a reuse-or-new start on a paused session resumes it and sends the prompt once`: start a session, pause it through the stub, move through a transition with `start_session` `reuse_or_new`; the tab shows the ready line; then the stub shows one resume and exactly one send carrying the rendered prompt.
- [ ] **Step 2: Run** the spec file in Docker (`docs/claude/e2e-one-spec-docker.md`). Expected: the three new tests FAIL against a build without the stub changes; then implement the stub and run again: PASS, with the file's existing tests green.
- [ ] **Step 3: Commit** `[ADEVT-867] E2E: an unclear start is adopted, a failed one retried, a paused session resumed and prompted`.

---

### Task 12: Docs and the full gates

**Files:**
- Modify: `docs/ARCHITECTURE.md` (the queued-start part of the agent session section), `api/internal/service/agent_session_queued_start.go` doc comments if any still say "never retried"

- [ ] **Step 1: Rewrite the queued-start section** of `docs/ARCHITECTURE.md` to describe: the two failure kinds, the mark, confirming and create-again, the backoff and the hour, the `ready` wait, the sweep, the older-loom fallback, and that ADEVT-871 is loom's half. Remove the statement that a start is never retried.
- [ ] **Step 2: Run** `rg -n "never retried|is never retried" api docs/ARCHITECTURE.md`. Expected: only lines about a *prompt* never being sent twice.
- [ ] **Step 3: Run the gates:** `make test` (Go, MCP, web, `lint-docs`, `lint-ci`), `scripts/db-test.sh`, then `make test-e2e`. Expected: all pass; a failure outside this change is named with its test, not waved through.
- [ ] **Step 4: Commit** `[ADEVT-867] ARCHITECTURE: queued starts retry, confirm with loom and wait for a ready session`.
