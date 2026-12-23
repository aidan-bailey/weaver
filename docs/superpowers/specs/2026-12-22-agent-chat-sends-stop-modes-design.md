---
status: implemented
item: ADEVT-608
---

# Agent chat: a sent message shows at once, Stop, and three send modes

Batch 1 of ADEVT-608: ADEVT-610 (a sent message shows at once) and ADEVT-617 (Stop and the three
send modes). Each item has its own description and acceptance criteria in Weaver; this document
fixes how they fit together and the choices they leave open. A choice the owner made is marked
**Decided**; one made here is marked **Call**, with what it costs if wrong.

## Why

The loom agent's chat in the dock doesn't feel immediate, and it is the lag ADEVT-608 was opened
for.

- Nothing is drawn when you send. `ReplyBox` waits for the POST, then clears the box; the message
  shows only when loom's transcript holds it and Weaver reads it.
- A message sent while the agent works is held by loom until the turn ends, and is invisible until
  then, which can be minutes.
- There is one way to send (held until the turn ends) and no way to stop a turn short of pausing
  or killing the session.

Loom has since gained what the chat needs (ADEVT-615, 616, 619): an interrupt, a `mode` on send, a
list of undelivered messages on the session, a cancel for a held one, and a stream. Weaver relays
loom's session object and the send body unchanged, so the list already reaches the browser; the
web ignores it.

## Goals

- A sent message is on screen and the box is empty before the server answers. It is never lost
  and never shown twice.
- While the agent works, a message can be sent in each of three modes, and the turn can be
  stopped.
- Messages the agent has not read yet show under the transcript with their mode, on every device
  and after a reload. A held one can be cancelled or sent now.
- The parts of the message box this needs (the Send menu, Stop, the waiting rows, the default-mode
  preference) are built once, in the shared box, so the assistant panel (ADEVT-614) reuses them.
- Against a loom without the new routes, the chat works as it does today, plus the sent message
  showing at once.

## Non-goals

- The assistant panel's modes and Stop (ADEVT-613, 614: batch 3).
- `@` tags, `/` commands and attachments in the agent chat (batch 4); drafts that survive a reload,
  recall, and editing a held message (batch 5).
- Any change to loom. Two gaps in loom are worked around here and tracked there: ADEVT-1806 (the
  `now` mode and promote) and ADEVT-1807 (a `next_step` message in loom's turns).
- Relaying the `notices` loom answers a send with. They are dropped today and stay dropped.
- Converging the two chats' looks.

## Anti-goals

- A message that shows twice: once as a waiting row and once as its transcript turn.
- A session row ended because an older loom answered 404 for a route it lacks.
- A Stop that cuts a turn the person did not mean to cut: a "Send now" on a row whose message was
  already delivered must not interrupt the turn that is now reading it.
- A second copy of any box feature in `ReplyBox` or `AssistantInput`.

## What loom gives, and what it lacks

Read from loom's `main` at `916d1e1a` (`docs/specs/web-api.md`, `core/sends.go`, `core/mod.go`,
`session/claudemod/mod/hooks/register.ts`).

| Loom | Behaviour |
|---|---|
| `POST /sessions/{id}/send` `{text, mode}` | `mode` is `when_finished` (default), `next_step`, or `now`, which is **refused** ("now is not available yet"). Answers `{id, notices}`. |
| `Session.undelivered` | `[{id, text, mode, queued, held, failed?}]` or `null`, oldest first; the key is absent from an older loom. `held` means loom still holds it and it can be cancelled. A message leaves the list when its turn starts, when it is attached to a step, when it is cancelled, or, failed, after 10 minutes. Slash commands are never listed. |
| `POST /sessions/{id}/messages/{msg}/cancel` | Cancels a held message; 409 with loom's words otherwise. There is no promote action. |
| `POST /sessions/{id}/interrupt` | `{interrupted, notices}`; `interrupted` is false when no turn ran. 409 with loom's words while an ask or dialog is open, or without a live mod. 503 past 30 s. Held messages run next. |
| `Session.interrupted_at` | When loom last cut the turn; in loom's memory only. |

Two things follow that the items did not foresee.

**`now` does not exist in loom.** **Decided** (Aidan, 2026-12-22): Weaver composes it. It sends
the message held (`when_finished`), then interrupts; the held message goes in when the cut turn
ends. "Send now" on a waiting row is an interrupt. Held messages ahead of it go in first, in
order, and the two calls are not one step. One service method holds the composition so it can
switch to loom's `now` and promote when ADEVT-1806 lands.

