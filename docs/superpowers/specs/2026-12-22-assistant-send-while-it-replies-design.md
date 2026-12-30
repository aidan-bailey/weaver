---
status: approved
item: ADEVT-608
---

# Assistant: send while it replies, Stop, and what it is doing

Batch 3 of ADEVT-608: ADEVT-613 (backend: a message mid-turn in three modes, and stop a turn),
ADEVT-614 (panel: send while it replies, Stop, waiting messages) and ADEVT-622 (show what it is
doing). Each item has its own description and acceptance criteria in Weaver; this document fixes
how they fit together and the choices they leave open. A choice the owner made is marked
**Decided**; one made here is marked **Call**, with what it costs if wrong.

It builds on the spike (ADEVT-612): `api/internal/assistant/runner/testdata/SPIKE.md`, section
"Mid-turn messages and interrupt". Where this document says "the spike", it means that section.

## Why

While the assistant replies, its box is locked: no second message, no way to stop. And while it
works, the panel shows only "The assistant is working…" until a tool finishes, so a slow tool call
looks like a stalled reply.

The cause is in three layers:

- The runner (`api/internal/assistant/runner`) holds one in-flight flag per conversation,
  refuses a second line while it is set, and can stop a turn only by killing the process.
- `AssistantService.send` refuses a send while a turn runs, and a send resets the turn's state
  (generation, partial text, pending approvals), so lifting the refusal alone would wipe the
  running turn.
- No event announces a user message, and no event sets "a turn is running" in the browser, so a
  second tab on the same chat shows the reply but not the question until it reloads.

## Goals

- The box stays open while a turn runs. A message can be sent in each of three modes, and the
  turn can be stopped; the chat and its process stay.
- Waiting messages are one list, held by the API, shown the same in every tab and after a reload.
- A message, once accepted, is never lost and never shown twice.
- The panel shows what the assistant is doing: each running tool's summary, or that it waits for
  an approval.

## Non-goals

- Editing a waiting message and recalling the last one (ADEVT-623, batch 5).
- Mid-turn messages during a run (see Runs).
- Any change to the agent chat's behaviour. It shares the box, the Send menu and the waiting rows.

## Anti-goals

- A second tab that disagrees with the first about what is waiting.
- A write tool that runs twice because a turn was stopped.
- A message that waits forever because the runner lost track of whether the process is free.

## Constraints

- **Decided (ADEVT-608):** the three modes are next step (the default, Enter), now (Ctrl+Enter) and
  when finished (Send menu). Stop interrupts on its own; anything waiting goes in next. The default
  mode is one user preference, `chat_send_mode`, shared with the agent chat. Only a held message
  can be cancelled.
- **No breaking API change:** a send without `mode` behaves exactly as today, including the 409
  `assistant_turn_in_flight` while a turn runs.
- The runner and the API are separate containers and can be upgraded apart. Nothing checks their
  versions against each other but `Status.ToolSets`.
- `assistant.Event` (`api/internal/assistant/types.go`), `web/src/api/assistantTypes.ts` and
  `test/e2e/stubs/assistant/server.mjs` change together: nothing compiles across the three.
- `api/CLAUDE.md` has 262 bytes of its budget left: no rule is added there; a guide in
  `docs/claude/` carries what a future session needs.
- Since ADEVT-1608 (on `main` from 2026-12-23) routes are registered in `newRouter`
  (`api/cmd/server/router.go`), and every route must be listed for agent users: each new route
  here goes in `agentClosedRoutes` (`api/cmd/server/agent_routes.go`; the assistant is closed to
  agent users by design) and raises the count in `TestRouter_BuildsAndWalks`. Guide:
  `docs/claude/agent-users.md`.

## Approaches

1. **The API keeps the waiting list and hands Claude Code one line at a time; now is Stop, then
   the message (chosen).** Every mode and Stop is built from the two things the spike showed in
   the most runs: a plain user line with a `uuid`, and the interrupt control request. The list is
   a table, so it survives a restart, is the same in every tab, and a held message can be
   cancelled, promoted and (batch 5) edited.
