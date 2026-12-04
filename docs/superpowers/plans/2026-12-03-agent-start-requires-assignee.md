# Agent start: assignee only, item moves to in progress — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Only a work item's assignee can start an agent session on it, and a successful start moves a to-do item to the workflow's first allowed in-progress status.

**Architecture:** `AgentSessionService.Start` refuses a non-assignee before recording anything. After loom accepts the session it calls a narrow `AgentItemProgress` interface, which `WorkItemService.StartProgress` implements: it picks the target status and moves the item through `WorkItemService.Update`, so history, notifications and SLA work as for a manual edit. The web app offers Start only to the assignee and refreshes the item after a start.

**Tech Stack:** Go (chi, in-package mocks), React + TanStack Query + i18next, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-03-agent-start-requires-assignee-design.md`

## Global Constraints

- Commit messages start with `[ADEVT-102]`; never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Stage by path (`git add <paths>`), never `git add -A`/`.`/`commit -a`.
- Run Go through `nix develop -c` (mise is absent on this machine), e.g. `cd api && nix develop -c go test ./internal/service/... -run X -race`. Submit builds and test runs through `loom job run -d "<what>" -- <cmd>` (or `loom job submit`).
- The error key is exactly `agent_not_assignee`, sentinel `model.ErrForbidden` (403), English message exactly `only the item's assignee can start an agent; assign it to yourself first`.
- The refusal applies to every role, the global admin included. Starting never changes the assignee.
- Move the status only when the current status's category is `todo`. The target is the lowest-`Position` status of category `in_progress` that `ValidateTransition` allows from the current status. With none allowed, leave the status and log a warning.
- The move is best-effort: an error is logged with `log.Ctx(ctx)` and Start still returns the session.
- Close, Copy now, Skip wrap-up, Send and Answer keep their current role checks. The agent prompt (`agent_prompt.tmpl`) is unchanged.
- Every new `en.json` key goes into every locale in `web/src/i18n/` (enforced by `web/src/i18n/i18n.test.ts`).

## Review Focus

1. A to-do status with no allowed transition to any in-progress status (e.g. `backlog` in a custom workflow): the session starts and the status stays. Tested in Task 1 (`TestStartProgress_NoAllowedTransition`).
2. An item of a type mapped to its own workflow (`project_type_workflows`): the target comes from that workflow, not the project default. Tested in Task 1 (`TestStartProgress_UsesTypeWorkflow`).
3. A done or cancelled item: never reopened. Tested in Task 1 (`TestStartProgress_LeavesNonTodo`).
4. A global admin who is not the assignee: refused like anyone else. Tested in Task 2 (`TestAgentStart_RequiresAssignee`).
5. The move failing after loom accepted (e.g. the update errors): the session is returned and stays recorded. Tested in Task 2 (`TestAgentStart_ProgressFailureKeepsSession`).

---

### Task 1: `WorkItemService.StartProgress`

**Files:**
- Create: `api/internal/service/workitem_start_progress.go`
- Test: `api/internal/service/workitem_start_progress_test.go`

**Interfaces:**
- Produces: `func (s *WorkItemService) StartProgress(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (string, error)`. It returns the status it moved to, or `""` when it left the status alone (category not `todo`, no workflow resolvable, or no allowed in-progress status). Errors from loading the project or item, or from `Update`, come back wrapped (`fmt.Errorf("moving work item to in progress: %w", err)`).

