---
status: approved
item: ADEVT-120
parent: ADEVT-116
depends_on: ADEVT-117 (transition action model, on main)
feeds: ADEVT-119 (trigger engine, caller), ADEVT-122 (output collection, reads the dispatch)
---

# Transition session lifecycle

## 1. Intent

ADEVT-116 lets an admin attach agentic actions to workflow transitions. When a person moves a work
item across such a transition, the trigger engine (ADEVT-119) runs each action in turn. This work is
the layer it calls for one action: given the action's type and session policy and its rendered
prompt, start the item's agent session, prompt the active one, or close it. It reports what happened
so ADEVT-122 can find the agent's reply later and post it as a comment.

Every failure comes back as a keyed error, which 119 turns into a `transition_action_failed`
warning. Nothing calls this layer until 119 lands.

## 2. Goals, non-goals, anti-goals

**Goals**
- One entry point, called once for each action after the status change is committed. It applies
  the policy table in section 5 and returns a `SessionDispatch`.
- A triggered start uses the transition's rendered prompt as the agent's task, inside the usual
  framing (item, repository, how to work). It never moves the item's status.
- A backward move (In Review → In Progress) with `reuse_or_new` prompts the existing session.
- An `end_session` uses the existing close (wrap-up, pause, archive, kill). With a final prompt, the
  worker sends that prompt as its own turn once the agent is idle, waits for that turn to end, and
  then runs the usual wrap-up as a separate turn.
- `reuse_or_new` recovers once from a lost start race and once from a session loom no longer has.
- The `new` policy's help text says what it does.

**Non-goals**
- Calling this layer from `WorkItemService.Update`, deciding which actions run, the assignee check
  and the per-action timeout (ADEVT-119).
- Rendering the prompt from `context_fields` (ADEVT-121).
- The run table, output collection, posting comments and notifications (ADEVT-122).
- Closing sessions left running when an item reaches Done or Cancelled without an `end` action.
  They are left alone; configuring an `end` action is the admin's job.
- Any HTTP endpoint or UI change apart from the `new` help text. The Start dialog and its handler
  are unchanged.

**Anti-goals**
- Two active sessions on one item, whatever the timing of two moves.
- A triggered start that moves the item's status.
- A final prompt merged with the wrap-up into one turn, which would mix the transition's output
  with the rulings and minors bookkeeping.
- Hard-killing a session, losing its chats and wrap-up.
- `EndForItem` for `end`. It revokes the key but leaves the loom session running.

## 3. Constraints

- **Time.** 119 gives each action about 10 s, through a context derived from the request. `Apply`
  makes at most two loom calls on its main path (a `Session` read and a `Send`, or one `Create`),
  plus one fallback (section 6). It never waits for the agent. The close only records the request.
- **What loom does.** Read from loom's source (`/home/aidanb/Source/Personal/loom`, `internal/web/api.go`,
  `core/mod.go`, `core/requests.go`, `session/instance.go`):
  - `POST /sessions` answers at once with the session `Loading`. The first prompt is delivered
    after the agent starts.
  - `POST /sessions/{id}/send` behaves by status:
    - **Refused (409):** while `Loading`, before the agent has started, and while `Paused`
      (probably also `Recoverable`).
    - **Queued behind the current turn or open dialog:** while `Running` or `Prompting`.
    - **Merged:** messages that wait through the same turn are answered together, as one turn.
  - When a turn ends, the status passes through `Ready`, and every status change updates `since`.
  - `since` is RFC 3339 with whole seconds, and blank after a loom restart until the next change.
  - A create prompt and a sent message are each capped at 64 KiB (`maxPromptBytes`,
    `maxReplyBytes`).
- **Repo rules (`api/CLAUDE.md`, root `CLAUDE.md`).**
  - Keyed errors go through `model.NewKeyedError`, with the key in `web/src/i18n/en.json` and all
    eight other locale files.
  - Wrap every returned error.
  - Log through `log.Ctx(ctx)`.
  - Store times in UTC.
  - Use in-package fakes for tests, and keep each package at 80%+ coverage.
  - Add migrations with `make migrate-new`.