2. **Claude Code does the modes** with the user line's `priority` (`now`, `later`). Least code, but
   `priority: now` called a stopped tool again in five of five mid-call runs; a held message could
   not be cancelled or edited (`cancel_async_message` is not confirmed); the order of two waiting
   lines is not confirmed; and a held message dies with the process.
3. **The runner keeps the list** in memory. It is lost when the runner restarts, and the API would
   mirror it for the view: two sources of truth.

## What the person sees

```
assistant  ▍ Reading ADEVT-12…
you        also check the migration      Next step · [Send now]
you        then open a PR                When finished · [Send now] [Cancel]
[ type a message…                      ] [Stop] [Send ▾]
```

- **The box** is open while a turn runs. Enter sends in the default mode, Ctrl+Enter (Cmd+Enter)
  sends now, the Send menu offers all three and the default. With no turn running every mode is a
  normal send. These are the shared box's `sendMenu` and `stop` props, as the agent chat uses them.
- **Stop** shows while a turn runs; Escape in the box does the same when no picker is open. The
  reply's text so far stays, with a "Stopped" line under it. Waiting messages then go in, in order.
- **Waiting messages** show under the transcript with their mode. Each has Send now. A held one
  has Cancel. When Claude Code takes a message in, its row goes and it appears in the transcript
  as a normal message, at the point it was read.
- **While an approval waits**, a next-step message is not handed over; its row says it waits for
  the approval. Now and Stop cancel the approval.
- **What it is doing (ADEVT-622):** under the transcript, one live line per running tool with its
  summary ("Reading ADEVT-12…"), replaced by the tool's card when it finishes. While an approval
  waits, the line says it waits for you. With neither, the working line shows as today. All of it
  is back after a reload.
- **The temp chat** has the same box, rows and lines.
- **A runner that cannot do this** (an older image) leaves the box as it is today: locked while a
  turn runs, no menu, no Stop.

## How a message travels

Claude Code is given at most **one line it has not started**. Everything else waits in the API.

| State | Meaning |
|---|---|
| `held` | in the API's list, not yet written to Claude Code |
| `handed` | written to Claude Code's stdin with its `uuid`; not yet `started` |
| (gone from the list) | Claude Code reported `started`: the message is now a transcript row |
| `failed` | the process ended before the message started; the row offers Retry and Dismiss |

- **Next step:** handed at once if nothing else is handed and no approval waits; otherwise held
  until that clears.
- **When finished:** held until the process is free (every line written has ended), then handed.
  Two held messages go one turn after the other, in order.
- **One rule picks the next message,** whenever something changes: the first in list order that
  may go. A next-step message may go when nothing is handed and no approval waits; a
  when-finished message only when the process is free. So a next-step message overtakes a
  when-finished one sent before it, and after a Stop the list empties in its own order.
- **Now** (a new message, or Send now on a row): the turn is interrupted, the message is written
  first, and the rest keep their order. If a line is `handed`, the interrupt carries
  `cancel_queued: true` and that line returns to `held` in its place. A now message interrupts
  once, when it is accepted or promoted; after that it is handed like a next-step message, ahead
  of the others. So a second now before the first was written goes in front of it, and a Stop
  while a now is on its way changes nothing: the turn is already stopping and the message still
  goes.
- **Stop:** the plain interrupt. A `handed` line then starts by itself; held ones follow as the
  process frees.
- **Call: now is "interrupt, then the line", not `priority: now`.** The interrupt did not make
  the model call the stopped tool again (four runs); `priority: now` did (five of five). The line
  is written after the stopped `result`, or at once if the interrupt's `control_response` comes
  and no `result` follows within a short limit (the turn had just ended). Cost if wrong: now is
  two writes where one would do.
- **Call: the waiting list is a table** (a migration), not memory. A message the API accepted and
  then lost in a restart would break "never lost". Cost: one table and its repository.
