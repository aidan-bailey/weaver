# Transition Trigger Engine Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** When a person moves a work item in the browser across a transition that has agentic actions, run those actions in order inside the PATCH request. Report the first failure as a `transition_action_failed` warning, shown in an amber banner, and record each run as an item event.

**Architecture:** A new `TransitionTriggerService` (`api/internal/service/transition_trigger.go`) is injected into `WorkItemService` through `SetTransitionTrigger`. `UpdateWithWarnings` calls it after the save, only when the opt-in `UpdateWorkItemInput.RunTransitionActions` is set, which the PATCH handler alone does. For each action, the engine renders the prompt (121), dispatches it (120) and hands the result to the recorder (122). It works on a context detached from the request, with its own deadlines. The web app formats the warnings with a pure module and shows them in a dismissible banner on the board, the item page and the bulk results.

**Tech Stack:** Go (chi, zerolog, in-package mocks), React + TanStack Query + i18next, Vitest (no DOM), Playwright with the loom stub.

**Spec:** `docs/superpowers/specs/2026-12-07-transition-trigger-engine-design.md`. Read it before starting any task. Section numbers below (§5.2 and so on) refer to it.

## Global Constraints

- Commit messages start with `[ADEVT-119] `. Never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage and commit by path. Never use `git add -A`, `git add .` or `git commit -a`.
- This machine has no mise. Run Go and Node through `nix develop -c …`. Run every build, test or lint as a loom job in the foreground: `loom job run -d "<what>" -- nix develop -c sh -c '<cmd>'`. Submit E2E jobs with `--mem 4`.
- Constants, verbatim from the spec:
  - `defaultTransitionActionTimeout = 70 * time.Second`
  - `transitionTriggerBudget = 100 * time.Second`
  - `transitionTriggerStartFloor = 65 * time.Second`
  - the environment variable `LOOM_TRANSITION_ACTION_TIMEOUT`
- Warning code: `transition_action_failed`. Event types: `transition_action_run` and `transition_action_failed`, both internal visibility.
- The engine's own reason keys:
  - `transition_action_not_assignee`
  - `transition_action_timeout`
  - `transition_action_dispatch_failed`
  - `transition_action_lookup_failed`
- Any other keyed error passes through as its key, with its params as `reason_params`.
- Only a JWT session (`info.KeyType == ""`) triggers. A nil `info`, any API key, and the agent bot (`strings.EqualFold(info.Email, AgentUserEmail)` when it is set) never trigger and cause no queries.
- Wrap returned errors with `%w`. Log only through `log.Ctx(ctx)`. Interfaces are declared by their consumer.
- Every new `en.json` key also goes into the other 8 locale files (`ar de es fr ja ko pt zh`), with the same `{{placeholders}}` and real translations. `web/src/i18n/i18n.test.ts` enforces this.
- Web: there are no toasts. Vitest tests only pure modules, which must not import `@/api/client`, directly or indirectly. Show API errors with `getLocalizedError`. Every UI string goes through `t()`.

## Review Focus

1. **A PATCH that assigns the item to the mover and changes its status in one request.** Expected: the actions run, because the assignee check reads the saved item. Pinned by `TestUpdateWithWarnings_TriggerSeesSavedAssignee` (Task 1).
2. **An `end_session` action with no prompt.** The renderer returns `""`. Expected: the engine passes `""` to `ApplyTransitionAction`, and does not treat it as a render failure. Pinned by `TestTransitionTrigger_EmptyPromptPassesThrough` (Task 2).
3. **A transition whose status is no longer in the workflow's status list.** This happens with a renamed or deleted status, or when `ListStatuses` fails. Expected: `from_name`/`to_name` fall back to the raw names, and the move still reports. Pinned by `TestTransitionTrigger_DisplayNameFallback` (Task 2).
4. **A reason key the web has no translation for**, for example a key a later 120 change adds. Expected: the banner shows "The action could not be started." and never the raw key. Pinned by the `unknown reason falls back` Vitest case (Task 4).
5. **A bulk change where one item's PATCH errors and another's succeeds with a warning.** Expected: both the existing bulk error and the warning banner show, and the selection keeps only the failed item. Pinned by the `bulk status change reports each item's failure` E2E case (Task 6) together with `handleBulkResult` (Task 5).

---

### Task 1: The hook — opt-in flag, `TransitionTrigger` interface, warning fields

**Files:**
- Modify: `api/internal/model/workitem.go`, where `WarningBlockedItemStarted` and `WorkItemWarning` are defined.
- Modify: `api/internal/service/workitem.go`: `UpdateWorkItemInput` (around line 153), the `WorkItemService` struct and setters (around lines 381–393), and `UpdateWithWarnings` (lines 775–1266).
- Modify: `api/internal/handler/workitem.go`: `Update`, before the `UpdateWithWarnings` call at around line 672.
- Create test: `api/internal/service/workitem_trigger_test.go`
- Create test: `api/internal/handler/workitem_trigger_test.go`

**Interfaces:**
- Produces, in `model`:
  - `const WarningTransitionActionFailed = "transition_action_failed"`
  - two new fields on `WorkItemWarning`, added after `HiddenBlockers` and leaving the existing fields as they are:
    - `Params map[string]string` with the tag `json:"params,omitempty"`
    - `ReasonParams map[string]string` with the tag `json:"reason_params,omitempty"`
- Produces, in `service`:
  - `UpdateWorkItemInput.RunTransitionActions bool`
  - `type TransitionMove struct { Project *model.Project; Item *model.WorkItem; WorkflowID uuid.UUID; From, To string }`
  - `type TransitionTrigger interface { Run(ctx context.Context, info *model.AuthInfo, move TransitionMove) []model.WorkItemWarning }`
  - `func (s *WorkItemService) SetTransitionTrigger(t TransitionTrigger)`

