---
status: approved
item: ADEVT-122
parent: ADEVT-116
depends_on: ADEVT-120 (SessionDispatch, close_prompt_sent_at; on main), a loom change (section 4)
feeds: ADEVT-119 (trigger engine, calls the recorder)
---

# Post agent output as comments

## 1. Intent

ADEVT-116 lets an admin attach agentic actions to workflow transitions. When an action has
`post_output_as_comment` set, the agent's reply to that action's prompt should appear on the work
item as a comment: the review checklist and assumptions for In Progress → In Review, or the
follow-up notes for In Review → Done. The person who moved the item reads the agent's answer where
they already look, on the item, without opening the Agent tab.

The trigger engine (ADEVT-119) dispatches each action through `ApplyTransitionAction` (ADEVT-120)
and hands each reply-producing dispatch to this work's recorder. From then on this work owns the
run: it waits for the agent's turn to end, takes the agent's final message from loom's transcript,
and posts it once, as the agent bot. When no reply can be collected, it leaves a note on the item
instead, which reaches the mover through the existing comment notifications.

Nothing records a run until 119 lands.

## 2. Goals, non-goals, anti-goals

**Goals**
- A recorder 119 calls after each successful dispatch. It tracks a run only for an action with
  `post_output_as_comment` on and an outcome that produces a reply.
- A worker task, `loom.transition_outputs`, that finds each run's reply turn, waits for it to end,
  and posts the agent's final message as one public comment by the agent bot, under a header that
  names the transition.
- Exactly once: a worker restart, a retry or two overlapping runs never post a second comment.
- A reply too long for a comment is cut, with a note pointing to the Agent tab.
- An empty reply posts nothing.
- A reply that never arrives (timeout, session paused, ended or gone, final prompt dropped) leaves
  an internal note on the item naming the transition, the action and the reason.
- An `end_session` final prompt's reply is posted before the session is paused.
- The agent is told not to post the same reply itself.

**Non-goals**
- Running actions, the assignee check, dispatch failures and item events for runs (ADEVT-119).
- Session start, reuse and close internals beyond the hold in section 7 (ADEVT-120).
- Rendering prompts from `context_fields` (ADEVT-121).
- Turning loom's parsed Markdown tree back into Markdown.
- Reading replies from the archived chats after a session closes.
- Any UI for runs, retrying a failed run, or an email of its own for a failed run.
- Posting replies to prompts a person typed in the Agent tab.

**Anti-goals**
- Two comments for one reply.
- Posting the wrong turn's text (an earlier reply, the wrap-up's reply, or a reply to a person's
  message) under a transition's header. When the reply can't be pinned down, fail the run with a
  note instead.
- A close held up while an agent is still working.
- An agent reply posted as an internal comment, or a failure note posted as a public one.

## 3. Constraints

