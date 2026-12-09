---
status: approved
item: ADEVT-472
---

# Agents workspace page (ADEVT-472)

## Intent

The user works with loom agents through Weaver in two habits (found in the ADEVT-405 brainstorm,
`docs/superpowers/specs/2026-12-08-agents-dock-design.md`): answering an agent while reading its
item, and hopping between several agents. The Agents dock serves the first. This page serves the
second: a full-size chat, a rail with room for each agent's title and status (not just a chip), and
switching agents without going to the item page.

It is approach C of that brainstorm, which the user picked "for later, with space for it" when they
chose the dock. It is also where richer views of an agent's work (diffs, visualisations) will go
later, so the layout leaves room for a third column.

## Goals

- One page lists your active agents in a rail and shows the selected one's chat at full height,
  with everything the dock's pane offers (asks, reply, Start, Close, wrap-up, earlier sessions).
- Switching agents is one click in the rail and never leaves the page. The selection lives in the
  URL, so Back and Forward, a reload and a shared link bring it back.
- Above the chat, the item's display ID, title, a link to the item page, and a collapsible,
  read-only copy of its description.
- A half-typed reply survives switching agents and moving between the page and the dock, until a
  reload.
- Every request for an agent in another namespace goes to that namespace, the description read
  included.

## Non-goals

- Diffs, visualisations and other richer views (later items).
- Other people's agents: they stay on the Agents table pages.
- Changing how asks, replies, Start, Close and wrap-up behave: the pane comes over as it is.
- Changing the dock beyond an expand control and not rendering on this page; changing the Agents
  table pages beyond a header link; changing the sidebar.
- An API change: none is needed.

## Anti-goals

- A chat that doesn't fill the height left below the item header, or a page that scrolls the
  window to reach the reply box.
- Losing a half-typed reply on a switch of agent, or between the page and the dock.
- A rail that re-sorts rows on the client, or a row that moves for any reason other than its agent
  starting or stopping waiting on you.
- Polling at the fast rate for an agent nobody is looking at, or polling at all after leaving.
- Any request or query key for another namespace's item that goes to the active namespace.
- A dock that renders on this page, or a page that writes the dock's open preference by itself.
  The user's own toggles on the page keep the one-dock rule (see The dock on this page).
- A chat that switches to another agent without the user picking one.

## Constraints

- The loom integration is optional (`loom_enabled`). The dock's gate, `dockAvailable`
  (`web/src/utils/agentDock.ts`: loom on, signed in, not customer-only), is this page's gate too.
- No API change. `GET /api/v1/user/agent-sessions` (`useMyAgentSessions`,
  `web/src/hooks/useAgentSession.ts`) already returns your active agents across namespaces, waiting
  on you first, then oldest first.
- The rules in `web/CLAUDE.md` apply. Those this page touches: every string in all ten locale files
  (`web/src/i18n/*.json`, flat keys); no native `title` tooltips; `overflow-x-clip`, never
  `overflow-hidden`/`overflow-auto`, on an ancestor of the top bar, a desktop sidebar or a page's
  title row; every request, query key and invalidation of a component that can show another
  namespace's item goes through `paneNamespace` (`web/src/utils/agentDock.ts`); a component that
  observes a query stays mounted while that query is in error; every navigable page is reachable
  from the Ctrl/Cmd+K palette; pure modules only under Vitest, kept free of `@/api/client`.
- The top bar and the desktop sidebar stay sticky on this page
  (`test/e2e/tests/navigation/sticky-chrome.spec.ts`).
- Project keys match `^[A-Z][A-Z0-9]{1,4}$` (`api/internal/service/project.go`), so a display ID
  `KEY-N` splits unambiguously at its hyphen.

## Approaches

- **A. A page at `/user/agents`, beside Inbox, Watchlist and Feed (picked).** It composes the
  existing `AgentSessionPane` with a new vertical rail and a new item header. `AppShell` skips the
  dock on this route. `/user/*` pages draw the app sidebar and carry no namespace in the URL, which
  suits a page whose rail spans namespaces. (The route itself is declared in `App.tsx`; see Route
  and selection.)
