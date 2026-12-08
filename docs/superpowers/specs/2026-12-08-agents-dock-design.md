---
status: approved
item: ADEVT-405
---

# Agents dock (ADEVT-405)

## Intent

The user works with loom agents through Weaver all day, in two ways: they answer an agent while
reading its item's description, and they hop between several agents. Today an agent's chat lives in
the item page's Agent tab, the sixth of eight tabs, below the description and the sub-items. Every
way in lands at the top of the item page: the header's agent badge switches the tab out of sight
(`onOpen={() => setActiveTab('agent')}`, `web/src/pages/WorkItemDetailPage.tsx`), and the links
from the project and global Agents pages and the Feed (`?tab=agent`) open the item scrolled to the
top. So every visit costs a scroll and a click, and the chat is never beside the description.

This change moves the chat into an **Agents dock**: a column beside whatever page is open, like the
assistant's dock (✦), with a strip of the user's agents across the top. Clicking an agent opens its
item beside its chat.

## Goals

- Any way into an agent (top bar, item header, Agents pages, Feed, an old `?tab=agent` link) shows
  its chat without scrolling, with the agent's item page beside it.
- Hopping to another of your agents takes one click from any page, and that agent's item comes up
  beside its chat.
- The top bar shows how many of your agents are waiting on you.
- The agent list and the agent's chat are separate components that a later workspace page can
  reuse (see Room for the workspace).

## Non-goals

- The Agents workspace page (approach C below), diffs, and visualisations: a later item.
- Changing what the conversation shows or how asks, replies, starting and closing behave. They
  move into the dock as they are.
- The Feed (`/user/feed`): it stays as it is, and its links open the dock.
- Other people's agents in the dock's strip. They stay on the project and global Agents pages.
- Rearranging the item page for narrow screens (see Calls).

## Anti-goals

- A chat that sits below the fold again, on any route into it.
- A dock that covers the page on desktop. It sits beside the page, as the assistant's does.
- Losing a half-typed reply when the dock switches to another agent.
- Polling loom at the fast rate for agents nobody is looking at.

## Constraints

- The loom integration is optional (`loom_enabled`). With it off there is no button, no dock, and
  `?tab=agent` does nothing, as today.
- One active session per item (`loom_sessions_active`), so "the item's agent" is always one session
  or none.
- Weaver's session rows change only when the worker's `loom.sync` task reads loom (every 30 s);
  only the per-item session view (`GET …/agent-session`) reads loom live.
- No breaking API change (root `CLAUDE.md`): the one API change is a new endpoint.
- The rules in `web/CLAUDE.md` apply. Some the dock touches: every string in all locale files; no
  native `title` tooltips; never a `<Modal>` over a `<Modal>`; clip overflow with `overflow-x-clip`
  near sticky chrome; read a mutation's result with `mutateAsync` where it can run twice; treat an
  approval's tool input as untrusted.
- The top bar, the desktop sidebars and the item page's header and properties panel stay sticky
  (`test/e2e/tests/navigation/sticky-chrome.spec.ts`).

## Approaches

Three were drawn at a 1440 px window and compared side by side:

- **A. Agents dock beside any page (picked).** An app-wide column like the assistant's dock, with
  a strip of your agents. Picking one opens its item beside the chat. It serves both habits, keeps
  the real (editable) item page beside the chat, and reuses a pattern Weaver already has. It costs
  the most of the three.
- **B. Chat column on the item page only.** The chat in a column beside the description, with a
  menu at its top for jumping to another agent's item. Less work, but hopping only works from an
  item page and nothing shows who's waiting from elsewhere.
- **C. Agents workspace page.** A list of agents, the selected chat, and a read-only copy of the
  item's description on one page. Hopping is smoothest, but the description beside the chat is a
  copy, and the item page still has no chat beside it.

The user picked **A for now, with space for C**: C comes later as the place for richer views of an
agent's work, such as diffs and visualisations.

## Design

### What the user sees

```
┌ top bar ─────────────────────────────────── ⌕  ✉  ✦  [🤖 2]  Aidan ┐
├ sidebar ┬ the page (here, ADEVT-405) ──────┬ props ┬ Agents      ✕ ┤
│ Items   │ ADEVT-405  In progress  High      │Status │ ●405 ●231 ●385 │ ← your agents
│ Board   │ Re-imaging Agent View             │…      ├────────────────┤
│ Agents  │ Description                       │       │ Needs you · …  │ ← the item's agent
│ …       │ Focus on re-imaging the …         │       │ conversation   │
│         │ Sub-items                         │       │ ┌ Needs you ─┐ │
│         │ Comments  Activity  Time  …       │       │ └────────────┘ │
│         │                                   │       │ [Reply…] Send  │
└─────────┴───────────────────────────────────┴───────┴────────────────┘
```

