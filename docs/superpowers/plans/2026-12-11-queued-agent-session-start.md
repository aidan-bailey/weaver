# Queued Agent Session Start Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A status move with [`end_session`, `start_session`] on an item whose agent session is open ends that session, wrap-up included, and then starts the new one, by queueing the start until the close is done.

**Architecture:** When `ApplyTransitionAction` finds the item's session closing, a `start_session` writes a row to a new `agent_session_queued_starts` table (one per item) instead of failing, and returns the outcome `queued`. A new worker task, `loom.queued_starts` (`QueuedStartService.Advance`), starts the session once the old row has ended, calling the existing `AgentSessionService.Start` as the mover. The Agent tab and the Activity tab show the queued and failed states.

**Tech Stack:** Go (chi, database/sql on Postgres, zerolog), React + TanStack Query + i18next, Playwright E2E against the loom stub.

**Spec:** `docs/superpowers/specs/2026-12-11-queued-agent-session-start-design.md`. Read it first: its numbered behaviour rules (1–13) are the requirements, and each task below names the rules it implements.

## Global Constraints

- Edit files only under `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-746-let-one-move-end-an_18f02d0d227c80a2`. Never edit the main checkout.
- Prefix every commit message with `[ADEVT-746]`. Never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage by path; never `git add -A` or `git add .`.
- On this machine mise is not installed. Run Go, npm and make through `nix develop -c …`, and run anything that compiles or tests as a loom job in the foreground: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c '<cmd>'`. Use `--mem 3` for Go package tests and `--mem 4` for E2E and `make test`. Add `GOFLAGS=-p=2` for `make test`, and `--lock weaver-e2e` for `make test-e2e`.
- Wrap every returned error with context (`fmt.Errorf("…: %w", err)`). Return user-facing errors as `model.NewKeyedError`. Write times in UTC. Log through `log.Ctx(ctx)`.
- Add every new error key as `errors.<key>`, and every new UI string, to `web/src/i18n/en.json` and all of `ar de es fr ja ko pt zh`, translated (the `i18n completeness` suite fails on untranslated values).
- New error keys, exactly: `queued_start_close_failed`, `queued_start_item_moved`, `queued_start_interrupted`, `queued_start_mover_inactive`.
- Queue states, exactly: `queued`, `starting`, `failed`. New dispatch outcome: `queued`. New worker task name: `loom.queued_starts`, every 15 s.
- Migration number: `000090`. ADEVT-747 also takes 000090; whichever branch merges second renumbers it, and also adds `allow_home_repo` to the queued row (spec, Storage).

## Review Focus

1. **A double move (a double-click, or two quick moves)**, [end, start] run twice before the close ends, must leave exactly one queued row and start exactly one session. Test in Task 2: `TestApplyTransitionAction_RepeatedMoveOneQueuedStart`.
2. **Loom down when the close ends** must fail the queued start once, with `loom_unreachable`, and never call `Create` again on a later run. Test in Task 3: `TestQueuedStart_LoomDownFailsOnceNoRetry`.
3. **The assignee changed between the move and the close's end** must fail the queued start with `agent_not_assignee` and show it, not start as the old mover. Test in Task 3: the `not-assignee` case of `TestQueuedStart_Advance`.
4. **The action deleted from the workflow after the move** (`action_id` set NULL by the cascade) must still start the session, record the output run with a nil `ActionID`, and leave `action_id` out of the events. Test in Task 3: `TestQueuedStart_ActionDeletedStillStarts`.
5. **The old session vanished from loom instead of closing** (`EndGone`: ended, no archive) must still start the new session (rule 9). Test in Task 3: the `ended-gone` case of `TestQueuedStart_Advance`.

---

### Task 1: The queued start table and repository

Implements the spec's Storage section and rule 3's same-transaction failure.

**Files:**
- Create: `api/internal/database/migrations/000090_create_agent_session_queued_starts.up.sql` and `.down.sql`
- Modify: `api/internal/model/loom_session.go` (new type and constants)
- Create: `api/internal/repository/agent_queued_start.go`
- Modify: `api/internal/repository/loom_session.go:267-272` (`FailClose`)
- Test: `api/internal/repository/agent_queued_start_test.go` (query shape), `api/internal/repository/agent_queued_start_db_test.go` (`TestDB_*`)

**Interfaces:**
- Produces, in `model`:
  ```go
  const (
      AgentQueuedStartQueued   = "queued"
      AgentQueuedStartStarting = "starting"
      AgentQueuedStartFailed   = "failed"
  )
  type AgentQueuedStart struct {
      ID, WorkItemID, AfterSessionID uuid.UUID
      Prompt                         string
      PostOutput                     bool
      ActionID                       *uuid.UUID
      ActionType                     string
      ActionPosition, ActionNumber   int
      WorkflowID                     *uuid.UUID
      FromStatus, ToStatus           string
      FromName, ToName               string
      RequestedBy                    uuid.UUID
      State                          string
      Error                          *string
      FailedAt                       *time.Time
      CreatedAt, UpdatedAt           time.Time
  }
  ```
- Produces, `*repository.AgentQueuedStartRepository` (`NewAgentQueuedStartRepository(db *sql.DB)`), with:
  - `Upsert(ctx, q *model.AgentQueuedStart) error`: inserts the row as `queued`, or replaces every column of the item's existing row (including `id`, clearing `error` and `failed_at`), except a row in `starting`. That case returns `model.ErrConflict` and changes nothing.
  - `CancelQueued(ctx, workItemID uuid.UUID) error`: deletes the item's row only if it is `queued`.
  - `GetForItem(ctx, workItemID uuid.UUID) (*model.AgentQueuedStart, error)`: `model.ErrNotFound` when there is none.
  - `ListDue(ctx, staleBefore time.Time, limit int) ([]model.AgentQueuedStart, error)`: rows in `queued`, plus rows in `starting` with `updated_at < staleBefore`, ordered `created_at, id`.
  - `Claim(ctx, id uuid.UUID, at time.Time) (bool, error)`: `queued → starting`. False when the row isn't `queued`.
  - `Fail(ctx, id uuid.UUID, key string, at time.Time) error`: sets `failed` with `error = key` and `failed_at = at`. A row already `failed` is left alone.
  - `Delete(ctx, id uuid.UUID) error`.
- Changes: `LoomSessionRepository.FailClose` keeps its signature. In the same statement it also fails the `queued` start waiting on that row (`after_session_id = id`), with `error = 'queued_start_close_failed'` and `failed_at = at`. Use a data-modifying CTE: `WITH failed AS (UPDATE loom_sessions … RETURNING id) UPDATE agent_session_queued_starts … FROM failed WHERE after_session_id = failed.id AND state = 'queued'`.

- [ ] **Step 1: Write the migration.** Columns as the spec's Storage section lists them, with `state TEXT NOT NULL CHECK (state IN ('queued','starting','failed'))`. Also: `UNIQUE (work_item_id)`; `work_item_id` and `after_session_id` `ON DELETE CASCADE`; `action_id` → `workflow_transition_actions(id)` and `workflow_id` → `workflows(id)`, both `ON DELETE SET NULL`; `requested_by` → `users(id)` `ON DELETE CASCADE`; `prompt TEXT NOT NULL`; `post_output BOOLEAN NOT NULL DEFAULT false`; `action_number INTEGER NOT NULL`; `from_name`/`to_name TEXT NOT NULL`; `error TEXT`; `failed_at TIMESTAMPTZ`; `created_at`/`updated_at TIMESTAMPTZ NOT NULL DEFAULT now()`. Add an index on `(created_at) WHERE state <> 'failed'` for `ListDue`. Head the file with a comment naming ADEVT-746, as `000078_create_transition_action_runs.up.sql` does. The down migration drops the table.

- [ ] **Step 2: Write the failing DB tests** in `agent_queued_start_db_test.go`. Seed with `seedLabelWorld` plus loom session rows inserted directly (`INSERT INTO loom_sessions (id, work_item_id, loom_workspace, title, status) …`).
  - `TestDB_AgentQueuedStart_UpsertReplaces`: upsert A, then B for the same item. `GetForItem` returns B's prompt and ID, state `queued`. After `Fail(B)` and an upsert of C, the row is C, `queued`, with `error` and `failed_at` nil.
  - `TestDB_AgentQueuedStart_UpsertRefusesStarting`: after `Claim`, `Upsert` returns `model.ErrConflict` (`errors.Is`), and the row keeps its ID and `starting`.
  - `TestDB_AgentQueuedStart_ClaimOnce`: the first `Claim` is true, the second false.
  - `TestDB_AgentQueuedStart_CancelOnlyQueued`: `CancelQueued` deletes a `queued` row. On a `failed` row it changes nothing.
  - `TestDB_AgentQueuedStart_ListDue`: with rows queued (old), starting updated 10 min ago, starting updated now, and failed, `ListDue(now-5min, 10)` returns the queued one and the old starting one, oldest first.
  - `TestDB_FailClose_FailsQueuedStart`: a closing loom session row and a `queued` start after it. `FailClose` leaves the session with `close_requested_at` NULL and the start `failed` with `queued_start_close_failed`. A `failed` start on another session is untouched.

- [ ] **Step 3: Run them to see them fail.**
  Run: `loom job run -d "ADEVT-746 db tests" --mem 3 -- nix develop -c bash scripts/db-test.sh`
  Expected: the new tests FAIL (the table and methods are missing). The existing `TestDB_*` tests pass.

- [ ] **Step 4: Implement the model type, the repository and the `FailClose` change.** Follow `transition_action_run.go`'s style: a column constant, a scanner, and package-level query constants so the shape test can read them (`upsertQueuedStartQuery`, `listDueQueuedStartsQuery`, `claimQueuedStartQuery`, `failQueuedStartQuery`, `cancelQueuedStartQuery`, `failCloseQuery`). Make `Upsert`'s conflict clause `ON CONFLICT (work_item_id) DO UPDATE SET … WHERE agent_session_queued_starts.state <> 'starting'`. Zero rows affected means `model.ErrConflict`.

- [ ] **Step 5: Write the shape test** `TestQueuedStartQueries_Shape` in `agent_queued_start_test.go`, in the style of `TestTransitionRunQueries_Shape`. It checks for: `"ON CONFLICT (work_item_id)"` and `"state <> 'starting'"` in the upsert; `"state = 'queued'"` and `"updated_at < $1"` and `"ORDER BY created_at, id"` and `"LIMIT $2"` in the list; `"WHERE id = $1 AND state = 'queued'"` in the claim; `"after_session_id"` and `"queued_start_close_failed"` in `failCloseQuery`.

- [ ] **Step 6: Run the DB tests and the package tests.**
  Run: `loom job run -d "ADEVT-746 db tests" --mem 3 -- nix develop -c bash scripts/db-test.sh`, then `loom job run -d "ADEVT-746 repo tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -race -count=1'`
  Expected: PASS.