- **B. A namespaced route (`/:namespace/agents/…`).** It ties the page to one namespace, which the
  item's decision 1 rules out, and the scope switcher would act on it.
- **C. A "maximised dock" with no route of its own.** It isn't a separate page (decision 1), and
  it can't keep the selection in the URL.

Within A, the rail is a new component rather than `AgentSessionList` with a vertical mode: its
rows carry the title, status label, wait reason and namespace, and need no tooltips. The strip
stays as it is.

The user decided the one point the item left open: on this page the top bar's Agents button keeps
toggling the dock's open preference, as on every other page. Here only its pressed state changes,
and the dock shows or not once you leave.

## Design

### What the user sees (from `lg` up)

```
┌ top bar ──────────────────────────────────────────── ⌕ ✉ ✦ [🤖 2] ┐
├ sidebar ┬ Your agents ─────────┬ ADEVT-405 Re-imaging Agent View  Open item ↗ ┤
│ …       │● ADEVT-405 Needs you │ ▸ Description                                │
│ Agents  │  Re-imaging Agent…   │ status · title · branch · Close · loom       │
│ …       │● ADEVT-231 Working   │ conversation …                               │
│         │  …                   │ ┌ Needs you ─┐                               │
│         │                      │ [Reply…]                               Send  │
└─────────┴──────────────────────┴──────────────────────────────────────────────┘
```

### Route and selection

- The URLs: `/user/agents` with no selection, and `/user/agents/:namespace/:itemRef` for an item,
  where `:namespace` is the namespace's URL segment (`toUrlSegment`, `d` for the default namespace)
  and `:itemRef` is the display ID (`ADEVT-405`).
- **Declare the route in `web/src/App.tsx`, beside `/admin`, not inside `UserPage`'s `/user/*`
  splat.** React Router ranks `/:namespace/agents` (the namespace Agents page) above `/user/*`, so
  a child of `UserPage` would never get the bare `/user/agents`: it would render the Agents table
  of a namespace called "user". `App.tsx` already declares `/admin` outside a splat for the same
  reason, and `docs/claude/adding-a-page.md` lists the trap. An explicit `/user/agents/…` route
  outranks `/:namespace/agents`. The page then draws `UserPage`'s layout itself (the container and
  `<AppSidebar />`): extract that layout into a component both use.
- One route for both forms (optional segments or a splat), so switching between them doesn't
  remount the page.
- Parsing turns the segment back into the real slug (`fromUrlSegment`) and the display ID into a
  project key (upper-cased) and an item number (a positive integer). A malformed or partial
  selection (`/user/agents/d`, `/user/agents/d/nonsense`) counts as no selection.
- The shown item is the selection; else the agent the page first showed without one; else none.
  With no selection, the page takes the rail's first row once, the first time the list has rows,
  and keeps it as page state until the user picks a row. It never follows the first row as the
  list changes: an agent that starts waiting on you moves to the top of the rail, but the chat
  you're reading stays. Back to `/user/agents` shows that same agent again. Nothing is written into
  the URL. (`resolveDockItem(route, last, rows)` in `web/src/utils/agentDock.ts` already has this
  shape, with the kept agent as `last`.)
- A selection that isn't in the rail still shows (expanding from the dock on someone else's item,
  or right after your agent ends and its row leaves the list). No row is then marked current.
- The rail's rows link to their selection URLs; a click pushes a history entry, so Back and Forward
  move between selections.
- The building, parsing and resolving are pure functions in a new client-free module beside
  `web/src/utils/agentDock.ts`, with Vitest tests.

### Layout

- The page fills the window below the top bar: the content column's height minus `UserPage`'s
  padding (`--app-header-h` in `web/src/index.css` holds the top bar's height). The rail and the
  chat scroll inside themselves; the window doesn't scroll to reach the reply box (the app footer
  may still sit below the page).
- From `lg` up, two columns: the rail at a fixed width with a border between, and the chat column
  filling the rest. A future third column (diffs, visualisations) can be added to the right of the
  chat in the same flex row.
