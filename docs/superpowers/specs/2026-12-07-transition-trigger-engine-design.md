---
status: approved
item: ADEVT-119
parent: ADEVT-116
depends_on: ADEVT-117 (ActionsFor), ADEVT-120 (ApplyTransitionAction), ADEVT-121 (RenderTransitionPrompt), ADEVT-122 (RecordRun); all on main
---

# Transition trigger engine

## 1. Intent

ADEVT-116 lets an admin attach agentic actions to a workflow transition: start the item's agent
session, prompt it, or end it. ADEVT-117 stores the actions, 120 applies one to the item's session,
121 renders an action's prompt, and 122 posts the agent's reply as a comment. Nothing runs the
actions yet. This work is the engine that does: when a **person** moves a work item across a
transition with actions, the actions run at once, in order, with no confirmation, and any failure
reaches the mover on the same request, naming the transition and the action.

The status change is the person's decision and always stands. An action failing never undoes it.

## 2. Goals, non-goals, anti-goals

**Goals**
- A person's status change from a signed-in web session, through
  `PATCH /projects/{key}/items/{n}`, runs the enabled actions of
  the exact `from → to` transition in position order, inside the request, after the item is saved.
- Each action is rendered (121), dispatched (120), and handed to the run recorder (122).
- The first failure stops the run. It comes back as a `transition_action_failed` warning in the
  PATCH response and is shown in an amber, dismissible banner on the board, the item page and the
  bulk-change result on the list and queue pages.
- Every action run, succeeded or failed, is an item event shown in the Activity timeline.
- A bulk status change triggers each item's actions and reports each item's failure.

**Non-goals**
- A toast system. The owner chose the banner now and a real toast later (a follow-up item).
- Triggering from API keys. A move made through MCP or a script, even with a person's own key,
  runs no actions. The owner chose this, so an assistant acting with someone's key cannot start
  agents, and MCP's 30 s client timeout never meets a 60 s start.
- Changing 120's session behaviour, 121's rendering or 122's collection.
- Fixing 117's rune cap versus 120's byte cap. 119 reports `agent_transition_prompt_too_long` or
  `transition_action_prompt_too_large` clearly, and the fix belongs to 121.

**Anti-goals** (failures even if it technically works)
- A move that does not stick because an action failed, or that comes back as a 4xx or 5xx because
  of one.