- [ ] **Step 1: Write the failing service tests** in `workitem_trigger_test.go`.
  - Define `fakeTransitionTrigger` with `calls []TransitionMove`, `infos []*model.AuthInfo` and `warnings []model.WorkItemWarning` (returned from `Run`).
  - Set up a workflow with statuses `open` (todo), `in_progress` (in progress), `review` (in progress) and `done` (done), with every transition allowed. Map it to `task` through `typeWorkflowRepo.Upsert`, as `TestUpdate_TypeChange_StatusCompatible` does (`workitem_test.go:3801`).
  - Create the item with `s.svc.Create`, then call `s.svc.SetTransitionTrigger(fake)`.
  - Tests:
    - `TestUpdateWithWarnings_RunsTriggerOnFlaggedStatusChange`: `UpdateWithWarnings(…, UpdateWorkItemInput{Status: ptr("in_progress"), RunTransitionActions: true})`.
      - `len(fake.calls) == 1`
      - `calls[0].From == "open"` and `calls[0].To == "in_progress"`
      - `calls[0].WorkflowID == wf.ID`
      - `calls[0].Item.Status == "in_progress"` and `calls[0].Project.Key == "TEST"`
      - the returned warnings contain `fake.warnings[0]`
    - `TestUpdateWithWarnings_NoTriggerWithoutFlag`: the same move without the flag. `len(fake.calls) == 0`.
    - `TestUpdateWithWarnings_NoTriggerWithoutStatusChange`: a flagged update of the title only, and a flagged update with `Status` equal to the current status. Zero calls in both.
    - `TestUpdateWithWarnings_NoTriggerOnTypeChangeWithStatus`: a flagged `Type: bug` plus a `Status`, where bug maps to a second workflow that has that status. Zero calls.
    - `TestUpdateWithWarnings_NoTriggerOnTypeChangeReset`: a flagged `Type: bug`, where bug's workflow lacks the current status, so the status resets. Zero calls.
    - `TestStartProgress_DoesNotRunTrigger`: `s.svc.StartProgress(ctx, info, "TEST", n)` moves the item to `in_progress`, with zero calls.
    - `TestUpdateWithWarnings_TriggerSeesSavedAssignee` (Review Focus 1): a flagged `{Status: in_progress, AssigneeID: &info.UserID}` on an unassigned item. `*calls[0].Item.AssigneeID == info.UserID`.

- [ ] **Step 2: Run them and see them fail.** They fail to compile because `SetTransitionTrigger`, `TransitionMove` and `RunTransitionActions` don't exist yet.
  Run: `loom job run -d "ADEVT-119 trigger hook tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "TestUpdateWithWarnings_|TestStartProgress_DoesNotRunTrigger" -race'`

- [ ] **Step 3: Implement the hook.**
  - Add the model fields and the constant, and the service types and setter listed under Interfaces. The trigger field is `trigger TransitionTrigger`.
  - In the status block of `UpdateWithWarnings`, declare `var statusWorkflowID uuid.UUID` beside `statusOld`. Set it in the existing first `resolveWorkflowID` branch (the one that runs `ValidateTransition`) when that resolve succeeds.
  - After `publishEmbedIndex` and before the re-fetch, call `s.trigger.Run(ctx, info, TransitionMove{project, item, statusWorkflowID, statusOld, statusNew})` when all of these hold: `input.RunTransitionActions`, `statusNew != ""`, `!typeChanged`, `statusWorkflowID != uuid.Nil` and `s.trigger != nil`.
  - Append its warnings after the `blocked_item_started` warning.
  - Update the doc comment on `UpdateWithWarnings` to mention the transition warnings.

- [ ] **Step 4: Run the service tests again and see them pass.** Use the same command as Step 2.

- [ ] **Step 5: Write the failing handler test** in `handler/workitem_trigger_test.go`.
  - `TestUpdateWorkItem_Handler_RunsTransitionActions`:
    - Use `env := newWorkItemTestEnv(t, newMockWorkItemRepo())`, then `env.withWorkflow(t)`, and add an item with `env.addItem`.
    - Create a handler-package `fakeTrigger` that implements `service.TransitionTrigger`. It records its calls and returns `model.WorkItemWarning{Code: model.WarningTransitionActionFailed, Params: {"from": "open", "to": "in_progress", "reason": "transition_action_no_session"}, ReasonParams: {"max": "49152"}}`.
    - Call `env.handler.items.SetTransitionTrigger(f)`, then `env.patchItem(t, n, `{"status":"in_progress"}`)`.
    - Assert:
      - `len(f.calls) == 1`, which proves the handler set the flag
      - `data["warnings"][0]["code"] == "transition_action_failed"`
      - `["params"]["reason"] == "transition_action_no_session"`
      - `["reason_params"]["max"] == "49152"`
  - Also check that the existing `TestUpdateWorkItem_Handler_WarnsWhenStartingBlocked` still matches its exact JSON. Nil maps are omitted, so it should.

- [ ] **Step 6: Run it and see it fail** (zero calls), then set `input.RunTransitionActions = true` in `WorkItemHandler.Update`, with a comment that only this handler path is a person's move. Run it again and see it pass.
  Run: `loom job run -d "ADEVT-119 handler trigger test" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run "TestUpdateWorkItem_Handler_" -race'`

- [ ] **Step 7: Commit.**
```bash
git add api/internal/model/workitem.go api/internal/service/workitem.go api/internal/service/workitem_trigger_test.go api/internal/handler/workitem.go api/internal/handler/workitem_trigger_test.go
git commit -m "[ADEVT-119] Run a TransitionTrigger after a person's status change"
```

