---
status: draft
date: 2026-12-09
item: ADEVT-473
---

# One dock for the assistant and agents (ADEVT-473)

## Intent

The owner keeps many assistant chats open and switches between them quickly, and works with loom
agents all day through the Agents dock (ADEVT-405). They use the assistant for high-level questions
and actions in Weaver, and to gather context when an agent asks them something: they ask the
assistant about related issues, memories and earlier work, then answer the agent.

Today that round trip crosses two docks that can't be open together, and the assistant's tabs don't
say what they are. This change replaces the assistant panel and the Agents dock with **one dock**:

- **a list** that replaces both the tab strip and the agent chips: one row per item, each naming its
  item, sorted by what the agent is doing so whatever waits on the owner is on top;
- **an item view** with an Assistant/Agent switch, and the agent's open question pinned above the
  assistant chat, so the owner can research and answer without the question leaving the screen.

It builds on the item-bound chats design (`docs/superpowers/specs/2026-12-03-item-bound-assistant-chats-design.md`,
ADEVT-92) and the Agents dock design (`docs/superpowers/specs/2026-12-08-agents-dock-design.md`,
ADEVT-405). What a conversation is, and what an agent session is, don't change.

## Problems with today's tabs

From the owner's account in the session, checked against the code:

1. **A tab doesn't say what it is.** A tab shows only the display ID (`ADEVT-92`); the title appears
   only on hover (`web/src/components/assistant/AssistantTabs.tsx`). After closing the assistant, or
   swapping to the Agents dock and back, the owner can't tell which tab is which issue.
2. **The strip scrolls sideways.** At the dock's default 420 px, General and three or four item tabs
   fit. The rest sit off to the right, so finding a chat means swiping and guessing.
3. **The order carries no meaning.** Item tabs follow the order their chats were created
   (`ORDER BY c.created_at`), and a closed tab comes back in its old place. Nothing groups the chats
   whose agent needs the owner.
4. **A chat doesn't lead to its item.** Picking a tab only swaps the chat. Opening an item page picks
   its tab, but picking a tab never opens the item.
5. **The agent's question and the assistant are never on screen together.** Only one dock can be
   open (`resolveDocks`, `web/src/utils/agentDock.ts`), so opening the assistant to research an
   agent's question hides the question, and going back to answer hides the research. Both docks
   side by side would leave the item's description about 70 px wide at 1440 px (about 220 px with the
   sidebar collapsed), against about 490 px with one dock.
6. **Two docks, built twice.** The panel and the Agents dock share the frame
   (`web/src/components/ui/dockFrame.ts`), the resize handle, the width hook (`useDockWidth`) and the
   item-route parser, but each has its own header, its own strip (a tab list of buttons in one, a nav
   of links in the other) and its own rules for which item it shows.

## Goals

- Every chat and agent can be told apart at a glance by its item's ID and title, from any page.
- Any chat or agent is one pick away from anywhere, with no sideways scrolling, however many there are.
- Whatever waits on the owner sits at the top without them arranging anything.
- From an agent's question, the owner can ask the assistant and answer the agent without the
  question leaving the screen, and can switch to the agent's whole session in one click.
- Every item's chat links to its item.
- One dock and one set of components serve the assistant and agents.

## Non-goals

- Dragging rows into an order of one's own (the owner doesn't need it).
- Grouping by the item's workflow status (the owner chose the agent's state).
- Changing what a conversation is: one General chat and one chat per item per user, New chat erasing a
  chat's transcript, closing keeping the history, the 4-live-chat cap, approvals and "approve all for
  this chat", temp chats in their modal. All stay as ADEVT-92 and ADEVT-401 built them.
- Changing what the agent pane shows, or how starting, replying, answering, closing, wrap-up and
  earlier sessions work. ADEVT-405's pane moves as it is.
- A list or archive of closed chats. A closed chat still comes back by visiting its item.
- Opening the assistant to non-admins.
- Any API change or migration.

## Anti-goals (failure even if it works)