- **Call: at most 20 waiting messages per chat;** the next is refused. Cost: none known.
- **Call: a waiting message runs on the process as it is.** The check that restarts a process
  whose credential, Context7 value or tool set changed (`retireStale`) applies to a send with no
  turn running, as today, not to a line written mid-turn or delivered when the turn ends. Cost: a
  message sent right after such a change runs on the old process once.
- **Call: when the process ends** (a crash, a close, New chat, the fallback kill) its waiting
  messages become `failed`, not delivered later: delivering later would need the sender's
  credentials again. New chat and close delete them with the chat. One exception: when a now's
  interrupt ends in the fallback kill, that request still holds its sender's credentials, so the
  API sends the now message through the normal send path, on a resumed process.

### When things go wrong

**Call, for all of these: on doubt, never write a message a second time.** A message that may have
been read becomes `failed`, and the person chooses whether to send it again; a write tool that
runs twice is worse than a Retry button. Cost: an occasional Retry for a message that was in
fact read.

| What happens | The message |
|---|---|
| The write to the runner fails or times out, and the runner still has the process | stays `held`; the rule above tries again at the next change |
| The same, and the process is gone | `failed` |
| The runner took the line but its answer was lost | the runner is asked about the line: read or waiting there, it is followed as if the answer had come; never given, it is written again under the same line id |
| Claude Code reports a `handed` line `cancelled` with no `started`, after our own `cancel_queued` | back to `held`, in its place |
| The same, with no `cancel_queued` of ours | `failed` |
| A `result` lists a `handed` line that never reported `started` | it was taken in: a transcript row, as on `started` |
| The process ends before a `handed` line started | `failed` |
| The runner restarts (every process is gone) | every waiting message of its chats is `failed` |
| The API restarts | the table stays. `held` messages stay held. For a `handed` one the API asks the runner, which reports each live process's unfinished lines: still unfinished, it stays `handed`; started meanwhile (the missed events are replayed), a transcript row; unknown to a process that still runs, written again under the same line id; the process gone, `failed` |

- **The turn's opening line** (a plain send, already a transcript row) is followed like a handed
  line but is never taken back. A Stop or a now that arrives before it has `started` (a new
  process is still starting) waits for that, then acts.
- **Retry** on a `failed` row is a route, `POST …/waiting/{id}/retry`: the API renders the kept
  message again with the caller's credentials, removes the failed row and sends it as a next-step
  send (a normal send when nothing runs). If the message has a line id the runner is asked first, and
  one that was read after all goes to the transcript and is not sent. **Dismiss** is the cancel route.

## The runner

- **Lines carry a `uuid`** (the transcript row's id for a plain send; for a waiting message one
  made at each hand-over, see "What the probe changed"), and the runner follows each by Claude Code's `command_lifecycle` (`queued`, `started`,
  `completed`, `cancelled`). The process is busy while any line it wrote has not ended. A line is
  also released by the `result` that lists it in `user_message_uuids`, and by the process
  ending, so a failed turn cannot leave the conversation busy for ever.
- **A `result` ends one turn, not the work.** `turn_done` says whether the turn was stopped
  (`terminal_reason` `aborted_streaming` or `aborted_tools`, read before `is_error`) and whether
  the process is now free. A stopped turn is not an error.
- **Interrupt:** a new runner route writes the control request, with `cancel_queued` when asked,
  and waits for its `control_response`. With none in 5 seconds (the slowest recorded was 395 ms)
  it falls back to today's kill; the chat resumes on the next send, as after a crash.
- **Approvals on an interrupt:** the runner closes waiting approval cards itself, after the
  stopped `result`, never before the interrupt is written (closing a card answers Claude Code
  with a deny, which must not arrive first).
- **The idle timer** is armed when the process is free, not on the first `result`.
- **Call: "Approve for this chat" survives a Stop.** The person chose it for the chat, and Stop
  no longer ends the process. Cost if wrong: a later write in that chat runs without a card.
- **A capability, `steer`,** in the runner's `Status`. The runner accepts a line mid-turn only
  when the request asks for it, so an old API still gets today's 409.