---

### Task 2: `TransitionTriggerService`, the engine

**Files:**
- Create: `api/internal/service/transition_trigger.go`
- Create test: `api/internal/service/transition_trigger_test.go`

**Interfaces:**
- Consumes:
  - `TransitionTrigger` and `TransitionMove` (Task 1)
  - `model.WarningTransitionActionFailed`, `WorkItemWarning.Params` and `.ReasonParams` (Task 1)
  - `TransitionRunInput` and `SessionDispatch` (existing)
  - `eventActorFromAuthInfo` (`workitem.go:2315`)
  - `model.ErrorKey(err) (string, map[string]string)`
- Produces:
  - Consumer interfaces, each with a compile-time assertion against the concrete type in parentheses:
    - `TriggerActions { ActionsFor(ctx, workflowID uuid.UUID, from, to string) ([]model.TransitionAction, error) }` (`*TransitionActionService`)
    - `TriggerRenderer { RenderTransitionPrompt(ctx, info *model.AuthInfo, item *model.WorkItem, action model.TransitionAction, from, to string) (string, error) }` (`*TransitionPromptService`)
    - `TriggerSessions { ApplyTransitionAction(ctx, info *model.AuthInfo, projectKey string, itemNumber int, action model.TransitionAction, prompt string) (*SessionDispatch, error) }` (`*AgentSessionService`)
    - `TriggerRecorder { RecordRun(ctx, in TransitionRunInput) error }` (`*TransitionOutputService`)
    - `TriggerEvents { Create(ctx, event *model.WorkItemEvent) error }` (`WorkItemEventRepository`)
    - `TriggerStatuses { ListStatuses(ctx, workflowID uuid.UUID) ([]model.WorkflowStatus, error) }` (`WorkflowRepository`)
  - `type TransitionTriggerDeps struct { Actions TriggerActions; Renderer TriggerRenderer; Sessions TriggerSessions; Recorder TriggerRecorder; Events TriggerEvents; Statuses TriggerStatuses; AgentUserEmail string; ActionTimeout time.Duration; Now func() time.Time }`
  - `func NewTransitionTriggerService(d TransitionTriggerDeps) *TransitionTriggerService`. It defaults `Now` to `time.Now`, treats an `ActionTimeout <= 0` as `defaultTransitionActionTimeout`, and caps the timeout at `transitionTriggerBudget`.
  - `func (s *TransitionTriggerService) Run(ctx context.Context, info *model.AuthInfo, move TransitionMove) []model.WorkItemWarning`, with `var _ TransitionTrigger = (*TransitionTriggerService)(nil)`.
  - Constants: the three durations from Global Constraints, the four reason keys, and `transitionActionRunEvent = "transition_action_run"` / `transitionActionFailedEvent = "transition_action_failed"`.

**Algorithm.** The order of checks is spec-pinned (§5.2, §5.3):

```go
base := context.WithoutCancel(ctx)
start := s.now()
// 1. excluded movers: return nil before any call
// 2. actions, err := s.actions.ActionsFor(base, move.WorkflowID, move.From, move.To)
//    err → log, return [warning(reason lookup_failed, no action_* params)]; len==0 → return nil
// names := lazily-memoized ListStatuses(base, move.WorkflowID) → map name→display_name;
//    loaded at most once per Run, the first time a warning or event needs it; on error log warn
//    and use the raw names
// 3. assignee: item.AssigneeID nil or != info.UserID → fail(actions[0], 1, not_assignee)
// 4. for i, a := range actions:
//      remaining := transitionTriggerBudget - s.now().Sub(start)
//      if remaining <= 0 || (canStart(a) && remaining < transitionTriggerStartFloor) {
//          fail(a, i+1, timeout); return }
//      actx, cancel := context.WithTimeout(base, min(s.timeout, remaining))
//      prompt, err := s.renderer.RenderTransitionPrompt(actx, info, move.Item, a, move.From, move.To)
//      if err == nil { d, err = s.sessions.ApplyTransitionAction(actx, info, move.Project.Key, move.Item.ItemNumber, a, prompt) }
//      timedOut := errors.Is(err, context.DeadlineExceeded) || actx.Err() == context.DeadlineExceeded
//      cancel()
//      err → reason: timedOut→timeout; key,params := model.ErrorKey(err); key!=""→key; else dispatch_failed (log err at error level)
//            fail(a, i+1, reason, params); return
//      ok  → if rerr := s.recorder.RecordRun(base, TransitionRunInput{...TriggeredBy: info.UserID}); rerr != nil { log }
//            event(run, a, i+1, outcome=d.Outcome, session_id=d.RowID unless uuid.Nil)
// canStart(a) = a.ActionType == start_session || (a.ActionType == prompt_session && a.SessionPolicy == reuse_or_new)
```

`fail` records the `transition_action_failed` event and returns exactly one warning. The warning's `Params` are `from`, `to`, `from_name`, `to_name`, `action_id`, `action_type`, `action_number` (1-based index, as a string), `action_count` (`len(actions)`, as a string) and `reason`. Its `ReasonParams` are the keyed error's params, or nil.

Event metadata (`map[string]interface{}`, merged with the actor metadata) holds `from`, `to`, `from_name`, `to_name`, `action_id`, `action_type`, `action_number` (an int), plus `outcome` and `session_id` for a run, or `reason` for a failure. The event uses `ID: uuid.Must(uuid.NewV7())`, `Visibility: model.VisibilityInternal`, and its actor comes from `eventActorFromAuthInfo(info)`. A failed `Events.Create` is logged, never returned.

