---
status: implemented
item: ADEVT-1418
---

# Agent chats, the third batch: one status vocabulary, loom's own word, and the dock's top line, pin and ways to the workspace

The third batch of ADEVT-1418: ADEVT-1433 and 1434 (which finish ADEVT-1419), and ADEVT-1428,
1430, 1436 and 1437. Each item has its own description and acceptance criteria in Weaver; this
document fixes how they fit together and the choices they leave open. The first cut
(`2026-12-16-agent-chats-first-cut-design.md`) split what waits on the user in two groups and added
the line that says when the dock shows another item than the page; the second batch
(`2026-12-17-agent-chats-closing-design.md`) made closing short. Both are on `main`.

The owner asked for the batches to be built without a round of questions, so every choice below
that the items leave open is marked **Call** and listed in the final report with what it costs if
wrong.

## Why

Two things still cost attention each time the user looks at an agent.

**What the agent is doing is told in four vocabularies and three colour tables.** The session
badge has nine states, a chat's marker in the dock four, a chat's status on the Agents pages four
others, and the graph four marks, where "waiting" also covers an agent that is asking nothing.
Loom already sends an exact word for each session ("Asks you", "Flow asks", "Waiting", "Not
started"), and Weaver drops it: an agent waiting on a job reads "Working", one never started
reads "Paused", and "Your turn" reads as a call to act for an agent listed under "Other agents".

**Where the dock is, and how to get from one view of an agent to another, is implicit.** The top
line names the item and not who the open chat is with. Whether the dock follows the page is a
rule the user has to infer. The Agents tables lead to the item's page, and from a chat in the dock
there is no way to the workspace.

## Goals

- One table gives every session and chat state one of a few meanings, and each meaning one
  colour, everywhere an agent is drawn.
- A session shows loom's own status word where loom sends one; no word reads as a call to act
  unless the agent is in a waiting group.
- The top of the dock says who the open chat is with and what it is doing.
- Following the page is a visible choice the user can turn off.
- An agent in a table, and a chat in the dock, are one click from the workspace.

## Non-goals

- No change to which sessions loom groups as needs-you, and no new verdicts.
- No new graph glyph: the graph keeps its four marks.
- The Feed's "Open session" link keeps its target (the item's page with the dock on the agent).
- No status word on a chat's tab or list row beyond what they show today (a dot with a
  screen-reader word); the visible word for the open chat is the top line's.
- A saved, cross-device preference for the pin.

## Anti-goals

- A status that changes colour between the dock, a table and the board.
- A pin the user cannot see is on, or one that survives into a new tab and surprises them there.
- A table row for someone else's agent that leads to a page that does not show it.
- A breaking API change: the API only gains a field, and one list gains rows it used to leave out.

## Approaches

**Where the meaning of a state lives.** (a) Keep the four modules and align their colours and
words by hand: the smallest diff, and the next state added drifts again. (b) One pure module,
`web/src/utils/agentStatus.ts`, that maps a session and a chat to a meaning, a colour and a word,
with the badge, the markers, the Agents pages' chat status, the indicator and the graph reading
it. (c) Compute the meaning in the API and send it. **Chosen: (b).** The API's states are already
enough to derive every meaning, a server-side meaning would have to be mirrored for the chats
(which the server judges differently), and (a) is how the three colour tables came to be.

**What the status word is.** (a) Weaver's badge word only, with more badge states. (b) Loom's
label as sent. (c) Loom's label mapped to translation keys, with Weaver's own word where Weaver
knows more than loom (starting, closing, ended, can't reach loom), and an unknown label shown as
sent. **Chosen: (c)**, as the item asks: the label is English text from another program, and four
of the nine badge states are Weaver's, not loom's.

**What the pin holds.** (a) One chat: anything that shows another chat takes the pin off. (b) A
mode, "the dock does not follow the page": the dock's own controls (its list, its tabs) still
change what it shows and the pin stays on; only a page's own way in that names an item takes it
off. **Chosen: (b).** A user who pins is triaging agents while browsing, and under (a) every pick
in the dock's list would silently drop the pin.

**Where the pin is kept.** (a) React state: lost on a reload. (b) `sessionStorage`, with the chat
it keeps: this tab, across reloads. (c) A saved preference. **Chosen: (b).** The pin is about the
chat on screen in this tab; a preference would turn following off in every tab and on every
device, for a chat those tabs are not showing.

## Design

### 1. Loom's label through the API (ADEVT-1433)

Loom's session JSON has `label` beside `group` (`groupOf` in loom's `internal/web/fleet.go`):
"Needs you", "Asks you", "Flow asks", "Done", "Waiting", "Your turn", "Not started", "Working",
"Loading", "Deleting", "Paused", "Recoverable", or the name of a status that build does not know.