- **Interfaces stay consumer-side.** 119 declares the interface it needs. This work adds a method to
  `AgentSessionService` and no interface of its own.

## 4. Approaches

**How the final prompt of an `end_session` reaches the agent** (the owner picked the first):
1. **The worker sends it.** `Apply` stores the prompt on the close request. The close's
   `wrapping_up` step sends it once loom reports `Ready`, waits for that turn to end, then sends the
   usual wrap-up. Turn boundaries are clean, because the agent is idle at each send. The cost is
   that `Apply` returns no `sent_at` for it: the worker records it on the session row, and 122
   reads it there. The wrap-up's window and its "waiting on a person" rule also apply to the final
   prompt.
2. **`Apply` sends it now and the close waits for its turn.** This gives 122 the same contract as
   a prompt. But a prompt sent to a busy agent queues, so the close may mistake the `Ready` between
   turns for its end. It would then send the wrap-up early, and the two could merge into one turn.
3. **One message with the final prompt and the wrap-up together.** This is the simplest, but the
   reply mixes both, so a posted comment would be muddled.

**`new` when the item already has an active session** (the owner picked the first):
1. **Refuse** with `transition_action_session_active`, and change the help text and the
   `SessionPolicyNew` comment to say so. This is simple and loses nothing.
2. **Close, and queue the start** for the `loom.close` worker to run after the kill. This matches
   today's help text, but the start is deferred: the assignee is checked minutes later, there's no
   `sent_at` at dispatch, and a failure is reported only asynchronously.
3. **Hard-kill and start in the same request.** This loses the old session's chats, and loom's kill
   can take longer than the action's budget.

**Where the code lives** (my call): a method on `AgentSessionService` in a new file,
`api/internal/service/agent_session_transition.go`. A separate `TransitionSessionLifecycle` type
would need `active`, `relayError`, `endGone`, `applyState` and the repositories, which are all
private to that service. Wrapping them would add an interface layer with nothing gained.

## 5. The entry point and the policy table

```go
// in api/internal/service/agent_session_transition.go
func (s *AgentSessionService) ApplyTransitionAction(ctx context.Context, info *model.AuthInfo,
	projectKey string, itemNumber int, action model.TransitionAction, prompt string) (*SessionDispatch, error)
```

- `info` is the mover. 119 has already checked they are the assignee.
- `projectKey` and `itemNumber` are what `WorkItemService.Update` holds. Resolving through
  `itemFor` with `agentWriteRoles` keeps the usual access check.
- `prompt` is 121's rendered text. It may be blank only for `end_session`. A blank prompt on a start
  or prompt action is refused with `transition_action_prompt_required`, the key 117 already uses.
- Prompts (all three kinds) are capped at `agentMaxTransitionPrompt` = 48 KiB, after trimming. This
  is checked before any write or loom call. Over the cap is `agent_transition_prompt_too_long`
  `{max}`. 48 KiB leaves 16 KiB of loom's 64 KiB for the start framing, and the description is cut
  to fit, as it is today.
- With the integration off, the result is `loom_not_configured`.

```go
type SessionDispatch struct {
	RowID        uuid.UUID  // the loom_sessions row; uuid.Nil for a noop on an item with no session
	Outcome      string     // DispatchStarted, DispatchPrompted, DispatchCloseRequested, DispatchNoop
	SentAt       *time.Time // started: just before loom's create; prompted: just before the send; else nil
	SinceBefore  string     // prompted: loom's `since` read just before the send; else ""
	StatusBefore string     // prompted: loom's status read just before the send; else ""
	FinalPrompt  bool       // close_requested: the close carries a final prompt the worker will send
}
```

Outcome strings: `started`, `prompted`, `close_requested`, `noop`.

**The session's state.** "Active" means `LatestForItem` returned a row with `ended_at` null. Within
that:
- **Closing:** `row.Closing()`.
- **Starting:** no `loom_session_id` yet, or loom reports `Loading`.
- **Paused:** loom reports `Paused` or `Recoverable`.