- [ ] **Step 1: Write the failing tests** in `transition_trigger_test.go`.
  - Use in-package fakes for each consumer interface:
    - `fakeTriggerSessions` takes a per-call `func(ctx, action, prompt) (*SessionDispatch, error)` and records `(action.ID, prompt)`.
    - `fakeTriggerRenderer` returns `"rendered " + action.ID` by default, with an optional per-action error.
    - `fakeTriggerRecorder` records its inputs and returns a configurable error.
    - `fakeTriggerStatuses` returns `open`→`Open`, `in_progress`→`In Progress` and `review`→`Review`, or a configurable error.
  - Reuse `newMockWorkItemEventRepo()` from `workitem_test.go`.
  - The helper `newTriggerTest()` builds the service with `Now` on a test clock (`*time.Time` the fakes can advance). Its mover is `info := &model.AuthInfo{UserID: u, Email: "mover@test"}` (a JWT session). Its item is assigned to `u`, and its move is `open → in_progress`.
  - Tests and their assertions:
    - `TestTransitionTrigger_NoActions`: `ActionsFor` returns none. Run returns nil, and there are no render, dispatch, record, statuses or event calls.
    - `TestTransitionTrigger_ExcludedMovers`: table cases `nil info`, `user API key assignee` (`KeyType: model.KeyTypeUser`, `UserID: u`), `system key whose creator is assignee` (`KeyType: model.KeyTypeSystem`, `UserID: u`), `agent bot` (`Email: "loom-agent@e2e.test"`, `AgentUserEmail: "loom-agent@e2e.test"`) and `agent bot other case` (`Email: "Loom-Agent@E2E.test"`). Each returns nil, and `ActionsFor` is never called.
    - `TestTransitionTrigger_NotAssignee`: the item is assigned to someone else, with two actions.
      - one warning, with `Params["reason"] == "transition_action_not_assignee"`, `action_number == "1"` and `action_count == "2"`
      - zero render and zero dispatch calls
      - one `transition_action_failed` event, with `metadata["reason"] == "transition_action_not_assignee"`
    - `TestTransitionTrigger_RunsInOrder`: three actions with positions 0, 2 and 5, all succeeding.
      - the dispatch order is the action IDs in order, each with its rendered prompt
      - three `transition_action_run` events, with `action_number` 1, 2 and 3 and `outcome` from each dispatch
      - three `RecordRun` inputs, each with `FromStatus "open"`, `ToStatus "in_progress"`, `WorkflowID`, `WorkItemID` and `TriggeredBy u`
      - no warnings
    - `TestTransitionTrigger_StopsOnFirstFailure`: action 2 of 3 returns `transition_action_no_session`.
      - action 3 is never rendered or dispatched
      - one warning, with `action_number "2"`, `action_count "3"`, `from_name "Open"` and `to_name "In Progress"`
      - events: one run, then one failed
    - `TestTransitionTrigger_KeyedReasons`: loop over the error constructors in `agent_session_transition.go` and `agent_session.go` for:
      - `transition_action_session_active`
      - `transition_action_no_session`
      - `agent_session_starting`
      - `agent_session_paused`
      - `agent_session_closing`
      - `agent_transition_prompt_too_long`
      - `agent_multiple_repos`
      - `agent_repo_not_linked`
      - `agent_repo_no_workspace`
      - `loom_not_configured`

      Where a constructor is not reachable, use `model.NewKeyedError` with the same key. Each warning's `Params["reason"]` equals the key, and `ReasonParams` equals the error's params. Add a case with params: `agent_transition_prompt_too_long`, or a `NewKeyedError` carrying `{"max": "49152"}`.
    - `TestTransitionTrigger_UnkeyedError`: the dispatch returns `fmt.Errorf("loading repos: %w", errors.New("db down"))`. The reason is `transition_action_dispatch_failed`, and `ReasonParams` is nil.
    - `TestTransitionTrigger_Timeout`: `ActionTimeout: 20 * time.Millisecond`, and the dispatch blocks on `<-ctx.Done()`, then returns `fmt.Errorf("minting key: %w", ctx.Err())`. The reason is `transition_action_timeout`.
    - `TestTransitionTrigger_BudgetExhausted`: two `reuse` prompts, and action 1's dispatch advances the clock by 101 s. Action 2 is not dispatched, and its reason is `transition_action_timeout` with `action_number "2"`.
    - `TestTransitionTrigger_StartFloor`, two subtests:
      - action 1 (a `reuse` prompt) advances the clock by 40 s, and action 2 is a `start_session` with `new`. Action 2 is not dispatched, and its reason is `transition_action_timeout`.
      - the same, but action 2 is a `prompt_session` with `reuse`. It is dispatched, and its context deadline is about 60 s away (`deadline - clock` between 59 s and 61 s, using `time.Until` against the real clock or the deadline captured in the fake).
    - `TestTransitionTrigger_DetachedFromRequest`: Run gets an already-canceled ctx. The dispatch sees `ctx.Err() == nil`, there is one run event, and there are no warnings.
    - `TestTransitionTrigger_RenderErrors`: two subtests:
      - keyed `transition_action_prompt_too_large` gives that reason
      - unkeyed gives `transition_action_dispatch_failed`

      In both, there is no dispatch.
    - `TestTransitionTrigger_EmptyPromptPassesThrough` (Review Focus 2): an `end_session` whose renderer returns `""`. The dispatch is called with prompt `""`, and the outcome `close_requested` is recorded.
    - `TestTransitionTrigger_RecorderErrorIsNotAWarning`: `RecordRun` returns an error. There are no warnings, and a run event is still recorded.
    - `TestTransitionTrigger_LookupError`: `ActionsFor` errors.
      - one warning, with reason `transition_action_lookup_failed`, `from "open"` and `to "in_progress"`
      - none of `action_id`, `action_type`, `action_number` or `action_count` is present
    - `TestTransitionTrigger_DisplayNameFallback` (Review Focus 3): two subtests:
      - `ListStatuses` errors
      - the list lacks `in_progress`

      The failing warning's `to_name` is `"in_progress"`. In the first subtest, `from_name` is also the raw `"open"`.
    - `TestTransitionTrigger_StatusesLoadedOnce`: three succeeding actions make one `ListStatuses` call.