- **What loom sends** (read from loom's source, `/home/aidanb/Source/Personal/loom`):
  - `GET /sessions/{id}/turns` returns pages of turns, oldest first (`internal/web/reads.go`).
    - A turn is one prompt and everything Claude did with it: `id` (byte offset), `at` (RFC 3339,
      whole seconds), `from` (`you`, `plugin`, `peer`, `task`, `brief`), `text` (the prompt, its
      first 16 KiB), `partial`, and `items`.
    - Items are `text`, `thinking`, `steps`, `compacted` and `note`.
    - A page holds at most 10 turns and 256 KiB of text, and the newest turn always joins. `earlier`
      is the `before` cursor of the page before it.
    - A turn whose start lies more than 16 MiB back comes as `partial`, without its prompt.
  - **Today a text item carries only `blocks`, loom's parsed Markdown tree.** That tree is lossy:
    images become alt text, relative links lose their target, and raw HTML becomes text. Section 4
    adds the raw text.
  - Loom keeps a text item's first 64 KiB (`maxItem`), and `truncated` says it was cut.
  - The Session object's `last_message` keeps only the last 4 KiB of Claude's final message
    (`hooks.MaxMessageBytes`), so it can't carry a long reply.
  - Statuses and `since` behave as ADEVT-120's spec, section 3, says: `since` is RFC 3339 in whole
    seconds and blank after a loom restart. A prompt sent while the agent is `Running` or
    `Prompting` is queued behind the current turn, and messages waiting through the same turn are
    answered together, as one turn.
- **What ADEVT-120 gives** (its spec, section 9, and the hand-off comment on ADEVT-122):
  - **`started`:** `RowID` and `SentAt`. `SentAt` is taken before loom's create, so the agent's
    first turn begins after it.
  - **`prompted`:** `RowID`, `SentAt`, `SinceBefore` and `StatusBefore`.
  - **`close_requested` with `FinalPrompt`:** the worker writes `close_prompt_sent_at` and
    `close_prompt_since` on the `loom_sessions` row once it sends the prompt. A row that has moved
    past `wrapping_up`, or ended, with `close_prompt_sent_at` still NULL means the prompt was
    dropped.
  - After the final prompt's turn ends, the close sends the wrap-up in the same `loom.close` run.
    One later run can then pause, copy, archive and kill the session.
- **Weaver**:
  - **The worker builds no `WorkItemService` today.** `CreateComment` is where the
    `comment_added` event, the watcher and comment-on-assigned notifications and the embed index
    happen, so the worker has to build one.
  - Weaver's notifications are emails each user opts into per project (off by default). Under 119
    the mover is the item's assignee, so a comment by the agent bot sends the mover the existing
    comment-on-assigned email when they have turned it on.
  - `CreateComment` checks the author's project role. `AgentSessionService.agentUser` checks that
    the bot exists, is active and is an owner, admin or member.
  - **Migration numbers:** ADEVT-232's branch holds `000076`. Use the next free number when this
    lands. Renumbered from `000076` to `000078` at merge, after ADEVT-232 took `000076` and ADEVT-231 took `000077`.
- **Repo rules** (`api/CLAUDE.md`, `api/internal/workers/CLAUDE.md`, root `CLAUDE.md`):
  - Consumer-side interfaces, wrapped errors, `log.Ctx(ctx)`, UTC times.
  - UUIDv7 for time-ordered rows.
  - Work that must not overlap gets its own `PeriodicTask` with a time budget, never folded into
    another task's `Fn`.
  - In-package fakes, and 80%+ coverage.
  - No `Co-Authored-By` trailers.

## 4. Approaches

**Where the reply's text comes from** (the owner picked the first):
1. **Loom sends each text item's raw Markdown.** In loom's `turnsOf` (`internal/web/reads.go`), a
   text item also gets `text` (`it.Text`), beside `blocks` and `truncated`. Loom's API only ever
   gains fields, so older clients are unaffected.
   - Weaver posts the agent's Markdown exactly, up to loom's 64 KiB cap.
   - The archived chats carry it too, since the copy stores loom's turns as loom sent them.
   - The cost is a loom release that Weaver needs.
2. **Weaver turns the tree back into Markdown.** This needs no loom change, but the result is lossy
   (images, relative links, raw HTML).
3. **`last_message` from the Session object.** It is raw, but only its last 4 KiB, so a long
   checklist loses its start.

**Weaver on a loom without the field (my call):** a reply turn whose text items lack `text` fails
the run. The note on the item says to upgrade loom, and a warning goes to the log. The run never
guesses at the text.

**How the mover hears about a reply that never arrives** (the owner picked the first):
1. **A note on the item.** The agent bot posts an internal comment where the output would have
   gone, naming the transition, the action and the reason. The mover sees it on the item, and gets
   the existing comment-on-assigned email if they've turned it on.
2. **An email to the mover**, always sent, with a new template in every locale. Nothing shows on
   the item, and nothing arrives without SMTP set up.
3. **Both.**

**An `end_session` final prompt's reply before the close** (the owner picked the first):
1. **The close waits.** The close's `pausing` step holds while the session has a pending run, with
   a cap. Only the outputs task collects and posts.
2. **The close posts it itself** when it sees the final prompt's turn end. That means two code
   paths collect output, and a slow post eats into the close's 2-minute run budget.
3. **Read the archive after the close.** This misses "posts before the session closes".

**The hold waits only while loom reports `Ready` (my call).** Then the close never waits for an
agent that is still working, only for a finished reply to be posted (section 7).

**Where the code lives (my call):** a new `TransitionOutputService` in
`api/internal/service/transition_output.go`.
- It owns the recorder, the worker task and the posting. Its dependencies are a run repository, the
  loom session repository, the loom client, a comment poster (`CreateComment`), the user and member
  lookups for the bot, and a workflow-status lookup for display names.
- `AgentSessionService` gains only the hold, through a one-method interface set on it.
- Putting all this on `AgentSessionService` would grow a 1,000-line service with a third worker
  loop and a dependency on `WorkItemService`, which already depends on it.

## 5. Run tracking

**Migration** `0000NN_create_transition_action_runs`, with a matching down that drops the table:

```sql
-- One reply-producing transition action run whose agent output Weaver posts
-- as a comment (ADEVT-122). Rows exist only for actions with
-- post_output_as_comment on.
CREATE TABLE transition_action_runs (
    id                   UUID PRIMARY KEY,                -- UUIDv7, set by the service
    action_id            UUID REFERENCES workflow_transition_actions(id) ON DELETE SET NULL,
    action_type          TEXT NOT NULL,                   -- snapshot, for the note
    action_position      INTEGER NOT NULL,                -- snapshot, for the note
    work_item_id         UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    loom_session_row_id  UUID NOT NULL REFERENCES loom_sessions(id) ON DELETE CASCADE,
    workflow_id          UUID REFERENCES workflows(id) ON DELETE SET NULL, -- for the statuses' display names
    outcome              TEXT NOT NULL CHECK (outcome IN ('started', 'prompted', 'close_requested')),
    from_status          TEXT NOT NULL,                   -- status names, as on the item
    to_status            TEXT NOT NULL,
    triggered_by         UUID REFERENCES users(id) ON DELETE SET NULL,
    sent_at              TIMESTAMPTZ,                     -- NULL for close_requested (read from the session row)
    since_before         TEXT,                            -- prompted only
    status_before        TEXT,                            -- prompted only
    state                TEXT NOT NULL DEFAULT 'pending'
                         CHECK (state IN ('pending', 'posted', 'empty', 'failed', 'timed_out')),
    reply_turn_id        BIGINT,                          -- loom's turn id once the reply is found
    comment_id           UUID,                            -- fixed before the insert (section 8)
    comment_body         TEXT,                            -- what is (or was) posted
    comment_posted_at    TIMESTAMPTZ,                     -- set once the comment row exists
    error                TEXT,                            -- the reason, for failed / timed_out / empty
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_transition_action_runs_pending ON transition_action_runs (created_at) WHERE state = 'pending';
CREATE INDEX idx_transition_action_runs_undelivered ON transition_action_runs (created_at)
    WHERE comment_id IS NOT NULL AND comment_posted_at IS NULL;
CREATE INDEX idx_transition_action_runs_session ON transition_action_runs (loom_session_row_id) WHERE state = 'pending';
```

- **Columns beyond the item's list (my calls):**
  - `action_type` and `action_position` let the note name the action after an admin edits or
    deletes it.
  - `workflow_id` is the workflow 119 resolved for the move. The header's display names come from
    it.
  - `outcome` and `status_before` pick the rule for finding the turn.
  - `reply_turn_id` keeps two runs from posting one merged turn twice.
  - `comment_body` and `comment_posted_at` make posting restart-safe (section 8).
- **Model** `model.TransitionActionRun` with the `TransitionRun*` state constants.
- **Repository** (`api/internal/repository/transition_action_run.go`):
  - `Create`
  - `ListPending(limit)`, oldest first
  - `ListUndelivered(limit)`
  - `HasPendingForSession(rowID)`
  - `Decide(id, state, replyTurnID, commentID, body, error, at)`. Its guard is
    `WHERE id = $1 AND state = 'pending'`, and it reports whether a row changed.
  - `MarkDelivered(id, at)`
  - `ReplyTurnTaken(rowID, turnID, exceptID)`: true when another run of the same session already
    decided on that turn.

**Recorder** (called by 119; 119 declares its own interface for it):

```go
type TransitionRunInput struct {
    Action      model.TransitionAction
    WorkItemID  uuid.UUID
    WorkflowID  uuid.UUID // the workflow 119 passed to ActionsFor
    Dispatch    *SessionDispatch
    FromStatus  string // status names, as stored on the item
    ToStatus    string
    TriggeredBy uuid.UUID
}

// RecordRun tracks a run when the action posts its output and the dispatch
// produces a reply (started, prompted, close_requested with FinalPrompt);
// otherwise it does nothing and returns nil.
func (s *TransitionOutputService) RecordRun(ctx context.Context, in TransitionRunInput) error
```

- 119 can call it for every dispatch. The filtering lives here, so "flag off: no run" holds by
  construction.
- An error is returned wrapped, and 119 logs it. The status change and the dispatch already stand.

## 6. Collecting the output

**Worker task.** `loom.transition_outputs` is its own `PeriodicTask` in `api/cmd/worker/main.go`,
registered beside `loom.sync` and `loom.close` when loom is configured.
- It runs every 15 s with a budget of 1 minute per run (`transitionOutputBudget`).
- Each run first delivers undelivered comments (section 8), then advances pending runs, oldest
  first. It leaves the rest to the next run once the budget is spent.

**Timeout.** The timeout is `LOOM_TRANSITION_OUTPUT_TIMEOUT`, a Go duration (default `30m`), read by
`config.LoadLoom`, and counted from `created_at`.
- The check for a finished reply comes first: a reply found after the timeout is still posted.
- A run that is still unfinished past the timeout becomes `timed_out`, with a note.

**Steps for one pending run**

1. **Load the session row.**
   - If the row has ended, the run is `failed` ("the agent session ended before it replied").
   - **`close_requested`:** while `close_prompt_sent_at` is NULL:
     - if the row is still in `wrapping_up`, wait;
     - if it has moved past `wrapping_up` (or ended), the run is `failed` ("the close dropped the
       final prompt").
     - Otherwise the run's send time is `close_prompt_sent_at`.
2. **Read the session from loom.**
   - `ErrNotFound` makes the run `failed` ("loom no longer has the agent session").
   - Unreachable or unauthorized: leave the run pending. The timeout still applies.
3. **Find the reply turn: the first turn with `from == "you"` and `at` at or after the send time,
   truncated to the second.**
   - Read the newest page of the current conversation (`Turns` with no query). Page back with
     `before = earlier` while the page's oldest turn is still after the send time, for at most 5
     pages. Past that bound the run is `failed` ("the reply could not be found in the
     transcript").
   - This one rule covers every outcome:
     - **`started`:** the session began after `SentAt`, so its first prompt is the task.
     - **`prompted` from `Ready`:** the agent was idle at the send, so the next prompt is ours.
     - **`prompted` while `Running` or `Prompting`:** loom delivers the queued prompt once the
       current turn ends, as a new turn after the send.
     - **`close_requested`:** the agent was `Ready` when the worker sent the prompt.
   - **A person's message can't take the reply's place (my call; no prompt-text check):**
     - **Agent idle at our send:** our prompt is delivered at once. A message a person sends
       afterwards queues behind our turn.
     - **Agent busy at our send:** a person's message that queued during the same turn is merged
       with ours into one turn, which answers both. A message delivered before our send starts its
       turn before the send time, so the search skips it.
     - **The cost:** a person's message delivered within the same second as our send, while the
       agent is idle, is an accepted tie.
     - **Why not match the prompt text:** that would rely on Claude recording the prompt verbatim
       within loom's 16 KiB prompt cut. For a started run it would also mean storing the whole
       framed prompt.
   - **Clocks:** the send time is Weaver's clock and `at` is loom's. Loom runs on the same machine
     (`api/internal/loom/client.go`), and `wrapUpFinished` already relies on the two agreeing.
   - **New conversations:** a session that moves to a new conversation after the send is not
     handled. Its run fails or times out.
   - Turns from `plugin`, `peer` and `task` are skipped.
   - **A `partial` turn** (one whose start lies more than 16 MiB back) is resolved by paging back
     to its start, under the same 5-page bound.
   - No such turn yet: wait. The timeout applies.
4. **Decide whether the turn has ended.** It has ended when either:
   - a later turn of any `from` exists in the conversation, or
   - loom reports `Ready` and `since` parses to a time strictly after the turn's `at`. For
     `prompted` runs, `since` must also differ from `since_before`, as `wrapUpFinished` requires.
     This is exactly `wrapUpFinished`'s test, with the turn's `at` in place of the send time. That
     function is renamed `turnEnded`, and the close and the outputs task both call it.

   If it hasn't ended:
   - **`Running`, `Loading` or `Prompting`:** wait. A person answering a question keeps the run
     waiting, and the timeout applies.
   - **`Paused` or `Recoverable`:** `failed` ("the agent session was paused before it replied").
5. **Merged turns.** If `ReplyTurnTaken` finds that another run of the same session already
   decided on this turn, the run is `empty`, with the error "answered together with an earlier
   run", and posts nothing (my call).
6. **Take the output.**
   - The output is the turn's `text` items after its last `steps` item, joined with a blank line
     and trimmed. Thinking items are skipped.
   - If the turn's last item is a `note` with `error: true`, the run is `failed` ("the agent
     stopped with an error: <note text>").
   - A text item without `text` (an older loom) makes the run `failed` (section 4).
   - An empty output makes the run `empty`, and no comment is posted.
   - Otherwise build the comment (section 8) and decide `posted`.

Each step that settles a run calls `Decide`. Its `state = 'pending'` guard makes a run settled
elsewhere a no-op.

## 7. The close's hold

- `AgentSessionService` gains `SetOutputHold(h AgentOutputHold)`, where
  `AgentOutputHold` is `HasPendingForSession(ctx, rowID) (bool, error)`. The worker sets it; the
  API server leaves it nil, which means no hold.
- **At the top of `closePausing`:** if the hold is set, loom reports `Ready`, the session has a
  pending run, and `now < close_requested_at + wrapUpBudget(row) + agentOutputHoldGrace` (2
  minutes), then `closeWait`.
  - Any other status is not held. A `Running` agent's reply is not coming soon, and the pause turns
    that run into `failed` with a note.
  - A failed lookup is logged and not held.
- **Why this is enough:**
  - At `pausing` the final prompt's turn has ended, or the step ended for one of 120's reasons.
  - When it has ended, the outputs task posts within one tick (15 s), or marks a dropped prompt
    `failed`, and the hold lifts.
  - The cap only matters when the worker's outputs task is broken.
- **Every pending run on the session is held,** not only the final prompt's. A `prompted` run
  whose reply has finished also gets posted before the pause.

## 8. Posting

**The output comment**
- **Author:** the agent bot (`LOOM_AGENT_USER`), checked as `agentUser` does.
- **Visibility:** public.
- **Body:**
  - The header, `**Agent output: <from> → <to>**`, with the statuses' display names from the
    run's workflow (`workflow_id`), falling back to the stored names. Then a blank line, then the output as it is.
- **Cut to fit:**
  - The body is capped at `agentOutputMaxBytes` (32 KiB, my call), cut at a rune boundary.
  - If the cut leaves an odd number of ```` ``` ```` fence lines, a closing fence is added.
  - Then a blank line and `_(Cut to fit. The full reply is on the item's Agent tab.)_`.
  - The same note is added when loom marked the text item `truncated`.

**The failure note**
- **Author:** the agent bot. **Visibility:** internal.
- **Body:** `**Agent output: <from> → <to>**`, a blank line, then
  `No reply was collected for action <position + 1> (<action_type>): <reason>.`
- **Reasons:** "no reply within 30 minutes" (the configured duration), plus the reasons in
  section 6.
- **No comment at all** when the bot can't post (missing, inactive, not a member) or the item is
  gone. The run still settles as `failed`, and the reason goes to `error` and the log.
- **Who is told:** the note's email goes to the item's assignee at post time, through
  `publishCommentOnAssigned`, when they have turned that notification on.
  - Under 119 that is the mover.
  - If the item was reassigned in between, or has no assignee, the note shows only on the item.
    That is accepted, and no `triggered_by`-specific channel is built.

**Exactly once.** Posting is two steps, and either may be retried:
1. **Decide.** One guarded `UPDATE` fixes the run's final `state`, `reply_turn_id`, a fresh UUIDv7
   `comment_id` and the `comment_body`, all together.
   - From here the run is no longer pending, so nothing collects it again.
   - `empty` (and a note-less `failed`) sets no `comment_id`.
2. **Deliver.** For each run with a `comment_id` and no `comment_posted_at`:
   - If a comment with that ID exists, only mark it delivered.
   - Otherwise call `CreateComment` with `CreateCommentInput.ID` set to it, then `MarkDelivered`.
   - `CreateCommentInput` gains an `ID uuid.UUID` field: zero means a new UUIDv7, as today. The
     handler never sets it.
   - **Why this holds:** a crash between the two steps retries delivery with the same ID. A crash
     after the insert finds the comment and skips it. Two writers racing on one insert collide on
     the comments primary key, and the loser treats the duplicate as delivered.
   - **What a crash costs:** a crash after the insert but before `CreateComment`'s side effects
     loses that comment's notifications. That is preferred to a duplicate comment.
- **Undeliverable comments:** a delivery whose item is gone, or whose bot is no longer a member,
  clears `comment_id` and records the reason in `error`, so it isn't retried forever.

**Worker wiring.**
- The worker builds a `WorkItemService` with the repositories it already opens (`workItemRepo`,
  `commentRepo`, `watcherRepo`, …) and its `eventPublisher`.
- It builds a `TransitionOutputService`. The API server builds one too, for `RecordRun` only (119).

## 9. Not posting the reply twice

Today `agent_prompt.tmpl` tells a started agent to comment its plan when it starts and a summary
when it finishes. A prompted agent follows whatever the prompt says. When the action posts its
output, `ApplyTransitionAction` tells the agent to reply in the session instead.
- **`start_session`:**
  - `agentPromptData` gains `PostOutput bool`.
  - With it set, "How to work" replaces the line "When you finish, comment on X with a summary,
    your branch and any pull request" with: "When you finish, reply here with a summary, your
    branch and any pull request. Weaver posts your reply on X as a comment, so don't post it
    yourself."
  - The plan comment at the start stays: it isn't the reply.
- **`prompt_session`, and `end_session` with a prompt:** append to the prompt sent:
  `\n\n(Reply here in the session. Weaver posts your reply on X as a comment, so don't post it
  yourself with add_comment.)`
- The 48 KiB `agentMaxTransitionPrompt` check stays on the prompt as given. The appended line is far
  inside loom's 64 KiB limit.
- **This lives in 120's code, not ADEVT-121's renderer,** which is in progress in another session.
  The 121 session is told about the template change once this lands.

## 10. The loom change

- **In loom (`/home/aidanb/Source/Personal/loom`):**
  - `turnsOf` sets `ij.Text = it.Text` for `transcript.KindText`.
  - The `itemJSON` comment says a text item has `text` too.
  - `internal/web/api.fields` already lists `Item.text?: string` (thinking items and notes use it),
    so the field list doesn't change, only what the field means.
  - The chats' turns (`/turns?of=`) go through the same `readTurns` → `turnsOf`, so the one line
    covers both. A test asserts a text item's `text` on `/turns`.
- **In Weaver:**
  - `web/src/api/loomTypes.ts`'s `Item.text` comment notes it.
  - The E2E loom stub (`test/e2e/stubs/loom/server.mjs`) sends `text` on its text items.
- **Who builds it** (the owner's call): a separate session in the loom workspace, started from this
  one with a self-contained brief (the `turnsOf` line, the `itemJSON` comment, a test). The owner
  merges and releases it as usual.
  - The Weaver plan doesn't wait for it: its tests use a fake loom, and the E2E stub sends `text`.
  - Running against a real loom needs that release.

## 11. Tests

- **Service** (`transition_output_test.go`, with fake loom, repositories and comment poster):
  - **Recorder:** flag off; each outcome; `noop` and `close_requested` without a final prompt
    record nothing.
  - **Finding the turn:** `started`; `prompted` from `Ready`, `Running` and `Prompting`; a
    `close_requested` before and after `close_prompt_sent_at`; skipped `task`/`peer` turns; paging
    back; the 5-page bound; a `partial` turn.
  - **Turn end:** a later turn; `Ready` with a newer `since`; `since` equal to `since_before`;
    blank `since`; `Prompting` keeps waiting.
  - **Output:** text after the last steps item; several text items; thinking skipped; an error
    note; an empty reply; a missing `text` field; `truncated`; the cut and the fence closing.
  - **Failures:** timeout (and a reply found after it, which is still posted); ended row; loom
    `ErrNotFound`; paused; dropped final prompt; bot missing or not a member; item gone.
  - **Exactly once:** decide then crash, so delivery reuses the ID; a comment that already exists;
    a duplicate-key insert; `Decide` on a settled run; a merged turn.
  - **Budget:** the run stops when the budget is spent.
- **Close hold** (`agent_session_close_test.go`): held while `Ready` with a pending run; not held
  when `Running`, without a hold, or past the cap; a lookup error is not held.
- **Prompt:** `agent_prompt_test.go` covers the `PostOutput` template line, and the transition
  tests cover the appended line for prompt and end actions and its absence when the flag is off.
- **Repository:** follow the package's existing pattern for query tests.
- **Config:** `LOOM_TRANSITION_OUTPUT_TIMEOUT` parses, defaults to 30m and rejects a bad duration.
- **E2E (my call):**
  - The full flow (move an item, the agent replies, the comment appears) needs 119's trigger, so
    that spec lands with 119.
  - This work leaves the loom stub able to serve a scripted reply turn with `text`, and 119's spec
    asserts the comment.

## 12. Docs

- `docs/ARCHITECTURE.md`: the `loom.transition_outputs` task beside `loom.sync` and `loom.close`.
- `api/internal/workers/CLAUDE.md`: the budget rule's example list names `loom.transition_outputs`.
- `.env.template` and `README_DEV.md`: `LOOM_TRANSITION_OUTPUT_TIMEOUT`. No compose change is
  needed, since the default applies.
- A short note on ADEVT-119 describing the recorder's signature and the "call it for every
  dispatch" contract.

## 13. Left to the builder

- The migration number at merge time.
- Exact SQL, the Go structs that decode loom's turns (only the fields above), and the names of
  private helpers.
- How the worker assembles `WorkItemService`'s options.
- Log fields and levels. Every settled run logs its run ID, state and reason.

## 14. Owner decisions after the final review (2026-12-07)

The whole-branch review found three gaps. The owner chose the rules below, and they override anything above that disagrees.

### 14.1 The timeout counts idle time only

- A run times out only while loom shows the session idle.
- With loom's status in hand (`waitOrPaused`):
  - A session at rest (Paused, Recoverable) fails as before.
  - Otherwise, when the status is not Running, Loading or Prompting, and now is after `max(run.CreatedAt, loom's since) + Timeout`, the run settles `timed_out`. Its reason is `no reply after the session sat idle for <durationWords(Timeout)>`.
- Running, Loading and Prompting never time out: the agent is working, starting, or waiting on an answer.
- A wait without loom's status never times out; the run waits for the next pass. That covers a store or loom read error, a session not yet in loom, and a close before its final prompt.
- An unparseable `since` counts from `run.CreatedAt` alone.
- `LOOM_TRANSITION_OUTPUT_TIMEOUT` keeps its name and its 30m default. It now means idle time.

### 14.2 Questions go through the question tool

- With `.PostOutput`, the start prompt's line `- Ask your questions here, in this session: they appear on the item's Agent tab in Weaver.` becomes `- Ask your questions with the AskUserQuestion tool, never in a plain reply: they appear on the item's Agent tab in Weaver, and a plain reply ends your turn and is posted on {{.DisplayID}} as your output.`
- `postOutputNote(displayID)` becomes `"\n\n(Reply here in the session. Weaver posts your reply on " + displayID + " as a comment, so don't post it yourself with add_comment. Ask any question with the AskUserQuestion tool, not in a plain reply.)"`.
- The question tool keeps the turn open while loom reports Prompting, so the turn's last reply is the summary. Under 14.1, a Prompting session never times out.

### 14.3 One posting action per transition

At most one action on a transition has `post_output_as_comment` set. Every action targets the item's one session, so this removes the same-second race between two runs.

`TransitionActionService`:
- **Create with the flag omitted:** the flag is true only when no other action on the transition has it, and false otherwise.
- **Create with the flag true, or Update setting it true, while another action on the transition has it:** 400 with `model.NewKeyedError(model.ErrValidation, "transition_action_post_output_taken", "Another action on this transition already posts its output as a comment.", nil)`.
- An action counts whether or not it is `enabled`, matching what the admin sees in the list.

The admin form:
- Mirror the rule in `web/src/utils/transitionActions.ts` as `postOutputTaken(actions, editingId): boolean`.
- A new action's toggle starts on only when no other action posts.
- While another action posts, the toggle is off and disabled, with the hint `admin.workflowActions.postOutputTaken` ("Another action on this transition already posts its output.").
- `errors.transition_action_post_output_taken` and the hint are in `en.json` and every other locale file.

Existing rows with two flagged actions are left as they are, with no migration.
