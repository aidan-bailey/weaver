---
status: implemented
item: ADEVT-1418
---

# Agent chats, the rest of closing: one close per item, skip the wrap-up up front, close on merge, the hide icon, close all finished

The second batch of ADEVT-1418: ADEVT-1422, 1423, 1424, 1425 and 1426. The first cut
([`2026-12-16-agent-chats-first-cut-design.md`](2026-12-16-agent-chats-first-cut-design.md)) put a
close control on every row; this batch removes the clicks that are left. Each sub-item carries its
own description and acceptance criteria in Weaver; this document fixes how they fit together and
the calls they leave open. The owner asked for the epic to be worked through without a design gate,
so every call below is the builder's and is marked **Call**.

## Intent

Closing is still slower than it should be in five ways:

- An item with chats and an agent takes one close per kind, from two controls on the same row.
- Skipping the wrap-up is a second button and a second confirm, after the close was confirmed.
- When a close the user asked for completes, the dock stays on "This agent session has ended".
- Merging a pull request leaves its session running, to be found and closed later.
- Finished agents are closed one at a time, each with its own confirm.

And the dock's hide control is drawn as ✕, the same mark as the controls that close something.

## Goals

- One control on a dock-list row closes the item's chats, its agent, or both, in one dialog.
- The close dialog offers "Skip the wrap-up", and the close request carries it.
- After a close asked in this browser tab completes, the dock no longer shows the ended session.
- The merge dialog offers to close the session after a successful merge.
- The dock's hide control has its own icon and says "Hide".
- One action and one confirm close every finished agent of the user's.

## Non-goals

- Changes to loom, and the wording of the busy-close dialog (ADEVT-1189).
- Closing a session when a merge is queued rather than done at once (ADEVT-1374 is not built: a
  merge answers when it has landed).
- Moving the Agent workspace's own pane on after a close: it shows the item its URL names.
- The third batch: ADEVT-1428, 1430, 1433, 1434, 1436 and 1437.

## Anti-goals

- A `Modal` over another `Modal`. Every surface below owns at most one open dialog.
- A close of the agent that the user did not see named: every dialog that can delete a loom
  session and its worktree says so, and names the items.
- A dock that jumps when a session ends for a reason the user did not ask for in this tab.
- A breaking change to the close route: a request with no body behaves exactly as today.

## Constraints

- Strings in all nine locales; tooltips by the app's pattern, never `title`.
- `web/CLAUDE.md` and `api/CLAUDE.md` have no bytes left for a new rule: lessons go into
  `docs/claude/` guides that an existing rule links.
- A mutation whose refetch can unmount its caller is read with `mutateAsync`
  ([`docs/claude/polled-lists.md`](../../claude/polled-lists.md)); a row's dialog is owned above
  every list the row can move between.
- Requests for another namespace's item carry its real slug through `paneNamespace`.

## Approaches

**Skipping the wrap-up from the dialog.** (a) The dialog calls close, then skip-wrap-up: no API
change, but the worker can run between the two and send the wrap-up message. (b) The close request
carries `skip_wrap_up`, written in the same `UPDATE` as the close. (c) A new route. **Picked (b)**:
one write, additive, and the existing skip route stays for a close already under way.

**Knowing that the user asked for a close.** (a) Ask the API who requested it
(`close_requested_by`) and compare with the user: a close asked on another device would move this
dock too, and an ended row may no longer carry the field in the list. (b) The dock's provider
remembers the closes asked in this tab. **Picked (b)**: "the user asked" means here, now.

**One close for an item.** (a) Keep two controls and add a third. (b) One control that opens one
dialog with a tick per kind. **Picked (b)**, as the item says: "asks once what to close".

**Close all finished.** (a) A server route that closes many. (b) One request per agent from the
browser. **Picked (b)**, as the item says; the close route already does the permission check per
item, and a refusal for one never stops the rest.

## Design

### 1. The close request carries the skip (ADEVT-1423, API)

`POST …/agent-session/close` takes an optional JSON body `{"skip_wrap_up": true}`.

- No body, an empty body or `{}`: as today.
- A body that is not one JSON object, or that has any other field, or a non-boolean value: `400`
  with the validation code, by the same reading as the Land route's optional body
  (`landRequestHead` in `api/internal/handler/agent_session.go`). A typo must not close with the
  wrap-up the caller meant to skip.
- `AgentSessionService.Close` takes the option and passes it to `RequestClose`, which writes
  `close_skip_wrap_up` in the same statement that starts the close. The transition's close
  (`requestTransitionClose`) passes false.