- [ ] **Step 2: Run the tests and see them fail.** They fail to compile.
  Run: `loom job run -d "ADEVT-119 engine tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestTransitionTrigger -race'`

- [ ] **Step 3: Implement `transition_trigger.go`** following the algorithm above.

- [ ] **Step 4: Run the tests again and see them pass.** Then run the whole package with coverage, and check that `transition_trigger.go` is fully covered apart from logging branches:
  `loom job run -d "ADEVT-119 service package" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race -cover'`

- [ ] **Step 5: Commit.**
```bash
git add api/internal/service/transition_trigger.go api/internal/service/transition_trigger_test.go
git commit -m "[ADEVT-119] TransitionTriggerService: run a transition's actions in order"
```

---

### Task 3: Configuration, server wiring and docs

**Files:**
- Modify: `api/internal/config/loom.go` and `api/internal/config/loom_test.go`
- Modify: `api/cmd/server/main.go`, in the agent block around lines 305–354
- Modify: `.env.template` (beside `LOOM_TRANSITION_OUTPUT_TIMEOUT`, line 130), `MANUAL_INSTALL.md` (the table row at line 242), `docs/ARCHITECTURE.md` (after the `ApplyTransitionAction` bullet, around line 286) and `api/CLAUDE.md`

**Interfaces:**
- Consumes: `NewTransitionTriggerService` and `TransitionTriggerDeps` (Task 2), and `SetTransitionTrigger` (Task 1).
- Produces:
  - `config.DefaultLoomTransitionActionTimeout = 70 * time.Second`
  - `Loom.TransitionActionTimeout time.Duration`

- [ ] **Step 1: Write the failing config test** `TestLoadLoom_TransitionActionTimeout`, mirroring `TestLoadLoom_TransitionOutputTimeout` (`loom_test.go:108`):
  - unset gives `70*time.Second`
  - `"90s"` gives `90*time.Second`
  - `"soon"`, `"0s"` and `"-1m"` each give an error containing `LOOM_TRANSITION_ACTION_TIMEOUT must be a positive duration`

  Also add a `TestLoadLoom_NotConfigured`-style case: only `LOOM_TRANSITION_ACTION_TIMEOUT` set gives the error `LOOM_* variables are set but LOOM_URL is not`.

- [ ] **Step 2: Run it and see it fail**, then implement the change in `LoadLoom`: read the variable, add it to the unset check, and parse it as `LOOM_TRANSITION_OUTPUT_TIMEOUT` is parsed. Run it again and see it pass.
  Run: `loom job run -d "ADEVT-119 config tests" -- nix develop -c sh -c 'cd api && go test ./internal/config/ -run TestLoadLoom -race'`

- [ ] **Step 3: Wire the server.** After `agentSessionService.SetItemProgress(workItemService)`:
  - Build `service.NewTransitionPromptService(service.TransitionPromptDeps{Items: workItemService, Members: projectService, Projects: projectRepo, TypeWorkflows: typeWorkflowRepo, Workflows: workflowRepo, Namespaces: projectRepo, BaseURL: cfg.BaseURL})`.
  - Build `service.NewTransitionOutputService(service.TransitionOutputDeps{Runs: repository.NewTransitionActionRunRepository(db)})`.
  - Build `triggerDeps := service.TransitionTriggerDeps{Actions: transitionActionService, Renderer: …, Sessions: agentSessionService, Recorder: …, Events: workItemEventRepo, Statuses: workflowRepo}`. When `loomCfg != nil`, set `AgentUserEmail = loomCfg.AgentUser` and `ActionTimeout = loomCfg.TransitionActionTimeout`.
  - Call `workItemService.SetTransitionTrigger(service.NewTransitionTriggerService(triggerDeps))`.
  - If a value fails an interface, use the existing value that satisfies it. The spec allows this (§5.7).

- [ ] **Step 4: Check that the server builds and `go vet` is clean.**
  Run: `loom job run -d "ADEVT-119 api build" -- nix develop -c sh -c 'cd api && go build ./... && go vet ./cmd/server/ ./internal/service/ ./internal/config/'`
  Expected: no output, exit code 0.

- [ ] **Step 5: Docs.**
  - **`.env.template`:** add a commented `# LOOM_TRANSITION_ACTION_TIMEOUT=70s`, with a one-line description: how long one transition action may take to dispatch; keep it above 60s so loom's own start timeout fires first.
  - **`MANUAL_INSTALL.md`:** add a table row.
  - **`docs/ARCHITECTURE.md`:** add a bullet covering:
    - `TransitionTriggerService` runs from `UpdateWithWarnings` after the save, and only for `RunTransitionActions` (JWT sessions; never API keys or the agent bot)
    - it runs the exact transition's actions in order, with the 70 s/100 s/65 s rules
    - it reports the first failure as a `transition_action_failed` warning, and records `transition_action_run`/`transition_action_failed` events
  - **`api/CLAUDE.md`:** under "Layering and wiring", add a rule in the required shape. First check the headroom with `cd tools && go run ./claudemd -root .. -v`. The rule: "**Set `UpdateWorkItemInput.RunTransitionActions` only on a path a person drives by hand in the browser (today `WorkItemHandler.Update`).** The flag makes the update run the transition's agentic actions, so setting it on an automated path (`StartProgress`, the portal, devseed, a worker) starts agent sessions nobody asked for. **Convention** — agents started by automation." If an existing handler test can be named as enforcement (`TestUpdateWorkItem_Handler_RunsTransitionActions` pins only the handler), keep it **Convention**.