- `decodeSessionState` (`api/internal/loom/client.go`) reads `label` into `SessionState.Label`.
- A new column `loom_sessions.status_label TEXT`, nullable, with its own migration (the next free
  number when the batch merges). `UpdateState` writes it as it writes `status_since`
  (`NULLIF($n, '')`), in the same statement.
- Every session response gains `status_label` (a string, or `null`): the field goes in
  `agentSessionResponse`, which every list and view embeds. **Additive.** An older loom sends no
  label and the field stays `null`.
- `web/src/api/agentSessions.ts`: `status_label?: string | null` on `AgentSession`.
- The E2E loom stub sends the session's title as `label` today. It sends loom's word instead,
  derived from its `status`, `group` and `verdict` as `groupOf` does; `setStubState` takes an
  optional `label` (a string to send as is, or `null` to send none, as an older loom).

### 2. One vocabulary (ADEVT-1434, and the words of ADEVT-1433)

`web/src/utils/agentStatus.ts`, pure and free of the API client, holds the whole table.

**Meanings and colours.** One colour per meaning, used for the badge, the pill, the dot and the
chat's status alike. `AGENT_BADGE_COLOR`, the indicator's `PILL` keys and `AGENT_CHAT_COLOR` are
replaced by it; `AGENT_DOT` and the pill classes stay as the two renderings of a colour name.

| Meaning | Colour | A session | A chat |
|---|---|---|---|
| `answer` | yellow | group `needs_you`; a close waiting on a question (section 3) | awaits an approval; judged to need the user |
| `finished` | green | group `your_turn` with verdict `done` | judged done, no turn in flight |
| `working` | blue | group `working`; starting | a turn in flight |
| `waiting` | indigo | group `working` with verdict `waiting` | (none) |
| `idle` | gray | group `your_turn`, not done | none of the above |
| `stalled` | gray | group `paused` | (none) |
| `unreachable` | red | a sync error | (none) |
| `closing` | gray | a close under way that is not waiting on a question | (none) |
| `ended` | gray | ended | (none) |

The order of the checks for a session is today's `agentBadge` order: ended, closing, sync error,
starting, then the group. `agentBadge` and the `AgentBadge` states stay (the close rules, the pin
and tests read them); the meaning is a function of the session, not a second state machine.

**Call:** starting turns from gray to blue (it is working), closing from yellow to gray (the item
asks for a neutral colour), and "Your turn" from indigo to gray; indigo now means waiting on
something that is not the user.

**The word of a session** (`sessionWord(session, t)`):

1. Ended, closing, sync error and starting keep Weaver's word ("Ended", "Closing", "Can't reach
   loom", "Starting"): loom's label says nothing about them, or is stale.
2. Else, with a `status_label`: a known label maps to a translation key; an unknown one shows as
   sent.
3. Else (an older loom, or a row not synced since the upgrade): the badge's word, as today.

| Loom's label | Weaver's word | Key |
|---|---|---|
| Needs you | Needs you | `agent.status.needs_you` (existing) |
| Asks you | Asks you | `agent.label.asks_you` |
| Flow asks | Flow asks | `agent.label.flow_asks` |
| Done | Done | `agent.status.done` (existing) |
| Waiting | Waiting on a job | `agent.label.waiting` |
| Your turn | Idle | `agent.status.your_turn` (existing key, new text) |
| Not started | Not started | `agent.label.not_started` |
| Working | Working | `agent.status.working` (existing) |
| Loading | Loading | `agent.label.loading` |
| Deleting | Deleting | `agent.label.deleting` |
| Paused | Paused | `agent.status.paused` (existing) |
| Recoverable | Recoverable | `agent.label.recoverable` |

**Call:** "Your turn" becomes "Idle" in every locale, with or without a label. **Call:** loom's
"Waiting" reads "Waiting on a job": loom's verdict means the agent waits on something that is not
the user (a job, a build, another agent), "Waiting" alone would read as waiting on the user, and
the item names the job case. A session with verdict `waiting` and no label (an older loom) reads
"Waiting on a job" too, since the meaning already tells it apart.

