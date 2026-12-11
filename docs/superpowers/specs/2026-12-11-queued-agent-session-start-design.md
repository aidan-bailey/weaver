# Queued agent session start (ADEVT-746)

Status: design, approved approach A (2026-12-11).

## Intent

ADEVT-744 runs one agent session per stage (Triage, Design, Implement).
So a single status move often has to end the item's current session,
including its final prompt and wrap-up, and then start the next stage's
session. That covers Triage → Design, Design → Implement, and every move
back. A workflow author configures it as two actions on the transition:
`end_session` (with a final prompt), then `start_session` with policy
`new`.

Today that move fails on its second action:

- `end_session` only *requests* the close
  (`requestTransitionClose`, `api/internal/service/agent_session_transition.go`).
  The worker's `loom.close` task (every 30 s, `AdvanceCloses` in
  `api/internal/service/agent_session_close.go`) then sends the final
  prompt and the wrap-up and waits for each turn, which can take up to
  20 min (`wrapUpBudget`). It then pauses the session, waits for its loom
  jobs (no limit unless someone clicks Copy now), copies the chats,
  archives them and kills the session.
- `start_session` `new` then finds the row still open and fails, with
  `agent_session_closing` while it closes or
  `transition_action_session_active` while it is still active. The database
  allows one open session per item (`loom_sessions_active`, a unique
  index on `loom_sessions (work_item_id) WHERE ended_at IS NULL`).
- The move's trigger (`api/internal/service/transition_trigger.go`) has
  100 s for all its actions (`transitionTriggerBudget`), so it cannot wait
  for a close.

## Goals

- A move with [`end_session`, `start_session` `new`] ends the old session,
  with its final prompt and wrap-up, and then starts the new one, without
  anyone doing anything after the move.
- The old session finishes completely (final prompt, wrap-up, branch push,
  hand-off comment) before the new agent exists. ADEVT-744 decision 6
  relies on that order: "the next Implement session continues on the
  pushed branch".
- The person who moved the item can see that a new session is waiting,
  and why it didn't start if it fails.

## Non-goals

- Running two sessions on one item at once. The one-open-session rule
  stays.
- Queueing anything but a start. A `prompt_session` on a closing session
  fails as it does today, including one later in the same move as a
  queued start.
- Showing queued starts on the Agents page, in the dock or in Needs you.
  Only the item's Agent tab shows them.
- Re-rendering the prompt when the session starts. The agent's start
  prompt already tells it to read the item, with its latest comments,
  through `get_items`, and that picks up the old session's hand-off.

## Anti-goals (a failure even if it works)

- A new session that starts while the old one is still wrapping up, or
  before it has pushed.
- A queued start that fires into an item that has moved on (to Done,
  Backlog, Cancelled, or another stage) since the move that queued it.
- A session started as someone who is no longer the item's assignee or
  a member of its project.
- A failure nobody can see: the start happens minutes after the move, so
  its failure can't be shown in the move's toast.

## Approaches

| | How | Trade-off |
|---|---|---|
| **A. Queue the start (chosen)** | The move saves the start and returns at once. A worker task starts the session once the old one has ended. | The old session finishes before the new one exists. The worker needs everything a start needs, and a failure that happens later shows in the Agent tab, not in the move's toast. |
| B. Replace | Start the new session at once, next to the closing one, by exempting closing rows from `loom_sessions_active`. | The move gets its result at once. But the new agent starts before the old one has pushed or handed off, two agents work the item at once, and every place that reads "the item's session" (Agent tab, Close, Skip wrap-up, Copy now, Needs you, sync) has to handle two. |
| C. Shorten the close (rejected) | Skip or cut the wrap-up when a start follows. | Breaks the "wrap-up included" requirement. |

Aidan picked A on 2026-12-11.

## Behaviour (decided with Aidan)

1. **Any start on a closing session is queued.** A `start_session` that
   finds the item's session closing records a queued start instead of
   failing. It doesn't matter whether this move's `end_session`
   requested the close or someone clicked Close earlier. An active
   session that isn't closing still fails with
   `transition_action_session_active`, as today: a workflow author who
   wants a new session puts `end_session` first.
2. **A later move supersedes it.** A later move's `end_session` on the
   item cancels its queued start. A later move's `start_session` that
   queues replaces it, so there is at most one queued start per item.
   (My call, following from this:) any session started on the item after
   the old one has ended also supersedes it. That covers a Start click,
   or a later move's start on an item with no open session, in the up to
   15 s before the worker's next run. The worker drops the queued start
   quietly when the item's latest session is no longer `after_session_id`,
   so a good running session never shows next to a "couldn't start" line.
