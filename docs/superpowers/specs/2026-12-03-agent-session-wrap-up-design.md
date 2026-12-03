---
status: implemented
item: ADEVT-93
depends_on: docs/superpowers/specs/2026-12-03-loom-close-session-design.md (the close step machine)
---

# Wrap up an agent session before it closes

## 1. Intent

Brainstorming sessions often end with a summary that holds **"Rulings I made"** and **"Deferred
minors"**. Once the session closes, those sit only in the archived chat, where nobody reads them.
This feature has Weaver ask the agent, as the first step of Close, to record them where they get
used: the rulings as a comment on the session's work item, and each deferred minor as its own work
item in the project's **Minors** milestone, related back to the session's item.

## 2. Goals, non-goals, anti-goals

**Goals**
- Closing a session first sends the agent one wrap-up message, then waits until the agent has
  finished the turn that message started, then goes on to pause, copy, archive and kill as today.
- The project's Minors milestone exists before the message is sent (Weaver finds it by name or
  creates it), and the message gives the agent its ID.
- An agent with neither section posts nothing.
- The wait is bounded (a timeout) and the user can skip it from the Agent tab, the way *Copy now*
  skips the wait for jobs.
- A retried close never sends the message a second time.

**Non-goals**
- Parsing the agent's summary in Weaver. The agent records its own rulings and minors through the
  Weaver MCP tools it already has.
- Any loom change. Loom's existing `status` and `since` say when the turn ended (section 3).
- A per-close or per-project opt-out of the wrap-up. *Skip* covers the case where it isn't wanted.
- Wrapping up a session that is paused, not started, or otherwise not idle when it can be sent to:
  the close goes straight on (section 5).
- Recording anything other than the two sections.

**Anti-goals**
- Sending the wrap-up twice to the same session.
- Treating the end of a turn that was already running at Close as the end of the wrap-up.
- A close that hangs on the wrap-up: it always moves on, by finishing, the timeout, *Skip*, or a
  state where sending makes no sense.
- Delaying the kill of chats past what is safe: the wrap-up runs before `pausing`, so nothing about
  archiving changes.

## 3. Constraints and facts the design rests on

Read from loom's source (`/home/aidanb/Source/Personal/loom`):
- **`status`** comes from Claude Code hooks: `UserPromptSubmit` sets `Running`, `Stop` sets
  `Ready` (`session/claude_state.go:174-230`), permission dialogs and waiting notifications set
  `Prompting`. A `Stop` while a plain background subagent runs leaves it `Running`.
- **`since`** is when the session last entered its current *status*, RFC3339 in UTC at second
  precision; `""` when this daemon process saw no transition yet (`session/instance.go:606-640`,
  `internal/web/fleet.go:297-299`). It changes on `Running → Ready`, not on a verdict change.
- **`group` is not usable** for "turn finished": `needs_you` also covers a mid-turn permission
  prompt and flow cards, and a stopped session with a `waiting` verdict reads `working`.
- **`POST /send`** queues the text behind any running turn or open dialog; its 200 means queued, not
  delivered. Nothing changes `status` until the agent's `UserPromptSubmit` fires. Loom refuses a
  send to a session that is `Loading` (busy), not started, or `Paused` (`core/mod.go:135-195`).

So: **the wrap-up turn has finished when `status == "Ready"` and `since` is later than the second
Weaver sent the message in**, provided the message was sent while the session was already `Ready`
(otherwise the end of the running turn would match first).

Weaver facts:
- Every session has the Weaver MCP server and an API key for the bot user, with `add_comment`,
  `create_work_item`, `update_work_item` (`milestone_id`), `create_relation` (`relates_to`) and
  `list_milestones`. `create_work_item` takes no milestone; the agent sets it with
  `update_work_item`.
- Creating a milestone needs project owner or admin (`api/internal/service/milestone.go:80`), but
  the bot only has to be owner, admin or member (`agent_session.go`, `agentUser`). Hence Weaver
  creates the milestone, not the agent.
- Milestone names are unique per project (`UNIQUE (project_id, name)`, migration 000007).
  `MilestoneService.Create` publishes `embed.index` for semantic search.
- The session prompt tells the agent "Never change the item's status, assignee or other fields:
  comment only." The wrap-up message must say plainly that filing *new* items and relations is
  allowed, and that the session's own item still only gets a comment.