### The top bar

- A `Bot` (lucide) button left of the assistant's `Sparkles` button, shown while loom is on and
  the user isn't customer-only (`isCustomerOnly`, `web/src/utils/sidebarNav.ts`). It toggles the
  dock and is `aria-pressed` while the dock is open.
- Its badge counts your agents waiting on you, in the style of the Inbox button's badge, hidden at
  zero. It reads `useNeedsYouCount` (`web/src/hooks/useAgentSession.ts`), the count behind the
  Feed's sidebar badge, so the two always agree and no new polling is added.
- A keyboard shortcut toggles the dock from anywhere, inputs included (as `Ctrl+.` does for the
  assistant). The shortcuts dialog lists it.

### The dock

- **Frame.** The assistant dock's frame (`AssistantPanel`'s `<aside>`): a column pinned below the
  top bar from `lg` up, a fixed overlay below `lg`, full width below `sm`. You can drag it between
  320 px and 60% of the window, 420 px by default (`web/src/utils/assistantWidth.ts`). The open
  state and width are user preferences (`agent_dock_open`, `agent_dock_width`), like
  `assistant_open` and `assistant_width`, so they follow the user between devices.
- **One dock at a time.** At most one dock renders. Opening either writes the other's open
  preference to false. If both preferences say open (set on two devices, say), the Agents dock
  renders and `assistant_open` is written false. Each dock keeps its own width. The assistant's
  dock exists only for admins (`available` in `web/src/contexts/AssistantContext.tsx`). For
  everyone else the Agents dock is the only one, and with loom off the assistant's dock behaves as
  it does today.
- **Header.** The `Bot` icon, "Agents", and a close button.
- **Strip: your agents.** One chip per agent from `GET /user/agent-sessions` (below), labelled with
  the item's display ID, with a dot in the colour its status badge uses (`AGENT_BADGE_COLOR`,
  `web/src/utils/agentSession.ts`). The chip's tooltip gives the item title, the status, and the
  namespace when your agents span more than one. Agents waiting on you come first (Needs you, then
  Done awaiting review), then the rest, each group oldest first. A new agent joins the end of its
  group, and a chip moves only when its agent starts or stops waiting on you. The chip of the agent
  shown below is highlighted. Clicking a chip opens that agent's item page (see Which item the dock
  is on), through the app's navigation guard (`useNavigationGuard`) so an unsaved comment still
  asks first. The dock stays open after the click at every width, phones included: below `lg` the
  overlay keeps showing the chat you hopped to, and closing it shows the item. The strip keeps the
  server's order and never re-sorts on the client. It scrolls sideways when it overflows, like the
  assistant's tab strip, and is hidden when you have no agents.
- **Pane: the item's agent.** Everything the Agent tab shows today (`AgentTab`), laid out for a
  full-height column:
  - a header row: status badge, session title, branch, Close (for managers), "Open in loom";
  - the loom error banner and the wrap-up progress (`AgentClosing`);
  - the conversation, filling the height left over and scrolling inside itself. The `max-h-[60vh]`
    cap in `AgentConversation` goes, and "follow the newest turn when at the bottom" stays;
  - the needs-you asks and the reply box at the bottom;
  - an ended session: the close failure if any, "ended", and Start again;
  - no session: the empty text with Start agent for the assignee, or the assign hint;
  - earlier sessions' archived chats (`AgentArchives`): listed in the pane when no session is live,
    and otherwise behind an "Earlier sessions (N)" toggle in the pane header.