Every place that prints `agent.status.${badge}` prints `sessionWord` instead: the badge, the
board and list pill, the dock list's row status, the rail, the loom tab's screen-reader word, the
tooltip lines ("Agent: Asks you"), the feed, and the folded strip (`DockPin`). The places that
hold only a badge today (the dock list's row, the loom tab) are handed the word and the meaning
beside it. The pill keeps `data-agent-status` as the badge's state (specs read it) and gains
`data-agent-meaning`; the badge and the dock list's status carry `data-agent-meaning` too, so a
test can compare one agent across surfaces.

**The word of a chat** (`chatWord`): awaiting an approval, "Waiting for your approval"; judged to
need the user, "Needs you"; a turn in flight, "Replying"; done, "Done"; else "Idle". The Agents
pages' chat status (`agentChatStatus`) and the dock's markers read the same function, so an
approval says "Waiting for your approval" on the Agents pages too (today "Needs you"), and the
marker for a chat judged to need the user says "Needs you" (today "Needs your answer", which
stays the name of the group). The unread dot is not a status and stays as it is. **Call:** the
dock's busy dot turns from indigo to blue, the colour of working.

**The graph.** The four marks read the meaning: `working` and `waiting` and `closing` draw the
working mark; `answer` the waiting mark; `finished` the finished mark; `idle`, `stalled` and
`unreachable` the stalled mark; `ended` none. So the graph's "waiting on you" covers exactly the
dock's "Needs your answer" group, and an idle agent leaves it. **Call:** the legend's "Agent
stalled" becomes "Agent idle or stalled", since the mark now covers an agent that stopped without
asking; a fifth glyph is not worth a new canvas layer for one state.

### 3. A close that waits on a question (ADEVT-1434)

A closing session waits on the user in one case: the close has sent its wrap-up message, the
wrap-up is not skipped, and loom's status is `Prompting` (`agent.close.step.wrapping_up_prompting`:
"The agent is waiting on a question or permission. Answer it in loom, or skip the wrap-up."). The
row stores loom's status (`status`), and a closing row is still synced, so lists can tell without
the live view.

- `closeWaitsOnYou(session)` in `web/src/utils/agentSession.ts`: closing, `close_step ===
  'wrapping_up'`, not `close_skip_wrap_up`, the wrap-up sent by this close (as `closeStepKey`
  decides it), and `status === 'Prompting'`. `closeStepKey` uses the same test.
- Its meaning is `answer` (yellow) and its word stays "Closing". `waitKind` answers `answer` for
  it, so it joins "Needs your answer" in the dock's list and the rail, with the step's text as
  what is asked. Every other closing session is `closing` (gray) and in no waiting group, as today.
- The server's needs-you list (`needsYouForUserQuery`), which the Feed and both counts read,
  leaves closing sessions out today. It takes this one case in, by the same test on the row's
  columns, ordered with the needs-you sessions. **Call:** this is a list that gains rows, not a
  change of shape; a client that wants the old list filters on `close_requested_at`.
- On the Feed its entry shows the step's text and **Skip wrap-up** in place of the reply box (a
  closing session takes no reply or answer: the API refuses both), and its link to the session
  as today. The Feed's own rules follow: `stillWaiting` keeps the entry while `closeWaitsOnYou`
  holds on the entry's loaded view (it drops every closing session today), `entryBody` gains a
  `closing` case that wins over loom's asks, and `WaitingSession` carries the close columns the
  test reads.
- Loom already groups a `Prompting` session as needs-you, so only the two exclusions on
  `close_requested_at` (in `waitKind` and in the query) hide this row today; nothing new is
  stored. Before the wrap-up is sent, the close moves a `Prompting` session on by itself, so the
  sent wrap-up is the only closing step that waits on a person.

### 4. The top line says who and what (ADEVT-1430)

Under the top line's row, inside the same header, one more row (`data-testid="dock-who"`), small
text, one line at every width:

- a chat: the agent's icon and name (the Assistant's, a Designer's), then its word from `chatWord`
  when it is not "Idle";
- the loom session: the session agent's icon and name when it runs as one, else the robot icon
  and "Agent", then the session's word from `sessionWord`;
- nothing when the dock shows no chat and no session (the agents-only dock with no agent picked).

The name truncates; the word never does, and carries the meaning's colour as a dot before it. The
row is text, not a control, with `aria-live="polite"` on the word so a change of status is
announced once. It changes with the tab because it reads the same `display` the tabs do.

**Call:** a second row, not more in the first. At the dock's narrowest width the first row holds
the ID and up to five icons, and a name and a word there would push the title out; a second row
costs one line of height and is always whole.

### 5. The expand button on every view (ADEVT-1437)