- A row that needs a hover to say which item it is.
- A list that scrolls sideways.
- Rows that move when nothing about them changed.
- A pick in the list that reloads the page.
- A half-typed reply to an agent lost by switching between the pin, the agent view or another item.
- Someone without the assistant losing anything today's Agents dock gives them.
- Another page's context reaching an item's chat (ADEVT-92's rule, unchanged).

## Constraints

- Root `CLAUDE.md`: no breaking API change (none is needed); times in UTC; test at the entry point the
  client hits, which for UI flows means E2E; 80% coverage per package.
- `web/CLAUDE.md`, among others: every string in every locale file (`web/src/i18n/*.json`); no native
  `title` tooltips; never a `<Modal>` over a `<Modal>`; `overflow-x-clip`, never `overflow-hidden`,
  near sticky chrome; `mutateAsync` where a mutation can run twice or unmount its caller; an
  approval's tool input is untrusted; every request and query key of a component that can show
  another namespace's item carries that item's slug through `paneNamespace`
  (`web/src/utils/agentDock.ts`); unit tests only for pure modules, kept free of `@/api/client`.
- The assistant exists only for system admins while `assistant_available` is on (`available` in
  `web/src/contexts/AssistantContext.tsx`). The Agents dock exists for anyone signed in who isn't
  customer-only, while loom is on (`dockAvailable`, `web/src/utils/agentDock.ts`).
- One active agent session per item (`loom_sessions_active`), so an item has one agent or none.
- Agent rows change only on the worker's 30 s `loom.sync`; only the per-item session view
  (`GET …/agent-session`) reads loom live.
- The top bar, the desktop sidebars and the item page's header stay sticky with the dock open
  (`test/e2e/tests/navigation/sticky-chrome.spec.ts`).

## Approaches

### How it's built

| | Approach | Trade-off |
|---|---|---|
| **Chosen** | **One new dock from today's pieces, lists merged in the browser.** `AgentSessionPane` is the agent view as it is. The assistant's chat comes out of `AssistantPanel` into a pane of its own. The pin reuses `NeedsYou` and `ReplyBox`. The list merges `GET /assistant/conversations` and `GET /user/agent-sessions` by item through one pure function. | No API change or migration, and one component per job. The two lists refresh on their own schedules (every 5 s while a chat is busy; every 30 s for agents), so a row can sit in its old group for up to 30 s after its agent changes, unless that agent is the one shown: its live view already forces a refresh when it disagrees with its row (`rowOutOfDate`). |
| Rejected | The same dock, with a new endpoint that returns the merged list. | One request and SQL ordering, but one handler mixing admin-only assistant data with agent data every member sees, and new Go code for an order the browser can work out from data it already has. |
| Rejected | Both docks kept, inside a shared shell. | The smallest first step, but two components keep separate ideas of the current item that must be kept in step, and the pin still needs agent pieces inside the assistant's body. |

### What the owner chose in the session

Each was drawn at a 1440 × 900 window and compared side by side.

- **What shares the dock while researching an agent's question:** a one-click Assistant/Agent switch,
  or the question pinned above the assistant chat. **The owner chose the pin, kept the switch as
  well, and asked for a pin that can be folded away.**
- **What "status" groups by:** what the agent is doing, or the item's workflow status. **The agent's
  state.**
- **What picking a row does:** switch the dock only, or also open the item's page, as agent chips do
  today. **The dock only.** This reverses ADEVT-405's call 3 (chips open the item); the ↗ by the
  item's title opens the page instead.
- **Moving rows by hand:** not needed.

## Design

### What the user sees

```
┌ top bar ─────────────────────────────── ⌕  ✉  [Agent 2]  ✦  avatar ┐
├ sidebar ┬ the page ─────────────────┬ props ┬ the dock ────────────────┤
│ Items   │ ADEVT-404  Needs you       │Status │ ▾ ADEVT-404 Assistant c…↗ ✕│ ← top line, opens the list
│ Board   │ Assistant chat: pill-style │…      │ [✦ Assistant][Agent ●]     │ ← the switch
│ Agents  │ @ tags in a rich text input│       │ ┌ Agent · Needs you  Fold ┐│ ← the pin
│ Feed    │ Description                │       │ │ When an item is renamed…││
│ …       │ …                          │       │ │ [Reply to the agent…]   ││
│         │                            │       │ └─────────────────────────┘│
│         │                            │       │ assistant chat             │
│         │                            │       │ [Ask the assistant…]       │
└─────────┴────────────────────────────┴───────┴────────────────────────────┘
```

The list, opened from the top line, over the item view:

```
▴ ADEVT-404  Assistant chat: pill-style @ tags…   ↗  ✕
┌ [Filter…]                                          ┐
│ ✦ General                 follows the page you're on │
│ WAITING ON YOU · 3                                   │
│ ● ADEVT-404  Assistant chat: pill-style @ tags…   ✦  │  yellow dot: needs you (shown now)
│ ● ADEVT-473  Re-imagine the assistant tabs system    │  yellow dot, no ✦: no chat yet
│ ● ADEVT-401  Assistant: "Temp chat" button…       ✦• │  green dot: done, to review; reply unseen
│ OTHER AGENTS · 1                                     │
│ ● ADEVT-232  Assistant Skills                     ✦  │  blue dot: working
│ CHATS · 4                                            │
│   ADEVT-92   Weaver: item-bound agent chats       ✦  │  no dot: no agent
│   ADEVT-409  Enter doesn't send the message…      ✦• │
│   …                                                  │
└──────────────────────────────────────────────────────┘
```

### The dock

- One `<aside>` replaces `AssistantPanel` and `AgentDock`, in the frame both use today
  (`DOCK_ASIDE_CLASS` and `dockWidthStyle` in `web/src/components/ui/dockFrame.ts`,
  `AssistantResizeHandle`, `useDockWidth`): a column pinned below the top bar from `lg` up, an overlay
  below `lg`, full width below `sm`, draggable between 320 px and 60% of the window, 420 px by
  default.
- What it holds depends on what the user has:

  | The user has | The list | The item view |
  |---|---|---|
  | the assistant and loom | General, their item chats, their agents | the switch, and the pin |
  | the assistant only (loom off) | General and their item chats | the assistant view; no switch, no pin |
  | loom only (everyone else who isn't customer-only) | their agents | the agent view; no switch, no pin |
  | neither | no dock and no top-bar buttons | |

- **The top bar keeps both buttons**, each shown while its half exists: ✦ (Ctrl+.) opens the dock on
  the assistant view, and the agent button (Ctrl+;), with its count of agents waiting on you, opens it
  on the agent view. Each button is `aria-pressed` while the dock shows its view. A shortcut whose
  view is already shown closes the dock; the other shortcut switches the view. The shortcuts dialog
  lists both.
- The one-dock-at-a-time rule (`resolveDocks`, and both providers writing each other's open
  preference) goes, since there is one dock.
- The open state and the width stay user preferences that follow the user between devices, and so do
  the view and the pin's fold. The preference store takes any key (`SetGlobal`,
  `api/internal/handler/user_setting.go`), so new keys need no API change.
- **Carry-over from today's keys** (`assistant_open`, `agent_dock_open`, `assistant_width`,
  `agent_dock_width`): a user who had either dock open finds the one dock open, on the view of the
  dock they had open, at that dock's width. With both saved open, the agent view wins, as today's
  load rule picks the Agents dock.