- The close machine runs in the worker's `loom.close` task every 30 s, within a 2-minute budget per
  run, and stores its step in `loom_sessions.close_step` (`TEXT`, no `CHECK`).
- Repo rules: handler → service → repository; consumer-side interfaces; keyed errors in every
  locale; UTC; never edit a migration on `main`, take the number from `make migrate-new`; 80%
  coverage; a handler test per HTTP path; an E2E test for the UI flow.

## 4. Approaches

**Where the Minors milestone comes from** (the only open choice; the step machine shape was set by
the work item).
- *Weaver finds or creates it before sending* — **picked by the owner.** Works whatever the bot's
  role. Cost: a project gets an empty Minors milestone the first time any of its sessions closes,
  even when nothing is deferred.
- *The agent finds or creates it, filing without a milestone if refused* — no empty milestones, but
  where the bot is a member the minors land outside Minors.
- *Require the bot to be an admin* — breaks starting sessions in projects where the bot is a member
  today.

**How Weaver tells the wrap-up turn ended** (decided by the facts in section 3, no loom change):
`status == Ready` with `since` after the send, sending only when the session is `Ready`. Rejected:
`group != working` (mid-turn prompts and `waiting` verdicts make it wrong), and a loom change to
expose a turn counter or last-stop time (not needed).

## 5. Design

### 5.1 The `wrapping_up` step

A new first close step, `model.LoomCloseStepWrappingUp = "wrapping_up"`. `Close` (and the retry
after a failed close) starts at it instead of `pausing`. `closeWrappingUp` runs these checks in
order, with `r.st` the session as just read from loom:

1. **Already settled → `pausing`.** Any of these holds (log at info which):
   - `close_skip_wrap_up` is set;
   - the timeout has passed (`now ≥ close_requested_at + agentWrapUpTimeout`);
   - the message was sent by an earlier close request (`close_wrap_up_sent_at <
     close_requested_at`): this is a retry of a failed close, and the wrap-up is never sent twice;
   - the message was sent and the turn finished (step 4's test).
2. **Already sent → wait.** `close_wrap_up_sent_at` is set and the turn hasn't finished: stay.
   - Exception: the session is `Paused` or `Recoverable` (someone paused it in loom) → `pausing`.
3. **Not sent yet**, by `r.st.Status`:
   - `Ready` → send (5.2), then stay. Don't test for completion in the same run: a fresh read could
     only be stale. Exception: when `now ≥ close_requested_at + agentWrapUpTimeout −
     agentWrapUpMinWindow` (`agentWrapUpMinWindow` is 2 minutes) → `pausing` without sending: a
     message sent that late could not be answered before the timeout.
   - `Running`, `Loading` → stay: the agent is busy, and a message sent now would queue behind
     that turn.
   - `Prompting` → `pausing`: the agent waits on a person, who may take longer than the wrap-up
     has, and a message sent now would queue behind that dialog. (After the send, `Prompting`
     still stays, by step 2: the wrap-up turn itself is waiting on the person.)
   - `Paused`, `Recoverable`, or anything else → `pausing`: no agent is there to wrap up.
4. **Finished test:** `r.st.Status == "Ready"`, `since` differs from `close_wrap_up_since`, and
   `since`, parsed as RFC3339, is after `close_wrap_up_sent_at` truncated to the second. A blank or
   unparseable `since` is "not
   finished" (after a loom restart it is blank until the next transition, which the wrap-up turn
   itself supplies).

`RequestClose` keeps `close_wrap_up_sent_at` (step 1's retry test needs it) and resets
`close_skip_wrap_up` to false; `Close` mirrors the same on the in-memory row (start step
`wrapping_up`, skip flag false) where it sets `CloseStep` and `CloseSkipJobs` today. A close that was
skipped or timed out before sending, and then failed, does send on its retry: still at most once.
*(My call.)*

**Reading `since`.** `loom.SessionState` gains `Since string`, parsed by `Client.Session` from the
Session object's `since` (loom's `internal/web/fleet.go:297`; the E2E stub already sends it). It is
not stored on the row.

**Clock guard.** The loom client talks to a daemon on the same machine, so Weaver's clock and
loom's agree. Still, at the send also keep the `since` read just before it
(`close_wrap_up_since`, `TEXT NULL`, same migration), and require the finished `since` to differ
from it as well as to be after the send's second. *(My call: it costs one column and removes any
dependence on the two clocks agreeing.)*