- **The pane loads what it needs.** It's addressed by namespace, project key and item number. From
  those it reads the session view, the item (for its assignee) and your role in the item's project
  (as `WorkItemDetailPage` derives `canEdit` from the project's members). So it behaves the same on
  an item page, on any other page, and in a later workspace, with no data passed in by the page.
  On an item page those reads may repeat the page's own; that's acceptable.
- **Every pane request goes to the item's namespace.** The strip spans namespaces, and off an item
  page the dock may show an item from a namespace other than the page's. So every request the pane
  makes uses the namespace the pane is addressed by, never the active one (`nsPrefix()` without a
  slug, `web/src/api/client.ts`). That covers the session view, turns, send, answer, start, close,
  copy now, skip wrap-up, archives, archived chats and the item and members reads. Their query keys
  and invalidations carry the namespace the way `agentSessionQueryKey` does. Today
  `useStartAgentSession`, `useCloseAgentSession`, `useCopyAgentNow`, `useSkipAgentWrapUp`,
  `useAgentArchives` and `useWorkItem` take no namespace, nor do `StartAgentModal`,
  `CloseAgentModal`, `AgentClosing` and `AgentArchives`. Each gains an optional one, and existing
  callers that pass none behave as before.
- **Reply drafts survive hopping.** A reply typed for one agent is still there after you hop away
  and back, or close and reopen the dock, until it's sent or the page reloads. The dock's provider
  holds the drafts in memory at the `AppShell` level, keyed by agent session ID. Only the reply
  box's draft is kept. Answers to an agent's questions (`AskTextModal`) and the Feed's reply boxes
  keep their own local state, as today.

### Which item the dock is on

1. **On an item page** (`/:namespace/projects/:key/items/:number`): that item, always. The dock
   follows navigation, so Back and Forward move it too. An item with no agent shows the pane's
   empty state.
2. **Anywhere else**: the item it was last on, for as long as the app stays open. With none yet, it
   shows the first agent in the strip. With no agents at all, it says so: "No agents are running for
   you. Start one from an item assigned to you."

`pageContextFromLocation` (`web/src/utils/assistantContext.ts`) already parses item routes for the
assistant; reuse it, or the parser under it.

### Ways in

- The top-bar button, and the shortcut.
- **The item header's agent control** (`AgentButton`): the live session's status badge opens the
  dock on this item. After Start agent succeeds, the dock opens on it.
- **Links with `?tab=agent`**: the project Agents page (`ProjectAgentsPage`), the global Agents page
  (`GlobalAgentsPage`), the Feed (`itemAgentTabPath`, `web/src/utils/needsYou.ts`), and old
  bookmarks. The links keep this form. The item page reads the parameter, opens the dock (writing
  `agent_dock_open: true`, even if you had closed it), shows Comments as its tab, and clears the
  parameter as it does today. With loom off, or for a customer-only user, the parameter is cleared
  and does nothing. A comment where it's read says the parameter's name predates the dock.

### The item page

- The Agent tab goes: `'agent'` leaves the `Tab` union and the tab list, and `AgentTab` becomes
  `AgentSessionPane` in the dock.
- The header controls stay (Start agent, or the live session's badge, on desktop and mobile), and
  now open the dock.
- Nothing else on the page changes. The page narrows beside the dock as it does beside the
  assistant's. At 1440 px with the left sidebar open, the description keeps about 490 px, or about
  640 px with the sidebar collapsed.

### Polling

- The shown agent's session view: every 5 s while the dock is open, as with the Agent tab open
  today (`agentPollMs`, `AGENT_POLL_OPEN_MS`). With the dock closed, the item header's badge keeps
  its 30 s poll.
- `GET /user/agent-sessions`: every 30 s while the dock is open. The rows change only on
  `loom.sync`. The highlighted chip may take its status from the pane's live view, so the two
  don't disagree for up to 30 s.
- The top-bar count: the Feed's existing 30 s query.
- With the dock closed, nothing polls that doesn't poll today.

### API: `GET /api/v1/user/agent-sessions`

- **Returns** the caller's active agent sessions: those on items assigned to them, in projects where
  they hold a read role (owner, admin, member, viewer), across namespaces, sessions being closed
  included, ended ones not. It sorts them in the strip's order (waiting on you first: `needs_you`,
  then `your_turn` with verdict `done`; then the rest; each group by `created_at` ascending). It
  never calls loom, and returns an empty list while loom is off. It refuses a missing caller and a
  system key, like `GET /user/agent-sessions/needs-you`.
- **Row shape**: the needs-you row's (`NeedsYouSession` in `web/src/api/agentSessions.ts`): the
  session's fields plus `item_number`, `item_title`, `repository_name`, `project_key`,
  `project_name`, `namespace_slug`, `namespace_name`, `can_answer`. No pagination and no cap, like
  needs-you: one user's active agents are few.
- **Built** as `LoomSessionRepository.ActiveForUser`: the needs-you query
  (`needsYouForUserQuery`, `api/internal/repository/loom_session.go`) without its group and
  close-request filters, and with the order above. Then `AgentSessionService.ListMine` and
  `AgentSessionHandler.ListMine`, routed next to needs-you in `api/cmd/server/main.go`.
- As with needs-you, while namespaces are disabled, sessions in non-default namespaces are listed,
  but their per-item reads 404 until namespaces are re-enabled.

### Room for the workspace (C)

Build the dock from three parts that don't know they're in a dock:

- `useMyAgentSessions` (the new endpoint);
- `AgentSessionList`, the strip, which a vertical list can later stand in for;
- `AgentSessionPane`, the pane, addressed by namespace, project key and item number, which works
  in any container.

A later workspace page composes them with an item preview and diff or visualisation panels, and the
dock header gets an "expand" control that opens it. Neither is built now.

### Wording that names the Agent tab

These texts send people to the Agent tab and change with it:

- `api/internal/service/agent_prompt.tmpl` (two lines), with
  `api/internal/service/testdata/agent_prompt.golden` and `agent_prompt_test.go`. The new wording
  is "the item's agent chat in Weaver", which stays true wherever the chat lives.
- `outputCutNote` in `api/internal/service/transition_output_reply.go`, with its test. Comments
  already posted keep the old wording.
- `README.md` (the Loom feature line) and `docs/ARCHITECTURE.md` (the Loom section's opening, and
  the polling line).
- Code comments that name the Agent tab (`useAgentSession`, `web/src/utils/agentSession.ts`,
  `itemAgentTabPath`).

## Testing

- **Go**: `ListMine` through a handler test that sends the request (`httptest` and chi wiring, per
  `api/CLAUDE.md`). Cover: no caller → 401; system key → 403; loom off → `[]`; only the caller's
  assigned items; a viewer role is listed and a customer isn't; ended sessions left out and closing
  ones kept; the order. Add a repository test if the package has a pattern for the needs-you query.
- **Web unit tests** (pure modules, no DOM): the strip order, the "which item the dock is on" rule,
  the item-route parse, and the width clamp if `assistantWidth.ts` is generalised.
- **E2E**, a new `test/e2e/tests/workitems/agents-dock.spec.ts` on the loom stub
  (`test/e2e/lib/loom.ts`, `setUpAgentItem`):
  1. From the project Agents page, one click lands on the item with the dock open on its agent.
     At 1440×900, the description and the reply box are both in the viewport without scrolling.
  2. With two agents, clicking the other chip opens its item with its chat. A typed draft is still
     there after hopping back.
  3. The top-bar badge counts the agents waiting on you, and drops once one is answered and the
     poll passes.
  4. The top-bar button and the shortcut toggle the dock, and the assistant's dock closes when it
     opens (where the assistant is available in E2E).
  5. On a phone-sized viewport, the item header's control opens the dock as an overlay, and it
     stays open after a chip click.
  6. An agent in a second namespace, reached from a page in the first: its chat loads, and a
     reply and a Close go to its own namespace. Check the browser's requests (Playwright's
     `waitForRequest`) for `/api/v1/<its namespace>/projects/…`.
  7. `?tab=agent` opens the dock even when you had closed it.