- No ancestor of the top bar or the sidebar gets `overflow-hidden`/`overflow-auto`. The scroll
  containers are inside the page: the rail's list, the description, and the pane's conversation.
- The page has a visually hidden `h1`, "Agent workspace". The rail's heading reads "Your agents"
  and the item header's title is a heading too.

### The rail

- A `<nav aria-label="Your agents">` with its heading and a list from `useMyAgentSessions`, in the
  server's order, never re-sorted.
- Each row is a link holding:
  - the status dot (the colour of the agent's status badge, `AGENT_BADGE_COLOR` and `agentBadge`
    in `web/src/utils/agentSession.ts`, as the strip's dot), the display ID, and the status label
    (`agent.status.<badge>`);
  - the item title, wrapping to at most two lines;
  - the wait reason, when the row has one, muted, at most two lines;
  - a namespace badge when the rows span more than one namespace (`spansNamespaces`). The row
    carries `namespace_slug` and `namespace_name` but no icon or colour, so take those from the
    user's namespace list (`useNamespaceContext().namespaces`) when it holds the slug, else show
    the name alone.
- The current row (the shown item, by `sameDockItem`) has `aria-current="true"` and the strip's
  highlight. No tooltips anywhere in the rail: everything shows in the row.
- The shown agent's live session view is polled faster than the list. When it disagrees with its
  row (`rowOutOfDate`), the page invalidates `MY_AGENTS_KEY` and `NEEDS_YOU_KEY`, as `AgentDock`
  does today. Move that effect into a hook both use, with no change to the dock's behaviour.

### The item header

- At the top of the chat column: the display ID, the item's title as a heading, and an "Open item"
  link to the item page (`itemPath`, `web/src/utils/globalView.ts`), in the same tab.
- The item comes from `useWorkItem(projectKey, itemNumber, ns)` with `ns` from `paneNamespace`, the
  same call the pane makes, so the two share one cache entry and one request. Until it loads, the
  title comes from the rail's row when there is one, else only the display ID shows.
- Under it, a "Description" disclosure button (`aria-expanded`, `aria-controls`, a chevron),
  closed by default. Its open state is page state: it stays as set while you switch agents, and
  resets on a reload.
- Open, it shows the description rendered with the item page's typography (`prose prose-sm
  dark:prose-invert max-w-none text-gray-700 dark:text-gray-300 break-words`), through
  `react-markdown`, `remark-gfm` and `getMarkdownComponents()`
  (`web/src/components/ui/markdownComponents.tsx`): GFM, Mermaid diagrams, authenticated images
  and attachment links. It is not `DescriptionWithInlineComments`, which reads comments and members
  from the active namespace and carries the inline-comment threads; a read-only copy needs neither.
  The region is capped (about a third of the window) and scrolls inside.
- An empty description shows "No description." A failed item read shows the localized error
  (`getLocalizedError`) in the region; loading shows a spinner.

### The chat

- `AgentSessionPane` (`web/src/components/agent/AgentSessionPane.tsx`), keyed by item as the dock
  keys it, fills the height left below the item header.
- Drafts need no new work: the pane already keeps the reply draft in the dock provider's store
  (`AgentDockProvider`, mounted around the whole `AppShell`), keyed by agent session ID.

### Narrow screens (below `lg`)

- No selection in the URL: the rail fills the width, and the chat column isn't rendered.
- A selection: the chat fills the width, the rail is hidden, and a back link ("Back to your
  agents", an arrow and the text, hidden from `lg` up) at the top of the chat column goes to
  `/user/agents`.
- The rail's width is CSS on the URL's selection (`hidden lg:flex` and the like). The chat column
  without a selection is left out below `lg` by `useMediaQuery` (`web/src/hooks/useMediaQuery.ts`),
  not hidden by CSS: a hidden chat would still poll its session, which the anti-goals forbid.

### The dock on this page

- `AppShell` doesn't render `<AgentDock />` while the path is the workspace's. The assistant's
  panel renders as today when the Agents dock's preference is closed, and the one-dock rule is
  unchanged.
- The page never writes `agent_dock_open` by itself. The top-bar Agents button, its count and its
  shortcut stay, and keep toggling the preference (the user's decision).
- `AgentDockProvider`'s one-dock rule stays global, with no exception for this page. So the user's
  own toggles here behave as they do everywhere:
  - pressing the Agents button (or its shortcut) while the assistant's panel is open closes the
    assistant, and no dock appears on this page;
  - opening the assistant while the Agents dock's preference is open turns that preference off, so
    the dock doesn't come back when you leave.
- The dock follows the page's selection as it follows item pages: the provider's route parse
  (`dockItemFromPath`) also reads a workspace URL. So after you leave for a page with no item, the
  dock shows the agent you last selected on the page.

### Ways in

- **The dock's header:** an expand button (lucide `Maximize2`) left of the close button, named
  "Open in the agent workspace". It opens the page on the dock's current item through
  `useNavigationGuard`'s `guardedNavigate` (an unsaved comment on the item page still asks first),
  or on `/user/agents` when the dock has no item.
- **The Agents table pages:** an "Agent workspace" link in the header of `GlobalAgentsPage` (the
  global `/d/agents` and each namespace's `/<slug>/agents`; `GlobalPageHeader` takes children for
  this) and of `ProjectAgentsPage`, opening `/user/agents`. It shows only while `dockAvailable`
  holds (`useAgentDock().available`).
- **The palette:** the page has no sidebar entry, so `buildNavigationCatalog`
  (`web/src/utils/navigationCatalog.ts`) gets a hand-written "Agent workspace" entry in the `user`
  group, inside the existing `!isCustomerOnly(user)` block and only when `agentsEnabled`, opening
  `/user/agents`.

### Polling

- The page observes `useMyAgentSessions(available)`: 30 s, the same query and key the dock uses.
- The pane polls the shown agent's session view every 5 s, as in the dock (`tabOpen: true`).
- Leaving the page unmounts both observers. The dock provider's own list query runs only while the
  dock's preference is open, as today.

### Off, empty, loading and error states

- **Loom off, or a customer-only user** (`!dockAvailable`): the heading and the Agents page's
  loom-off box (`agents.loomOff`, in the dashed box `GlobalAgentsPage` uses). No queries run, and
  no link to the page shows anywhere (dock, Agents pages, palette).
- **No agents and no selection:** the rail shows the dock's empty text (`agentDock.empty`) and
  takes the width; there is no chat column.
- **The list loading:** a spinner in the rail. With a selection the chat loads on its own; without
  one the chat column shows a spinner until the list picks the first row.
- **The list failed:** the rail shows `getLocalizedError(error, t, 'agentDock.loadFailed')`. With a
  selection the chat still works; without one there is no chat column.

### Strings

New keys, in all ten locale files: the page title ("Agent workspace", also the links' and the
palette's label), the dock's expand button ("Open in the agent workspace"), "Open item", "Back to
your agents", "No description." and the item read's fallback error. Reused: `agentDock.yourAgents`,
`agentDock.empty`, `agentDock.loadFailed`, `agents.loomOff`, `agent.status.*`, and the existing
"Description" label.

### Docs

`docs/ARCHITECTURE.md`'s Loom section names the dock where it says where an agent's chat shows,
who polls `GET /user/agent-sessions`, and the 5 s poll. Add the workspace page to each.

## Testing

- **Vitest** (pure modules):
  - the new workspace module: building a URL from an item (the default namespace as `d`), parsing
    it back, malformed and partial selections, the shown-item rule (the selection, else the kept
    agent, else the first row, else none; a kept agent that has left the list still shows), and
    the "is this the workspace's path" check `AppShell` uses;
  - `web/src/utils/agentDock.test.ts`: `dockItemFromPath` reads a workspace URL;
  - `web/src/utils/navigationCatalog.test.ts`: the palette entry is present for a member with loom
    on, and absent with loom off and for a customer-only user.
- **E2E**, a new `test/e2e/tests/workitems/agents-workspace.spec.ts` on the loom stub
  (`test/e2e/lib/loom.ts`: `setUpAgentItem`, `startAgentAndWait`):
  1. The header links on the global and the project Agents pages open the page on the first agent,
     and the bare `/user/agents` is the workspace, not a namespace's Agents table.
  2. With two agents, clicking the second row switches the chat in place: the path stays under
     `/user/agents`, the URL names the agent, `aria-current` moves. Back and Forward move the
     selection.
  3. A typed reply survives switching away and back, and is still in the dock's reply box after
     "Open item" takes you to the item page with the dock open.
  4. The selection survives a reload.
  5. With the dock open on an item page, its expand button opens the page on that agent. The dock
     doesn't render on the page (assert the absence only after the preferences read, per
     `test/e2e/CLAUDE.md`), and it's back, preference unchanged, after leaving.
  6. The description is closed at first, opens to show the item's description, and closes again.
  7. On a phone-sized viewport, the rail fills the width; picking an agent shows its chat alone; the
     back link returns to the rail.
  8. A user with no agents sees the empty text (after the list's response). A customer-only user
     who visits the URL sees the loom-off text and no rail.
- **E2E**, `test/e2e/tests/workitems/agents-workspace-namespace.spec.ts`. It has to be its own file:
  it turns namespaces on, so it must run in the serial `namespace` Playwright project, which picks
  specs by "namespace" in the name (`test/e2e/playwright.config.ts`). With one agent in the default
  namespace and one in a second, the rows carry namespace badges. Selecting the second namespace's
  agent loads its chat, and the item read (the description), the session view and a reply all go to
  `/api/v1/<its slug>/projects/…` (Playwright's `waitForRequest`).
- **`sticky-chrome.spec.ts`:** add the workspace page to the top bar and sidebar checks ("stay in
  view when … scrolls").
- Loom-off can't be driven in the E2E stack (loom is on there); `dockAvailable`'s unit tests and the
  shared gate cover it.

## Calls I made (for the user to check)

1. The page lives at `/user/agents/<namespace>/<KEY-N>` (`d` for the default namespace), beside
   Inbox, Watchlist and Feed. The sidebar doesn't change. The route is declared in `App.tsx` so it
   outranks the namespace Agents page. One side effect: a namespace whose slug is `user` (which the
   API doesn't reserve) loses its own Agents page to this one. Reserving the slug would be an API
   change, so it's left alone.
2. A palette entry, "Agent workspace", gated like the links: the web rules require every page in
   the palette.
3. The read-only description renders the item's Markdown as the item page does (GFM, diagrams,
   images, attachment links) but without inline comments and the sub-item status chips. It starts
   closed, and stays as you set it while you switch agents, until a reload.
4. A selected item that isn't in the rail still shows (expanding from the dock on someone else's
   item, or right after your agent ends). No row is marked then.
5. After you leave the page, the dock shows the agent you last selected there.
6. With no selection, wide screens show the first agent without writing it into the URL; narrow
   screens show the rail. The page keeps that agent until you pick another, even when a new agent
   that needs you moves to the top of the rail.
7. The one-dock rule stays as it is on this page. Pressing the Agents button here while the
   assistant is open closes the assistant, with no dock appearing. Opening the assistant here turns
   the dock's preference off, so the dock doesn't come back when you leave. The page itself never
   changes the preference.
8. Names: "Agent workspace" for the page, its links, the palette and the expand button; the rail's
   heading is "Your agents".
9. "Open item" opens the item page in the same tab (a middle-click still opens a new one); so do the
   rail rows' links within the page.
10. A malformed selection URL counts as no selection.
11. Two E2E files, because the cross-namespace case has to run in the namespace project.

## Left to the builder

- File, component and hook names beyond those above.
- The rail's width and the rows' styling, within `web/CLAUDE.md`'s colour and tooltip conventions;
  whether the strip and the rail share the dot colour map.
- Whether the expand button gets a tooltip in the repo's pattern (never `title`).
- The exact copy of the new strings in each locale.
- Whether the page shows a spinner while the public settings load, rather than the loom-off box.
- How the dock provider reads a workspace URL without an import cycle between
  `web/src/utils/agentDock.ts` and the new workspace module: for example, the provider composes
  the two parsers, or the workspace module imports only types from `agentDock.ts`.