- [ ] **Step 7: Commit.**
  `git add api/internal/database/migrations/000090_create_agent_session_queued_starts.up.sql api/internal/database/migrations/000090_create_agent_session_queued_starts.down.sql api/internal/model/loom_session.go api/internal/repository/agent_queued_start.go api/internal/repository/agent_queued_start_test.go api/internal/repository/agent_queued_start_db_test.go api/internal/repository/loom_session.go`
  `git commit -m "[ADEVT-746] Queued agent session starts: table and repository; a failed close fails the start waiting on it"`

---

### Task 2: Queue the start at the move

Implements rules 1, 2 (cancel and replace), 5, 6 and 13 (the `queued` event).

**Files:**
- Create: `api/internal/service/agent_session_queued_start.go` (the service-side repository interface and the error key constants; Task 3 adds the worker service to it)
- Modify: `api/internal/service/agent_session_transition.go` (`ActionMove`, `DispatchQueued`, `ApplyTransitionAction`)
- Modify: `api/internal/service/agent_session.go` (`AgentSessionDeps.QueuedStarts`, field `queuedStarts`)
- Modify: `api/internal/service/transition_trigger.go` (`TriggerSessions`, the call at line 185)
- Modify: `api/cmd/server/main.go` (set `agentDeps.QueuedStarts`)
- Test: `api/internal/service/agent_session_transition_test.go`, `api/internal/service/transition_trigger_test.go`, plus a fake queue in `api/internal/service/agent_session_test.go` wired into `asEnv`