- [ ] **Step 6: Run the docs lint.**
  Run: `loom job run -d "ADEVT-119 lint-docs" -- nix develop -c make lint-docs`
  Expected: PASS.

- [ ] **Step 7: Commit.**
```bash
git add api/internal/config/loom.go api/internal/config/loom_test.go api/cmd/server/main.go .env.template MANUAL_INSTALL.md docs/ARCHITECTURE.md api/CLAUDE.md
git commit -m "[ADEVT-119] Wire the trigger engine into the API server; LOOM_TRANSITION_ACTION_TIMEOUT"
```

---

### Task 4: Web warning formatting, types and translations

**Files:**
- Modify: `web/src/utils/dependencies.ts` (`WorkItemWarning`, lines 13–17)
- Modify: `web/src/api/workitems.ts` (`updateWorkItem`, line 348)
- Create: `web/src/utils/transitionWarnings.ts`
- Create test: `web/src/utils/transitionWarnings.test.ts`
- Modify: every file in `web/src/i18n/*.json` (9)

**Interfaces:**
- Produces:
  - `WorkItemWarning` becomes `{ code: string; blockers?: string[] | null; hidden_blockers?: number; params?: Record<string, string>; reason_params?: Record<string, string> }`. Fix any narrowing errors `tsc` reports in `StartBlockedConfirm.tsx`.
  - `updateWorkItem(...)` returns `Promise<WorkItem & { warnings?: WorkItemWarning[] }>`, typed through `DataResponse<WorkItem & { warnings?: WorkItemWarning[] }>`.
  - In `transitionWarnings.ts`, which must not import `@/api/client` and imports only types:
    - `export type TranslateFn = (key: string, params?: Record<string, unknown>) => string`
    - `export const TRANSITION_ACTION_FAILED = 'transition_action_failed'`
    - `export function transitionActionWarnings(warnings?: WorkItemWarning[] | null): WorkItemWarning[]`
    - `export function formatTransitionWarning(w: WorkItemWarning, t: TranslateFn, displayId?: string): string`
    - `export function formatTransitionActionEvent(event: { event_type: string; metadata: Record<string, unknown> }, t: TranslateFn): string | null`

**en.json keys.** This copy is exact. Translate it into the other 8 locales.

| Key | English |
|---|---|
| `errors.transition_action_not_assignee` | `Assign the item to yourself to run its transition actions.` |
| `errors.transition_action_timeout` | `The action took too long to start and was stopped.` |
| `errors.transition_action_dispatch_failed` | `The action could not be started.` |
| `errors.transition_action_lookup_failed` | `The transition's actions could not be loaded.` |
| `workitems.transitionWarning.failed` | `Moved from {{from}} to {{to}}, but action {{number}} of {{count}} ({{action}}) failed: {{reason}}` |
| `workitems.transitionWarning.remaining` | `The remaining actions didn't run.` |
| `workitems.transitionWarning.lookupFailed` | `Moved from {{from}} to {{to}}, but its actions could not run: {{reason}}` |
| `activity.transitionActionRun` | `ran action {{number}} ({{action}}) on {{from}} → {{to}}` |
| `activity.transitionActionFailed` | `action {{number}} ({{action}}) failed on {{from}} → {{to}}: {{reason}}` |

**Formatting rules:**
- The status label is `params.from_name || params.from`, and likewise for `to`.
- The action label is `t('admin.workflowActions.types.' + action_type)`.
- The reason is `t('errors.' + reason, reason_params ?? {})`. When the result equals the key, the key is missing, so use `t('errors.transition_action_dispatch_failed')`.
- Append `' ' + t('workitems.transitionWarning.remaining')` when `Number(action_number) < Number(action_count)`.
- A warning without `action_number` uses `lookupFailed`.
- With a `displayId`, the result is `` `${displayId}: ${message}` ``.
- `formatTransitionActionEvent` returns null for any other event type. For the two event types it reads `metadata.from_name ?? metadata.from` and so on, and resolves the reason the same way.

- [ ] **Step 1: Write the failing Vitest file.**
  - The fake `t` looks up a small dictionary holding the keys above, `admin.workflowActions.types.prompt_session` ("Prompt session"), `admin.workflowActions.types.start_session` ("Start session") and `errors.transition_action_no_session` ("This item has no active agent session to prompt."). It interpolates `{{x}}` and returns the key when the key is missing.
  - Cases:
    - `filters to transition warnings`: given `[{code:'blocked_item_started'}, {code:'transition_action_failed', params:{…}}]`, the result has length 1.
    - `formats a failure with remaining actions`: params `from_name 'In Progress'`, `to_name 'In Review'`, `action_type 'prompt_session'`, `action_number '1'`, `action_count '2'` and `reason 'transition_action_no_session'` give exactly `Moved from In Progress to In Review, but action 1 of 2 (Prompt session) failed: This item has no active agent session to prompt. The remaining actions didn't run.`
    - `omits the remaining sentence for the last action`: `number 2`, `count 2`. The result does not contain `remaining`.
    - `falls back to status names`: no `from_name`/`to_name`. The result contains `from open to in_progress`.
    - `unknown reason falls back` (Review Focus 4): `reason 'transition_action_brand_new'`. The result ends with `failed: The action could not be started.`
    - `lookup failure`: no `action_*`, with `reason 'transition_action_lookup_failed'`. The result is exactly `Moved from Open to In Progress, but its actions could not run: The transition's actions could not be loaded.`
    - `prefixes display id`: the result starts with `ADEVT-7: Moved from`.
    - `formats run and failed events`, and `ignores other events`, which returns null for `created`.