- Actions firing for a move nobody made by hand: an Agent-tab start's `StartProgress`, the agent
  bot, any API key (a script, an assistant using a person's key through MCP, a system key), or a
  type change's status reset.
- An unconfigured transition doing any more than it does today, beyond one read-only lookup.
- A request that outlives the server's 120 s write timeout, or nginx's 120 s proxy timeout, so the
  browser sees a 504 for a move that succeeded.
- Actions firing twice for one move. (Two PATCHes racing to the same status are two moves to the
  server, because `WorkItemRepository.Update` has no status precondition. Each runs the
  transition's actions. A `start_session` is caught by 120's `agent_session_active` guard, while a
  `prompt_session` prompts twice. The board sends one request per drop and nothing retries, so
  this design accepts the race rather than adding a conditional update to the repository. That is
  my call.)

## 3. Constraints

- **Hook point.** `WorkItemService.UpdateWithWarnings` (`api/internal/service/workitem.go`), after
  `s.items.Update` succeeds. `s.items.Update` is a single statement with no wrapping transaction,
  so "after it returns" is "after commit". The engine must never run before it.
- **Request time.** `http.Server.WriteTimeout` is 120 s (`api/cmd/server/main.go`), and nginx's
  `proxy_read_timeout` is 120 s (`docker/nginx.conf`). loom's `Create` has its own 60 s HTTP
  timeout (`loom.CreateTimeout`). Other loom calls have 15 s (`loom.DefaultTimeout`).
- **Orphans (120).** If an action's deadline hits after loom's `Create` returns, 120 undoes the
  start. If it hits while `Create` is in flight, loom can be left with an orphan session. The
  per-action deadline must therefore normally outlast `Create`'s own 60 s timeout.
- **Layering.** Rules live in `service`. Interfaces are declared by the consumer. Dependencies are
  injected through constructors or the existing `Set…` setters.
- **Errors and i18n.** Reasons are error keys translated as `errors.<key>` in all 10 locales
  (`web/src/i18n/*.json`, checked by `i18n.test.ts`). 120's keys already have translations.
- **Who is a person.** A signed-in web session authenticates with a JWT (`info.KeyType == ""`).
  User API keys (`KeyType` `user`) carry their user's ID and email, and system keys (`system`)
  carry the ID of the admin who created them (`AuthService.ValidateSystemAPIKey`). The assignee
  check alone therefore does not tell a key from a person. The agent bot calls with a user API key
  for the user whose email is `LOOM_AGENT_USER`. The MCP server's HTTP client gives up after 30 s
  (`mcp/client.go`).
- **No toasts for success** (`web/CLAUDE.md`). This design adds no toast of any kind.

## 4. Approaches

How the engine learns that a person made the move. All three options use the same engine service.

| | Approach | Trade-off |
|---|---|---|
| **A (chosen)** | An opt-in field, `UpdateWorkItemInput.RunTransitionActions`, set only by the PATCH handler. The engine runs inside `UpdateWithWarnings` after the save. | It's explicit and visible in the signature. Every other caller of `Update` (`StartProgress`, the portal, devseed, future code) never triggers unless it opts in. It costs one field. |
| B | A context flag set by the PATCH handler, with the same hook point. | It's invisible in signatures, and it carries into nested calls, so a later in-request move could fire actions twice. |
| C | The handler runs the engine after `UpdateWithWarnings` returns. | The service would have to return the transition it made, and the business rules would live in a handler, which breaks the layering rule. |

The owner picked A. For the failure display, the owner picked an amber inline banner in the style
of the board's existing update-error banner over a new toast system. A toast is wanted later. For
who counts as a person, the owner picked signed-in web sessions only, not any user API key.

## 5. Design

### 5.1 Trigger conditions (WorkItemService)

`UpdateWorkItemInput` gains `RunTransitionActions bool`. The struct has no JSON tags and the
handler builds it by hand, so no client can set it. `WorkItemHandler.Update` sets it to `true`. No
other caller sets it.

In the status block of `UpdateWithWarnings`, record the workflow ID the transition was validated
against (`statusWorkflowID`, set only when `resolveWorkflowID` succeeds). After the save and the
existing publishes, and before the re-fetch, call the engine when all of these hold:

- `input.RunTransitionActions`
- `statusNew != ""`. The type-change reset never sets `statusNew`, because it nils `input.Status`.
- `!typeChanged`. A status sent together with a type change crosses workflows and is not a
  transition. Validation is skipped for it today.
- `statusWorkflowID` was resolved.
- a trigger is wired (`s.trigger != nil`).

The engine's warnings are appended after the `blocked_item_started` warning. The re-fetch comes
after the engine, so the returned item reflects anything the actions did. `WorkItemService` gets
`SetTransitionTrigger(t TransitionTrigger)`. `TransitionTrigger` is a one-method interface declared
in `workitem.go`:

```go
type TransitionTrigger interface {
    Run(ctx context.Context, info *model.AuthInfo, move TransitionMove) []model.WorkItemWarning
}

// TransitionMove is a committed status change a person made.
type TransitionMove struct {
    Project    *model.Project
    Item       *model.WorkItem // as saved
    WorkflowID uuid.UUID
    From, To   string // status names
}
```

### 5.2 The engine (`api/internal/service/transition_trigger.go`)

`TransitionTriggerService`, built from `TransitionTriggerDeps`. The consumer declares each
interface. The concrete types are in parentheses.

| Dep | Method used | Concrete |
|---|---|---|
| `Actions` | `ActionsFor(ctx, workflowID, from, to)` | `*TransitionActionService` |
| `Renderer` | `RenderTransitionPrompt(ctx, info, item, action, from, to)` | `*TransitionPromptService` |
| `Sessions` | `ApplyTransitionAction(ctx, info, key, n, action, prompt)` | `*AgentSessionService` |
| `Recorder` | `RecordRun(ctx, TransitionRunInput)` | `*TransitionOutputService` |
| `Events` | `Create(ctx, *model.WorkItemEvent)` | `WorkItemEventRepository` |
| `Statuses` | `ListStatuses(ctx, workflowID)` | `WorkflowRepository` |
| `AgentUserEmail` | | `LOOM_AGENT_USER`, `""` when loom is off |
| `ActionTimeout` | | 0 means the 70 s default |
| `Now` | | defaults to `time.Now` |

**Detached from the request (my call).** `Run` works on `context.WithoutCancel(ctx)`, which keeps
the request's values, such as its logger, and drops its cancellation. Every deadline below is the
engine's own. A browser that closes the tab or navigates away after the save therefore doesn't
abandon a half-run action, a run 122 never records, or a missing event. The move stands, so its
actions finish. The 100 s budget still bounds the work. Tests cover it: a canceled request context
does not stop a dispatch.

`Run` returns at most one warning per move. In order:

1. **Excluded movers return nil with no queries.** Only a signed-in web session (a JWT, so
   `info.KeyType == ""`) is a person moving the item, which is the owner's decision. Excluded are
   a nil `info`, any API key (`info.KeyType != ""`, which covers user keys used by scripts or MCP
   as well as system keys), and, as a backstop, the agent bot (`AgentUserEmail != ""` and
   `strings.EqualFold(info.Email, AgentUserEmail)`).
2. **Lookup.** `ActionsFor`. On error, log it and return a warning with reason
   `transition_action_lookup_failed` and no action params. With no actions, return nil. This read
   is the only extra query an unconfigured transition makes.
3. **Assignee.** If `move.Item.AssigneeID` is nil or not `info.UserID`, the first action fails with
   `transition_action_not_assignee`: one failed event and one warning, and nothing runs. The saved
   item is used, so a PATCH that assigns to self and moves in one request passes.
4. **For each action, in order:**
   1. **Deadline.** The action's context is
      `context.WithTimeout(ctx, min(ActionTimeout, budget remaining))`. The budget is 100 s from
      the start of `Run` (the `transitionTriggerBudget` constant). If none is left, the action fails
      with `transition_action_timeout` without being called.
      **Start floor (my call).** An action that can start a session (any `start_session`, or a
      `prompt_session` with `reuse_or_new`) is called only when at least
      `transitionTriggerStartFloor` (65 s, which is loom's 60 s `CreateTimeout` plus a margin) of
      budget remains. Otherwise it fails with `transition_action_timeout` without being called.
      This keeps the deadline from firing while loom's `Create` is in flight, which is 120's orphan
      case. It only matters on a transition whose earlier actions used more than 35 s. Other
      actions (`reuse` prompts, `end_session`) make only short loom calls (15 s timeout each) and
      take whatever budget remains.
   2. **Render** with the action's context. An error fails the action.
   3. **Dispatch.** `ApplyTransitionAction(actionCtx, info, project.Key, item.ItemNumber, action,
      prompt)`. An error fails the action.
   4. **On success:** call `RecordRun` with the **request** context, not the action's, which may be
      nearly spent. Pass `Action`, `WorkItemID`, `WorkflowID`, `Dispatch`, `FromStatus`, `ToStatus`
      and `TriggeredBy: info.UserID`. `RecordRun` filters by flag and outcome itself. A recorder
      error is logged and never fails the action (122's contract). Then record a
      `transition_action_run` event.
   5. **On failure:** map the error to a reason (5.3), record a `transition_action_failed` event,
      build the warning (5.4) and return. Later actions don't run.

### 5.3 Reasons

| Error | Reason |
|---|---|
| The action's context hit its deadline (`errors.Is(err, context.DeadlineExceeded)`, or `actionCtx.Err() == context.DeadlineExceeded`) | `transition_action_timeout` |
| A keyed error (`model.ErrorKey(err)`): 120's `transition_action_session_active`, `transition_action_no_session`, `agent_session_starting`, `agent_session_paused`, `agent_session_closing`, `agent_transition_prompt_too_long`, `agent_multiple_repos`, `agent_repo_not_linked`, `agent_repo_no_workspace`, `loom_not_configured`, plus any other keyed error such as 121's `transition_action_prompt_too_large`, `agent_not_assignee`, `agent_user_missing` and `agent_session_gone` | that key, with the error's own params |
| Anything else | `transition_action_dispatch_failed`, with the underlying error logged at error level |
| The engine's own checks | `transition_action_not_assignee`, `transition_action_lookup_failed` |

The timeout check comes before the key check: a deadline inside `Start` comes back wrapped and
unkeyed.

### 5.4 The warning

`model.WorkItemWarning` gains two fields, both `omitempty`. The change is additive, and existing
clients read `code` only:

```go
Params       map[string]string `json:"params,omitempty"`
ReasonParams map[string]string `json:"reason_params,omitempty"`
```

There is a new code constant, `WarningTransitionActionFailed = "transition_action_failed"`. Its
`Params`:

- `from` and `to`: the status names.
- `from_name` and `to_name`: the display names, from `Statuses.ListStatuses`, which is called only
  when there is a failure. A lookup error falls back to the names.
- `action_id` and `action_type`.
- `action_number`: the action's 1-based index in the `ActionsFor` result. Stored positions may have
  gaps.
- `action_count`: how many actions the transition has.
- `reason`: the error key from 5.3.

`ReasonParams` carries the keyed error's params, such as `max`. A lookup failure has no `action_*`
params.

### 5.5 Item events

Both events are recorded through `Events.Create` with internal visibility and the mover as actor.
The actor comes from the same logic as `eventActorFromAuthInfo`. The event types are
`transition_action_run` and `transition_action_failed`. Metadata:

- `from`, `to`, `from_name`, `to_name`. The display names are read only when needed, so on a
  success the names may equal the status names. The builder may load the statuses once per run
  when actions exist, which is still a read.
- `action_id`, `action_type`, `action_number`.
- `outcome` (run only): `SessionDispatch.Outcome`.
- `session_id` (run only): `SessionDispatch.RowID`, when not nil.
- `reason` (failed only).

### 5.6 Configuration

`LOOM_TRANSITION_ACTION_TIMEOUT` is a Go duration parsed in `config.LoadLoom` beside
`LOOM_TRANSITION_OUTPUT_TIMEOUT`, with the same validation (it must be positive). The default is
70 s: above loom's 60 s `CreateTimeout`, so loom's client times out first and 120 can undo the
start cleanly. The engine caps it at the 100 s budget. Add the variable to the check at the top of
`LoadLoom` that rejects `LOOM_*` variables set without `LOOM_URL`. Document it in `.env.template` and the
operator docs where `LOOM_TRANSITION_OUTPUT_TIMEOUT` is documented.

### 5.7 Server wiring (`api/cmd/server/main.go`)

After `agentSessionService` is built:

- `transitionPromptService := service.NewTransitionPromptService(...)`, with `Items:
  workItemService`, `Members: projectService`, `Projects: projectRepo`, `TypeWorkflows:` the
  project type workflow repository, `Workflows:` the workflow repository, `Namespaces:
  projectRepo`, and `BaseURL: cfg.BaseURL`. Use whichever existing values satisfy the interfaces.
- `transitionOutputService := service.NewTransitionOutputService(service.TransitionOutputDeps{Runs:
  repository.NewTransitionActionRunRepository(db)})`.
- `workItemService.SetTransitionTrigger(service.NewTransitionTriggerService(...))`, with
  `AgentUserEmail` and `ActionTimeout` from `loomCfg` when it is set.

The engine is wired even when loom is off. `ApplyTransitionAction` then fails with
`loom_not_configured`, which tells the mover why the configured actions did nothing.

### 5.8 Web

- **Types.** `WorkItemWarning` (`web/src/utils/dependencies.ts`) gains optional `params` and
  `reason_params`, and `blockers` becomes optional. `updateWorkItem` (`web/src/api/workitems.ts`)
  returns `WorkItem & { warnings?: WorkItemWarning[] }`.
- **Formatting.** A pure, client-free module, `web/src/utils/transitionWarnings.ts`, with Vitest
  tests:
  - `transitionActionWarnings(warnings)` filters to the `transition_action_failed` code.
  - `formatTransitionWarning(w, t, displayId?)` returns one message such as "Moved from *In
    Progress* to *In Review*, but action 1 of 2 (Prompt session) failed: This work item has no
    active agent session to prompt. The remaining actions didn't run."
  - The action label reuses `admin.workflowActions.types.<type>`, and the reason is
    `t('errors.<reason>', reason_params)`, falling back to `errors.transition_action_dispatch_failed`
    when the key has no translation.
  - The "remaining actions" sentence appears only when `action_number < action_count`.
  - The not-assignee and lookup-failure reasons read naturally in the same template. The lookup
    failure omits the action clause.
  - With a `displayId`, the message is prefixed "KEY-12: " for bulk results.
- **Banner.** `web/src/components/workitems/TransitionWarningsBanner.tsx` is amber
  (`border-amber-200 bg-amber-50 text-amber-800`, plus dark variants), `role="alert"`, lists one
  message per warning, and has a close button (`aria-label={t('common.close')}`). It sits where
  each page shows its update error:
  - **Board** (`BoardView.tsx`): kept in local state, set from the move's `onSuccess` and cleared on
    the next move or on dismiss.
  - **Item page** (`WorkItemDetailPage.tsx`): the same, beside the attributes panel's update error,
    in both the desktop and mobile layouts.
  - **Bulk** (`useBulkUpdateWorkItems`): `BulkUpdateResult` gains `warnings: { itemNumber,
    displayId?, warning }[]`. `WorkItemListPage` and `QueueWorkItemsPage` render them in the banner
    with display IDs, next to the existing bulk error. A bulk move whose items all succeeded but
    produced warnings still clears the selection.
- **Activity timeline** (`ActivityTimeline.tsx`): labels for the two event types, for example "ran
  action 1 (Start session) on Open → In Progress" and "action 1 (Start session) failed on Open → In
  Progress: <reason>". The reason uses the same `errors.<reason>` lookup.
- **i18n**, in all 10 locales:
  - `errors.transition_action_not_assignee`: "Assign the item to yourself to run its transition
    actions."
  - `errors.transition_action_timeout`
  - `errors.transition_action_dispatch_failed`: "The action could not be started."
  - `errors.transition_action_lookup_failed`
  - the banner and message keys
  - the timeline keys

### 5.9 Tests

- **Engine unit tests (`transition_trigger_test.go`)**, with in-package mocks:
  - no actions means no calls past `ActionsFor`
  - excluded movers make no calls at all: nil, a user API key that is the assignee, a system key
    whose creator is the assignee, and the agent bot, including its email in another case
  - not the assignee: one failed event and one warning, and no render or dispatch
  - actions run in order. A failure stops the run: action 2 of 3 fails, and action 3 is never
    rendered or dispatched
  - every 120 key in 5.3 maps to itself, with its params in `ReasonParams`
  - an unkeyed error maps to `transition_action_dispatch_failed`
  - a deadline maps to `transition_action_timeout`: the dispatch mock blocks until the context is
    done, with a tiny `ActionTimeout`
  - an exhausted budget fails without a call, using an injected `Now`
  - a session-starting action with less than the start floor left fails without a call, while a
    `reuse` prompt with the same budget left runs
  - a canceled request context does not cancel a dispatch
  - render errors, keyed and unkeyed
  - `RecordRun` is called once per successful dispatch with the right input, and a recorder error
    is not a warning
  - event metadata for run and failed
  - display names in params, and the fallback when `ListStatuses` fails
- **WorkItemService tests:**
  - the trigger is called with the right move when the flag is set and the status changes
  - it is not called without the flag (the `StartProgress` path), on a type change with a status,
    on the type-change reset, or with no status change
  - trigger warnings are appended to the returned warnings
- **Handler test:** the PATCH sets `RunTransitionActions`, and a warning's `params` and
  `reason_params` reach the JSON response.
- **Config test** for `LOOM_TRANSITION_ACTION_TIMEOUT`: the default, a valid value, and an invalid
  one.
- **Vitest** for `transitionWarnings.ts`.
- **E2E, `test/e2e/tests/workitems/transition-actions-trigger.spec.ts`.** Reuse 118's
  workflow-creation pattern (`transition-actions-ui.spec.ts`) and 120's `setUpAgentItem`
  (`test/e2e/lib/loom.ts`). Map the test project's `task` type to the new system workflow, then
  cover:
  - **Configured move:** on the board, move Open → In Progress, which has a `start_session` action
    with a prompt. The loom stub records a session whose prompt has the rendered text, no banner
    shows, and the Activity tab shows the run event.
  - **Failure:** a `prompt_session` (`reuse`) action on a transition the item takes with no session
    shows the amber banner naming the transition, the action and "no active agent session", and the
    item stays in the new column.
  - **Not the assignee:** unassign the item, then move it. The banner tells the user to assign the
    item to themselves, and the stub records no session.
  - **Skipped transition:** Open → Done runs only Open → Done's actions.
  - **Bulk**, if it fits: a list-page bulk status change shows each item's warning with its display
    ID.

  The `StartProgress` and agent-bot exclusions are covered by unit tests. An Agent-tab start in
  E2E would also show it, and the builder may add that cheaply.

### 5.10 Docs

- `docs/ARCHITECTURE.md`: where the agentic workflow pieces are described, add the engine, its hook
  point, the opt-in flag and the timeouts.
- `api/CLAUDE.md`: a rule, "**Set `UpdateWorkItemInput.RunTransitionActions` only on a path a
  person drives by hand (today only `WorkItemHandler.Update`).** Setting it on an automated path
  runs agentic actions nobody asked for", in the shape the root `CLAUDE.md` requires. Check the
  size budget first.

## 6. Left to the builder

- Exact message wording in English and the translations, within the meaning above.
- Where exactly each banner sits on the item page, as long as it is next to the update error.
- Whether events load the status display names on success (5.5).
- Whether the bulk E2E case fits the spec's run time.
- Names of unexported helpers.