- Mount the dock's heavy parts only while it's open, so a closed dock polls nothing it doesn't poll
  today (see Polling).

### The top line

- The dock's first line names what it shows and opens the list:
  `▾ ADEVT-404 Assistant chat: pill-style @ tags in a rich text input ↗ ✕`. The ID, the title cut to
  fit, ↗, then close.
- **↗ is a link to the item's page.** A plain click navigates through the navigation guard
  (`useNavigationGuard`, so an unsaved comment asks first); a modified click opens a new tab.
- On General: `▾ ✦ General ✕`, with no ↗.
- Clicking the line or ▾, or the list's key, opens the list.

### The list

- **Rows.** One per item, from the user's open item chats (`GET /assistant/conversations`, kind
  `item`) and their active agents (`GET /user/agent-sessions`), merged by namespace slug, project key
  and item number. Both lists carry the slug (`item.namespace` and `namespace_slug`), never the URL
  segment `d`. An item with both a chat and an agent is one row. General is the first row, outside
  the groups, whenever the assistant is available.
- **What a row shows:**
  - the agent's dot, in its status badge's colour (`AGENT_BADGE_COLOR` through `agentBadge`,
    `web/src/utils/agentSession.ts`, as today's chips), or no dot when the user has no agent on the
    item;
  - the display ID, then the title, always shown and cut to fit;
  - ✦ when the item has an open chat, carrying today's tab markers (`markerOf` in
    `web/src/utils/assistantTabs.ts`): a dot for a reply not seen yet, a pulse while a reply runs,
    amber while a change waits for approval;
  - the namespace, when the rows span more than one (`spansNamespaces`).