Loom is read only on the prompt path. That read gives the state and `since_before` together.

| Action + policy | No active session | Active (`Ready`, `Running`, `Prompting`) | Closing | Starting | Paused in loom |
|---|---|---|---|---|---|
| `start_session` + `reuse_or_new` | start | prompt | `agent_session_closing` | `agent_session_starting` | `agent_session_paused` |
| `start_session` + `new` | start | `transition_action_session_active` | `agent_session_closing` | `transition_action_session_active` | `transition_action_session_active` |
| `prompt_session` + `reuse` | `transition_action_no_session` | prompt | `agent_session_closing` | `agent_session_starting` | `agent_session_paused` |
| `prompt_session` + `reuse_or_new` | start | prompt | `agent_session_closing` | `agent_session_starting` | `agent_session_paused` |
| `end_session` + `end` | noop | close requested | noop | `agent_session_starting` | close requested |

Notes on the table:
- **`new` makes no loom call.** Any active row blocks it. The closing case keeps its own key because
  the advice differs: wait, rather than close it first.
- **`end` makes no loom call either.** Like `Close`, it only records the request. A session loom
  reports as `Loading` or `Paused` is closed normally, and the close machine already handles both.
  For a paused session that means no final prompt and no wrap-up. A row with no
  `loom_session_id` is still being created by another request. It returns `agent_session_starting`
  rather than a silent noop, so a session never outlives a move to Done unnoticed (my call; the
  acceptance criteria name only "none" and "closing" as noops).
- **A pair of rules 117 forbids** (for example `end_session` with `reuse`) returns
  `transition_action_policy_mismatch`, defensively.

**Prompting** (one path for every "prompt" cell):
1. `loom.Session` reads the status and `since`, and stores it with `applyState`.
   - A 404 ends the row through `endGone` and counts as gone (section 6).
   - Any other error goes through `loomError`.
2. The status decides:
   - `Loading` gives `agent_session_starting`.
   - `Paused` or `Recoverable` gives `agent_session_paused`.
   - Anything else is sent, including `Running` and `Prompting`, where loom queues the message.
3. `sent_at` is set from `s.now()`, then `loom.Send` sends `{"text": prompt}`.
   - A 404 goes through `relayError`, which ends the row, and counts as gone.
   - A 409 is `loom_rejected` with loom's message (a status change between the read and the send).
   - Anything else goes through `loomError`.
4. The result is `prompted`, with `SentAt`, `SinceBefore` and `StatusBefore`.

**Starting** (every "start" cell):
1. `sent_at` is set from `s.now()`.
2. `Start` is called with `StartAgentInput{TransitionPrompt: prompt, SkipStartProgress: true}`.
3. The result is `started`, with the new row's ID and `SentAt`.
4. Start's own errors pass through unchanged. These include `agent_not_assignee`, the repository
   errors (`agent_multiple_repos`, `agent_repo_not_linked`, `agent_repo_no_workspace`), the agent
   user errors and the loom errors.
5. For `new` only, a lost race (`agent_session_active`) is returned as
   `transition_action_session_active`.

**Ending** (the "close requested" cells):
1. `RequestClose(row, mover, now, prompt or nil)`.
2. The result is `close_requested`, with `FinalPrompt` set when a prompt is stored.
3. If the request finds the row already ended (`ErrNotFound`), the result is `noop`.

## 6. Races and recovery

Each `Apply` makes at most one start attempt and at most one fallback step:
- **A `reuse_or_new` start loses the race.** `Start` returns `agent_session_active` because another
  request created the row first. Re-read `LatestForItem` and run the prompt path on that row once.
  That usually returns `agent_session_starting`, because the winner has no loom ID yet or loom
  reports `Loading`.
- **A `reuse_or_new` prompt finds the session gone.** `Session` or `Send` returned 404, and the row
  has been ended. Start once. If that start loses a race, return its error unchanged; there is no
  second fallback.
