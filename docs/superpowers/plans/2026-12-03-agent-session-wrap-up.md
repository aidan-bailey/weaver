# Agent Session Wrap-up Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Closing a loom agent session first asks the agent to record its "Rulings I made" (a comment) and "Deferred minors" (items in the Minors milestone), and waits for that turn to end before pausing.

**Architecture:** A new first step `wrapping_up` in the close step machine (`api/internal/service/agent_session_close.go`). It waits for loom `status == "Ready"`, ensures the project's Minors milestone through `MilestoneService`, sends one templated message with `loom.Client.Send`, records the send, then waits until loom reports `Ready` with a new `since`, a 10-minute timeout, or a user *Skip wrap-up*. The Agent tab shows the step and the Skip button.

**Tech Stack:** Go (chi, pgx, golang-migrate, zerolog), React + TypeScript + react-i18next (Vitest), Playwright E2E with the Node loom stub.

**Spec:** `docs/superpowers/specs/2026-12-03-agent-session-wrap-up-design.md`

## Global Constraints

- Run Go and npm through `make` targets or `mise exec --`; if mise is absent, `nix develop -c <cmd>` gives the pinned toolchain. Heavy commands (`go test`, `npm run …`, `make test-*`) go through `loom job run -d "<what>" -- <cmd>`.
- Commit messages start with `[ADEVT-93]`; no `Co-Authored-By` trailer. Stage by path only (`git add <paths>`), never `-A`/`.`/`commit -a`.
- Layering `handler → service → repository`; interfaces are declared in `service` (consumer side).
- Times written to the database in UTC.
- Never edit a migration on `main`; create the pair with `make migrate-new name=loom_session_wrap_up` (expected number `000073`).
- Any new i18n key goes in `web/src/i18n/en.json` and all of `ar de es fr ja ko pt zh`.
- Hold each package at 80%+ coverage; every HTTP path gets a handler test through a chi router.
- Timeout: `agentWrapUpTimeout = 10 * time.Minute`, counted from `close_requested_at`.
- Milestone: name `Minors` (matched case-insensitively, any status), created with status `open` and description `Small follow-ups deferred from agent sessions.`
- Loom status strings: `Ready`, `Running`, `Loading`, `Prompting`, `Paused`, `Recoverable`.

## Review Focus

- **A close pressed while the agent is mid-turn** (`Running`/`Prompting`): no message is sent until `Ready`; the end of that earlier turn must not count as the wrap-up finishing. Pinned in Task 4 (`TestAgentWrapUp_BusyAtCloseWaitsThenSends`).
- **A retried close after a failed one** whose wrap-up was sent: goes straight to `pausing`, never sends twice. Pinned in Task 4 (`TestAgentWrapUp_RetryNeverResends`).
- **Loom restarted, `since` blank:** never read as finished. Pinned in Task 4 (`TestAgentWrapUp_BlankSinceNotFinished`).
- **A project already holding `minors` (lower case) or a closed `Minors`:** reused, no duplicate-name error that blocks the close. Pinned in Task 3.
- **Skip pressed after the close has moved past `wrapping_up`:** unchanged view, no error. Pinned in Task 5 (`TestAgentSkipWrapUp_PastStepUnchanged`).

---

### Task 1: Schema, model, repository, DTO, and loom `since`

**Files:**
- Create: `api/internal/database/migrations/000073_loom_session_wrap_up.up.sql`, `…down.sql` (via `make migrate-new name=loom_session_wrap_up`)
- Modify: `api/internal/model/loom_session.go`, `api/internal/repository/loom_session.go`, `api/internal/repository/loom_session_test.go`, `api/internal/loom/client.go`, `api/internal/loom/client_test.go`, `api/internal/handler/agent_session.go`, `web/src/api/agentSessions.ts`

