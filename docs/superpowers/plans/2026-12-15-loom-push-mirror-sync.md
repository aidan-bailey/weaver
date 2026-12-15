# Request a mirror sync when loom reports a push: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Store loom's `push` block on each agent session row, and request a mirror-only fetch of the session's repository whenever its pushed head changes.

**Architecture:** loom's `push` block is decoded beside `head`/`ahead`/`pr`. It is stored by the same per-read statement as ADEVT-688's whereabouts (`setWhereaboutsQuery`), and `storeWhereabouts` compares the stored pushed head before and after. A change calls `RepoMirrorRepository.RequestSync` through a new optional dependency, wired only with the mirror on.

**Tech Stack:** Go (API and worker), Postgres 16 migrations, Node (the loom stub), Playwright.

**Spec:** `docs/superpowers/specs/2026-12-15-loom-push-mirror-sync-design.md`

## Global Constraints

- Prefix every commit message with `[ADEVT-1168]`. Never add a `Co-Authored-By` trailer: the commit-msg hook that rejects it isn't installed in loom worktrees.
- Edit only under this worktree: `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-1168-weaver-request-a_18f15854aeee60bd`.
- Run Go, make and npm through `nix develop -c …` (mise isn't installed on this machine). Run anything that compiles or tests through `loom job run` in the foreground: Go package tests with `--mem 3`, `make test` with `--mem 4` and `GOFLAGS=-p=2`, E2E with `--lock weaver-e2e --mem 4` (a per-spec stack under its own project name needs no lock) and `--workers=2`.
- Column names, exactly: `loom_push_head TEXT`, `loom_push_at TIMESTAMPTZ`, `loom_push_error TEXT`, `loom_push_error_at TIMESTAMPTZ`, all nullable.
- Store rules, exactly:
  - A non-empty `head` replaces the stored head, and its `at` replaces the stored time (null if unreadable).
  - A non-empty `error` replaces the stored error and its time.
  - An empty `error` with a non-empty `head` clears the stored error and its time.
  - Anything else keeps what is stored.
  - An ended row never changes.
- No UI, API payload or Push action change: `pushed_at`/`pushed_head` and the session JSON stay as they are.
- Times are stored in UTC. Wrap every returned error with context. Log through `log.Ctx(ctx)`.
- In the loom stub, change a field only when loom would, and stamp `push.at` only when `push.head` changes, never on each read.

## Review Focus

- **Loom's daemon restarts** and its block reads `{head: "", error: ""}`. The stored head and error are kept, and no sync is requested (Task 2's DB test, Task 3's empty-read test).
- **A failed push after a successful one:** `head` and `error` are both set, and both are stored. A later success clears the error (Task 2's DB test).
- **A session with no repository, or Weaver with the mirror off.** Its head is still stored, and nothing is requested and nothing panics. That includes a nil `Mirrors` interface, never a typed nil (Task 3).
- **The same pushed head read again,** by the next `loom.sync` or the feed after the worker. No second request (Task 3).
- **The mirror request fails.** The read stays stored, `Sync` returns nil, and later sessions in the same run are still read (Task 3).

---

### Task 1: Decode loom's push block

**Files:**
- Modify: `api/internal/model/loom_session.go` (`LoomWhereaboutsRead`, about line 102)
- Modify: `api/internal/loom/client.go` (`decodeSessionState`, about line 330)
- Modify: `web/src/api/loomTypes.ts` (`Session`, about line 104)
- Test: `api/internal/loom/client_test.go`

**Interfaces:**
- Produces:
  - `model.LoomPushRead{Head string; At *time.Time; Error string; ErrorAt *time.Time}`.
  - `model.LoomWhereaboutsRead.Push *LoomPushRead`, nil when loom sent no `push` block.
  - The TS `Push {auto: boolean; head: string; at: string; error: string; error_at: string}` and `Session.push?: Push`.

- [ ] **Step 1: Write the failing tests** in `client_test.go`, beside `TestSession_DecodesWhereabouts`:
  - `TestSession_DecodesPush`: the body adds `"push":{"auto":true,"head":"<sha40>","at":"2026-12-15T10:00:00Z","error":"rejected","error_at":"2026-12-15T10:05:00+02:00"}`. It wants `Push` to be `{Head: sha40, At: 2026-12-15T10:00:00Z, Error: "rejected", ErrorAt: 2026-12-15T08:05:00Z}`, both times with `Location() == time.UTC`.
  - `TestSession_PushUnknowns`, a table:
    - a body with no `push` gives `Push == nil`;
    - `"push":null` gives `Push == nil`;
    - `"push":{"auto":false,"head":"","at":"","error":"","error_at":""}` gives a non-nil `Push` with zero fields and nil times;
    - `"push":{"head":"<sha40>","at":"soon"}` gives `Head` set, `At == nil`, and no decode error.

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run --mem 3 -d "loom decode tests" -- nix develop -c sh -c 'cd api && go test ./internal/loom/ -run "TestSession_(DecodesPush|PushUnknowns)" -v'`
Expected: the build fails because `Push` is undefined.

- [ ] **Step 3: Implement.**
  - Add `LoomPushRead` and the `Push` field, with doc comments: `""` and nil mean "not reported" and never replace a stored value; loom's `head` is the last SHA pushed since its daemon started.
  - In `decodeSessionState`, decode `push` as `*struct{Head, At, Error, ErrorAt string}` with JSON names `head`, `at`, `error`, `error_at`. Parse each time with `time.Parse(time.RFC3339, …)` into UTC.
  - An empty time stays nil. An unparseable one stays nil, with `log.Ctx(ctx).Warn()` naming the session, as the usage block does. It never errors.

- [ ] **Step 4: Add the web type.** In `web/src/api/loomTypes.ts`, add `export interface Push` with a one-line doc ("whether the workspace pushes on commit, the last SHA pushed since loom's daemon started and when, and the latest failure, `''` once one succeeds, and when") and `push?: Push` on `Session` ("absent from an older loom").

- [ ] **Step 5: Run the package's tests**

Run: `loom job run --mem 3 -d "loom package tests" -- nix develop -c sh -c 'cd api && go test ./internal/loom/ -race'`
Expected: PASS. The existing whereabouts tests still pass, since their bodies carry no `push`.

- [ ] **Step 6: Commit**

```bash
git add api/internal/model/loom_session.go api/internal/loom/client.go api/internal/loom/client_test.go web/src/api/loomTypes.ts
git commit -m "[ADEVT-1168] Decode loom's push block on a session"
```

### Task 2: Store loom's push block on the session row

**Files:**
- Create: `api/internal/database/migrations/000105_loom_session_push.{up,down}.sql`, from `nix develop -c make migrate-new name=loom_session_push` (take whatever number it gives)
- Modify: `api/internal/model/loom_session.go` (`LoomSessionWhereabouts`)
- Modify: `api/internal/repository/loom_session.go` (`loomSessionColumns`, `scanLoomSession`, `setWhereaboutsQuery`, `SetWhereabouts`)
- Test: `api/internal/repository/loom_session_test.go`, `api/internal/repository/loom_session_db_test.go`

**Interfaces:**
- Consumes: `model.LoomPushRead` and `LoomWhereaboutsRead.Push` from Task 1.
- Produces:
  - `model.LoomSessionWhereabouts` gains `LoomPushHead *string`, `LoomPushAt *time.Time`, `LoomPushError *string` and `LoomPushErrorAt *time.Time`. `SetWhereabouts` returns them, and every `LoomSession` read scans them.
  - `SetWhereabouts`' signature doesn't change.

- [ ] **Step 1: Write the migration.** The up file adds the four columns of Global Constraints in one `ALTER TABLE loom_sessions`, under a header comment saying what they hold: loom's `push` block, filled from each read, kept when a read lacks a value, frozen once the row ends. The down file drops them with `DROP COLUMN IF EXISTS`.

- [ ] **Step 2: Write the failing tests.**
  - `loom_session_test.go`: `TestLoomSessionColumns_IncludeLoomPush` checks that `loomSessionColumns` contains each of the four names. `TestSetWhereaboutsQuery_ReturnsLoomPush` checks that `setWhereaboutsQuery`'s `RETURNING` clause (the text after `RETURNING`) contains each of them.
  - `loom_session_db_test.go`: `TestDB_LoomSessionSetWhereabouts_LoomPush`. Seed the session with `seedWhereaboutsSession`, then run the steps in order and check the four returned fields after each. `t1`, `t2` and `t3` are UTC times.

    | Step | `Push` in the read | Wanted head / at / error / error_at |
    |---|---|---|
    | 1 | `{Head: "p1", At: &t1}` | p1 / t1 / nil / nil |
    | 2 | nil (no block) | unchanged |
    | 3 | `{}` (daemon restart) | unchanged |
    | 4 | `{Head: "p1", At: &t1, Error: "rejected", ErrorAt: &t2}` | p1 / t1 / rejected / t2 |
    | 5 | `{Error: "still rejected", ErrorAt: &t3}` | p1 / t1 / still rejected / t3 |
    | 6 | `{Head: "p2", At: &t3}` | p2 / t3 / nil / nil |
    | 7 | `{Head: "p3"}` (unreadable `at`) | p3 / nil / nil / nil |

    Then re-read the row through a method that scans `loomSessionColumns`, the same one the existing DB tests use, and check it holds step 7's values.
  - Extend `TestDB_LoomSessionWhereabouts_EndedRowUnchanged`: after the row ends, a read with `Push{Head: "p9", Error: "x"}` leaves the four columns as they were.

- [ ] **Step 3: Run the unit tests and see them fail**

Run: `loom job run --mem 3 -d "repository query tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -run "TestLoomSessionColumns_IncludeLoomPush|TestSetWhereaboutsQuery_ReturnsLoomPush" -v'`
Expected: the build fails (`LoomPushHead` is undefined), or the tests FAIL.

- [ ] **Step 4: Implement.**
  - Add the four fields to `LoomSessionWhereabouts`, with doc comments.
  - Append the four columns to `loomSessionColumns` before `created_at` and scan them in `scanLoomSession` (times in UTC).
  - In `setWhereaboutsQuery`, add parameters `$7` (head), `$8` (at), `$9` (error) and `$10` (error_at), these SET clauses, and the four columns at the end of `RETURNING`:

```sql
loom_push_head     = COALESCE(NULLIF($7::text, ''), loom_push_head),
loom_push_at       = CASE WHEN $7::text <> '' THEN $8::timestamptz ELSE loom_push_at END,
loom_push_error    = CASE WHEN $9::text <> '' THEN $9::text WHEN $7::text <> '' THEN NULL ELSE loom_push_error END,
loom_push_error_at = CASE WHEN $9::text <> '' THEN $10::timestamptz WHEN $7::text <> '' THEN NULL ELSE loom_push_error_at END,
```

  - `SetWhereabouts` passes `""`/nil for all four when `b.Push` is nil, and the times as UTC (`any(nil)` when the pointer is nil). It scans the four new returned columns.
  - Extend the query's doc comment with the rule in one sentence.

- [ ] **Step 5: Check the query against Postgres.** Follow `docs/claude/checking-sql-against-postgres.md`: `PREPARE` the new `setWhereaboutsQuery` text in `scripts/pg-scratch.sh`'s throwaway database, with the migration applied.

Expected: `PREPARE` succeeds, and an `EXECUTE` against a seeded row returns the new columns.

- [ ] **Step 6: Run the repository tests, then the DB tests**

Run: `loom job run --mem 3 -d "repository tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -race'`, then `loom job run --mem 3 -d "make test-db" -- nix develop -c make test-db`
Expected: both PASS, including `TestDB_LoomSessionSetWhereabouts_LoomPush` and `TestMigrations_NoTwoShareAVersion`.

- [ ] **Step 7: Commit**

```bash
git add api/internal/database/migrations/000105_loom_session_push.up.sql api/internal/database/migrations/000105_loom_session_push.down.sql api/internal/model/loom_session.go api/internal/repository/loom_session.go api/internal/repository/loom_session_test.go api/internal/repository/loom_session_db_test.go
git commit -m "[ADEVT-1168] Store loom's pushed head and push error on the session row"
```

### Task 3: Request a mirror sync on a new pushed head

**Files:**
- Modify: `api/internal/service/agent_session.go` (`AgentSessionDeps`, `AgentSessionService`, `NewAgentSessionService`, `storeWhereabouts`, about line 1882)
- Modify: `api/cmd/server/main.go` (`agentDeps`, about line 430), `api/cmd/worker/main.go` (`NewAgentSessionService(...)`, about line 513)
- Modify: `docs/ARCHITECTURE.md` (the mirror's due rule, about line 135; the `loom.sync` paragraph, about line 748)
- Test: `api/internal/service/agent_session_test.go`

**Interfaces:**
- Consumes: `LoomSessionWhereabouts.LoomPushHead` (Task 2) and `LoomWhereaboutsRead.Push` (Task 1).
- Produces:
  - `type AgentMirrorSyncs interface { RequestSync(ctx context.Context, id uuid.UUID) (bool, error) }`, implemented by `*repository.RepoMirrorRepository`.
  - `AgentSessionDeps.Mirrors AgentMirrorSyncs`: optional; nil means no requests.

- [ ] **Step 1: Write the failing tests.**
  - Add `asFakeMirrors{calls []uuid.UUID; requested bool; err error}` and an `asEnv.mirrors` field, set in `newASEnv` with `requested: true` and passed as `Mirrors` in `deps()`.
  - Extend `asFakeSessions.SetWhereabouts` to apply Task 2's store rules for `b.Push` to `r`. Give the fake's head a fresh pointer: `ListActive` hands out copies, so compare by value.
  - All the tests below run through `e.sync(t)`, the worker's entry point:
    - `TestAgentSync_NewPushedHeadRequestsMirrorSync`: loom reports `Push{Head: "p1"}`. One sync gives `e.mirrors.calls == [e.repo.ID]` and `LoomPushHead == "p1"` on the stored row. A second sync with the same state still has exactly one call. Then `Push{Head: "p2"}` and a sync give two calls.
    - `TestAgentSync_EmptyPushReadRequestsNothing`: the row's `LoomPushHead` is already "p1". Reads with `Push == nil`, with `Push{}`, and with `Push{Error: "rejected"}` give no call, and the head stays "p1".
    - `TestAgentSync_PushedHeadWithoutARepositoryRequestsNothing`: the row's `SourceRepositoryID = nil` and `Push{Head: "p1"}` give no call, and the head is still stored.
    - `TestAgentSync_PushedHeadWithoutMirrorsStoresIt`: build the service from `d := e.deps(e.loom); d.Mirrors = nil` (an untyped nil, never a nil `*asFakeMirrors`). `Push{Head: "p1"}` and a sync store the head and don't panic.
    - `TestAgentSync_MirrorRequestErrorKeepsTheRead`: `e.mirrors.err = errors.New("db down")` and `Push{Head: "p1"}`. The sync returns nil, `row.Status` is loom's, and the head is stored. With a second active session (`e.start` on a second item, or a second row added to the fake), that session is read too: its state is stored.
  - Each test's comment says the dependency has only `RequestSync`, so no metadata sync is reachable from here. That is acceptance criterion 1's "no metadata sync".

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run --mem 3 -d "agent sync tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestAgentSync_(NewPushedHead|EmptyPushRead|PushedHeadWithout|MirrorRequestError)" -v'`
Expected: the build fails (`Mirrors` is undefined).

- [ ] **Step 3: Implement.**
  - Add `AgentMirrorSyncs` and `AgentSessionDeps.Mirrors`. The comment says: the mirror's sync request (`RepoMirrorRepository.RequestSync`), set only with the mirror on, nil for none.
  - Add a `mirrors` field, set in `NewAgentSessionService`.
  - In `storeWhereabouts`, take `before := row.LoomPushHead` before `SetWhereabouts`. After a non-nil result, call a new `s.requestMirrorSync(ctx, row, before)` when the new `LoomPushHead` is non-nil and differs by value from `before`.
  - `requestMirrorSync(ctx context.Context, row *model.LoomSession, before *string)` returns at once when `s.mirrors == nil` or `row.SourceRepositoryID == nil`.
    - A `false` answer logs at Debug ("repository not mirrored").
    - An error logs at Error with `loom_session_row` and `repository_id`, and never fails the read.
    - Its doc comment: a racing read (the API's feed and the worker's `loom.sync`) can request twice, which is harmless because the request only stamps `sync_requested_at`; and a failed request isn't retried: the next pushed head asks again, and `MIRROR_SYNC_INTERVAL` is the backstop.

- [ ] **Step 4: Wire both processes.**
  - In `api/cmd/server/main.go`, after the `agentDeps` literal: `if mirrorCfg.Enabled() { agentDeps.Mirrors = repository.NewRepoMirrorRepository(db) }`.
  - In `api/cmd/worker/main.go`, before `service.NewAgentSessionService(...)`: `var agentMirrors service.AgentMirrorSyncs` (an interface var, so it stays an untyped nil), set to `repository.NewRepoMirrorRepository(db)` inside `if mirrorCfg.Enabled()`, and pass `Mirrors: agentMirrors`.

- [ ] **Step 5: Update `docs/ARCHITECTURE.md`.**
  - In the mirror's due rule, "a Sync was requested since its last attempt" names both requesters: the repository's Sync route, and a loom session whose pushed head changed.
  - In the `loom.sync` paragraph, after the whereabouts sentences, add one or two: every read also stores loom's `push` block (`loom_push_head`, `loom_push_at`, `loom_push_error`, `loom_push_error_at`) under the same keep and freeze rules, with a successful head clearing a stored error. A changed pushed head requests a mirror sync of the session's repository (`AgentSessionDeps.Mirrors`, set in the server and the worker only with the mirror on), with no metadata sync. Loom's `head` isn't used, because it moves before the push finishes.

- [ ] **Step 6: Run the service tests and the docs lint**

Run: `loom job run --mem 3 -d "service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race'`, then `loom job run --mem 3 -d "lint-docs" -- nix develop -c make lint-docs`
Expected: both PASS.

- [ ] **Step 7: Commit**

```bash
git add api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/cmd/server/main.go api/cmd/worker/main.go docs/ARCHITECTURE.md
git commit -m "[ADEVT-1168] Request a mirror sync when a session's pushed head changes"
```

### Task 4: The loom stub's push block, and an E2E of the worker's request

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs` (the header's hook docs, about lines 61-81; `view`, about line 223; `push`, about line 500)
- Modify: `test/e2e/lib/loom.ts` (`StubWhereabouts`, about line 263)
- Create: `test/e2e/tests/workitems/agent-push-mirror-sync.spec.ts`

**Interfaces:**
- Consumes: the API and worker from Tasks 1-3.
- Produces:
  - `StubWhereabouts.push?: Partial<StubPush>`, with `export interface StubPush { auto: boolean; head: string; at: string; error: string; error_at: string }` in `test/e2e/lib/loom.ts`.
  - Set through the existing `setStubWhereabouts(request, id, facts)`.

- [ ] **Step 1: The stub.**
  - `view(s)` always sends `push: { auto: false, head: '', at: '', error: '', error_at: '', ...(s.branchFacts?.push ?? {}) }`.
  - A 200 `push(res, s)` that moves `s.branchFacts.head` also sets `s.branchFacts.push` to `{ ...s.branchFacts.push, head: STUB_PUSHED_HEAD, at: <now, ISO>, error: '', error_at: '' }`, once per push, as loom does.
  - Update the header comment for `PUT /__stub/sessions/{id}/branch` (it now takes `push?`) and for the push-now answer.

- [ ] **Step 2: Write the spec.** `test('a new pushed head has the worker fetch the repository mirror', …)`, with `test.setTimeout(120_000)`:
  1. Set up with `setUpMergedAgentItem`, which waits for the mirror's first sync.
  2. Read `T1`: the repository's `mirror.last_attempt_at` from `GET /api/v1/namespaces/default/repositories`, as the admin.
  3. `startAgentAndWait`, then `id = await loomSessionId(…)`.
  4. `setStubWhereabouts(request, id, { push: { auto: true, head: 'abcdef0123456789abcdef0123456789abcdef01', at: new Date().toISOString() } })`.
  5. Poll the same list, with `expect.poll` and a 60 s timeout, until `mirror.last_attempt_at > T1`.
  6. After step 4, send no agent-session GET and open no page, so only the worker's `loom.sync` (30 s) can see the push. A comment says so: the spec is the only check of the worker's wiring, and without the request the mirror waits `MIRROR_SYNC_INTERVAL` (15 min).
  7. Clean up as `graph-merged.spec.ts` does.

- [ ] **Step 3: Run the spec in a per-spec Docker stack**, following `docs/claude/e2e-one-spec-docker.md`. Use a project name of your own (`-p weaver-e2e-adevt1168`), run the stack steps through one `loom job run --mem 4` script with an `#!/usr/bin/env bash` shebang, kept outside the worktree, and pass `--workers=2` to the spec's run.

Expected: the spec PASSES. Then check that it can fail: comment out the `Mirrors` wiring in `api/cmd/worker/main.go`, rebuild, see the spec FAIL on the poll's timeout, and restore the line. Don't commit that change.

- [ ] **Step 4: Commit**

```bash
git add test/e2e/stubs/loom/server.mjs test/e2e/lib/loom.ts test/e2e/tests/workitems/agent-push-mirror-sync.spec.ts
git commit -m "[ADEVT-1168] Loom stub reports a push block; E2E: a pushed head fetches the mirror"
```

### Task 5: Final gates

- [ ] **Step 1:** `loom job run --mem 4 -d "make test" -- nix develop -c env GOFLAGS=-p=2 make test`. Expected: PASS (Go, MCP, web lint, Vitest, build, docs lint, CI lint).
- [ ] **Step 2:** `loom job run --lock weaver-e2e --mem 4 -d "make test-e2e" -- nix develop -c make test-e2e`. Expected: PASS. The stub's session object changed shape for every agent spec. Record any flaky test by name.