`expandPath` is `workspacePath(item)` for the item the dock shows, on either view, and
`workspacePath(null)` (the bare workspace) for General; `null`, hiding the button, only on the
workspace itself. After the click the dock stays open on the same chat: the workspace's selection
is the route's item, the route effect shows the chat it showed, and on the workspace the dock
renders its assistant view. From the agent view the dock hides on the workspace, as today.

A chat reached by a pick in the list shows on a one-off view (an override) while the saved view
may still be the agent's, and the route step on the workspace clears the override: the dock would
then hide with the chat. **Call:** a click on the button from the assistant view first chooses
that view (`chooseView('assistant')`), which saves it as the dock's view: it is the view the user
is looking at, and it is what keeps the chat open after the move.

### 6. A table row opens the workspace (ADEVT-1436)

- A loom row's main link, in both Agents tables, goes to `workspacePath(item)`.
- A chat row's main link goes to `workspacePath(item)` and opens that chat in the dock
  (`showChat(item, agentKey)` on click), as the rail's chat rows do.
- Each row gains a small **Open item** link (the arrow icon the dock's top line uses, named
  "Open ADEVT-12"), to the item's page. **Call:** with no `?tab`: the dock follows the page there
  by its own rule, and a link that forced the dock open would undo a dock the user closed.
- The workspace shows any item its URL names, including one that is not in the user's own list:
  the pane reads that item's session by its own request. So every row, another user's included,
  leads to the workspace. The rail marks no row current for it, as today.
- One case hides the agent today: for an item with no row of the user's own, `workspaceMiddle`
  shows only the item's header when the user has a chat on that item. **Call:** for a selection
  with no own row and a chat, the page asks for that item's session and shows the loom pane when
  one is live; the header alone stays for an item with a chat and no session.
- The link sits in the item cell, after the title, so no column is added and the table's fixed
  widths stand.

### 7. Keep this chat (ADEVT-1428)

A toggle in the top line (`data-testid="dock-keep"`, the pin icon, `aria-pressed`), named "Keep
this chat while you browse", shown whenever the top line shows a chat or an agent.

**Off (the default):** today's rules, unchanged. The dock shows the page's item on every item
page; a pick holds until the next one.

**On:** a change of page no longer changes what the dock shows. The provider still records the
page's item, so the line of the first cut can compare the two:

- on a page whose item differs: "Kept on ADEVT-12. This page is ADEVT-40." with **Follow the
  page** in place of "Show this page's chat";
- on a page with no item: the "Not the page you are on" mark is not drawn; the pressed pin says
  why;
- the line shows wherever the page has an item that differs from the kept one, the workspace's
  selection included. With General kept there is no item to compare and no line.

What changes the dock while it is on:

- The dock's own controls (a row of its list, a tab, General, a close and the move that follows
  it) work as before, and the pin stays on: it then keeps what they showed.
- A page's own selection (`showItem`: the graph's selected node) is a kind of following, and does
  nothing while the pin is on.
- A way in from a page that names a chat (`showAgent` and `showChat`: a link with `?tab=agent` or
  `?tab=assistant`, the item header's agent button, Start agent, the graph card's button, a rail
  or table chat row; and `openWithPrefill`, a page's "ask the assistant" button, which names
  General) **turns the pin off** and shows what it names. **Call:** off, not "re-pin on the new
  chat": the user sees the pin release, and following is the default they return to.
- The top bar's buttons and shortcuts (`toggleView`, `setOpen`) change the view or hide the dock
  and leave the pin as it is. On the workspace a kept agent view is not drawn, as any agent view
  there; the pin is still on when the dock shows again.
- The move after a close can land on the page's item (the second batch's rule); the pin stays on
  there and keeps it.
- **Follow the page**, or pressing the pin again, turns it off and shows the page's item at once
  (the same step as "Show this page's chat"); on a page with no item it only turns off.

**Kept for the tab.** `sessionStorage` key `weaver.dock.keep` holds the item the dock shows (or
General) and the view, written when the pin turns on and whenever the kept chat changes, removed
when it turns off. On a load with a stored value the dock starts on that chat instead of the
route's, pinned; a stored item whose chat and session are both gone shows as any item with
neither does. A storage that fails leaves the pin in memory, as the chosen chats do.