**A `next_step` message that Claude reads mid-turn never becomes a turn.** Loom hands it to Claude
as context on the next tool result; its text is not submitted. It leaves `undelivered` and loom's
turns never show it. Only when the turn ends before any tool runs is it submitted as a prompt, and
then it is an ordinary turn. **Decided** (Aidan, 2026-12-22): the browser remembers it. When a
`next_step` message leaves the list and no turn carries it, Weaver keeps drawing it in the
transcript, marked as read mid-turn, from a record in the browser's storage. A reload on that
browser keeps it; another device does not show it, until ADEVT-1807 puts it in loom's turns.

## Approaches

Where the waiting rows come from was the one real choice.

1. **Loom's list, plus a browser record for the gaps (chosen).** Loom's `undelivered` is the truth
   for every message it lists, so rows survive a reload and show on every device. The browser
   keeps a record only where loom has none: the moment before loom answers the POST, a send that
   failed, the short gap between a message leaving the list and its turn being read, and a
   steered message loom's turns never show.
2. **A browser-only record, as ADEVT-610 was written.** It was written before loom had the list.
   It forgets on reload and shows on one device, and ADEVT-617 would then replace it. It survives
   here only as the fallback against an older loom.
3. **Weaver stores agent-chat messages.** A table, a migration and clean-up, to hold what loom
   already holds; and ADEVT-1807 would later replace the one thing it adds. The owner chose the
   browser record over this for steered messages.

## API

All four routes sit under `…/work-items/{itemNumber}/agent-session`, beside `send`. Each asks for
the roles `Send` asks for (`agentWriteRoles`), is refused with `agent_session_closing` while the
session is closing, and writes a server-log entry that never holds message text.

| Route | Does | Answers |
|---|---|---|
| `POST /send` `{text, mode?}` | Sends in `mode`: absent, `when_finished`, `next_step` or `now`. Any other value is 400 `agent_send_mode_invalid`. | 200 `{id, command, interrupted?, refused?}` |
| `POST /interrupt` | Stops the running turn. | 200 `{interrupted}` |
| `POST /messages/{msg}/cancel` | Cancels a held message. | 204 |
| `POST /messages/{msg}/now` | Sends a waiting message now (today: an interrupt). | 200 `{interrupted}` |

**`send`.**
- Without `mode`, loom gets `{text}` exactly as today. With `when_finished` or `next_step`, loom
  gets `{text, mode}`.
- With `now`, the service sends `{text, mode: "when_finished"}`, then reads the session from loom,
  and interrupts **only if the list holds the new id with `held: true`**. A message loom did not
  hold (the agent was idle, or the turn ended first) is already going to Claude, and an interrupt
  would cut the turn that reads it: the answer is then `interrupted: false` and nothing is cut.
  **Call.** *If wrong:* one extra read of loom per `now` send.
- The message is accepted once loom took it: if the interrupt is then refused or fails, the answer
  is still 200 with the `id`, `interrupted: false`, and `refused` holding loom's words (or a plain
  reason for a failure). The message stays held and shows as a waiting row.