**Interfaces:**
- Produces:
  - `model.LoomCloseStepWrappingUp = "wrapping_up"` (listed first in the step const block).
  - `model.LoomSession` fields `CloseWrapUpSentAt *time.Time`, `CloseWrapUpSince *string`, `CloseSkipWrapUp bool`.
  - `(*LoomSessionRepository).SetWrapUpSent(ctx, id uuid.UUID, sentAt time.Time, since string, at time.Time) error` — sets `close_wrap_up_sent_at = sentAt`, `close_wrap_up_since = NULLIF(since,'')`.
  - `(*LoomSessionRepository).SetCloseSkipWrapUp(ctx, id uuid.UUID, at time.Time) error`.
  - `RequestClose` also sets `close_skip_wrap_up = false` and leaves `close_wrap_up_sent_at`/`close_wrap_up_since` untouched.
  - `loom.SessionState.Since string`, parsed from the Session object's `since`.
  - JSON on the session DTO: `close_wrap_up_sent_at` (UTC, nullable), `close_skip_wrap_up` (bool); TS `AgentSession` gains `close_wrap_up_sent_at: string | null`, `close_skip_wrap_up: boolean`.

- [ ] **Step 1: Write failing tests**
  - `api/internal/loom/client_test.go` `TestSession`: the served body gains `"since":"2026-12-03T10:00:05Z"`; assert `st.Since == "2026-12-03T10:00:05Z"`.
  - `api/internal/repository/loom_session_test.go`: extend `TestLoomSessionColumns_IncludeClose` to require `close_wrap_up_sent_at`, `close_wrap_up_since`, `close_skip_wrap_up`; extend `TestCloseWriters_GuardEndedAndRequested` to cover the two new writers' SQL (both guarded by `ended_at IS NULL AND close_requested_at IS NOT NULL`); assert the `RequestClose` SQL contains `close_skip_wrap_up = false` and does not contain `close_wrap_up_sent_at`.