**Call:** the pin stays on when the dock is hidden and shown again, and when the kept chat or
session ends (the dock moves on by the second batch's rules and keeps where it lands).

In code the feature is named `keep` (`dockKeep`, `DOCK_KEEP_KEY`), not "pin": `DockPin` is
already the folded strip for an agent that waits while the dock is closed, and `kept` in the
provider is the kept view.

### Strings

Every new string in all nine locale files. New: the six `agent.label.*` words; the legend text;
the who row's "Agent" reuses `dock.tabs.agent`; `dock.keep.label`, `dock.keep.on` (the pressed
tooltip), `dock.keep.line` ("Kept on {{shown}}. This page is {{page}}."), `dock.keep.follow`;
`agents.row.openItem` reuses `assistant.openItem` ("Open {{item}}"). Changed: the text of
`agent.status.your_turn`.

### Docs

`docs/ARCHITECTURE.md` where it describes the session's stored state, the dock's page-following
and the Agents tables; `docs/claude/` gains the one-vocabulary rule as a short guide linked from
`web/CLAUDE.md` only if that file has the bytes for a link (it is near its budget: otherwise the
guide is listed in `docs/claude/INDEX.md` and named from the module's header comment);
`RELEASE_NOTES.md` under Unreleased, with the API field, the needs-you list's new rows and the
migration.

## Tests

At the entry point each client hits.

- **API:** a handler test that a session response carries `status_label` and `null` without one;
  the decoder's test for `label`; `UpdateState`'s statement and a `TestDB_` that it stores the
  label; the migration's up and down; a handler test that the needs-you list returns a closing
  session waiting on a question and no other closing one, and a `TestDB_` of that query.
- **Unit (Vitest):** the whole of `agentStatus.ts`: every session state to its meaning, colour
  and word, with and without a label, an unknown label shown as sent; every chat state;
  `closeWaitsOnYou`; the graph's mark from each meaning; `waitKind` for the closing case; the
  keep record's parse and serialise, and the reducer step that ignores a route change while kept.
- **E2E:** an agent waiting on a job, one never started and one asked a flow question each show
  their own word in the dock list, the Agents table and the board pill, and "Idle" replaces "Your
  turn"; with a stub that sends no label the words are today's; the same agent has the same
  colour in the dock, the table and the board; the graph draws the stalled mark for an idle agent
  and the waiting mark only for one that needs an answer; a close waiting on a question is listed
  under "Needs your answer" in the dock and on the Feed, with Skip wrap-up there. The who row
  names the Assistant, a Designer and the loom agent and changes with the tab, at 320 px too. The
  expand button from a chat opens the workspace with the chat still open, and is absent there. A
  table row opens the workspace on its agent, a chat row opens its chat there, and Open item
  leads to the item. Keep: off, the dock follows two item pages; on, it keeps its chat across
  them and says so; Follow the page returns; a `?tab=agent` link turns it off; a reload keeps it;
  the toggle works from the keyboard and has its name and pressed state.

## Left to the builder

- The exact Tailwind classes, icons' sizes and the who row's spacing, within the repo's rules (no
  native `title`; the tooltip pattern of `web/CLAUDE.md`).
- How the provider restores a kept chat on load (the pick path with its lookup is the model). Two
  facts bind it: while kept, the route effect still records the page's item (`setPageItem`) and
  the route it ran for, and only skips the step and its lookup; and a page's `?tab=` effect runs
  before the provider's route effect in the same commit, so turning the pin off must be readable
  there at once (a ref beside the state), on a reload with a stored pin as well.
- Whether the stub derives the label in `view()` or stores it; only what it sends is fixed.
- The order of the tasks, except that the vocabulary (2) lands before the who row (4) reads it.

## As built

What the build settled that the sections above leave open or say otherwise:

- The Feed's and the dock pin's **Skip wrap-up** asks to confirm first, with the pane's text, as
  the pane's does.
- Phone notifications (ADEVT-1568, merged in during this batch) tell no closing session, so a
  close that waits on a question is listed and counted but does not buzz.
- The kept chat is stored with its user's id; a record of another user, or with none, is ignored
  and removed on load. While the pin is on, its toggle shows on every view of the dock, the
  agents-only one included.
- Turning the pin off shows the page's item only when the dock shows something else
  (`followNeeded`); a kept record is restored through the provider's first state, and the bare
  item's own lookup asks for its chat.
- A chat row runs `showChat` only on a plain click; a modified click opens a new tab and leaves
  this tab's dock and pin alone.
- `rowOutOfDate` also refetches the lists when the row's meaning or `status_label` differs from
  the view's, so the who line and the tabs follow the pane within its poll.
- The migration is `000124_loom_session_status_label` (main took 000123).