**Interfaces:**
- Consumes: Task 1's repository methods.
- Produces:
  ```go
  // agent_session_queued_start.go
  type AgentQueuedStartRepository interface {
      Upsert(ctx context.Context, q *model.AgentQueuedStart) error
      CancelQueued(ctx context.Context, workItemID uuid.UUID) error
      GetForItem(ctx context.Context, workItemID uuid.UUID) (*model.AgentQueuedStart, error)
      ListDue(ctx context.Context, staleBefore time.Time, limit int) ([]model.AgentQueuedStart, error)
      Claim(ctx context.Context, id uuid.UUID, at time.Time) (bool, error)
      Fail(ctx context.Context, id uuid.UUID, key string, at time.Time) error
      Delete(ctx context.Context, id uuid.UUID) error
  }
  const (
      queuedStartCloseFailed   = "queued_start_close_failed"
      queuedStartItemMoved     = "queued_start_item_moved"
      queuedStartInterrupted   = "queued_start_interrupted"
      queuedStartMoverInactive = "queued_start_mover_inactive"
  )

  // agent_session_transition.go
  const DispatchQueued = "queued"
  // ActionMove is the move a transition action runs for: what a queued start
  // stores to start the session later and to record its events as the trigger does.
  type ActionMove struct {
      WorkflowID       uuid.UUID
      From, To         string
      FromName, ToName string // display names, as the trigger's events carry them
      ActionNumber     int    // 1-based place in the move's actions
  }
  func (s *AgentSessionService) ApplyTransitionAction(ctx context.Context, info *model.AuthInfo,
      projectKey string, itemNumber int, action model.TransitionAction, prompt string, move ActionMove) (*SessionDispatch, error)
  ```
  `TriggerSessions.ApplyTransitionAction` gains the same trailing `move ActionMove`.