`agentWrapUpTimeout` is **10 minutes**, counted from `close_requested_at` so it bounds both the
wait for idle and the wait for the turn. *(Builder's call within reason; 10 minutes leaves room for
an agent filing several items through MCP.)* `agentWrapUpMinWindow` is **2 minutes**: the least
time left before the timeout at which the message is still sent, so a session that only becomes
idle near the timeout is not sent a message whose turn the timeout would cut off. *(Decided in the
final review.)*

The step's test for "resumed in loom" in the later steps is unchanged: `waiting_jobs` and `copying`
still go back to `pausing`, never to `wrapping_up`.

### 5.2 Sending

1. **Find or create Minors.** Through a consumer-side interface on `AgentSessionService` (e.g.
   `minorsMilestones.EnsureNamed(ctx, projectID, name, description) (*model.Milestone, error)`),
   implemented by a new system method on `MilestoneService` that skips the role check: list the
   project's milestones, take the first whose name equals `Minors` case-insensitively (any status,
   since the name is unique and a closed one can't be recreated), else create `Minors` (status
   open, description "Small follow-ups deferred from agent sessions.") and publish `embed.index` as
   `Create` does. On `ErrConflict` (a concurrent create) list again. The project is the session's
   work item's project.
2. **Render the message** from an embedded template `agent_wrapup.tmpl`, as `agent_prompt.tmpl` is,
   with the item's display ID, project key, and the milestone's name and ID. Wording, in substance:

   > Weaver is closing this session. Before it ends, record two things from this conversation, if
   > you have them, then end your turn:
   > 1. **Rulings I made**: post them as one comment on ADEVT-93 (add_comment), under the heading
   >    "Rulings I made".
   > 2. **Deferred minors**: for each one, create a work item in project ADEVT (create_work_item),
   >    put it in the "Minors" milestone (update_work_item with milestone_id `<id>`), and link it to
   >    ADEVT-93 with create_relation, relation type relates_to.
   >
   > If you have neither, do nothing and end your turn. Creating these items and relations is
   > allowed; ADEVT-93 itself still only gets a comment. Don't start other work: the session is
   > paused and archived when this turn ends.

3. **Send** with `loom.Client.Send(ctx, id, {"text": …})`, taking `sentAt := now()` just *before*
   the call.
4. **Record** `close_wrap_up_sent_at = sentAt` and `close_wrap_up_since = r.st.Since` (new
   repository method, guarded like the other close writes: `ended_at IS NULL AND
   close_requested_at IS NOT NULL`).

Failures:
- Milestone lookup or create fails → `closeStoreFailure` (stays, error shown, retried next run;
  the timeout still applies).
- Send: `RejectedError` (loom refuses: not started, paused, `Loading`) → re-check on the next run.
  The step's status table decides; `Loading` waits and a paused session goes on. A 404 →
  `closeGone`. Unreachable → `closeLoomFailure` (transient).
- Send succeeded but recording `sent_at` failed → log an error and stay. The next run resends: an
  accepted, rare duplicate, preferred to marking it sent before it was.

### 5.3 Skip

`POST /api/v1/{ns}/projects/{key}/items/{n}/agent-session/close/skip-wrap-up` →
`AgentSessionService.SkipWrapUp`, modelled on `CopyNow`: owner, admin or member; 409
`agent_session_not_closing` when not closing; sets `close_skip_wrap_up = true` only while the step is
`wrapping_up`, otherwise returns the view unchanged. The next `loom.close` run moves on to `pausing`.
The flag is a column, not a direct step change, for the same reason as `close_skip_jobs`: the worker
owns step changes.

A skipped wrap-up whose message was already sent may still be delivered; `pausing` interrupts it.
Accepted.

### 5.4 Data

One migration (`make migrate-new name=loom_session_wrap_up`):

```sql
ALTER TABLE loom_sessions
    ADD COLUMN close_wrap_up_sent_at TIMESTAMPTZ,
    ADD COLUMN close_wrap_up_since   TEXT,
    ADD COLUMN close_skip_wrap_up    BOOLEAN NOT NULL DEFAULT false;
```