- [ ] **Step 2: Run it and see it fail** because the module is missing. On the first run, install dependencies first.
  Run: `loom job run -d "ADEVT-119 web vitest" -- nix develop -c sh -c 'cd web && npm ci && npx vitest run src/utils/transitionWarnings.test.ts'`

- [ ] **Step 3: Implement the module, the types and the translations.**

- [ ] **Step 4: Run Vitest, the i18n suite and the typecheck, and see them pass.**
  Run: `loom job run -d "ADEVT-119 web checks" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/transitionWarnings.test.ts src/i18n/i18n.test.ts && npm run typecheck'`

- [ ] **Step 5: Commit.**
```bash
git add web/src/utils/dependencies.ts web/src/api/workitems.ts web/src/utils/transitionWarnings.ts web/src/utils/transitionWarnings.test.ts web/src/i18n/*.json
git commit -m "[ADEVT-119] Format transition action warnings and events; translations"
```

---

### Task 5: The banner, wired into the board, item page, bulk results and timeline

**Files:**
- Create: `web/src/components/workitems/TransitionWarningsBanner.tsx`
- Modify: `web/src/components/workitems/BoardView.tsx` (`moveItem` at lines 41–51, and the `banner` at lines 79–97)
- Modify: `web/src/components/workitems/DetailSidebar.tsx` (props at lines 36 and 68, and the error at line 141)
- Modify: `web/src/pages/WorkItemDetailPage.tsx` (the two `DetailSidebar` usages, around lines 732 and 761)
- Modify: `web/src/hooks/useWorkItems.ts` (`BulkUpdateResult` and `useBulkUpdateWorkItems`, lines 115–143)
- Modify: `web/src/pages/WorkItemListPage.tsx` (`handleBulkResult` at line 483, and the bulk toolbar)
- Modify: `web/src/pages/QueueWorkItemsPage.tsx` (`handleBulkResult` at line 147, and the toolbar at lines 407–432)
- Modify: `web/src/components/workitems/ActivityTimeline.tsx` (`formatEventLabel`, line 41)

**Interfaces:**
- Consumes: `transitionActionWarnings`, `formatTransitionWarning` and `formatTransitionActionEvent` (Task 4), and `updateWorkItem`'s `warnings` (Task 4).
- Produces:
  - `export function TransitionWarningsBanner({ messages, onDismiss }: { messages: string[]; onDismiss: () => void })`. It renders nothing for an empty list. Otherwise it renders a `role="alert"` box with the classes `mb-3 flex items-start justify-between gap-2 rounded-md border border-amber-200 dark:border-amber-800 bg-amber-50 dark:bg-amber-900/30 px-3 py-2 text-sm text-amber-800 dark:text-amber-200`, one `<p>` per message, and the same close button as the BoardView banner (`X`, `aria-label={t('common.close')}`).
  - `BulkUpdateResult.warnings: { itemNumber: number; displayId?: string; warning: WorkItemWarning }[]`
  - `DetailSidebar` gains the props `transitionMessages?: string[]` and `onDismissTransitionMessages?: () => void`.

- [ ] **Step 1: Banner and board.**
  - In `BoardView`, add `const [transitionMessages, setTransitionMessages] = useState<string[]>([])`.
  - In `moveItem`, call `setTransitionMessages([])` before the mutate. Pass `{ onSuccess: (data) => setTransitionMessages(transitionActionWarnings(data.warnings).map((w) => formatTransitionWarning(w, t))) }` as the mutate's second argument.
  - Render `<TransitionWarningsBanner messages={transitionMessages} onDismiss={() => setTransitionMessages([])} />` inside `banner`, after the error alert.

- [ ] **Step 2: Item page.**
  - In `WorkItemDetailPage`, add the same state. Both `onUpdate` props become `(input) => { setTransitionMessages([]); updateMutation.mutate({ itemNumber, input }, { onSuccess: (data) => setTransitionMessages(…) }) }`, through one shared handler.
  - Pass the messages and their dismiss callback to both `DetailSidebar`s.
  - `DetailSidebar` renders the banner directly above its update-error block (line 141).