- [ ] **Step 1: Write the failing tests** in `workitem_start_progress_test.go`. Use `newTestWorkItemSetup()`, `userAuthInfo()`, `setupProjectWithMember(..., model.ProjectRoleMember)`, and `createTestWorkflow(name, statuses, transitions)` with `s.workflowRepo.Create` and `project.DefaultWorkflowID = &wf.ID; s.projectRepo.Update(...)`, as `setupWorkflowForStatusOnCreate` does (`workitem_test.go:3673`). Create the item with `s.svc.Create(... Status: "<start status>")`. Workflow for most tests: `backlog`(todo, pos 0), `open`(todo, 1), `review`(in_progress, 3), `in_progress`(in_progress, 2), `done`(done, 4), `cancelled`(cancelled, 5). Deliberately list `review` before `in_progress` in the slice so a test proves sorting by `Position`. Transitions: `open→in_progress`, `open→review`, `in_progress→done`, `open→cancelled`.
  - `TestStartProgress_MovesTodoToFirstAllowedInProgress`: item in `open` → returns `"in_progress"`; the stored item's status is `in_progress`; `s.eventRepo` holds a `status` field-change event from `open` to `in_progress` by `info.UserID`.
  - `TestStartProgress_NoAllowedTransition`: item in `backlog` (no transition out) → returns `""`, nil error; status stays `backlog`.
  - `TestStartProgress_LeavesNonTodo`: table over `in_progress`, `done`, `cancelled` start statuses → each returns `""`, nil, with the status unchanged and no new status event.
  - `TestStartProgress_UsesTypeWorkflow`: map the item's type to a second workflow (`open`(todo,0) → `doing`(in_progress,1), transition `open→doing`) through `s.typeWorkflowRepo`; the project default is the workflow above → returns `"doing"`.
  - `TestStartProgress_UnknownItem`: item number 999 → `errors.Is(err, model.ErrNotFound)`.

- [ ] **Step 2: Run them to verify they fail**

Run: `cd api && nix develop -c go test ./internal/service/ -run TestStartProgress -race`
Expected: FAIL to compile, `s.svc.StartProgress undefined`.

- [ ] **Step 3: Implement `StartProgress`** in `workitem_start_progress.go`. Load the project (`s.projects.GetByKey`) and item (`s.items.GetByProjectAndNumber`), then call `s.resolveWorkflowID(ctx, project.ID, item.Type, project.DefaultWorkflowID)`; on `ErrNotFound` return `""`. If `GetStatusCategory` of the current status isn't `model.CategoryTodo`, return `""`. `ListStatuses`, then sort a copy by `Position` (`slices.SortStableFunc`). Take the first status with `Category == model.CategoryInProgress` for which `ValidateTransition(wfID, item.Status, st.Name)` is true. With none, log `log.Ctx(ctx).Warn()` with the item ID and status and return `""`. Otherwise call `s.Update(ctx, info, projectKey, itemNumber, UpdateWorkItemInput{Status: &name})` and return `name`. Role checks come from `Update`; add a doc comment saying so.

- [ ] **Step 4: Run the tests to verify they pass**