- **A `reuse` prompt finds the session gone.** Return `agent_session_gone`.
- **Two quick moves.** The `loom_sessions_active` unique index still allows only one active row.
  Neither fallback can loop.

**A start cut short by 119's deadline.** `Start` runs on 119's context of about 10 s. If that
context ends between the row insert and `SetLoomSessionID`, `Start`'s cleanup (`discard`, the
orphan `Kill`, the key revoke) runs on a dead context and fails, leaving the row active with no
loom ID.
- **Fix (my call):** this work runs `Start`'s cleanup calls on
  `context.WithoutCancel(ctx)` with their own 5 s timeout, so a cut-short start undoes itself. The
  Start dialog benefits too, since a client disconnect cancels its context the same way. Nothing
  else about Start changes.
- **Backstop:** if the cleanup itself fails, `Sync` (the `loom.sync` task) already ends a row that
  has waited `agentStaleStart` (5 minutes) for loom's ID and revokes its key. Until then, the item's
  actions return `agent_session_starting`.

A start followed quickly by a prompt usually fails. For example, a transition whose actions are
`start_session` then `prompt_session`, or Backlog → Open → In Progress within a few seconds. The
second action finds loom still `Loading` and fails with `agent_session_starting`. This is the agreed
behaviour; the message tells the user to try again.

## 7. Starting with a transition prompt

`StartAgentInput` gains two fields:

```go
TransitionPrompt  string // a triggered start's rendered prompt: the agent's task
SkipStartProgress bool   // don't move the item to in progress once loom has the session
```

- `TransitionPrompt` is trimmed and capped at `agentMaxTransitionPrompt`
  (`agent_transition_prompt_too_long`). This is separate from the 8 KiB `Instructions` cap.
- `agentPromptData` gains `TransitionPrompt`. `agent_prompt.tmpl` renders it as a `## Task` section
  after "How to work" and before "Extra instructions", and only when it is set. The rest of the
  framing stays: the header, the description, and "How to work" with its comment and commit rules.
  Removing duplication with 121's context fields is 121's job.
- `renderAgentPrompt` still cuts only the description, so a 48 KiB task plus the framing always fits.
- With `SkipStartProgress` set, `Start` never calls `StartProgress`. The assignee check stays.

## 8. Ending with a final prompt

**Migration** `000075_loom_session_close_prompt`, with a matching down:
```sql
ALTER TABLE loom_sessions
    ADD COLUMN close_prompt          TEXT,
    ADD COLUMN close_prompt_sent_at  TIMESTAMPTZ,
    ADD COLUMN close_prompt_since    TEXT;
```
`model.LoomSession` gains `ClosePrompt`, `ClosePromptSentAt` and `ClosePromptSince`, and
`loomSessionColumns` and `scanLoomSession` read them. No response DTO exposes them.