- **Groups**, in this order, each with its count and shown only when it has rows:
  1. **Waiting on you:** rows whose agent waits on the user by `isWaitingOnUser`
     (`web/src/utils/needsYou.ts`): Needs you, or Done and awaiting review. It's the rule behind the
     top bar's count, so the two always agree.
  2. **Other agents:** rows with any other active agent (starting, working, your turn, paused,
     closing, can't reach loom); the dot tells which.
  3. **Chats:** rows with an open chat and no active agent of the user's.
- **Order.** The client groups rows and never otherwise re-sorts them. Inside the two agent groups,
  rows keep the agents list's order (`activeForUserQuery`, `api/internal/repository/loom_session.go`:
  needs-you before done, each oldest first, then the rest oldest first). Inside Chats, they keep the
  chat list's order (oldest first). A new row joins the end of its group. A row changes group only
  when its agent starts, stops, or starts or stops waiting on the user.
- **Picking a row** switches the dock to that item and leaves the page alone. The dock stays open
  after the pick at every width, phones included.
- **Rows are buttons in a menu**, not tabs, and not links (they don't navigate; ↗ is the link). The
  open list has a filter box that matches the ID and title; arrow keys move, Enter picks, Escape
  closes the list.
- **Closing.** A row with an open chat has a close control, shown on hover and focus, that closes the
  chat as × on a tab does today: the history stays, a chat that is replying or waiting for an
  approval asks first, and visiting the item brings it back. A row whose agent is still active stays
  after its chat closes, without ✦. An agent row leaves the list when its session ends, as chips do
  today. General can't be closed.
- **A draft.** On the page of an item with no chat and no agent, the dock shows that item in the top
  line with an empty chat, as today's draft tab does. It isn't a row until the first message creates
  its chat. Leaving the page without sending returns the dock to the item it showed before.

### The item view

- **The switch** sits under the top line: `✦ Assistant | Agent ●`, the dot in the agent's status
  colour. It shows only when the user has both halves and the dock shows an item, not General.
- **The assistant view** is today's chat for the item: the transcript, approvals, the context chip
  pinned to the item, the input with its skills and @ tags, New chat (with its confirm while a reply
  runs) and Temp chat. Item chats still send no page context; General still sends it.
- **The agent view** is `AgentSessionPane` (`web/src/components/agent/AgentSessionPane.tsx`) as
  ADEVT-405 built it: status, branch, Close, Open in loom, the conversation, the needs-you asks, the
  reply box, wrap-up and earlier sessions; for an item with no agent, its empty state (Start agent for
  the assignee, otherwise the assign hint).
- **Which view shows.** A choice made with the switch, a top-bar button, a shortcut or a way in that
  names a view sets the view, and the dock keeps it across items. Two exceptions: picking a row in
  Chats shows the assistant view, since that's all the row has; General shows the assistant view.
- **The pin.** In the assistant view, while the item's agent waits on the user, the top of the view
  holds what the Inbox's waiting entry (`NeedsYouFeedEntry`, `web/src/components/agent/NeedsYouFeed.tsx`)
  shows for that agent, decided by the same helpers in `web/src/utils/needsYou.ts`, so the pin, the
  Inbox and the top bar's count never disagree:
  - **Whether it shows:** `stillWaiting` on the item's live session view, which applies
    `isWaitingOnUser` (Needs you, or Done and awaiting review) to loom's live state.
  - **What it holds**, as `entryBody` picks: the agent's asks with their answer controls
    (`NeedsYou`); or the reason (`entryReason`), Approve and a `ReplyBox`; or the reason with the
    read-only or can't-reach-loom line.
  - **Its first line:** the agent's status badge and Fold. The switch's Agent side opens the whole
    session.

  The pin doesn't show in the agent view, in General, or while the agent isn't waiting. Who may
  answer from it follows the agent view's rule; the Inbox's `can_answer` lives only on its own rows.
- **Folding the pin.** A Fold control shrinks the pin to one line: the dot, "Agent needs you:", the
  start of the question, and Show. Folding is one user preference for every item, kept until the user
  unfolds it. A folded pin still shows a new question's first line.
- **One reply draft.** The pin's reply box and the agent view's reply box share one draft: the
  dock's drafts, held in memory and keyed by agent session ID, as the Agents dock keeps them today
  (`getDraft`/`saveDraft` from `useAgentDock`, passed to `ReplyBox` as `initialText` and
  `onTextChange`). Switching views or items never loses a half-typed reply; a reload still does, as
  today.

### Which item the dock shows

1. **On an item page:** that item, whether the dock is open or closed. The dock follows navigation,
   so Back and Forward move it.
2. **After a pick in the list, or a way in that names what to show** (below): that item, or General,
   with no navigation. The page and the dock may show different items until the next navigation.
3. **Anywhere else:** the item last shown, for as long as the app stays open. With none yet: General
   when the assistant is available, else the first agent row, else the empty text ("No agents are
   running for you. Start one from an item assigned to you.").
4. **On a reload:** the route decides, by rules 1 and 3.
5. **When what's shown goes away** (a chat closed in another tab, its item deleted): an item chat with
   no agent falls back to General, as an orphaned tab does today; an ended agent stays shown in its
   ended state, as the pane already handles.

### Ways in

Every way into either dock today opens the one dock, showing what it showed before:

| Way in | Where it is | Opens |
|---|---|---|
| ✦ and Ctrl+. | the top bar (`web/src/components/AppShell.tsx`) | the assistant view of what the dock shows |
| the agent button, with its count, and Ctrl+; | the top bar | the agent view of what the dock shows |
| `?tab=agent` links: the Inbox's waiting entries (`itemAgentTabPath`, `web/src/utils/needsYou.ts`), the rows of the project and global Agents pages (`ProjectAgentsPage`, `GlobalAgentsPage`) | `WorkItemDetailPage` reads the parameter, opens the dock once per visit, even after the user closed it, and strips the parameter | the item's agent view |
| the agent's status badge in the item header, desktop and phone (`AgentButton`) | the item page | the item's agent view |
| a successful Start agent from the item header (`AgentButton`'s `StartAgentModal`) | the item page | the item's agent view |
| Suggest a workflow, Ask assistant, Draft with assistant (`openWithPrefill`) | the system workflow actions page (`SystemWorkflowActionsPage`) | General, with the request typed in and not sent |

The items list's saved search still reaches General's page context (`useAssistantPageExtras` in
`WorkItemListPage`); it opens nothing.

### Polling

- The cadences stay as they are: the chat list every 5 s while the dock is open and a chat is busy;
  the agents list every 30 s while the dock is open; the top bar's count every 30 s; the shown item's
  session view every 5 s while the dock is open on it and its session is live.
- New: the shown item's session view also polls while the assistant view shows, since the pin reads
  it. That's the one request every 5 s the Agents dock already makes for its shown item.
- With the dock closed, nothing polls that doesn't poll today.

### What goes and what stays

- **Goes:** the tab strip (`AssistantTabs`), the agent chip strip (`AgentSessionList`), the two
  separate docks and their headers, `resolveDocks`.
- **Changes shape:** the tab rules in `web/src/utils/assistantTabs.ts` and the dock rules in
  `web/src/utils/agentDock.ts` become the one dock's rules (which item, which view, the rows), still
  pure and unit-tested.
- **Stays:** General following the page; item chats bound to their item; drafts; closing that keeps
  the history and a revisit that restores it; New chat; the temp chat modal; the live-chat cap;
  approvals; the unread, busy and approval markers; the agent pane with everything in it; reply
  drafts kept until a reload; every request of the agent view going to the item's own namespace.

## Delivery: three steps, each shipped on its own

1. **The grouped list replaces the assistant's tab strip.** In today's assistant panel: the top line
   with ↗; the list with its groups, filter and close; agent rows from the agents list while loom is
   on, read while the panel is open as well as while the Agents dock is. Picking an agent-only row
   opens that item's chat, as a draft if it has none. The Agents dock is unchanged. Fixes problems 1
   to 4.
2. **One dock with the Assistant/Agent switch.** The panel and the Agents dock become one dock: the
   switch; both top-bar buttons and shortcuts as ways in, and every other way in; the table of what
   each user gets; the open state and width carried over; the chip strip and `resolveDocks` removed;
   users without the assistant get the list with their agents. Fixes problem 6 and half of 5.
3. **The agent's question pinned above the assistant chat.** The pin, its fold preference, the shared
   draft, and the session view polled for it. Fixes the rest of problem 5.

## Testing

- **Vitest** (pure modules: no DOM, no `@/api/client`):
  - the row merge: chats only, agents only, both on one item, the same key in two namespaces;
  - grouping and order: each agent state to its group, the server's order kept inside groups, an
    ended agent's row moving to Chats, General first;
  - the filter;
  - which item the dock shows: the route, a pick, a draft and leaving it, a reload, each fallback;
  - which view shows, and when the pin shows;
  - the table of what each user gets;
  - the preference carry-over.

  The existing suites change with their modules: `web/src/utils/assistantTabs.test.ts` (tab state,
  `stripModel`) and `web/src/utils/agentDock.test.ts` (`resolveDocks` goes; `resolveDockItem`
  changes). The pin's helpers are already covered in `web/src/utils/needsYou.test.ts`.
- **E2E**, at the entry points the owner uses. Test ids, landmark names and button names may change;
  every spec that finds a dock by them changes with them.
  - **New:**
    - the list: titles shown, the groups and their order, the filter and keys, a pick that doesn't
      navigate, ↗ navigating and asking first over an unsaved comment, closing a chat from its row;
    - the switch and which view shows;
    - the pin: answering an ask from it, Approve, the fold kept after a reload, one draft between the
      pin and the agent view;
    - what each user gets: a member sees the agents-only dock, an admin with loom off the assistant
      only;
    - the preference carry-over.
  - **Changed** in `test/e2e/tests/admin/assistant.spec.ts`:
    - the tests that find tabs (`assistant-tab`, `data-tab-key`, `role=tab`): the draft tab, an
      item chat keeping its own history, closing a tab, two item chats, closing a busy chat, and the
      unknown-skill test's draft check;
    - "the Agents dock and the assistant never show together; on load, Agents wins", which becomes
      the one dock's open state and view after a reload.
  - **Changed** in `test/e2e/tests/workitems/agents-dock.spec.ts`: hopping between agents, and the
    phone test, pick rows instead of following chip links, so the page no longer changes; the
    unsaved-comment check moves to ↗. `agents-dock-namespace.spec.ts` picks its row the same way.
  - **Kept**, with locators updated:
    - `?tab=agent` opening the dock (`agents-dock.spec.ts`, `agents-page.spec.ts`,
      `feed-need-yous.spec.ts`);
    - the dock after Start (`agent-session.spec.ts`);
    - the button, close and Ctrl+; test;
    - the assistant's resize test;
    - the workflow page's prefill (`test/e2e/tests/admin/assistant-agentic-workflow.spec.ts`);
    - the sticky header with the dock open (`test/e2e/tests/navigation/sticky-chrome.spec.ts`, which
      sets `agent_dock_open`);
    - "a non-admin never sees the assistant".
  - The workitems specs run with the assistant off (the `admin` project runs first, and both of its
    assistant specs turn it off in `afterAll`), so they test the agents-only dock. Specs for the
    switch and the pin turn it on for an admin of their own, as `assistant.spec.ts` does.
- **Go**: none; nothing on the server changes.

## Docs

Docs that describe today's docks, each updated in the step that makes it false:

- `docs/ARCHITECTURE.md`:
  - the Agents dock showing a session beside any page;
  - `GET /user/agent-sessions`, whose order it calls the dock strip's;
  - the frontend's polling;
  - the assistant as "a right-hand chat panel", a chat as "a tab in the panel", closing a tab, and
    a temp chat never listed as a tab;
  - the workflow actions page's buttons opening the panel.
- `docs/claude/other-namespace-components.md` and `web/CLAUDE.md`'s `paneNamespace` rule: the
  component and spec names they cite, if those move.
- `test/e2e/CLAUDE.md`: its preference rules name `agent_dock_open` and `assistant_open`.
- `web/src/i18n/*.json`: the `assistant.tabs.*` and `agentDock.*` keys go or change with the strips,
  in every locale; `agentDock.title` has an exemption in `web/src/i18n/i18n.test.ts`.
- Stay true: `README.md`'s "a chat panel on the right of every page", `api/CLAUDE.md`'s "the
  assistant panel", and the assistant's prompt (`api/internal/service/assistant_prompt.tmpl`, "a chat
  panel beside the page").
- The ADEVT-92 and ADEVT-405 design docs stay as written; this doc names what it replaces.

## Calls I made (for the owner to check)

1. **One dock replaces both.** ✦ and the agent button stay as ways in, each opening its view.
2. **Without the assistant, the dock is agents only**, today's Agents dock with the new list. With
   loom off, it's the assistant only.
3. **The pin shows only while the agent waits on the user**: Needs you, or Done and awaiting review.
   Not in the agent view, not in General.
4. **Folding is one setting for every item**, and a folded pin still shows a new question.
5. **The pin and the agent view share one reply draft.**
6. **An item with no agent has no pin**; its agent side shows Start agent to the assignee.
7. **↗ opens the item's page**, through the navigation guard.
8. **The list drops down from the top line**, with a filter, a key, and arrow keys, Enter and Escape.
9. **Inside a group, rows keep the server's order**, oldest first.
10. **A row goes once its agent has ended and its chat is closed**; closing keeps the history.
11. **A draft item isn't a row** until its first message.
12. **The second group is "Other agents"**, not "Agent working" as drawn, because it also holds
    paused and closing agents.
13. **An assistant approval marks a row's ✦ amber but doesn't move the row**; the groups follow the
    agent only, as the owner chose.
14. **The dock keeps the last chosen view across items**, except that a Chats row and General show
    the assistant view.
15. **A shortcut whose view is shown closes the dock**; the other switches the view.
16. **Rows are buttons, not links**; ↗ is the link.
17. **Picking a row keeps the dock open** at every width.
18. **Delivery in three steps**: the list first, then one dock, then the pin.
19. **The pin shows what the Inbox's waiting entry shows**, from the same helpers, so the pin, the
    Inbox and the count never disagree.
20. **Each way in opens the view it opens today**: `?tab=agent`, the header's badge and Start open
    the item's agent view; the workflow page's buttons open General.
21. **Open state and width carry over** from the dock the user had open; with both saved open, the
    agent view wins.

## Left to the builder

- Component, hook and preference names, and how the two providers become one.
- The list's key: free, works from inputs, listed in the shortcuts dialog.
- Where New chat and Temp chat sit in the assistant view.
- The copy (group labels within the meanings above, empty states, the Done pin) in every locale.
- Styling within `web/CLAUDE.md`'s tooltip and colour rules.