- **Update** the specs that use the tab: `agent-session.spec.ts` and `agent-close.spec.ts` (open
  the dock instead of clicking the Agent tab), and `agents-page.spec.ts` and
  `feed-need-yous.spec.ts` (the URL still ends `?tab=agent`; assert the dock rather than the tab).
  Run `sticky-chrome.spec.ts` with the dock open.

## Calls I made (for the user to check)

1. The strip lists only **your** agents (items assigned to you), across namespaces. Anyone else's
   agent shows in the dock only while you're on its item.
2. Agents waiting on you sort first. Otherwise chips keep their places: oldest first, new ones at
   the end.
3. Clicking a chip **opens that agent's item**, from any page.
4. On an item page the dock always shows that item's agent. Elsewhere it keeps the last one.
5. The **Agent tab goes**. Start, close, wrap-up and earlier sessions all move into the dock.
6. **One dock at a time**: opening Agents closes the assistant, and the other way round.
7. Links keep their `?tab=agent` form, which now opens the dock.
8. No narrow-screen rearranging of the item page this round. The properties column stays, and the
   description keeps about 490 px at 1440 px.
9. Reply drafts survive hopping and closing the dock, until a reload. Drafts of answers to an
   agent's questions don't.
10. A keyboard shortcut toggles the dock.
11. If both docks were left open (on two devices, say), Agents wins.
12. On a phone, the dock stays open after you hop to another agent. Close it to see the item.
13. `?tab=agent` opens the dock even if you'd closed it, and it stays open afterwards.

## Left to the builder

- File and component names beyond those above, and whether the dock frame becomes a shared
  component used by both docks or a shared set of classes.
- The shortcut's key. It must be free (see `useKeyboardShortcut` calls), work from inputs, and be
  listed in the shortcuts dialog.
- Strip and chip styling within `web/CLAUDE.md`'s tooltip and colour conventions, and the strip's
  accessible roles. The chips navigate, so they are links or buttons that navigate, not tabs.
- The empty states' exact copy, in all locales.