- **A slash command takes no mode.** Loom refuses any mode but the default for one ("a slash
  command runs once Claude is idle"), and never lists it. The service applies loom's own rule
  (`parseCommand` in loom's `core/mod_command.go`: the trimmed text starts with `/` and a first
  word of 1 to 128 letters, digits, `_`, `-` or `:`): such a text goes to loom as `{text}`
  whatever `mode` was asked, a `now` never interrupts for it, and the answer says `command: true`.
  The web takes the answer's word for it and holds no copy of the rule. **Call.** *If wrong:* a
  command sent with Ctrl+Enter waits for the turn where the person expected it to cut in.
- `id` is the id loom answered, `""` from a loom that answers none.
- **Call:** the route answered 204 with no body; it now answers 200 with a body. The web app is
  its only caller in this repository (`mcp/` does not call it). A script that checks for exactly
  204 would have to accept 200. The alternative, a second route, would leave two ways to send.
  *If wrong:* such a script breaks; restoring 204 for a request without `mode` is a small change.
- The body is no longer relayed unread: the handler decodes `text` and `mode` and passes nothing
  else on. Loom still judges the text (empty, too long), and its 400 is `loom_rejected` as today.
- The transition-action callers of `loom.Client.Send` send no mode and ignore the id.

**`interrupt`.** Loom's 409 is 409 `agent_interrupt_refused`, with loom's words as `message` (the
model is `agent_session_ask_closed`). Loom's `notices` are not relayed.

**`messages/{msg}/cancel`.** Loom's 409 is 409 `agent_message_not_held`, with loom's words.

**`messages/{msg}/now`.** The service first reads the session from loom and checks that `msg` is
in `undelivered`, not failed, and either `held` or a `next_step` message (which is never held: the
mod keeps it for the turn's next step, and submits it when the turn ends or is cut). Anything else
is 409 `agent_message_not_waiting` and no interrupt: that includes a `when_finished` message loom
has already handed to Claude. This is the guard against cutting a turn that already has the
message. Then it interrupts, with `interrupt`'s errors.

**For both `messages` routes,** the handler checks `msg` is 16 hex digits before anything is sent
to loom (400 otherwise), since it goes into loom's URL path.

**An older loom.** `interrupt` and the `messages` routes never use `relayError`: a 404 from loom
there may be a loom that lacks the route while the session is live. Loom's 404 is 404
`agent_send_modes_unavailable`, and the row is left alone; a session that is really gone is ended
by the session read the page polls. The same holds for the interrupt half of a `now` send (it
becomes `refused`). `send` itself keeps `relayError`: every loom has that route.

**`loom.Client`.** `Send` returns loom's id. `Interrupt` and a message action (`cancel`) are new.
A 503 from the interrupt is the client's ordinary unreachable error.

**The composition.** One unexported service method, used by `send` with `now` and by
`messages/{msg}/now`, is the only place that knows "now" is an interrupt.

## Web

### The message's life

A message sent from the agent chat passes through these states. Rows 1 to 4 are drawn after the
turns, inside the transcript's scroll pane, oldest first; row 5 is drawn in the transcript itself.

| # | State | Where it is known | What the row shows |
|---|---|---|---|
| 1 | Sending | The browser: the POST is out | "Sending…" |
| 2 | Not sent | The browser: the POST failed | The error, **Retry**, **Dismiss** |
| 3 | Waiting | Loom's `undelivered` | Its mode; **Send now** while a turn runs; **Cancel** when `held`. A `failed` entry shows loom's reason, **Retry** and **Dismiss** |
| 4 | Handed over | The browser: it left the list, and its turn is not read yet | The text, no mark |
| 5 | Read mid-turn | The browser's storage | The text, marked "read while the agent was working" |

The rules:

- **Send** draws row 1, empties the box at once (text typed since stays) and scrolls the pane to
  the end, wherever it was scrolled. The box's `onSend` resolves true as soon as the message is
  drawn: the POST runs outside the box, so it finishes even if the box unmounts.
- **The POST failing** makes it row 2. The text is not put back in the box: the row holds it.
  Dismiss drops the row. Retry sends it again in the same mode, except after a refusal by loom
  (a 409): there the row shows loom's words and offers **Send when finished**, the one mode every
  session takes. That covers a session whose mod predates send modes on a loom that has them:
  loom refuses `next_step` there with words that say to pause and resume it. **Call.** *If wrong:*
  a person who wanted the same mode again has to type the message again.
- **A POST that failed without an answer** (a timeout, a dropped connection, a 5xx) may have
  reached loom. If loom's list then shows an entry this browser has not seen, with the same text
  and mode, the row becomes that entry's row 3 and loses its Retry, so a retry cannot deliver it
  twice. **Call.** *If wrong:* an identical message from another device, sent in that moment,
  clears a row whose send really failed.
- **The POST succeeding** gives the message loom's `id`. From then on it is drawn from loom's list
  whenever the list holds that id (row 3), and from the browser's record otherwise (row 4). It is
  never drawn from both. The session view is read again at once, and so are the newest turns.
- **The browser keeps a record only of messages it sent.** Loom's list also holds messages from
  other devices and from the `loom` CLI; those are row 3 while loom lists them, without a sender's
  name, and are not followed after they leave the list. The list says nothing of who sent a
  message, and a CLI message's turn is not the person's. **Call.** *If wrong:* a `next_step`
  message sent from a second browser, and read mid-turn, shows only in the browser that sent it,
  which the owner's decision already accepts for another device.
- **A message this browser sent leaves loom's list** (or the first view after the POST no longer
  lists it). It is row 4 until a turn of the person's carries it: a `you` turn that began after
  the message was queued and whose text contains the message's text (a turn whose text loom cut:
  the message's text starts with it). Matching by text is needed because loom's turns carry no
  message id; it is confined to this short window. Several messages that waited through one turn
  may land in one turn, so one turn may carry several.
- **Giving up on a turn.** When a turns read that began at least 5 seconds after the message left
  the list has landed without such a turn, the wait is over: a `next_step` message that had not
  failed becomes row 5 and is written to the browser's storage; any other is dropped.
- **Row 5 is final.** It is never matched against turns again. It is drawn after the last loaded
  turn that began at or before the message was queued, and only in the conversation it was sent
  in. It is not drawn while that turn is on an earlier page that is not loaded.
- **Cancel** removes the row once loom confirms. **Dismiss** of a failed entry hides it in this
  browser; loom drops it after 10 minutes.
- **A slash command** is never listed by loom and runs when the session is free. Its row is
  dropped when the POST answers `command: true`, as a sent command behaves today.

**Call:** the 5-second wait, and matching by containment. *If wrong:* a turn that takes longer
than that to reach loom's transcript shows a `next_step` message twice, once marked and once as
its turn; a message whose text is contained in an unrelated turn that began in the same window is
dropped early. Both go away with ADEVT-1807.

**Known limits, accepted.** A message this browser sent and another device or the CLI then
cancelled shows as row 4 for up to the 5 seconds before it is dropped. Loom's own limit stands:
Claude reads a `next_step` message but may treat it as tool output and not act on it.

### Where the browser's record lives

- Rows 1, 2 and 4 live in memory, in one store keyed by Weaver's agent session id, outside any
  component. A switch of item and back, or the box unmounting while loom loads, keeps them. A
  reload forgets rows 1 and 2; row 3 comes back from loom.
  **Call:** a module-level store, not the dock's context where the reply draft is kept, because
  the Inbox's answer box has no dock draft and the POST must outlive the component.
- What must outlive a reload lives in `localStorage`, per agent session: each `next_step` message
  this browser sent that loom accepted (its id, text, queued time and conversation), from the
  moment loom accepts it, so a reload while it waits still follows it; and whether it has become
  row 5. It is capped per session, pruned when old, and cleared at sign-out. **Call:** the cap
  (the newest 100 per session) and the age (30 days).
- The rules above are pure functions of the record, loom's list and the loaded turns, in a module
  free of `@/api/client`, so Vitest covers them.

### The shared box

`MessageBox` gains, each as a prop its wrapper sets:

- **A Send menu.** A caret beside Send opens it. It lists the modes the chat offers; picking one
  sends in that mode. Under a divider, "Enter sends" chooses the default mode. The Send button and
  Enter send in the default mode; Ctrl+Enter (Cmd+Enter on a Mac) sends in `now`. `onSend` gains
  the mode.
- **Stop.** A button beside Send while the host says a turn is running. Esc in the field does the
  same when no picker is open, and the event stops there. The button is disabled while the call is
  out.
- **The waiting rows** are a component of their own beside the box (`components/chat/`), which the
  agent chat draws in the transcript's pane and the Inbox's answer box draws above the box. The
  assistant panel will draw the same component in batch 3.

```
 agent   …running the tests
 you     also check the migration            Next step · Send now
 you     then open a PR                      When finished · Send now · Cancel
 you     and tag me                          Sending…
 you     fix the typo            Not sent: loom is unreachable · Retry · Dismiss
┌───────────────────────────────────────────┐
│ Reply to the agent…                       │  [Stop] [Send ▾]
└───────────────────────────────────────────┘
                                        ┌──────────────────────────────┐
                                        │ Next step             Enter  │
                                        │ Now              Ctrl+Enter  │
                                        │ When finished                │
                                        ├──────────────────────────────┤
                                        │ Enter sends:  Next step  ▾   │
                                        └──────────────────────────────┘
```

**Call:** the menu shows whenever the loom has send modes, also while the agent is idle, where
every mode sends at once and the menu says so in one muted line. That keeps the default-mode
setting reachable. Stop shows only while the session's status is `Running`. *If wrong:* a menu
that looks pointless on an idle agent; hiding it then is a one-line change.

**Call:** "Send now" on a row shows only while the status is `Running`; loom refuses an interrupt
while an ask is open, and with no turn running there is nothing to cut.

### The agent chat

- `ReplyBox` sets the box to empty on send, offers the menu and Stop when the session's loom has
  send modes, and hands each send to the store.
- **The loom has send modes** when the session object has the `undelivered` key (an array or
  `null`). Without it there is no menu, no Stop and no row 3: the box sends as today, with no
  `mode`, and the message is row 1, then row 4 until its turn is read, with no 5-second limit (on
  such a loom every message becomes a turn).
- **Stop.** `interrupted: false` shows one muted line under the box ("the agent wasn't working").
  A refusal shows loom's words there. After a stop, the transcript shows a muted line, "turn
  stopped", after the last turn that began at or before `interrupted_at`, for as long as loom
  reports that time, **unless that turn already ends in loom's own "interrupted" note**. Loom's
  turns draw that note when Claude writes its interruption marker; whether the mod's abort writes
  one is not verified, so the line fills in only where the note is missing and the stop never
  shows twice. **Call.**
- **A session whose mod predates send modes**, on a loom that has them, still has the
  `undelivered` key, so it gets the menu and Stop; loom refuses `next_step` and the interrupt
  there. The refusals show as loom words them (the not-sent row above, the line under the box for
  Stop). Nothing in the session object tells the web beforehand.
- **The Inbox's Approve button** sends its fixed text as today, with no mode and no row.
- **A `now` send that comes back with `refused`** shows loom's words under the box; the message
  stays a waiting row.
- **Roles and closing.** A role that can't answer the agent has no box, so no menu and no Stop,
  and sees the waiting rows without their buttons. While a close is under way the rows' buttons
  are disabled with the box.
- **Another namespace's item.** Every new request and every invalidation carries the pane's
  namespace through `paneNamespace`, as Send does.
- **The Inbox's answer box** gets the same box and draws rows 1 to 3 above it. It has no
  transcript, so no rows 4 and 5.

### The default mode

A user preference, `chat_send_mode`, through the existing preferences API: `next_step` (the
default when unset or unreadable), `now` or `when_finished`. Both chats read it. The new value is
kept in local state until a reload, as the web rule on preferences asks. When a chat does not
offer the stored mode, Enter sends in `next_step`, and on a loom without modes with none.

## Tests

- **Go, through the chi router** (`api/CLAUDE.md`'s pattern): each mode reaches loom with that
  mode; `now` sends held and then interrupts, in that order, and answers `refused` when the
  interrupt is refused; a `now` for a message loom did not hold does not interrupt; a slash
  command goes without a mode in every mode and answers `command: true`, and a text that opens
  with a path keeps its mode; a request without `mode` reaches loom as `{text}`; an unknown mode
  is 400; each new route's roles and its closing refusal; `messages/{msg}/now` for a message no
  longer listed, or a `when_finished` one no longer held, does not interrupt; a malformed `msg`
  reaches loom never.
- **Go, pinned by name** for the 404 rule: an interrupt, a cancel and a send-now against a loom
  that answers 404 leave the session row live.
- **Go, `loom.Client`** against `httptest`: the id, the interrupt's body, the message action's
  path and its 409.
- **Vitest** for the pure rules: which row a message is in for each combination of record, list
  and turns; the turn match (contained, cut, began before the message, several in one turn); the
  5-second rule; another sender's entry never followed; a failed send adopted by a matching new
  entry; the stop line beside loom's note; the storage cap and pruning; the preference's fallback;
  the capability check.
- **E2E against the loom stub**, in a new spec beside `agents-dock-live.spec.ts`: the box is empty
  and the row drawn with the send held back; a message sent mid-turn waits, then is replaced by
  its turn exactly once; a failed send shows the error and Retry; sending while scrolled up brings
  the row into view; each mode reaches loom with that mode; Stop ends the turn, the transcript
  says so and the next message works; a held message is cancelled, another is sent now, and a held
  one still shows after a reload; a `next_step` message read mid-turn stays in the transcript,
  marked, across a reload; against a stub session without the routes there is no menu and no Stop
  and a plain send works; a pane of another namespace sends each mode to that namespace
  (`agents-dock-namespace.spec.ts`).
- **The loom stub** (`test/e2e/stubs/loom/server.mjs`) gains: `mode` on send and its `{id}`; the
  `undelivered` list; cancel; interrupt with `interrupted_at`; a control that delivers a waiting
  message as a turn or as a step (no turn); a control that makes a session answer as an older loom
  (no `undelivered`, 404 for the new routes); and what it records of each send for assertions. It
  changes a session only when loom would, as `test/e2e/CLAUDE.md` asks.
- **Strings** in every locale; new error keys in every locale file.

## Docs

- `docs/ARCHITECTURE.md`: the agent chat's send path, the four routes and the browser's record.
- A guide in `docs/claude/` for the message's life and the two loom gaps, listed in `INDEX.md`.
- The three `CLAUDE.md` files have under 400 bytes of headroom each. New rules go in the guide;
  an existing rule gains at most a link, and the 404 rule's new tests are named in the guide.
- `README`-level API notes for `send`'s new answer, where the API is documented.

## Left to the builder

- Names of components, hooks, store, routes' handlers and i18n keys; the server-log action names.
- How the menu, Stop and rows look within each chat's existing `look`; the rows' handling of long
  text.
- Whether the turn match uses loom's `queued` against the turn's `at`, or the newest turn held
  when the message was first seen; either satisfies "a turn that began after the message".
- The stub controls' shapes.
- Whether the row for a `now` send says "Now" while loom lists it as `when_finished` (the browser
  knows what it sent; another device does not).