- **Call:** a close asked with the skip for a session that is already closing, still at
  `wrapping_up` and without the flag, sets the flag (what the skip route would do) and returns the
  session; any other already-closing session is returned as it is.
- The response and every other route are unchanged. Nothing in `mcp/` calls the close route.

### 2. The close dialog (ADEVT-1423, web)

`CloseAgentModal` gains a tick box "Skip the wrap-up", off by default, with one line under it:
anything the agent has not recorded yet stays only in the archived chat. Confirming sends the close
with the skip when ticked. The in-pane Skip wrap-up stays for a close already under way.

The close request, its cache invalidation and the note that this tab asked for it (section 3) live
in one place, a hook that closes any item's session (`useCloseAgents`), which
`useCloseAgentSession` is built on. Every close in this document goes through it.

### 3. The dock moves on after a close the user asked for (ADEVT-1423)

The provider keeps the closes asked in this tab: item key to session id.

- An ask is recorded when a close request succeeds (it knows the session's id from the answer).
- **Call:** an ask is forgotten as soon as the dock shows anything but that item on the agent view.
  So a user who goes elsewhere and later returns to the ended session on purpose sees it, with its
  earlier sessions and Start again, and is not sent away.
- While the dock's agent view shows an item, the dock reads its live session view (it already
  does). When that view is the asked session and it has ended, the ask is forgotten and the dock
  moves on. When it shows the asked session with a failed close, the ask is forgotten and nothing
  moves: the pane's error and Retry close are what the user needs. A session that ends with no ask
  recorded moves nothing.
- A dock hidden while the session ends moves on when it is next shown, if it still shows that item
  on the agent view.

Where it moves, first that applies:

1. The first of the user's agents that needs an answer, else the first that finished and awaits
   review, the closed item excepted: the dock shows it on the agent view. **Call:** "waiting on the
   user" covers both groups, answers first. An agent that is closing waits on nobody (`waitKind`),
   and every close refetches the user's agents list, so the other agents of a bulk close (section
   7) are not where the dock lands.
2. The page's item, when the page has one and it is not the closed item: as the mismatch line's
   "Show this page's chat" does, on the view the dock shows.
3. Otherwise the agent view closes: with the assistant half the dock shows the assistant view;
   with agents only the dock hides.

The choice is a pure function of the agents list, the closed item, the page's item and the halves,
unit-tested; the provider applies it.

### 4. One close for an item's chats and agent (ADEVT-1422)

A dock-list row draws one close control:

- chats only: ✕, as today (idle chats close at once; a busy one asks first);
- an agent only that the user may close: the circled ✕ and the agent's close dialog, as today;
- both, the agent being one the user may close now: one ✕ named "Close {{item}}…", which opens
  one dialog, "Close {{item}}?". A row whose agent cannot be closed now (it is closing, its close
  failed, or the user may not manage it) draws the chats' ✕ alone.

The dialog has a tick per kind, each with what it costs:

- "Its chats (n)": a reply in progress stops; the history is kept.
- "Its agent session": the session's text of today (asked to record, paused, chats copied, the loom
  session and its worktree deleted, unpushed work lost), with "Skip the wrap-up" under it, enabled
  while the agent is ticked.

**Call:** both are ticked for a finished agent (`done`); otherwise only the chats are, so closing a
working agent is always a tick the user made. Confirm is disabled with nothing ticked.

Confirming runs the chats part to its end, then the agent part, and waits for both; a chats part
that fails does not stop the agent's close. The order matters: closing the chat of the item the
dock shows moves the dock to that item's agent view, and the dock keeps an ask (section 3) only
for a session it already shows when the close answers. A part that succeeded leaves the
dialog; a part that failed stays, ticked, with its error under it, and Confirm tries it again. With
nothing failed the dialog closes. The busy-close confirm is not shown from this dialog: its chats
line already says a reply stops.