Down drops all three. `close_step` needs no change (plain `TEXT`). A row already closing when this ships
has a step past `wrapping_up` and never sees it.

`model.LoomSession` gains `CloseWrapUpSentAt *time.Time` and `CloseSkipWrapUp bool`. The repository's
select list, scan, `RequestClose` (reset the skip flag, keep `sent_at`) and a new `SetWrapUpSent` /
`SetCloseSkipWrapUp` follow the existing close columns. The handler's session DTO gains
`close_wrap_up_sent_at` and `close_skip_wrap_up`; `web/src/api/agentSessions.ts` mirrors them.

### 5.5 Agent tab

`AgentClosing.tsx`:
- `wrapping_up` joins the steps with progress text, chosen by `closeStepKey(session, loomStatus)`
  from what the close waits for. "Sent by this close" means `close_wrap_up_sent_at` is set and not
  before `close_requested_at`, so a retry's earlier send counts as not sent.
  - Skip chosen (`close_skip_wrap_up`): "Skipping the wrap-up…".
  - Not sent by this close: loom `Running` or `Loading` → "Waiting for the agent's current turn to
    finish before asking it to record its rulings and deferred minors…"; otherwise "Asking the
    agent to record its rulings and deferred minors…".
  - Sent by this close: loom `Prompting` → "The agent is waiting on a question or permission.
    Answer it in loom, or skip the wrap-up."; otherwise "Waiting for the agent to record its
    rulings and deferred minors…".
- While the step is `wrapping_up`, a manager (owner, admin, member) sees **Skip wrap-up** with a
  confirm, like *Copy now*: "Close without waiting? Anything the agent hasn't recorded yet stays
  only in the archived chat."
- The close dialog's body (`agent.close.body`) adds that the agent is first asked to record its
  rulings and deferred minors.
- New keys in `en.json` and all eight other locales (`de`, `es`, `fr`, `ja`, `ko`, `pt`, `zh`, `ar`).
  No new error keys.

### 5.6 Tests

Service (next to `agent_session_close_test.go`):
- Happy path: Ready → sends once with the milestone ID in the text → stays → loom reports `Ready`
  with a `since` after the send → `pausing`, and the close completes in later runs.
- Busy at Close (`Running`, `Loading`) → doesn't send; becomes `Ready` → sends.
- `Prompting` before the send → `pausing` without sending; `Prompting` after it stays.
- `Ready` at or after `close_requested_at + agentWrapUpTimeout − agentWrapUpMinWindow` → `pausing`
  without sending; a second earlier it sends.
- `Ready` with a `since` from before the send, or in the same second → not finished.
- Blank `since` → not finished.
- Paused/Recoverable before the send → `pausing` without sending; after the send → `pausing`.
- Timeout → `pausing`, before and after the send.
- Skip flag → `pausing`.
- Retry of a failed close whose wrap-up was sent → `pausing`, no second send.
- Send rejected, unreachable, 404; `sent_at` store failure; milestone failure.
- Milestone: existing `minors` (case) reused, closed one reused, created when missing (with
  `embed.index`), conflict re-lists.

Handler: `SkipWrapUp` roles, not-closing 409, a step past `wrapping_up` unchanged, through a chi
router as the other agent-session handler tests do.

Web: Vitest for any new pure helper in `web/src/utils/agentSession.ts`.

E2E: the loom stub's `reply()` sets `status: 'Ready'` and `since: now()`, so a wrap-up completes in
one tick. `agent-close.spec.ts` asserts the stub received the wrap-up text naming the item and the
Minors milestone, and that the project now has a Minors milestone. A second test (or step) presses
*Skip wrap-up* against a stub session held `Running` (a stub control, such as a reply of
`[e2e] busy`), and the close finishes.

## 6. Left to the builder

- Names of the new Go identifiers, the template file and the i18n keys, following the existing
  `agent.close.*` ones.
- Exact message wording, within 5.2's substance.
- How the worker constructs `AgentSessionService` with the milestone dependency
  (`api/cmd/worker/main.go` and `api/cmd/server/main.go`). The worker builds only `milestoneRepo`
  today, so it needs a `MilestoneService` (with the publisher and embed cache `embed.index` uses),
  or an equivalent that still publishes the event.
- Updating `docs/ARCHITECTURE.md` and the close design's step list where they name the steps.