- [ ] **Step 2: Run** `loom job run -d "loom+repo tests" -- sh -c 'cd api && nix develop -c go test ./internal/loom/ ./internal/repository/ -run "TestSession|TestLoomSessionColumns|TestCloseWriters" -v'` — expect FAIL.
- [ ] **Step 3: Implement.** Migration up:
  ```sql
  ALTER TABLE loom_sessions
      ADD COLUMN close_wrap_up_sent_at TIMESTAMPTZ,
      ADD COLUMN close_wrap_up_since   TEXT,
      ADD COLUMN close_skip_wrap_up    BOOLEAN NOT NULL DEFAULT false;
  ```
  Down drops the three columns. Add the model fields/const, the select list + scan, the two writers, the `RequestClose` change, `Since` in `Client.Session`, the DTO fields (time via the handler's existing `utc(...)`), and the TS fields.
- [ ] **Step 4: Run** the Step 2 command — expect PASS; also `cd api && go build ./...`.
- [ ] **Step 5: Commit** `[ADEVT-93] Store the close wrap-up's send and skip, read loom's since`.

### Task 2: Wrap-up message template

**Files:**
- Create: `api/internal/service/agent_wrapup.tmpl`, `api/internal/service/agent_wrapup.go`, `api/internal/service/agent_wrapup_test.go`

**Interfaces:**
- Produces: `type agentWrapUpData struct { DisplayID, ProjectKey, MilestoneName, MilestoneID string }` and `func renderAgentWrapUp(d agentWrapUpData) (string, error)` (template embedded and parsed once, like `agent_prompt.go`).

- [ ] **Step 1: Write the failing test** `TestRenderAgentWrapUp`: with `{DisplayID:"ADEVT-93", ProjectKey:"ADEVT", MilestoneName:"Minors", MilestoneID:"<uuid>"}` the output contains `Rulings I made`, `Deferred minors`, `add_comment`, `create_work_item`, `update_work_item`, `milestone_id <uuid>` (or the ID in backticks), `create_relation`, `relates_to`, `ADEVT-93`, `project ADEVT`, and the sentence that ADEVT-93 still only gets a comment; and is under `loomMaxPromptBytes`.
- [ ] **Step 2: Run** `go test ./internal/service/ -run TestRenderAgentWrapUp` — FAIL.
- [ ] **Step 3: Write the template** with the substance of spec §5.2 step 2 (copy that wording, substituting the fields): record the two sections if present, then end the turn; rulings → one `add_comment` on the item headed "Rulings I made"; each minor → `create_work_item` in the project, `update_work_item` with the milestone ID, `create_relation` type `relates_to` to the item; neither → do nothing; creating these is allowed, the item itself only gets a comment; start no other work, the session is paused and archived when the turn ends.
- [ ] **Step 4: Run** — PASS.
- [ ] **Step 5: Commit** `[ADEVT-93] Add the close wrap-up message template`.

### Task 3: `MilestoneService.EnsureNamed`

**Files:**
- Modify: `api/internal/service/milestone.go`, its test file (`api/internal/service/milestone_test.go`, create if absent following the in-package mock pattern used by other service tests)

**Interfaces:**
- Produces: `func (s *MilestoneService) EnsureNamed(ctx context.Context, projectID uuid.UUID, name, description string) (*model.Milestone, error)` — a system call with no role check. Lists `s.milestones.List(ctx, projectID)`, returns the first with `strings.EqualFold(m.Name, name)` (any status); otherwise creates `{ID: uuid.New(), ProjectID, Name: name, Description: &description, Status: model.MilestoneStatusOpen}` and calls `publishEmbedIndex(ctx, s.publisher, s.embedCache, model.EntityTypeMilestone, m.ID, &projectID)`; on a create error matching `model.ErrConflict`, lists again and returns the match (error if still none). Wrap errors with context.

- [ ] **Step 1: Write failing tests**
  - `TestMilestoneEnsureNamed_ReusesCaseInsensitive`: existing `minors` → returned, no create.
  - `TestMilestoneEnsureNamed_ReusesClosed`: existing closed `Minors` → returned.
  - `TestMilestoneEnsureNamed_CreatesAndIndexes`: none → one create with the exact name, description and `open`; with a publisher and an enabled embed cache, one `embed.index` published.
  - `TestMilestoneEnsureNamed_ConflictRelists`: create returns `ErrConflict`, second list holds it → returned.
  - `TestMilestoneEnsureNamed_ListError`: wrapped error.
- [ ] **Step 2: Run** — FAIL.
- [ ] **Step 3: Implement** `EnsureNamed`.
- [ ] **Step 4: Run** — PASS.
- [ ] **Step 5: Commit** `[ADEVT-93] Find or create a project milestone by name`.

### Task 4: The `wrapping_up` step and its wiring

**Files:**
- Modify: `api/internal/service/agent_session.go` (deps + interfaces), `api/internal/service/agent_session_close.go`, `api/internal/service/agent_session_close_test.go`, `api/internal/service/agent_session_test.go` (fakes), `api/cmd/worker/main.go`, `api/cmd/server/main.go`
- Create: `api/internal/service/agent_session_wrapup.go`, `api/internal/service/agent_session_wrapup_test.go`

**Interfaces:**
- Consumes: Task 1's fields/writers/`Since`; Task 2's `renderAgentWrapUp`; Task 3's `EnsureNamed`.
- Produces:
  - `AgentSessionRepository` gains `SetWrapUpSent(ctx, id uuid.UUID, sentAt time.Time, since string, at time.Time) error` and `SetCloseSkipWrapUp(ctx, id uuid.UUID, at time.Time) error`.
  - `type AgentMilestones interface { EnsureNamed(ctx context.Context, projectID uuid.UUID, name, description string) (*model.Milestone, error) }`.
  - `type AgentWrapUpItems interface { GetByID(ctx context.Context, id uuid.UUID) (*model.WorkItem, error) }` and `type AgentWrapUpProjects interface { GetByID(ctx context.Context, id uuid.UUID) (*model.Project, error) }`.
  - `AgentSessionDeps` gains `Milestones AgentMilestones`, `WrapUpItems AgentWrapUpItems`, `WrapUpProjects AgentWrapUpProjects`; the service stores them. Update the `AgentSessionDeps` doc comment's list of what the worker sets.
  - `const agentWrapUpTimeout = 10 * time.Minute`, `const minorsMilestoneName = "Minors"`, `const minorsMilestoneDescription = "Small follow-ups deferred from agent sessions."`.
  - `func (s *AgentSessionService) closeWrappingUp(ctx context.Context, r *closeRun) bool`, dispatched first in `advanceClose`; `advanceClose`'s default step when `CloseStep` is nil stays `pausing` (rows from before this change).
  - `Close` starts at `wrapping_up` and mirrors `CloseSkipWrapUp = false` on the row; `RequestClose` is called with `model.LoomCloseStepWrappingUp`.

`closeWrappingUp` (spec §5.1, in this order; each "→ pausing" is `s.moveTo(ctx, r.row, model.LoomCloseStepPausing)`, and logs at info which reason):
```
sent := row.CloseWrapUpSentAt
switch {
case row.CloseSkipWrapUp:                                   → pausing ("skipped")
case !now.Before(row.CloseRequestedAt + agentWrapUpTimeout): → pausing ("timed out")
case sent != nil && sent.Before(*row.CloseRequestedAt):     → pausing ("sent by an earlier close")
case sent != nil && wrapUpFinished(r.st, *sent, row.CloseWrapUpSince): → pausing ("finished")
case sent != nil:
    if atRest(r.st.Status) → pausing ("paused in loom"); else return s.closeWait(ctx, row)
}
switch r.st.Status {
case "Ready":                         return s.sendWrapUp(ctx, r)   // always false: never test completion in the same run
case "Running", "Loading", "Prompting": return s.closeWait(ctx, row)
default:                              → pausing ("no agent to wrap up")
}
```
`wrapUpFinished(st loom.SessionState, sentAt time.Time, prevSince *string) bool`: `st.Status == "Ready"`, `st.Since != ""`, `prevSince == nil || st.Since != *prevSince`, and `time.Parse(time.RFC3339, st.Since)` succeeds and is `After(sentAt.Truncate(time.Second))`.

`sendWrapUp(ctx, r) bool` (spec §5.2): load the item with `WrapUpItems.GetByID(row.WorkItemID)`, its project with `WrapUpProjects.GetByID(item.ProjectID)` (display ID `fmt.Sprintf("%s-%d", project.Key, item.ItemNumber)`); `Milestones.EnsureNamed(item.ProjectID, minorsMilestoneName, minorsMilestoneDescription)`; any of those failing → `closeStoreFailure`. Render; JSON-encode `{"text": msg}`; `sentAt := s.now().UTC()`; `s.loom.Send`. Send errors: `loom.ErrNotFound` → through `closeLoomFailure` (which calls `closeGone`); `*loom.RejectedError` → `closeWait` (the next run's status decides); otherwise `closeLoomFailure`. On success `sessions.SetWrapUpSent(row.ID, sentAt, r.st.Since, now)`; on its error log at error level and `return false` (the next run resends: accepted); on success mirror `CloseWrapUpSentAt`/`CloseWrapUpSince` on the row and clear any `CloseError` via `closeWait`. When `Milestones`, `WrapUpItems` or `WrapUpProjects` is nil, log an error and move to `pausing` (a misconfigured service never blocks closes).

- [ ] **Step 1: Write failing tests** in `agent_session_wrapup_test.go` (use `newASEnv`; extend `asFakeLoom` with `sendErr` already present, `asFakeSessions` with the two writers, and add a fake `AgentMilestones` that records calls and can return an error; set the new deps in `newASEnv`). Set `e.loom.sessions`/`e.loom.states` to drive `Status`/`Since`. Tests:
  - `TestAgentWrapUp_HappyPath`: Close (row at `wrapping_up`), loom `Ready` `Since:"2026-11-30T11:00:00Z"` → advance: exactly one entry in `e.loom.sent`, containing the item's display ID and the fake milestone's ID; row `CloseWrapUpSentAt == e.now`, `CloseWrapUpSince == "2026-11-30T11:00:00Z"`, step still `wrapping_up`. Then loom `Ready` `Since:"2026-11-30T12:00:05Z"` (e.now + 5 s) and the pause/copy fakes as in `TestAgentClose_HappyPathOneRun` → advance: no second send, close reaches `closed`.
  - `TestAgentWrapUp_BusyAtCloseWaitsThenSends`: statuses `Running`, `Prompting`, `Loading` each → advance: no send, step `wrapping_up`; then a `Ready` with a `since` after `e.now` → advance: sends (and does *not* move on in that run).
  - `TestAgentWrapUp_NotFinishedSameSecondOrOld`: after a send at `e.now` (12:00:00.000 + set `e.now` to 12:00:00.700 for the send), `Ready` with `since` `12:00:00Z` → not finished; `Ready` with `since` equal to the stored pre-send `since` → not finished.
  - `TestAgentWrapUp_BlankSinceNotFinished`: after a send, `Ready` with `Since:""` → stays.
  - `TestAgentWrapUp_PausedSkips`: `Paused` before any send → `pausing`, no send; `Recoverable` after a send → `pausing`.
  - `TestAgentWrapUp_TimeoutMovesOn`: advance `e.now` past `CloseRequestedAt + 10m`, both with and without a send → `pausing`.
  - `TestAgentWrapUp_SkipFlagMovesOn`: `CloseSkipWrapUp = true` → `pausing`, no send.
  - `TestAgentWrapUp_RetryNeverResends`: row with `CloseWrapUpSentAt` set, then a failed close and `Close` again (later `CloseRequestedAt`), loom `Ready` → advance: no send, moves on through `pausing`.
  - `TestAgentWrapUp_SendErrors`: `RejectedError` → stays, no `CloseWrapUpSentAt`; `ErrNotFound` → row ended via the gone path; `ErrUnreachable` → `CloseError == "loom_unreachable"` (the key `syncErrorKey` gives).
  - `TestAgentWrapUp_SentStoreFailureStays`: `SetWrapUpSent` errors → step `wrapping_up`, next advance sends again (two sends).
  - `TestAgentWrapUp_MilestoneFailureStays`: `EnsureNamed` errors → `CloseError == "archive_storage_failed"`, no send.
  - `TestAgentWrapUp_MissingDepsMovesOn`: service built without `Milestones` → `pausing`, no send.
  - `TestAgentWrapUp_Unit`: table test of `wrapUpFinished`.
- [ ] **Step 2: Run** `loom job run -d "service wrap-up tests" -- sh -c 'cd api && nix develop -c go test ./internal/service/ -run "TestAgentWrapUp|TestAgentClose" -race'` — FAIL.
- [ ] **Step 3: Implement** the interfaces, deps, constants, `closeWrappingUp`, `wrapUpFinished`, `sendWrapUp`, the dispatch, and `Close`'s start step. Existing tests that start from `Close()` or `closingRow` keep passing because their loom status is `Paused` (wrap-up moves straight on); update any existing assertion that names `pausing` as Close's start step to `wrapping_up` (`TestAgentClose_Idempotent`, `TestAgentClose_RetryAfterFailure`, `TestAgentClose_Roles` as applicable).
- [ ] **Step 4: Wire.** `api/cmd/worker/main.go`: build `milestoneService := service.NewMilestoneService(milestoneRepo, projectRepo, projectMemberRepo)` (add `projectMemberRepo := repository.NewProjectMemberRepository(db)` if the worker lacks it), `milestoneService.SetPublisher(eventPublisher)`, `milestoneService.SetEmbedCache(service.NewFeatureFlagCache(model.SettingFeatureSemanticSearch, 60*time.Second, systemSettingRepo))`; pass `Milestones: milestoneService, WrapUpItems: workItemRepo, WrapUpProjects: projectRepo` to the worker's `AgentSessionDeps`. `api/cmd/server/main.go`: pass the same three (`milestoneService`, `workItemRepo`, `projectRepo`) in `agentDeps` (the server never advances closes, but keep the service whole).
- [ ] **Step 5: Run** the Step 2 command and `cd api && go build ./... && go vet ./internal/service/` — PASS. Run the full `./internal/service/` package with `-cover` and confirm ≥ 80%.
- [ ] **Step 6: Commit** `[ADEVT-93] Wrap up an agent session as the first close step`.

### Task 5: Skip wrap-up endpoint

**Files:**
- Modify: `api/internal/service/agent_session_close.go`, `api/internal/service/agent_session_close_test.go`, `api/internal/handler/agent_session.go`, `api/internal/handler/agent_session_test.go`, `api/cmd/server/main.go`, `web/src/api/agentSessions.ts`, `web/src/hooks/useAgentSession.ts`

**Interfaces:**
- Consumes: Task 1's `SetCloseSkipWrapUp`, Task 4's repository interface.
- Produces:
  - `func (s *AgentSessionService) SkipWrapUp(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (*AgentSessionView, error)` — same shape as `CopyNow`: `agentWriteRoles`; `errAgentSessionNotClosing()` when not closing; sets the flag only when step is `wrapping_up` and not already set.
  - Handler `(*AgentSessionHandler).SkipWrapUp`, route `r.Post("/close/skip-wrap-up", agentSessions.SkipWrapUp)` next to `/close/copy-now`.
  - TS `skipAgentWrapUp(projectKey, itemNumber)` posting to `${sessionPath(...)}/close/skip-wrap-up`; hook `useSkipAgentWrapUp(projectKey, itemNumber)` mirroring `useCopyAgentNow` (same cache updates/invalidation).

- [ ] **Step 1: Write failing tests**
  - Service `TestAgentSkipWrapUp`: at `wrapping_up` → flag set and stored; viewer role → forbidden (as `TestAgentCopyNow` asserts); not closing → not-closing error.
  - Service `TestAgentSkipWrapUp_PastStepUnchanged`: at `copying` → returned, flag not set, no store call.
  - Handler `TestAgentSessionHandler_SkipWrapUp`: through a chi router like `TestAgentSessionHandler_CopyNow`: 200 with `close_skip_wrap_up: true`; 409 `agent_session_not_closing`; 403 for a viewer.
- [ ] **Step 2: Run** service + handler tests — FAIL.
- [ ] **Step 3: Implement** service, handler, route, TS API function and hook.
- [ ] **Step 4: Run** — PASS; `cd web && npm run typecheck`.
- [ ] **Step 5: Commit** `[ADEVT-93] Add Skip wrap-up to a closing session`.

### Task 6: Agent tab and translations

**Files:**
- Modify: `web/src/components/agent/AgentClosing.tsx`, `web/src/utils/agentSession.ts`, `web/src/utils/agentSession.test.ts`, `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`

**Interfaces:**
- Consumes: Task 1's TS fields, Task 5's `useSkipAgentWrapUp`.
- Produces: `export function closeStepKey(session: AgentSession): string` in `web/src/utils/agentSession.ts`, returning `agent.close.step.wrapping_up_asking` when `close_step === 'wrapping_up'` and `close_wrap_up_sent_at` is null, `agent.close.step.wrapping_up_waiting` when it is set, and `agent.close.step.<step>` otherwise (the `waiting_jobs` plural handling stays in the component).

English copy (exact):
- `agent.close.step.wrapping_up_asking`: "Asking the agent to record its rulings and deferred minors…"
- `agent.close.step.wrapping_up_waiting`: "Waiting for the agent to record its rulings and deferred minors…"
- `agent.close.skipWrapUp`: "Skip wrap-up"
- `agent.close.skipWrapUpConfirm`: "Close without waiting? Anything the agent hasn't recorded yet stays only in the archived chat."
- `agent.close.body` (replace): "The agent is first asked to record its rulings and deferred minors in Weaver. Then it is paused, its chats are copied into Weaver, and the loom session and its worktree are deleted. Push anything you want to keep first: unpushed work is lost."

- [ ] **Step 1: Write the failing test** `closeStepKey` cases in `agentSession.test.ts`: wrapping_up unsent → `…wrapping_up_asking`; wrapping_up sent → `…wrapping_up_waiting`; `copying` → `agent.close.step.copying`.
- [ ] **Step 2: Run** `cd web && npx vitest run src/utils/agentSession.test.ts` — FAIL.
- [ ] **Step 3: Implement** `closeStepKey`; in `AgentClosing.tsx` add `wrapping_up` to `STEP_TEXT`, render its text through `closeStepKey`, and add the Skip wrap-up button with the confirm, shown while `close_step === 'wrapping_up' && canManage && !session.close_skip_wrap_up`, structured exactly like the Copy now block (own `confirming` state, `common.confirm`/`common.cancel`, error via `getLocalizedError(err, t, 'agent.close.requestFailed')`). Add the keys to `en.json` and translations to the other eight locales.
- [ ] **Step 4: Run** `loom job run -d "test-web" -- make test-web` — PASS (lint, Vitest incl. `i18n completeness`, typecheck, build).
- [ ] **Step 5: Commit** `[ADEVT-93] Show the wrap-up step and Skip wrap-up in the Agent tab`.

### Task 7: E2E

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs`, `test/e2e/tests/workitems/agent-close.spec.ts`, `test/e2e/lib/loom.ts` (if a helper is needed)

**Interfaces:**
- Consumes: everything above.
- Produces (stub): `reply()` sets `s.status = 'Ready'` and `s.since = now()` for every reply (rounded to whole seconds is not required: Weaver parses RFC3339 with fractions); a reply of exactly `[e2e] busy` sets `status: 'Running'`, `group: 'working'` and does *not* reset to Ready; header comment updated to describe both.

- [ ] **Step 1: Extend the existing test** `close a session, then read its archived chats and download the zip`: after the archive appears, assert the stub's `replies` for the session contain one message including `displayId`, `Rulings I made` and `Minors`; and `api` (add a helper if missing) lists the project's milestones including one named `Minors`. The close still completes within the existing timeouts (the wrap-up adds at most one 30 s tick: send in one tick, reply sets `since`, next tick finishes).
- [ ] **Step 2: Add the test** `skip the wrap-up while the agent is busy`: start a session, answer its question, send `[e2e] busy` through the API reply endpoint, press Close session and confirm, wait for the text "Asking the agent to record its rulings and deferred minors…", click **Skip wrap-up**, confirm, and expect the "Archived chats" region within 90 s; assert the stub received no wrap-up message.
- [ ] **Step 3: Run** the spec in the Docker stack per `docs/claude/e2e-one-spec-docker.md` through `loom job run` — PASS.
- [ ] **Step 4: Commit** `[ADEVT-93] E2E: the close wrap-up and Skip wrap-up`.

### Task 8: Docs

**Files:**
- Modify: `docs/ARCHITECTURE.md` (the close step list near line 215), `docs/superpowers/specs/2026-12-03-agent-session-wrap-up-design.md` (`status: implemented`)

- [ ] **Step 1:** Add `wrapping_up` as the first step in ARCHITECTURE's `close_step` list with one sentence on what it does and that it uses loom's `status`/`since`.
- [ ] **Step 2: Run** `loom job run -d "lint-docs" -- make lint-docs` — PASS.
- [ ] **Step 3: Commit** `[ADEVT-93] Document the wrap-up close step`.