- [ ] **Step 1: Add the fake queue and write the failing tests.** Add `asFakeQueue` (rows keyed by work item; `Upsert` refuses a `starting` row with `model.ErrConflict`, as the repository does) to `asEnv`, wired as `QueuedStarts`. `asEnv.apply` passes `ActionMove{WorkflowID: <fixed>, From: "triage", To: "design", FromName: "Triage", ToName: "Design", ActionNumber: 2}`. Then:
  - In `policyCells`, the `closing` cell becomes `{"closing", DispatchQueued, "", 0, 0, 0}` for `start_session` with `new`, and for `start_session` with `reuse_or_new`. `prompt_session` `reuse_or_new` keeps `agent_session_closing`. Split the shared `reuseOrNew` list by action.
  - `TestApplyTransitionAction_StartOnClosingQueues`: seed `closing`, apply `start_session` `new` with `"  " + startPrompt + "  "` and `PostOutputAsComment: true`. Expect `Outcome == DispatchQueued`, `RowID ==` the closing row's ID, and loom `Create` called 0 times. The queued row has `Prompt == startPrompt` (trimmed, no post-output note), `PostOutput` true, `AfterSessionID ==` the closing row, `RequestedBy ==` the mover, the action's ID, type and position, and the `ActionMove`'s workflow, statuses, names and number, all as passed. State is `queued`.
  - `TestApplyTransitionAction_EndCancelsQueuedStart`: a `queued` row exists and the session is closing. `end_session` returns `DispatchNoop`, and the row is gone. With a `failed` row instead, the row stays.
  - `TestApplyTransitionAction_QueueRefusedWhileStarting`: a `starting` row exists, so `start_session` on the closing session fails with key `agent_session_starting`.
  - `TestApplyTransitionAction_RepeatedMoveOneQueuedStart`: seed `Ready`, then apply end, start, end, start. The first end gives `close_requested`, the second end `noop`, and both starts `queued`. The fake holds exactly one row, from the second start.
  - `TestApplyTransitionAction_NoQueueRepoKeepsClosingError`: with `QueuedStarts` nil, start on closing still fails with `agent_session_closing`.
  - In `transition_trigger_test.go`, `TestTransitionTrigger_EndThenStartQueues`: two actions, end then start. The fake returns `close_requested` then `queued`. `Run` returns no warnings. Two `transition_action_run` events are recorded, with `outcome` `close_requested` and `queued`. The fake saw `ActionMove{From, To, FromName, ToName}` from the move and the status list, with `ActionNumber` 1 and 2. `RecordRun` got the `queued` dispatch and stored nothing (the real `TransitionOutputService` with a fake `Runs`).

- [ ] **Step 2: Run them to see them fail.**
  Run: `loom job run -d "ADEVT-746 service tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestApplyTransitionAction|TestTransitionTrigger" -race -count=1'`
  Expected: compile failure, then FAIL on the new cases.