- [ ] **Step 3: Bulk.**
  - In `useBulkUpdateWorkItems`, keep `const updated = await updateWorkItem(...)`, and push one `{ itemNumber, displayId, warning }` per `transitionActionWarnings(updated.warnings)`. Initialize `warnings: []`.
  - In each page's `handleBulkResult`, set `bulkWarnings` (`useState<string[]>([])`) to `result.warnings.map(({ itemNumber, displayId, warning }) => formatTransitionWarning(warning, t, displayId ?? <the page's existing display-ID lookup>))`.
  - Keep the existing failure handling. With no failures, the selection still clears even when there are warnings.
  - Render the banner beside `bulkError`. Clear `bulkWarnings` where `bulkError` is cleared (on a new bulk action and on Clear).
  - Leave out the bulk toolbar's visibility condition, so the banner stays visible after the selection clears. Render it just above or below the toolbar, wherever the page keeps it visible with nothing selected.

- [ ] **Step 4: Timeline.** In `formatEventLabel`, first check `const ta = formatTransitionActionEvent(event, t); if (ta) return ta`.

- [ ] **Step 5: Run the lint, typecheck, Vitest and build, and see them pass.**
  Run: `loom job run -d "ADEVT-119 test-web" -- nix develop -c make test-web`
  Expected: PASS. This runs `npm ci`, eslint, Vitest, `tsc -b` and `vite build`.

- [ ] **Step 6: Commit.**
```bash
git add web/src/components/workitems/TransitionWarningsBanner.tsx web/src/components/workitems/BoardView.tsx web/src/components/workitems/DetailSidebar.tsx web/src/pages/WorkItemDetailPage.tsx web/src/hooks/useWorkItems.ts web/src/pages/WorkItemListPage.tsx web/src/pages/QueueWorkItemsPage.tsx web/src/components/workitems/ActivityTimeline.tsx
git commit -m "[ADEVT-119] Show transition action failures in a banner on the board, item page and bulk results"
```

---

### Task 6: E2E spec

**Files:**
- Create: `test/e2e/tests/workitems/transition-actions-trigger.spec.ts`

**Interfaces:**
- Consumes:
  - `api.createWorkflow`, `api.getWorkflow`, `api.setProjectTypeWorkflow`, `api.createTransitionAction`, `api.updateWorkItem` and `api.createWorkItem` (`test/e2e/lib/api.ts`)
  - `setUpAgentItem` and `stubSessions` (`test/e2e/lib/loom.ts`)
  - `getAdminToken` and the `testUser`/`testProject` fixtures
- Setup per test:
  - Create a system workflow with a unique name, using `getAdminToken()`. Its statuses are `open`/Open/todo, `in_progress`/In Progress/in_progress, `in_review`/In Review/in_progress and `done`/Done/done. Its transitions are `open→in_progress`, `open→done`, `in_progress→in_review` and `in_review→done`. Copy `createExampleWorkflow` and `tid` from `test/e2e/tests/admin/transition-actions-ui.spec.ts` into the spec.
  - Add only that test's actions.
  - Call `api.setProjectTypeWorkflow(request, testUser.token, testProject.key, 'task', wf.id)` **before** `setUpAgentItem`, so the item starts in `open`.
  - Move cards in the UI on `/d/projects/${key}/items?view=board`: the card (`div[draggable]` filtered by title), its `…` button, then the target status's menu button.

- [ ] **Step 1: Write the spec** with these tests:
  1. `a configured move starts the agent with the rendered prompt`
     - action: `open→in_progress` `start_session`, policy `new`, prompt `Plan the work on {{display_id}}.`
     - move to In Progress
     - `stubSessions` holds a session whose `created.title` starts with `[${displayId}]` and whose `created.prompt` contains `Plan the work on ${displayId}.`
     - no alert containing `failed` is visible
     - the item's Activity tab shows `ran action 1 (Start session) on Open → In Progress`
  2. `a failing action shows the banner and the move stands`
     - action: `open→in_progress` `prompt_session`, policy `reuse`, prompt `Review it.`
     - move to In Progress
     - the alert contains `Moved from Open to In Progress, but action 1 of 1 (Prompt session) failed: This item has no active agent session to prompt.`
     - `api.getWorkItem(...).status === 'in_progress'`
     - after a reload, the card is in the In Progress column
  3. `a mover who is not the assignee runs nothing`
     - action: `open→in_progress` `start_session`
     - `api.updateWorkItem(request, testUser.token, key, n, { assignee_id: null })`
     - move to In Progress
     - the alert contains `Assign the item to yourself to run its transition actions.`
     - no stub session's title starts with `[${displayId}]`
  4. `a skipped transition runs only its own actions`
     - actions: `open→in_progress` `start_session` with prompt `Begin {{display_id}}.`, and `open→done` `start_session` with prompt `Wrap up {{display_id}}.`
     - move straight to Done
     - exactly one stub session for `displayId`, whose prompt contains `Wrap up` and not `Begin`
  5. `a bulk status change reports each item's failure` (Review Focus 5)
     - action: `open→in_progress` `prompt_session` `reuse`
     - two items: `setUpAgentItem` once, plus `api.createWorkItem` with the same `repository_ids` and `assignee_id`
     - on the list page, select both rows, then choose In Progress in the bulk status select
     - the alert has two lines, starting `${displayIdA}: Moved from Open to In Progress` and `${displayIdB}: Moved from Open to In Progress`

- [ ] **Step 2: Typecheck the web app** (the Docker web build runs `tsc -b`), then run the spec in a per-spec Docker stack, following `docs/claude/e2e-one-spec-docker.md`:
  ```bash
  loom job run --mem 4 -d "ADEVT-119 e2e spec" -- sh -c 'C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-adevt119"; $C build && $C up -d --wait api web worker mailpit loom-stub assistant-stub github-stub && mkdir -p /tmp/e2e-auth-adevt119 && chmod 777 /tmp/e2e-auth-adevt119 && R="$C run --rm --no-deps -v /tmp/e2e-auth-adevt119:/e2e/.auth playwright" && $R --project=setup && $R --project=chromium-setup --no-deps && $R --project=chromium --no-deps tests/workitems/transition-actions-trigger.spec.ts; s=$?; $C down -v --rmi local --remove-orphans; exit $s'
  ```
  Expected: 5 passed. If a test fails, fix the spec or the code under test with superpowers:systematic-debugging, and never loosen an assertion to make it pass.

- [ ] **Step 3: Commit.**
```bash
git add test/e2e/tests/workitems/transition-actions-trigger.spec.ts
git commit -m "[ADEVT-119] E2E: transition actions run on a person's move and report failures"
```

---

### Final gate (after all tasks)

- [ ] `loom job run -d "ADEVT-119 make test" -- nix develop -c make test`. Expected: test-api, test-mcp, test-web, lint-docs and lint-ci all pass.
- [ ] `loom job submit --mem 4 --lock weaver-e2e -d "ADEVT-119 full e2e" -- nix develop -c make test-e2e`. Expected: the full suite passes.