**Repository**
- `RequestClose(ctx, id, by, at, prompt *string)` always sets `close_prompt` to the prompt, so a nil
  prompt stores NULL.
  - A non-nil prompt also clears `close_prompt_sent_at` and `close_prompt_since`. A new transition's
    final prompt is always sent, even on a row where an earlier failed close sent one.
  - A nil prompt (a person's Close, or its retry of a failed close) means "no final prompt".
    `close_prompt` becomes NULL, so a stored prompt, sent or not, is never sent by a person's retry.
    The sent fields are kept, so what 122 reads stays.
  - `close_wrap_up_sent_at` and `close_wrap_up_since` stay untouched, as today
    (`TestRequestClose_ResetsSkipWrapUpKeepsSent`).
  - `Close` (the person's button) passes nil.
- `SetClosePromptSent(ctx, id, sentAt, since, at)` records the send. It has the same guard as every
  close writer (`ended_at IS NULL AND close_requested_at IS NOT NULL`), and joins the list in
  `TestCloseWriters_GuardEndedAndRequested`.

**The `wrapping_up` step**, when the row has a `close_prompt`: the step runs a final-prompt phase,
then the wrap-up phase. The wrap-up phase is today's logic.

**The step's time budget (my call).** Today the whole step ends `agentWrapUpTimeout` (10 minutes)
after `close_requested_at`. With a final prompt stored, the budget is doubled to
`2 × agentWrapUpTimeout`, through one helper used by every timeout test in the step:
- The final prompt must be sent within the first `agentWrapUpTimeout - agentWrapUpMinWindow`.
- The wrap-up's "too late to wrap up" test is measured against the doubled budget.
- So a final prompt that takes up to about 8 minutes, including any wait for the agent to be idle,
  still leaves the wrap-up a full window.
- The close stays bounded (20 minutes at most) and needs no extra column.
- A final prompt whose turn runs into the end of the budget ends the step ("timed out"), and the
  wrap-up is dropped.

1. **Shared exits first, as today:**
   - With the skip-wrap-up flag set, the whole step ends and the close moves to `pausing`. Skipping
     the wrap-up skips the final prompt too.
   - Past the step's budget, the step ends ("timed out").
2. **The final-prompt phase** applies while the wrap-up has not been sent by this close (no
   `close_wrap_up_sent_at` at or after `close_requested_at`).
   - **Not sent yet:**
     - **`Ready`:** send `{"text": close_prompt}`, unless the first-window limit above has passed,
       in which case the step ends. Record `SetClosePromptSent(sent_at, since read this run)`, then
       wait. The send needs no milestone or work item, so it goes out even when the wrap-up is not
       configured.
     - **`Running` or `Loading`:** wait.
     - **`Prompting`:** the step ends ("waiting on a person"). This drops the final prompt and the
       wrap-up both.
     - **Anything else** (`Paused`, `Recoverable`, unknown): the step ends.
     - **Loom refuses the send** (409): wait, as `sendWrapUp` does.
   - **Sent, and `wrapUpFinished(st, close_prompt_sent_at, close_prompt_since)`:** go on to the
     wrap-up phase in the same run. The agent is `Ready`, so the wrap-up goes out at once.
   - **Sent, and loom reports the session at rest:** the step ends.
   - **Sent, otherwise:** wait. Never test for the end of the turn in the run that sent it, as today.
3. **The wrap-up phase** is today's logic, timed against the step's budget above.
   - Its "sent by an earlier close" rule still holds: the wrap-up is sent at most once per session.
   - A transition's final prompt on a row whose earlier failed close already wrapped up is therefore
     sent, and then the step ends without a second wrap-up. This is intended.

**The hand-off to 122**
- The final prompt's turn is identified by `close_prompt_sent_at` and `close_prompt_since` on the
  row. Both are written by the worker once the prompt is sent.
- The agent was `Ready` when the prompt went out, so the next `Ready` with a newer `since` ends that
  turn. The ambiguity of a busy agent (section 9) does not arise here.
- The session lives at least until the wrap-up turn after it ends, or its window runs out. After
  that, one `loom.close` run can pause, copy, archive and kill it.
- 122 should therefore collect promptly. Its fallback is the archived transcript in object storage
  (`loom-archives/<row id>/conversations/<id>.json`).
- This work adds no hold on the close for 122. If 122 needs one, it adds it.

## 9. What 122 gets from a dispatch

- **`started`:** `RowID`, and `SentAt` taken just before the create.
  - Loom goes `Loading` → `Running` → `Ready` (the agent's start) → `Running` (the first prompt) →
    `Ready`.
  - So 122 must not take the first `Ready` after `SentAt` as the reply's end.
- **`prompted`:** `RowID`, `SentAt`, `SinceBefore` and `StatusBefore`.
  - With `StatusBefore == "Ready"`, the first `Ready` whose `since` is newer than `SentAt` and
    differs from `SinceBefore` ends the reply's turn, as `wrapUpFinished` checks today.
  - With `Running` or `Prompting`, the prompt was queued. The first such `Ready` may end the earlier
    turn instead, and two queued prompts may be answered as one turn.
- **`close_requested` with `FinalPrompt`:** read the row's `close_prompt_sent_at` and
  `close_prompt_since` once they are set (section 8).
  - **When the prompt was dropped:** the worker can drop it (skip-wrap-up, a paused session,
    `Prompting`, the budget running out, or loom losing the session). 122 recognises this when the
    row has moved past `wrapping_up`, or ended, with `close_prompt_sent_at` still NULL.
  - The worker logs the reason. No column records it (my call). 122 can add one if it wants to tell
    the mover why.
- **`noop`, and `close_requested` without `FinalPrompt`:** no reply to collect.

## 10. Errors and copy

New keys, each in `en.json` and the eight other locale files:

| Key | Sentinel | English |
|---|---|---|
| `agent_session_starting` | `ErrConflict` | This agent session is still starting. Try again in a moment. |
| `agent_session_paused` | `ErrConflict` | This agent session is paused in loom. Resume it first. |
| `agent_transition_prompt_too_long` | `ErrValidation` | The transition prompt is too long (at most {{max}} bytes). |
| `transition_action_no_session` | `ErrConflict` | This item has no active agent session to prompt. |
| `transition_action_session_active` | `ErrConflict` | This item already has an active agent session. Close it before starting a new one. |

- `admin.workflowActions.policyHelp.new` becomes "Starts a fresh session. The action fails if the
  item already has one; close it first." This changes in every locale.
- The comment on `model.SessionPolicyNew` changes to match.

## 11. Tests

All tests are in-package, with the existing fakes in `agent_session_test.go` (`asEnv`,
`asFakeLoom`, `asFakeSessions`).
- **The policy table:** a test for each cell in section 5. Each checks the outcome or error key,
  which loom calls were made, and the row's state afterwards.
- **A triggered start:**
  - The create prompt holds the `## Task` section and the framing.
  - `StartProgress` is not called.
  - `SentAt` is set.
  - An over-cap prompt is refused before any write.
- **The two recovery paths, and both "no second fallback" endings:**
  - A start that loses the race, by seeding a winner row from the fake's `Create`.
  - A prompt that finds `Session` returning `ErrNotFound`.
  - A prompt that finds `Send` returning `ErrNotFound`.
- **The close machine with a final prompt:**
  - It is sent only at `Ready`.
  - The wrap-up waits for the final prompt's turn to finish, then goes out in the same run.
  - `Prompting` ends the step.
  - The final prompt is not sent once its first window has passed.
  - The doubled budget lets the wrap-up go out after a slow final prompt, and ends the step at
    its end.
  - A person's retry (nil prompt) never sends a stored prompt, whether or not it was sent.
  - A new prompt on a row with an old send is sent.
  - A row whose earlier close sent the wrap-up gets the final prompt and no second wrap-up.
- **A cut-short start:** with the context cancelled after loom's create, the orphan is killed and
  the row deleted through the detached cleanup context.
  - A close with no prompt behaves exactly as today: the existing wrap-up tests pass unchanged.
- **Repository SQL text tests,** as the file already does:
  - `RequestClose` writes `close_prompt` and conditionally clears its sent fields.
  - The wrap-up's sent fields stay untouched.
  - `SetClosePromptSent` is guarded.
- **Prompt rendering:** the `## Task` section, and the description still cut to fit.
- **i18n completeness,** for the new keys and the changed copy.

There is no HTTP entry point in this work, so the handler-level test of a move that triggers an
action belongs to 119.

## 12. Docs

- **`docs/ARCHITECTURE.md`, loom section:**
  - A bullet for `ApplyTransitionAction` and its outcomes.
  - The final-prompt phase of `wrapping_up`.
  - The three new columns.
- **ADEVT-122:** a comment pointing at section 9's hand-off.

## 13. Left to the builder

- The migration number: 000075 is free today. Renumber it at merge if another branch, such as
  122's run table, claims it first.
- The names of private helpers, and how the final-prompt phase is folded into `closeWrappingUp`.
- The exact English wording of log lines.
- The translations of the new keys.