- [ ] **Step 3: Implement.**
  - `start_session` (either policy), when `row != nil && row.Closing()`: before any other branch, and only when `s.queuedStarts != nil`, `Upsert` a new row (UUIDv7 ID; fields from `prompt` (trimmed, not `sent`), `action`, `move`, `info.UserID`, `row.ID`, `item.ID`). An `ErrConflict` returns `errAgentSessionStarting()`. Return `&SessionDispatch{RowID: row.ID, Outcome: DispatchQueued}`.
  - `end_session`: when `s.queuedStarts != nil`, call `CancelQueued(item.ID)` before `requestTransitionClose`. Wrap and return its error.
  - In the trigger, build `ActionMove` from `move` and `r.displayName`, with `ActionNumber: i+1`, and pass it.
  - In `api/cmd/server/main.go`, set `QueuedStarts: repository.NewAgentQueuedStartRepository(db)` in `agentDeps`.

- [ ] **Step 4: Run the service package.**
  Run: `loom job run -d "ADEVT-746 service tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race -count=1'`
  Expected: PASS.

- [ ] **Step 5: Commit.**
  `git add <the files above>`
  `git commit -m "[ADEVT-746] A start on a closing session is queued, and a later end cancels it"`

---

### Task 3: The worker starts the queued session

Implements rules 2 (supersede), 3 (backstop), 7, 8, 9, 10, 11, 12 and 13 (`started`/`failed` events), and the stale `starting` rule.

**Files:**
- Modify: `api/internal/service/agent_session_queued_start.go` (`QueuedStartService`)
- Modify: `api/internal/service/transition_trigger.go` (extract the event builder that `triggerRun.record` uses, so both share it)
- Modify: `api/cmd/worker/main.go` (full start deps, the service, the task)
- Modify: `docker-compose.e2e.yml` (worker `BASE_URL: "http://web:80"`)
- Test: `api/internal/service/agent_session_queued_start_test.go`