The dock holds one piece of state for all its dialogs (the busy-close confirm, an agent's close,
an item's close, the close of all finished), so two can never be open.

### 5. Close after merging (ADEVT-1424)

`MergePullRequestModal` shows a tick box "Close the agent session after merging" when the pull
request's session is live (`pr.session` with no `ended_at`) and the page knows the session's item
among the pull request's linked items, since that item is what it closes through. The page already shows Merge only to
someone who may write, which is who may close.

- **Call:** on by default, except when loom reports a head for the session that is not the commit
  the dialog lands: then it is off, with a line saying the session has newer commits the merge does
  not land and that closing deletes them unless they are pushed. A session whose head loom has
  not reported counts as no difference. The box follows this default until the user touches it,
  so a session found to be ahead while the dialog is open unticks it.
- The dialog hands the tick to the page with the confirm (`onConfirm(closeAfter)`): the dialog can
  be dismissed while the merge runs and the pull request refetched, so the page never reads the
  choice back from either.
- The page's `merge` awaits the merge. Only after it succeeds, and only with the box ticked, it
  asks for the close of the session item's session, through the same hook as every other close (so
  a dock showing that session moves on when it ends).
- A close that fails after a good merge shows its own line ("Merged. Couldn't close the agent
  session: …"); the merge's notices stay. **Call:** an answer that the session is already gone
  (`agent_session_gone`, `agent_session_not_found`) is not a failure: the merge's own transition
  may have closed it.
- A close that was asked shows one line: "The agent session is closing."
- A merge that fails closes nothing.

### 6. The hide control (ADEVT-1425)

The top line's last button is drawn with lucide's `PanelRightClose`. Its accessible names become
"Hide the assistant and agents panel", "Hide the assistant" and "Hide the Agents panel" (the keys
are renamed from `…close` to `…hide`), and its tooltip, by the app's pattern, reads "Hide" with the
shortcut that hides the view shown: `Ctrl+.` on the assistant view, `Ctrl+;` on the agent view.
✕ stays on the controls that close a chat or an agent.

### 7. Close all finished agents (ADEVT-1426)

**Which agents.** The user's agents (the list the dock and the rail show: sessions on items
assigned to the user) whose badge is `done` and that the user may close (`can_answer`, live, not
closing, no failed close). An agent that asks a question is never one of them. One pure function
picks them, for every surface.

**Where.** A text button "Close finished agents":

- at the end of the "Finished, to review" heading in the dock's list and in the workspace rail.
  **Call:** in the dock's list it covers the rows the filter box leaves, so it never closes an
  agent the list is not showing;
- in the header of both Agents tables, beside the workspace link. **Call:** the tables list every
  session in scope, but the button there still closes only the user's own finished agents, narrowed
  to the page's scope (the project; the global page's selected namespaces and projects): closing
  other people's agents in bulk is not something a table header should do, and the dialog names
  what it closes. The pages read the user's agents list for it, since a table's rows carry no
  permission.

**Call:** the button shows from two such agents; with one, the row's own control is the same clicks.

**The dialog.** "Close {{count}} finished agents?", the session-close text once, then a list: a tick
box (on), the item's ID and title, its namespace when the list spans several, and an amber mark
"Work not pushed or merged" when the row can tell: commits ahead of the base (`ahead > 0`), not
merged (`merged_at` empty), and either nothing was pushed through Weaver or the last Push's head
is known and is not the session's head. An unknown `ahead`, or a Push whose head is not read yet,
shows no mark. "Skip the wrap-up" applies to all. Confirm is "Close {{count}}
sessions", counting the ticked.

Confirming sends one close per ticked agent, each with its item's real namespace slug, and waits
for all. Those that succeeded leave the list; those that failed stay with their error, and Confirm
tries them again. With none failed the dialog closes.

**Ownership.** The dock owns the dialog for its list (section 4's one state), the rail for its own,
and the tables' button owns its own, staying open whatever the list does.

## Left to the builder

- The exact wording of each string, within the meanings above, and the fit of the heading button at
  the dock's and the rail's smallest widths (wrap rather than widen).
- How the provider exposes the asks to the dock (an action that the dock calls with what its live
  view shows is enough).

## Tests

- API: a handler test per body shape (none, `{}`, the skip, a bad body, an unknown field), a service
  test that the skip reaches the row and that an already-closing session takes it only at
  `wrapping_up`, and a database test that the close and the flag are one write.
- Unit: where the dock moves after a close; which agents are finished and which carry unsaved work;
  the asks' forgetting.
- E2E, each at the entry point the user hits: a close with the wrap-up skipped in one confirm; the
  dock leaving an ended session it was asked to close, and staying on one that ended otherwise; one
  dialog closing a row's chats and agent, and a failed part staying; a merge that closes the
  session, one with the box off, and no box for an ended session; the hide control's name and the
  specs that hide the dock through it; closing all finished agents from the dock's list, with a
  refusal for one shown beside it.