- Parser tests replay the spike's fixtures; the fake `claude` in the manager's tests learns to
  read a line and a control request while a turn runs.

## The API

- **Send** (`POST …/messages`, both the General route and the per-chat one) takes `mode`.
  Without it: today's behaviour. With it and no turn running: a normal send, 201 with the stored
  message. With it and a turn running: 202 with the waiting message `{id, text, mode, state,
  tags?, picks?, skill?}`. Tags, picks, the skill and the page context are rendered into the
  line's text when the message is accepted, as for any send, and kept with it.
- **New routes,** each for both route families: `POST …/interrupt` (200 `{interrupted}`, false
  when nothing runs), `POST …/waiting/{id}/cancel` (204; 409 `assistant_message_not_held` unless
  `held` or `failed`), `POST …/waiting/{id}/now` (200; 409 `assistant_message_not_waiting` unless
  `held` or `handed`), `POST …/waiting/{id}/retry` (as a send answers; 409 unless `failed`).
- **The conversation view** gains `waiting` (the list, in order), `running_tools`
  (`{tool_use_id, tool, summary}`, in start order) and `can_steer`.
- **New events.** `user_message` carries a stored user message, and the waiting message it was, if any (`waiting_id`); `waiting` carries the whole
  list. Both are snapshots a tab can apply twice without harm, so they need no place in the
  runner's sequence. `turn_done` gains `stopped`. A stopped turn always leaves a stored assistant
  message marked `interrupted`, announced like any reply: it holds the reply's text so far, or
  no text when there was none (stopped during a tool, or before the first word), and the panel
  draws "Stopped" under it either way.
- **A plain send's message is stored before the runner is called** and removed if the call
  fails, so a fast reply cannot sort before its question.
- **Bookkeeping.** "A turn is in flight" now means the process is not free or a message is
  being handed; the tab list's flag follows it. The turn generation, the run mark and the
  attention judge are touched only when a turn starts from a free process, which includes the
  delivery of a held message. **Call:** a busy stretch is judged for attention once, when the
  process becomes free, on its last reply; a stretch that ended in a Stop is not judged. The
  panel and the tab list go idle at the same moment, not at an earlier `turn_done`.
- **New error keys,** in every locale: `assistant_send_mode_invalid`,
  `assistant_steer_unavailable` (an older runner, or a run), `assistant_message_not_held`,
  `assistant_message_not_waiting`, `assistant_waiting_full`.

## Runs

**Call: a run's turn takes no mid-turn message and has no Stop in the box.** A run answers its
approvals by the unattended rule while its turn is the current one, and requeues on a busy chat;
steering it would need rules for both. While a run's turn is in flight `can_steer` is false; a
send without `mode` is refused as today (`assistant_turn_in_flight`), and a send with `mode`, an
interrupt, a Send now and a Retry are refused with `assistant_steer_unavailable`, which is also
what a tab that still shows Stop gets. Dismissing a `failed` row works at any time. Cost if
wrong: a person watching a run must wait for it or stop the run where runs are stopped today.

## The panel

- `AssistantInput` passes `sendMenu` and `stop` to the shared `MessageBox` when `can_steer`, and
  no longer passes the turn as `busy`. A mid-turn send draws a `sending` row at once and resolves
  when the API answers.
- **Waiting rows** are the shared `WaitingRows`. Its row type moves out of the agent chat's
  module into a neutral one; the assistant maps the view's list and its own unsent sends to rows.
  The agent chat's own rules (`agentSends.ts`) are not reused: they exist to reconcile loom's
  list with the browser's memory, and the assistant's list is the server's.
- **Events:** `user_message` adds the bubble and marks the turn running (this also fixes the
  second tab today); `waiting` replaces the list; `tool_started` and `tool_finished` drive the
  running lines; a pending approval, which the transcript already knows, drives the approval line.
  **Call:** while an approval waits, only the approval line shows. The tool it gates has already
  been announced as started, and the approval event does not say which tool it is, so its
  running line would be false. Cost: a second tool truly running beside it is hidden for the wait.