**Interfaces:**
- Consumes: `AgentQueuedStartRepository` (Task 2), `AgentSessionService.Start`, `TriggerRecorder`, `TriggerEvents`, `TransitionRunInput`, `SessionDispatch`, `eventActorFromAuthInfo`.
- Produces:
  ```go
  type QueuedStarter interface {
      Start(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, in StartAgentInput) (*model.LoomSession, error)
  }
  type QueuedStartSessions interface {
      LatestForItem(ctx context.Context, workItemID uuid.UUID) (*model.LoomSession, error)
      GetForItem(ctx context.Context, id, workItemID uuid.UUID) (*model.LoomSession, error)
  }
  type QueuedStartItems interface{ GetByID(ctx context.Context, id uuid.UUID) (*model.WorkItem, error) }
  type QueuedStartProjects interface{ GetByID(ctx context.Context, id uuid.UUID) (*model.Project, error) }
  type QueuedStartUsers interface{ GetByID(ctx context.Context, id uuid.UUID) (*model.User, error) }
  type QueuedStartDeps struct {
      Queue    AgentQueuedStartRepository
      Sessions QueuedStartSessions
      Starter  QueuedStarter
      Items    QueuedStartItems
      Projects QueuedStartProjects
      Users    QueuedStartUsers
      Recorder TriggerRecorder
      Events   TriggerEvents
      Now      func() time.Time // defaults to time.Now
  }
  func NewQueuedStartService(d QueuedStartDeps) *QueuedStartService
  // Advance is the worker's loom.queued_starts task. It returns an error only when ListDue fails;
  // a row's failure is recorded on the row and logged, and the next row goes on.
  func (s *QueuedStartService) Advance(ctx context.Context) error
  ```
  Constant `queuedStartBatch = 50` (`ListDue`'s limit). The stale cutoff is `now - agentStaleStart`.

- [ ] **Step 1: Write the failing tests** in `agent_session_queued_start_test.go`, with small fakes for each dep. The starter fake records its calls and returns a row or an error. `TestQueuedStart_Advance` is table-driven over the old row's state and the world, and checks the starter calls, the row's final state or absence, the recorded run, and the events. Its cases:
  - `still-closing`: no start; the row stays `queued`.
  - `close-failed` (unended, not closing): `failed` with `queued_start_close_failed`; a `failed` event.
  - `ended-closed`: one `Start` with `projectKey`/`itemNumber` from the item's project; `AuthInfo{UserID, Email, GlobalRole}` from the user row, with `KeyType` empty; `StartAgentInput{TransitionPrompt: <stored>, PostOutput: <stored>, SkipStartProgress: true}`. The row is deleted. A `transition_action_run` event has `outcome` `started`, the new `session_id`, and `action_number` from the row. With `post_output` set, `RecordRun` gets `Dispatch{Outcome: DispatchStarted, RowID: <new>, SentAt: <now>}` plus the row's action, workflow, statuses and mover.
  - `ended-gone` (ended with `close_step` `failed` and `close_error` `agent_session_gone`): starts, as `ended-closed`.
  - `superseded` (the item's latest session isn't `after_session_id`): no start; the row is deleted; no event.
  - `item-moved` (item status ≠ `to_status`): no start; the row is deleted; a `failed` event with `queued_start_item_moved`.
  - `mover-inactive`: no start; `failed` with `queued_start_mover_inactive`.
  - `not-assignee` (the starter returns `errAgentNotAssignee()`): `failed` with `agent_not_assignee`.
  - `unkeyed-start-error` (the starter returns `fmt.Errorf("boom")`): `failed` with `transition_action_dispatch_failed`.
  - `claim-lost` (`Claim` returns false): no start; the row is untouched.
  - `stale-starting-succeeded` (a `starting` row older than `agentStaleStart`; the item's latest session is unended, `StartedBy` the mover, and created after the row's `updated_at`): the row is deleted; no start.
  - `stale-starting-unknown`: otherwise `failed` with `queued_start_interrupted`; no start.
  - `TestQueuedStart_LoomDownFailsOnceNoRetry`: the starter returns `loomError(loom.ErrUnreachable)`, so the row fails with `loom_unreachable`. A second `Advance` calls the starter no more.
  - `TestQueuedStart_ActionDeletedStillStarts`: with the row's `ActionID` nil and `post_output` set, it starts, the recorded run's `Action.ID` is `uuid.Nil`, and no event carries `action_id`.
  - `TestQueuedStart_OneRowFailureDoesNotStopOthers`: two due rows; the first's item lookup fails; the second starts.
  - `TestQueuedStart_EndThenStartThroughClose`: the Go-level done-when test, with the real `AgentSessionService` from `newASEnv`, a fake queue and this service, its `Starter` being `e.svc`. Seed `Ready`, then apply `end_session` with `endPrompt` and `start_session` `new` with `startPrompt`. Drive the close to its end with `e.advance` and loom states, as `TestApplyTransitionAction_EndThenCloseSendsFinalPrompt` and `agent_session_close_test.go` do (final prompt, wrap-up, pause, copy, archive, kill). Run `Advance` before the close ends: no second `Create`. Run it after: exactly one second `Create`, whose prompt contains `startPrompt`; the old row is ended with `close_step` `closed`.

- [ ] **Step 2: Run them to see them fail.**
  Run: `loom job run -d "ADEVT-746 queued start tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestQueuedStart -race -count=1'`
  Expected: compile failure, then FAIL.

- [ ] **Step 3: Implement `Advance`.** For each row from `ListDue`:
  - A stale `starting` row takes the stale rule (cases above).
  - Otherwise, in order: the old row (`GetForItem(after_session_id, work_item_id)`: closing → skip; unended → fail with `queued_start_close_failed`); `LatestForItem` (not the old row → delete); the item and project (status ≠ `to_status` → delete and record the `failed` event); `Claim` (false → skip); the user (`!IsActive` → fail); `Start`; and then delete with the run and event, or fail with the key.
  - The key is `model.ErrorKey(err)`, else `reasonTransitionDispatchError`.
  - Events go through a function extracted from `triggerRun.record`. It builds the same metadata (`from`, `to`, `from_name`, `to_name`, `action_id` when set, `action_type`, `action_number`, the actor fields, plus extras), and both callers use it.

- [ ] **Step 4: Wire the worker.** In `api/cmd/worker/main.go`, inside `if loomCfg != nil`, give the worker's `AgentSessionService` the start deps that `api/cmd/server/main.go` gives `agentDeps`:
  - `Projects`, `Members`, `Items`, `RepoLinks` (`repository.NewWorkItemSourceRepoRepository(db)`), `ProjectNamespaces`, `Namespaces`, `NSMembers` and `Users`.
  - `KeyMinter`: `service.NewAuthService(userRepo, apiKeyRepo, repository.NewOAuthAccountRepository(db), cfg.JWTSecret, cfg.JWTExpiry, nil)`; only `CreateAPIKey` is used.
  - `Env`: a `service.NewAgentEnvService` built as the server builds it, with the worker's `encryptor`.
  - `AgentUserEmail`, `AgentWeaverURL` and `AgentMCPCommand` from `loomCfg`, and `BaseURL` from `cfg.BaseURL`.

  Build the `QueuedStartService` after `transitionOutputs`, with `Recorder: transitionOutputs` and `Events: repository.NewWorkItemEventRepository(db)`. Add `workers.PeriodicTask{Name: "loom.queued_starts", Interval: 15 * time.Second, Fn: queuedStarts.Advance}` with a comment saying why it's its own task (a 60 s loom create never holds up `loom.close`). Add `BASE_URL: "http://web:80"` to the worker service's `environment` in `docker-compose.e2e.yml`.

- [ ] **Step 5: Run the service package and build both binaries.**
  Run: `loom job run -d "ADEVT-746 service+build" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race -count=1 && go build ./cmd/...'`
  Expected: PASS, and both binaries build.

- [ ] **Step 6: Commit.**
  `git add <the files above>`
  `git commit -m "[ADEVT-746] The worker starts a queued session once the old one has closed"`

---

### Task 4: Show it in the Agent tab and the Activity tab

Implements rule 4, the spec's API and web section, and rule 13's Activity text.

**Files:**
- Modify: `api/internal/service/agent_session.go` (`AgentSessionView.QueuedStart`, set in `Get`)
- Modify: `api/internal/handler/agent_session.go` (`agentSessionViewResponse.QueuedStart`)
- Modify: `web/src/api/agentSessions.ts`, `web/src/components/agent/AgentSessionPane.tsx`
- Create: `web/src/components/agent/AgentQueuedStart.tsx`
- Modify: `web/src/utils/transitionWarnings.ts`
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`
- Test: `api/internal/service/agent_session_queued_start_test.go` (view rule), `api/internal/handler/agent_session_test.go`, `web/src/utils/transitionWarnings.test.ts`

**Interfaces:**
- Consumes: `AgentQueuedStartRepository.GetForItem` (Task 2).
- Produces:
  - `AgentSessionView.QueuedStart *model.AgentQueuedStart` (nil unless the rule below shows it).
  - JSON `queued_start`, always present, `null` or `{ "state", "to_status", "requested_at", "error" }`, with `requested_at` being the row's `created_at` in UTC.
  - Web: `AgentQueuedStart` and `AgentSessionView.queued_start: AgentQueuedStart | null`.

- [ ] **Step 1: Write the failing Go tests.**
  - `TestAgentSessionGet_QueuedStartShown`, table-driven. `queued` and `starting` rows are shown. A `failed` row with `failed_at` after the latest session's `created_at`, on an item whose status is `to_status`, is shown. A `failed` row on a moved item is hidden. A `failed` row older than the latest session is hidden. With no row, nil.
  - In `api/internal/handler/agent_session_test.go`: the GET's JSON has `"queued_start": null` with no row, and the four fields with a queued row.
- [ ] **Step 2: Write the failing Vitest case** in `transitionWarnings.test.ts`: a `transition_action_run` event with `metadata.outcome: 'queued'` formats with `activity.transitionActionQueued` and its params. One with `outcome: 'started'` still uses `activity.transitionActionRun`.
- [ ] **Step 3: Run them to see them fail.**
  Run: `loom job run -d "ADEVT-746 view tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/handler/ -run "QueuedStart|AgentSession" -race -count=1'`, then `loom job run -d "ADEVT-746 vitest" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/transitionWarnings.test.ts'`
  Expected: FAIL.
- [ ] **Step 4: Implement.**
  - In `Get`, when `s.queuedStarts != nil`, load the item's row and apply the rule. A lookup error other than `ErrNotFound` is logged and leaves the field nil: the session still shows.
  - The handler maps the field.
  - `AgentQueuedStart.tsx` renders one `<p>` in the closing panel's style (`ATTENTION` for queued or starting, `ERROR_TEXT` for failed), keyed on state and on whether the session is live:
    - `queued` and the session live: `agent.queuedStart.waiting`: "A new session starts once this one has closed."
    - `queued` and the session ended, or `starting`: `agent.queuedStart.starting`: "Starting the next session…"
    - `failed`: `agent.queuedStart.failed`: "The next session couldn't start: {{reason}}", with `reason` being `t('errors.<key>')`.
  - Render it in `AgentSessionPane` right after `AgentClosing` in the live branch, and first in the `!live` branch.
  - `formatTransitionActionEvent` picks `activity.transitionActionQueued` for a run whose `metadata.outcome === 'queued'`: "queued action {{number}} ({{action}}) on {{from}} → {{to}}; it starts once the current session has closed".
  - English for the error keys:
    - `queued_start_close_failed`: "The session's close failed, so the next session wasn't started."
    - `queued_start_item_moved`: "The item moved to another status before the session closed."
    - `queued_start_interrupted`: "Starting the next session was interrupted."
    - `queued_start_mover_inactive`: "The person who moved the item is no longer active."

    Translate every new string into the other eight locales.
- [ ] **Step 5: Run the Go tests, then the web lint, typecheck and Vitest.**
  Run: the Go command from Step 3, then `loom job run -d "ADEVT-746 web" --mem 3 -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`
  Expected: PASS, including `i18n completeness`.
- [ ] **Step 6: Commit.**
  `git add <the files above>`
  `git commit -m "[ADEVT-746] The Agent tab shows a queued or failed next session, and Activity says queued"`

---

### Task 5: The done-when E2E test and the docs

Implements the spec's E2E test and the doc update it leaves to the builder.

**Files:**
- Modify: `test/e2e/tests/workitems/transition-actions-trigger.spec.ts` (one new test, which reuses `withWorkflow`, `openBoard`, `moveCard`, `sessionsFor`)
- Modify: `docs/ARCHITECTURE.md` (the agent session and transition action sections)

**Interfaces:**
- Consumes: `startAgentAndWait` and `driveAgent` from `test/e2e/lib/loom.ts`, and everything in Tasks 1–4.

- [ ] **Step 1: Write the test** `a move that ends the session and starts a new one starts it once the close is done`, with `test.setTimeout(240000)`. In `withWorkflow`, on `open → in_progress`:
  - Actions: `[{ action_type: 'end_session', session_policy: 'end', prompt: 'Push your branch and say where it is.' }, { action_type: 'start_session', session_policy: 'new', prompt: 'Plan the next stage of {{display_id}}.' }]`.
  - Body:
    - `startAgentAndWait`, then `driveAgent(…, 'finished')`, so the old session is Ready and takes the final prompt and the wrap-up.
    - Move the card to In Progress. Expect no `alert` with "failed".
    - Open the item page and the "Agents panel". Expect "A new session starts once this one has closed." within 15 s.
    - `expect.poll` until `sessionsFor(…)` has length 2, timeout 210 s.
    - The first stub session: `replies` includes `'Push your branch and say where it is.'` and a later reply containing `Minors` (the wrap-up), and `paused` and `killed` are true.
    - The second: `created.prompt` contains `` `Plan the next stage of ${displayId}.` ``.
    - On the Activity tab: "queued action 2 (Start session) on Open → In Progress; it starts once the current session has closed" and "ran action 2 (Start session) on Open → In Progress".
- [ ] **Step 2: Run the spec in its own Docker stack** with the procedure in `docs/claude/e2e-one-spec-docker.md`, under compose project `weaver-e2e-adevt746` and `.auth` dir `/tmp/e2e-auth-adevt746`, as one foreground loom job (`--mem 4`). Watch it fail first against a build with Task 3's periodic task commented out (no second session), then pass on the real build.
  Expected: PASS on the real build. Tear the stack down after.
- [ ] **Step 3: Update `docs/ARCHITECTURE.md`.** Where it describes transition actions and the loom tasks, add: a start on a closing session is queued in `agent_session_queued_starts`; the worker's `loom.queued_starts` starts it once the old session has ended; and a failed close fails it.
- [ ] **Step 4: Run the docs lint.**
  Run: `loom job run -d "ADEVT-746 lint-docs" --mem 3 -- nix develop -c make lint-docs`
  Expected: PASS.
- [ ] **Step 5: Commit.**
  `git add test/e2e/tests/workitems/transition-actions-trigger.spec.ts docs/ARCHITECTURE.md`
  `git commit -m "[ADEVT-746] E2E: one move ends the session and starts the next once it has closed"`

---

### Final gates

- [ ] `loom job run -d "ADEVT-746 make test" --mem 4 -- nix develop -c sh -c 'GOFLAGS=-p=2 make test'`: PASS.
- [ ] `loom job run -d "ADEVT-746 db tests" --mem 3 -- nix develop -c bash scripts/db-test.sh`: PASS.
- [ ] `loom job run -d "ADEVT-746 make test-e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`: PASS.
- [ ] The hand-off comment on ADEVT-746 gives the branch, and says the production compose vendored outside this repo must pass the worker the same `BASE_URL` and `LOOM_*` values as the API.