3. **A failed close drops it.** If the close fails and the old session is
   an ordinary active session again (`FailClose`: `close_requested_at`
   cleared, `ended_at` still null), the queued start is marked failed
   (`queued_start_close_failed`) and never runs, even if someone retries
   the close later. (My call:) `FailClose`'s statement also fails the
   queued start waiting on that row, in the same transaction. A worker
   run that only saw the row "unended and not closing" would miss a retry
   clicked within its 15 s, and the start would then fire after the
   retried close.
4. **The Agent tab shows it.** While a start is queued, the item's Agent
   tab says a new session will start once this one has closed. Once a
   queued start has failed, it says the next session couldn't start, and
   why.

## Behaviour (my calls; Aidan can correct)

5. **Both start policies queue.** `start_session` with `reuse_or_new`
   queues too when the session is closing: a closing session can't be
   reused, and starting after it is what the policy asks for.
   `prompt_session` doesn't change.
6. **The prompt is rendered at the move.** The trigger renders the
   prompt as it does today (`RenderTransitionPrompt`) and the queued start
   stores the rendered, trimmed text. No renderer is needed in the worker,
   and the prompt names the move that queued it.
7. **It runs only where the move put the item.** When the old session
   has ended, the queued start runs only if the item's status is still
   the move's `to` status. Otherwise it is dropped quietly: the row is
   deleted, and a `transition_action_failed` item event with reason
   `queued_start_item_moved` keeps it in the history. That covers a later
   move that has no actions (for example to Done) and so can't cancel it
   under rule 2. The Agent tab doesn't show it: Aidan moved the item and
   knows.
8. **It starts as the mover.** The worker loads the item and its project
   from `work_item_id`, for the project key and item number `Start`
   takes, and rebuilds the mover's identity from their user row
   (`AuthInfo` with `UserID`, `Email`, `GlobalRole`; `KeyType` empty).
   Then it calls the existing `Start`, so membership, the assignee check,
   repository picking and env defaults all apply as they do at the move.
   A mover whose user row is inactive (`IsActive` false) can't start
   anything: the start fails with `queued_start_mover_inactive`.
   `StartAgentInput` gets `TransitionPrompt`, `PostOutput` and
   `SkipStartProgress: true`, as `startForTransition` passes them today.
9. **A session that vanished still counts.** If the old session ended
   because loom no longer has it (`closeGone`, `EndGone`), the queued
   start still runs: the item still needs its next stage.
10. **No automatic retry.** If `Start` fails for any reason, the queued
    start fails with the error's key, or `loom_unreachable` for an
    unkeyed loom error, and the Agent tab shows it. Aidan then starts by
    hand or moves the item again, as he would after a failed start at a
    move today. The loom client reports a refused connection, a timeout
    and a 5xx all as `loom.ErrUnreachable`, and a `Create` that timed out
    may still have started the session (`undoStart` can't kill a loom
    session whose ID it never got). So a retry could leave a second loom
    session running on the item. Loom was up moments earlier anyway,
    because the close's last step is a loom kill.
11. **Its own worker task.** A new periodic task, `loom.queued_starts`,
    runs every 15 s. It is separate from `loom.close` so a 60 s loom
    create never holds up closes, and from `loom.sync`. The worst-case
    delay between the old session ending and the new one starting is one
    tick plus loom's create.
12. **Output as comment works.** If the action has
    `post_output_as_comment` on, the worker records the transition
    action run once the session has started, with the same
    `TransitionRunInput` the trigger builds today (action snapshot, item,
    workflow, from/to, mover, a `started` dispatch). The existing
    `loom.transition_outputs` task posts the reply.