- **Call: the shared menu's two hints that say "the agent" are reworded for both chats** ("Read
  at the next step", "Idle: every mode sends at once."), in every locale, and the E2E that
  asserts the old text follows. Cost: none known.
- New strings for Stop's result ("Stopped"), "waits for the approval", and the approval line.

## Tests

- **Runner:** the parser against the spike's fixtures (a stopped `result`, the lifecycle of a
  joined, a waiting and a dropped line, the `control_response`); the manager with the extended
  fake (a line mid-turn, an interrupt, the kill fallback, an approval closed after the stop, the
  idle timer).
- **Handler** (the entry point a client hits): each mode while a turn runs, what reaches the
  runner and what is stored; an interrupt ends the turn, the next send works, a pending approval
  is cancelled; a held message is delivered when the turn ends and never after a cancel; no
  `mode` during a turn is still 409; an older runner (no `steer`) refuses with
  `assistant_steer_unavailable`; the view after each.
- **Web units:** the transcript rules for the new events, the running lines and the row mapping.
- **E2E** against the assistant stub, which gains the interrupt, mid-turn lines, a tool that can
  be held open, `tool_started` on its approval path, and a switch for "no `steer`": the three
  modes, Stop, cancel and Send now, two pages on one chat, a reload mid-tool, an approval wait,
  the temp chat, and an older runner. The specs' "the input is enabled again" signal for a
  finished turn is replaced, since the box no longer locks.

## A short probe first

The design avoids most of what the spike left unconfirmed, but rests on four arrangements no run
covered. **Call: the plan's first task records them** with the spike's harness, at most 25 short
Haiku turns on the owner's account, and adds what it finds to `SPIKE.md`:

1. a Stop before the turn's first text (the model still thinking);
2. an interrupt followed at once by a line, and by a line after the stopped `result`;
3. an interrupt with `cancel_queued: true`, then the dropped line written again;
4. what Claude Code reports for a line with a `uuid` whose turn fails (not signed in).

If one of them behaves otherwise, the runner section changes before it is built, and the owner
hears of it if it changes what the person sees.

### What the probe changed (2026-12-30)

All four ran, on Claude Code 2.1.358 (24 Haiku turns); the record is in `SPIKE.md`, "Four
arrangements for the assistant's send modes". Three of the design's assumptions held: a line after
an interrupt runs in its own turn and the stopped tool is not called again; a failed turn's `result`
lists its line; `cancel_queued` together with an opening line drops both, so waiting for the opening
line to start is right. Two things are new:

- **A line written again needs a new `uuid`.** Claude Code ignores one it has seen, with no output,
  so a message taken back by a now and written again under its own id would wait for ever. The
  table keeps a line id beside the message's id, made anew once the last one was dropped
  unread (see "What the building changed"). Nothing the person sees changes.
- **After a Stop before the first word, the next turn may also do what the stopped message asked**
  (three of three runs, Haiku). The stopped message stays in Claude Code's conversation. This is
  Claude Code's own behaviour and is built as it is; the owner is told, since the person sees it.

### What the building changed (2026-12-30)

The design said "on doubt, never write a message a second time" and left open how a doubt is
settled. Built, that is one rule and one question; nothing the person sees changes, except that a
Retry of a message which was read after all sends nothing.

- **The rule:** a waiting message keeps its line id until the runner says that line was dropped
  unread, and a message with a line id is never written under another. Claude Code ignores a line id
  it has finished, so the same id twice is safe; two ids are not.
- **The question:** the runner remembers the lines a chat was given, across the chat's processes, and
  a new runner route says what became of one. It is asked after a send that got no answer and before
  a Retry. So a message shown `failed` by mistake costs nothing.
- **What stays open:** if the runner itself restarts in the middle of a reply, its memory is gone, and
  a Retry of that message has Claude Code read it again: the restart cut the turn that read it.

## Left to the builder

The table's columns and the events' field names; how the runner tells the API that the process
is free; the fake `claude`'s script words; where the running lines sit in the list component; the
guide's name in `docs/claude/`.