Run: `cd api && nix develop -c go test ./internal/service/ -run TestStartProgress -race`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/workitem_start_progress.go api/internal/service/workitem_start_progress_test.go
git commit -m "[ADEVT-102] Add WorkItemService.StartProgress"
```

### Task 2: Start requires the assignee and moves the item

**Files:**
- Modify: `api/internal/service/agent_session.go` (errors near line 300, the struct/deps near 150–225, `Start` at 382)
- Modify: `api/cmd/server/main.go` (after `workItemService.SetAgentSessions(agentSessionService)`, line ~339)
- Modify: `web/src/i18n/*.json` (all ten locale files, beside `errors.agent_multiple_repos`)
- Modify: `docs/ARCHITECTURE.md` (Loom agent sessions, the `AgentSessionService` bullet)
- Test: `api/internal/service/agent_session_test.go`, `api/internal/handler/agent_session_test.go`

**Interfaces:**
- Consumes: `(*WorkItemService).StartProgress` from Task 1.
- Produces:
  - `type AgentItemProgress interface { StartProgress(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (string, error) }`
  - `func (s *AgentSessionService) SetItemProgress(p AgentItemProgress)`, where nil means no move (the worker never sets it).
  - `func errAgentNotAssignee() error`

- [ ] **Step 1: Write the failing tests.** In `agent_session_test.go`, add an `asFakeProgress` (records each call's `info.UserID`, `projectKey` and `itemNumber`, returns a configurable `(string, error)`), and an `e.starter(role string) *model.AuthInfo` helper: `e.user(role)`, then `e.item.AssigneeID = &info.UserID`. Switch `e.start` and every existing test that expects a start to succeed (`TestAgentStart_Success`, the admin case in `TestAgentStart_Access`, `RepositoryChoice`, `Rollback`, and so on) to `e.starter`. In `newASEnv`, wire `e.progress = &asFakeProgress{}` via `e.svc.SetItemProgress(e.progress)`; tests that build their own service with `NewAgentSessionService(e.deps(...))` set it too where they start. New tests:
  - `TestAgentStart_RequiresAssignee`: with the item unassigned, a member gets `errors.Is(err, model.ErrForbidden)` and `asKey(err) == "agent_not_assignee"`. With the item assigned to another user, so does a member, and so does `&model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}`. After all three, `len(e.sessions.rows) == 0`, `len(e.keys.minted) == 0` and `len(e.loom.created) == 0`.
  - `TestAgentStart_MovesItemToInProgress`: a successful `e.starter` start calls progress once with that starter's user ID, `"PROJ"` and `23`.
  - `TestAgentStart_ProgressFailureKeepsSession`: progress returns `errors.New("boom")`; Start returns the row with nil error, and the stored row has its `LoomSessionID`.
  - `TestAgentStart_NoProgressOnFailedStart`: loom create fails (as `TestAgentStart_Rollback` makes it fail), so progress is never called.
  - In `api/internal/handler/agent_session_test.go`, give the env the same `starter` helper (assign the env's item, line ~325, to the user) and switch the succeeding starts to it. Add `TestAgentSessionHandler_StartNotAssignee`: POST `ashBase` `{}` as an unassigned member → `403` and `ashErrorKey == "agent_not_assignee"`.

- [ ] **Step 2: Run them to verify they fail**

Run: `cd api && nix develop -c go test ./internal/service/ ./internal/handler/ -run 'TestAgentStart|TestAgentSessionHandler' -race`
Expected: FAIL to compile (`SetItemProgress` undefined).

- [ ] **Step 3: Implement.**
  - Add `errAgentNotAssignee()` with the key, sentinel and message from Global Constraints.
  - Add the `AgentItemProgress` interface, an `itemProgress` field and `SetItemProgress`. Use a setter, not `AgentSessionDeps`, because `WorkItemService` is built before and already holds this service.
  - In `Start`, right after `itemFor` succeeds, return `errAgentNotAssignee()` unless `item.AssigneeID != nil && *item.AssigneeID == info.UserID`.
  - After `row.LoomSessionID = &loomID`, when `s.itemProgress != nil`, call it with `info, projectKey, itemNumber`. On error, log `log.Ctx(ctx).Warn().Err(err)` with the item ID and keep going. Update `Start`'s doc comment to mention both rules.
  - In `main.go`, add `agentSessionService.SetItemProgress(workItemService)`.
  - In every `web/src/i18n/*.json`, add `errors.agent_not_assignee`. English: `"Only the item's assignee can start an agent. Assign it to yourself first."`; translate the others.
  - In `docs/ARCHITECTURE.md`'s `AgentSessionService` bullet, add a sentence: a start is refused (`agent_not_assignee`) unless the caller is the item's assignee, and once loom accepts it, a to-do item moves to the first allowed in-progress status through `WorkItemService.StartProgress` (best-effort).

- [ ] **Step 4: Run the tests to verify they pass**

Run: `cd api && nix develop -c go test ./internal/service/ ./internal/handler/ -race` and `cd web && nix develop -c npx vitest run src/i18n`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/handler/agent_session_test.go api/cmd/server/main.go web/src/i18n/*.json docs/ARCHITECTURE.md
git commit -m "[ADEVT-102] Only the assignee starts an agent; start moves the item to in progress"
```

### Task 3: Web: Start only for the assignee, refresh the item after a start

**Files:**
- Modify: `web/src/utils/agentSession.ts`, `web/src/utils/agentSession.test.ts`
- Modify: `web/src/components/agent/AgentButton.tsx`, `web/src/components/agent/AgentTab.tsx`, `web/src/pages/WorkItemDetailPage.tsx` (the three `AgentButton`/`AgentTab` uses at ~360, ~466, ~700)
- Modify: `web/src/hooks/useAgentSession.ts` (`useStartAgentSession`, line 118)
- Modify: `web/src/i18n/*.json`

**Interfaces:**
- Produces: `export function agentStartableBy(assigneeId: string | null | undefined, userId: string | null | undefined): boolean` in `web/src/utils/agentSession.ts`, true only when both are set and equal. `AgentButton` and `AgentTab` get a new prop, `isAssignee: boolean`.

- [ ] **Step 1: Write the failing test** in `agentSession.test.ts`, `describe('agentStartableBy')`: `('u1','u1')` → true; `('u1','u2')` → false; `(null,'u1')` → false; `(undefined,undefined)` → false; `('u1',null)` → false.

- [ ] **Step 2: Run it to verify it fails**

Run: `cd web && nix develop -c npx vitest run src/utils/agentSession.test.ts`
Expected: FAIL, `agentStartableBy` is not exported.

- [ ] **Step 3: Implement.**
  - Add `agentStartableBy`.
  - In `WorkItemDetailPage`, pass `isAssignee={agentStartableBy(item?.assignee_id, user?.id)}` to all three uses. `canStart={canEdit}` stays.
  - In `AgentButton`: when `canStart && !isAssignee`, render no button, and instead a muted `text-xs` hint with `t('agent.assignToStart')`.
  - In `AgentTab`: the Start and Start again buttons need `canStart && isAssignee`. When `canStart && !isAssignee`, show the same hint in their place. `canManage={canStart}` and the close controls are unchanged.
  - In `useStartAgentSession`, also invalidate `['projects', projectKey, 'items']` on settle; that prefix covers the item and the lists.
  - Add `agent.assignToStart` to every locale. English: `"Assign this item to yourself to start an agent."`

- [ ] **Step 4: Run the checks**

Run: `loom job run -d "ADEVT-102 test-web" -- make test-web`
Expected: eslint, Vitest (including the i18n completeness suite), `tsc -b` and `vite build` all pass.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/agentSession.ts web/src/utils/agentSession.test.ts web/src/components/agent/AgentButton.tsx web/src/components/agent/AgentTab.tsx web/src/pages/WorkItemDetailPage.tsx web/src/hooks/useAgentSession.ts web/src/i18n/*.json
git commit -m "[ADEVT-102] Web: offer Start agent only to the assignee"
```

### Task 4: E2E

**Files:**
- Modify: `test/e2e/lib/loom.ts` (`setUpAgentItem`, line 79: pass `assignee_id: testUser.id` to `createWorkItem`)
- Modify: `test/e2e/tests/workitems/agent-session.spec.ts` (items created at ~80 and ~141), `test/e2e/tests/workitems/agents-page.spec.ts` (~21), `test/e2e/tests/projects/memories.spec.ts` (~158), `test/e2e/tests/workitems/feed-need-yous.spec.ts` (the `unassigned` item at ~24)
- Test: a new test in `test/e2e/tests/workitems/agent-session.spec.ts`

- [ ] **Step 1: Make every item an agent is started on assigned to the starter** (`assignee_id: testUser.id`, or the starting user's ID). In `feed-need-yous.spec.ts`, the `unassigned` item still needs a session: create it assigned to `testUser`, start its session, then clear the assignee through the item update API (`assignee_id: null`, whichever `lib/api` helper updates items) before the Feed assertions.

- [ ] **Step 2: Add `test('starting moves the item to in progress, and only the assignee sees Start agent')`** to `agent-session.spec.ts`:
  - Create an item through `setUpAgentItem`. It's assigned to `testUser` and starts in the task workflow's initial to-do status.
  - Open it, click `Start agent`, then `Start agent` in the dialog.
  - Assert the item's status control shows `In Progress`, using the detail page's status display as the existing status specs read it.
  - Create a second linked item assigned to nobody and open it. Assert `getByRole('button', { name: 'Start agent', exact: true })` has count 0 and the text `Assign this item to yourself to start an agent.` is visible.

- [ ] **Step 3: Run the E2E suite**

Run: `loom job submit -d "ADEVT-102 e2e" -- make test-e2e` (Docker; see `test/e2e/CLAUDE.md` for project order).
Expected: all specs pass, including the agent ones.

- [ ] **Step 4: Commit**

```bash
git add test/e2e/lib/loom.ts test/e2e/tests/workitems/agent-session.spec.ts test/e2e/tests/workitems/agents-page.spec.ts test/e2e/tests/projects/memories.spec.ts test/e2e/tests/workitems/feed-need-yous.spec.ts
git commit -m "[ADEVT-102] E2E: agent start needs the assignee and moves the item"
```

### Final gate

- [ ] `loom job run -d "ADEVT-102 make test" -- make test` passes (`test-api`, `test-mcp`, `test-web`, `lint-docs`, `lint-ci`), with `api/internal/service` coverage still at 80%+.