13. **Events.** At the move, the trigger records its usual
    `transition_action_run` item event, with the new outcome `queued`
    and the closing session's row ID. When the worker starts the
    session, it records `transition_action_run` with outcome `started`
    and the new row ID. When the queued start fails, it records
    `transition_action_failed` with the reason. Both name the mover as
    actor and carry the same from/to/action metadata as the trigger's
    events, and the action number the trigger gave them (its 1-based
    place in the move's actions), stored on the queued row with the
    statuses' display names. The item's Activity tab shows both event
    types (`formatTransitionActionEvent`,
    `web/src/utils/transitionWarnings.ts`) with one text whatever the
    outcome, which would read "ran action 2 (Start session)" for a start
    that hasn't happened. So a `queued` run gets its own text, saying the
    session starts once the current one has closed. The worker's later
    `started` and `failed` events use the existing texts. These are rows in `work_item_events`
    (`WorkItemEventRepository.Create`, as `triggerRun.record` writes
    them), of the two types the trigger already uses. They aren't NATS
    events, so `docs/claude/adding-an-event.md` doesn't apply.

## Shape of the change

### Storage

A new table, one row per item (migration via `make migrate-new
name=create_agent_session_queued_starts`):

- `id` UUID primary key (v7)
- `work_item_id`: unique, references `work_items` `ON DELETE CASCADE`
- `after_session_id`: the closing `loom_sessions` row it waits for,
  `ON DELETE CASCADE`
- `prompt` (text, not null) and `post_output` (bool): a snapshot of every
  start input the action gives `Start`, taken at the move, never re-read
  from the action (which may be edited or deleted meanwhile).
  - ADEVT-747 (a parallel branch) adds `allow_home_repo` to
    `start_session` actions, and `startForTransition` passes it to
    `Start` as `StartAgentInput.AllowHomeRepo`. The queued row must
    snapshot it too, as `allow_home_repo BOOLEAN NOT NULL DEFAULT false`,
    and the worker must pass it on. Otherwise a queued start on an item
    with no linked repository fails with `agent_repo_not_linked`.
  - Whichever branch merges second adds the column and the pass-through,
    and renumbers its migration (both take 000090).
- the action snapshot for the output run and the events: `action_id`
  (`ON DELETE SET NULL`), `action_type`, `action_position`,
  `action_number`
- `workflow_id` (`ON DELETE SET NULL`), `from_status`, `to_status`,
  `from_name`, `to_name`
- `requested_by`: the mover, references `users`. A deleted user can't
  start a session, so `ON DELETE CASCADE` drops the row with them.
- `state`: `queued`, `starting` or `failed`, with `error` (a key) and
  `failed_at`
- `created_at`, `updated_at`

"Replace" (rule 2) is an upsert on `work_item_id`: whatever row the item
had, failed or queued, becomes the new queued row. "Cancel", a
supersede (rule 2) and an item that moved on (rule 7) delete the row. So
does a successful start. A failed row stays until the item's next upsert,
so the Agent tab can show it (below). At most one row exists per item.

### Trigger side (API)

In `ApplyTransitionAction`:

- `start_session` (either policy) with a closing row: upsert the queued
  start and return a `SessionDispatch` with the new outcome
  `DispatchQueued` (`"queued"`) and the closing row's ID. This replaces
  today's `errAgentSessionClosing` for start actions only.
  `ApplyTransitionAction` needs the move's from/to/workflow and the
  action to store the snapshot. The trigger has them, so either the
  trigger passes them in (a widened signature or an input struct), or
  the trigger stores the queued start itself from the dispatch. The
  builder picks one. `TriggerSessions` is a consumer-side interface in
  the same package, so widening it is local.
- `end_session`: besides today's behaviour, delete the item's `queued`
  start, if any. This happens in every outcome, `noop` included: a
  second end on a closing session is exactly the cancel case.
- `RecordRun` ignores `queued` dispatches: its `default` branch already
  returns nil.

### Worker side

- `api/cmd/worker/main.go` builds an `AgentSessionService` that can
  `Start`, with the same deps the API server gives it
  (`api/cmd/server/main.go`, `agentDeps`): projects, members, items, repo
  links, namespaces, namespace members, users, a key minter, the env
  service (the worker already has the encryptor), base URL, agent Weaver
  URL, MCP command and agent user email. All of these come from `.env`,
  which the worker service already loads (`env_file: .env` in
  `docker-compose.yml`), so no new environment variable is needed.
  `BASE_URL` defaults to `http://localhost:3000` (`config.Load`), so a
  worker without it would build wrong item links into the start prompt
  without any error.
  - `docker-compose.e2e.yml`: the worker service sets its environment
    explicitly and lacks `BASE_URL`. Add `BASE_URL: "http://web:80"`, as
    the API service has it, so the E2E test's rendered prompt matches.
  - The production compose is vendored outside this repository. Pointing
    it out to Aidan in the hand-off is in scope; editing it is not.
- The `loom.queued_starts` task:
  1. Lists the `queued` rows (and `starting` rows older than
     `agentStaleStart`; see below).
  2. Loads each one's `after_session_id` row. Still closing: skip it.
     Unended and not closing: mark it failed,
     `queued_start_close_failed`. `FailClose` normally does this already
     (rule 3), so this is a backstop. Ended: go on.
  3. Loads the item's latest session. If it isn't `after_session_id`,
     drops the row quietly (rule 2).
  4. Loads the item and project, and checks the status against
     `to_status` (rule 7).
  5. Claims the row with a conditional `queued → starting` update, so
     two workers, or a run that overlaps another, never start twice.
     The `loom_sessions_active` index is the second guard.
  6. Loads the mover, refuses an inactive one, rebuilds the `AuthInfo`
     and calls `Start` (rule 8).
  7. On success, deletes the row, records the output run (rule 12) and
     the `started` event. On failure, marks the row failed with the
     error's key and records the `failed` event (rule 10).
- A worker that dies between the claim and the delete leaves a
  `starting` row. When the next run finds one older than
  `agentStaleStart` (5 min): if the item has an active session started
  by the mover after the row's `updated_at`, delete the row. Otherwise
  mark it failed, `queued_start_interrupted`. It is never retried: the
  first attempt may have reached loom.

### API and web

- `GET …/items/{n}/agent-session` (`AgentSessionService.Get`, handler
  `agentSessionViewResponse`) gains `queued_start`, or null:
  `{ state, to_status, requested_at, error }`. It is set while the row is
  `queued` or `starting`. A `failed` row is shown only while both of
  these hold: its `failed_at` is after the item's latest session's
  `created_at`, and the item is still in `to_status`. So a failed start
  stops showing once a later session exists or the item moves, and
  nobody needs to dismiss it. This is an additive field, so it isn't a
  breaking change.
- The web types (`web/src/api/agentSessions.ts`) and the Agent tab:
  - queued or starting, while the old session is closing: one line under
    the close's progress in `AgentClosing`.
  - queued or starting, after the old session has ended: the same line,
    where the ended session's view shows.
  - failed: "The next session couldn't start", plus the error, localized
    through `errors.<key>`.
- New error keys (`queued_start_close_failed`, `queued_start_item_moved`,
  `queued_start_interrupted`, `queued_start_mover_inactive`) and the new
  UI strings go in
  `web/src/i18n/en.json` and every other locale (`i18n completeness`
  enforces it).

## Tests

- **Service** (`agent_session_transition_test.go` and a new test file
  for the worker task), with in-package mocks:
  - a start on a closing row queues
  - a start on an active row still fails
  - a later end cancels the queued start; a later start replaces it
  - the task skips a row whose session is still closing
  - starts the session once it has ended, as the mover, with the stored
    prompt and flags
  - fails it when the close failed, on any `Start` error (keyed or not,
    with no retry), and for an inactive mover
  - drops it quietly when the item has moved on, or when a newer session
    exists
  - records the output run only with `post_output`
  - resolves a stale `starting` row both ways
- **Close machine**: a failed close (`closeFail`) fails the queued
  start waiting on that row.
- **Activity text** (`web/src/utils/transitionWarnings.test.ts`): a
  `transition_action_run` event with outcome `queued` gets the queued
  text, and any other outcome keeps today's.
- **Trigger** (`transition_trigger_test.go`): a move with
  [`end_session`, `start_session` `new`] on an active session gives
  `close_requested` then `queued`, records both run events, and returns
  no warning.
- **Handler**: the agent-session GET returns `queued_start` in each state.
- **Repository**: the new queries (upsert, claim, the list, the delete),
  run through `scripts/pg-scratch.sh` with `PREPARE`.
- **E2E**, the done-when test, at the real entry point: configure
  [`end_session` with a final prompt, `start_session` `new`] on a
  transition, start a session on the item, and move the item in the UI.
  The Agent tab shows the queued line. The worker sends the final prompt
  and the wrap-up, archives the old session (as `agent-close.spec.ts`
  shows), and then the loom stub sees a second session created with the
  rendered prompt. Allow for the worker's 30 s close ticks plus a 15 s
  start tick, with the spec's own `test.setTimeout`, as
  `agent-close.spec.ts` does.

## Left to the builder

- Whether the trigger or `ApplyTransitionAction` writes the queued row,
  and how the move's context reaches it.
- The key minter wiring in the worker: build `AuthService`, or a minimal
  minter over the API key repository that keeps `CreateAPIKey`'s exact
  key format and hashing.
- The repository's method names and the exact SQL.
- Where exactly the Agent tab line sits, and its wording, within the
  existing closing panel's style.
- Updating `docs/ARCHITECTURE.md`'s agent session and transition action
  sections with the queued start.
