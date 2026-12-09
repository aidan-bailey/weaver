# One dock for the assistant and agents (ADEVT-475) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace `AssistantPanel` and `AgentDock` with one right-hand dock that has an Assistant/Agent switch for an item, as step 2 of the ADEVT-473 design.

**Architecture:** One provider (`DockProvider`) replaces `AssistantProvider` and `AgentDockProvider`. It owns the open state, the kept view, the list and the item state machine (`TabState`, extended so the agent view can show an item without asking for its chat). One `Dock` component holds the shared frame, the top line, the list, the switch and both views. `AssistantChatPane` (cut out of `AssistantPanel`) is the assistant view, and `AgentSessionPane` is the agent view as it is. Every decision (which item, which view, who gets what, the preference carry-over) is a pure function under Vitest.

**Tech Stack:** React 19, TanStack Query, i18next, Vitest (no DOM), Playwright.

**Spec:** `docs/superpowers/specs/2026-12-09-assistant-and-agents-dock-design.md` ("Delivery" step 2; read "The dock", "The top line", "The list", "The item view" without the pin, "Which item the dock shows", "Ways in", "Polling", "What goes and what stays", "Testing", "Docs", "Calls I made").

## Global Constraints

- No API change and no migration. New preference keys go through `PUT /user/preferences/{key}`.
- Every new string goes in `web/src/i18n/en.json` and every other locale (`ar de es fr ja ko pt zh`). The `i18n completeness` suite enforces this.
- No native `title` tooltips. Never a `<Modal>` over a `<Modal>`. Use `overflow-x-clip` near sticky chrome.
- Unit tests only for pure modules, kept free of `@/api/client` (type imports only from `@/api/*`).
- Every request of a component that can show another namespace's item goes through `paneNamespace`.
- Not in this step: the pin, its fold preference and the shared draft between the pin and the agent view (step 3). Polling stays as today: the session view polls only while the agent view shows it.
- Commits start with `[ADEVT-475]`. Never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Run web checks through loom jobs with the pinned toolchain: `loom job run -d "…" -- nix develop -c make test-web`, or `nix develop -c sh -c 'cd web && npx vitest run src/utils/<file>.test.ts'`.

## Calls this plan makes (where the design is silent)

1. **The Agents workspace page (`/user/agents`, ADEVT-472, built after the design).** On that page the dock never shows its agent view, since the page shows the agent. The dock renders only while it shows the assistant view, and it has no switch there. This matches today: the Agents dock hides on the page and the assistant panel still shows. The page's selection drives the dock as an item page does, but it never asks for a chat by itself. The assistant view asks when it shows the item.
2. **The agent view with no item chosen** (on General, or before anything is shown): the agent view shows the last item shown that still has an active agent, else the first agent waiting on you, else the first agent, else the empty text. The item it lands on is kept, as today's Agents dock keeps `last`. So a user whose kept view is the agent view opens the dock on a page with no item and sees an agent, as today, not General.
3. **Leaving an item page while the dock is on the agent view** keeps that item shown. A draft or a pending chat lookup from the visit becomes a bare item. On the assistant view, the visit's draft still goes and the dock returns to what it showed before, as today.
4. **Closing the chat the dock shows, on an item with an active agent**, shows that item's agent view without changing the kept view (an override, like the Chats and General exceptions, per call 23). The next item follows the kept view.
5. **The workflow page's prefill** opens General, which shows the assistant view without changing the kept view.
6. **Names:** the landmark is "Assistant and agents" for a user with both, "Assistant" for the assistant only and "Agents" for agents only, so the members' specs keep finding `complementary` "Agents". The dock's test id is `dock`. The list's test ids become `dock-list`, `dock-row` and `dock-group-count`, the top line's `dock-top-line` and `dock-open-item`. The Agents dock's `agent-dock-toggle` and `agent-dock-expand` and the assistant's `assistant-toggle` and `assistant-*` view ids stay.
7. **Preference keys:** `dock_open`, `dock_view` (`'assistant' | 'agent'`) and `dock_width`. Each one is read from the old keys until the dock saves its own.

## Review Focus

1. **The agents list still loading or failed while the agent view has no item:** a spinner, or the load error, never the empty text. Pinned by `agentFallback(undefined)` returning null (Task 2) and by the Dock's three-way render (Task 3).
2. **The shown agent ends while it is shown:** the dock stays on the item, showing the ended session, and never jumps to the fallback. Pinned by a `dockDisplay` case with a bare item whose agent row is gone (Task 2).
3. **A chat closed in another tab while shown, on an item with an agent:** the dock moves to that item's agent view. Pinned by `onClose` with an agent item (Task 1); the Dock's orphan effect calls it.
4. **Leaving an item page on the agent view while the chat lookup is in flight:** the item stays shown and the late answer is dropped. Pinned in Task 1.
5. **A saved view the user can no longer have** (`dock_view: 'agent'` after loom goes off, or garbage in `dock_view` or `dock_width`): the half they have, and the default width. Pinned by `dockDisplay` and `dockPrefs` cases (Task 2).

---

### Task 1: The item state gains a bare item and a view override

**Files:**
- Modify: `web/src/utils/assistantTabs.ts`
- Test: `web/src/utils/assistantTabs.test.ts`

**Interfaces:**
- Produces:
  - `type DockView = 'assistant' | 'agent'`
  - `TabState` with two new fields:
    - `bare: AssistantItemRef | null`: an item shown without its chat asked for. Never set together with `draft` or `want`.
    - `override: DockView | null`: the view this state shows whatever the kept view; null follows the kept view.
    - `initialTabState` sets both to null.
  - `shownRef(s: TabState, tabs: AssistantTab[]): AssistantItemRef | null`: `want ?? draft ?? bare ??` the active chat's item, or null for none.
  - `onRouteChange(s, item, tabs, opts: { ask: boolean; view: DockView }): RouteStep`
  - `onPick(s, item, chatId, opts: { ask: boolean; override: DockView | null }): RouteStep`
  - `onAsk(s: TabState): RouteStep`
  - `onGeneral(s: TabState): TabState`, which replaces `onSelect`
  - `onViewChosen(s: TabState): TabState`
  - `onClose(s: TabState, id: string, agentItem: AssistantItemRef | null): TabState`
  - `onLookup`, `onLookupFailed` and `onDraftCreated` keep `s.override`.

Rules (each is one or more test cases):
- `onRouteChange` with an item:
  - an open chat gives `showing(id)` with the override null;
  - otherwise, with `ask`, it wants the item (origin `'route'`) and returns it as `lookup`;
  - otherwise it gives `bare: item` with no lookup.
- `onRouteChange` with null (leaving item pages):
  - on `view: 'agent'`, a route want or a route draft becomes `bare` (the item stays) and the want is dropped, so a late `onLookup` for it is ignored;
  - on `'assistant'`, it behaves as today (the draft goes back to `beforeDraft`, the want is dropped);
  - a bare item and the override stay.
- `onPick`:
  - with a `chatId`, it shows that chat;
  - the same draft or want is kept, as today;
  - with `!ask`, it gives `bare: item` and no lookup;
  - with `ask`, it wants the item (origin `'pick'`) with a lookup;
  - every result carries `opts.override`.
- `onAsk`: a bare item becomes a want (origin `'pick'`) with a lookup, keeping the override; any other state is unchanged, with no lookup.
- `onGeneral`: `showing(null)` with `override: 'assistant'`.
- `onViewChosen`: the same state with the override null.
- `onClose`:
  - when the closed chat is the one shown (active, with no draft, want or bare), an `agentItem` gives `bare: agentItem, override: 'agent'`, and null gives General with `override: 'assistant'`;
  - otherwise, as today, `activeId` and `beforeDraft` drop the id.

- [ ] **Step 1: Update `assistantTabs.test.ts`.** Migrate the current `onRouteChange`, `onPick`, `onSelect` and `onClose` cases to the new signatures (`{ ask: true, view: 'assistant' }`, `{ ask: true, override: null }`, `onGeneral`, `agentItem: null`) and add one case per rule above. Include:
  - "a route's item in the agent view with ask off is bare";
  - "leaving an item page on the agent view keeps a visit's draft as bare";
  - "leaving on the agent view while the lookup is in flight keeps the item, and drops the late answer" (`onLookup` after it returns the state unchanged);
  - "closing the shown chat of an item with an agent shows its agent view".
- [ ] **Step 2: Run** `nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantTabs.test.ts'`. Expected: FAIL on the new fields and signatures.
- [ ] **Step 3: Implement the interfaces above in `web/src/utils/assistantTabs.ts`,** and update the module comment to name the one dock.
- [ ] **Step 4: Run** the same command. Expected: PASS. (`tsc` fails in callers until Task 3, which replaces them.)
- [ ] **Step 5: Commit** `[ADEVT-475] Dock state: a bare item for the agent view, and a view override`.

### Task 2: The dock's rules: who gets what, which view, the fallback, the carry-over

**Files:**
- Create: `web/src/utils/dock.ts`, `web/src/utils/dock.test.ts`
- Modify:
  - `web/src/utils/agentDock.ts`: remove `DockOpen`, `resolveDocks` and both pref constants, which move to `dock.ts`;
  - `web/src/utils/agentDock.test.ts`: drop the `resolveDocks` cases;
  - `web/src/utils/assistantList.ts` and `web/src/utils/assistantList.test.ts`.

**Interfaces:**
- Consumes: Task 1's `TabState`, `DockView` and `shownRef`; `dockAvailable` and `DockItem` from `agentDock.ts`; `isSystemAdmin` and `NavUser` from `sidebarNav.ts`.
- Produces (`dock.ts`):
  - `DOCK_OPEN_PREF = 'dock_open'`, `DOCK_VIEW_PREF = 'dock_view'` and `DOCK_WIDTH_PREF = 'dock_width'`; the old keys `ASSISTANT_OPEN_PREF = 'assistant_open'`, `ASSISTANT_WIDTH_PREF = 'assistant_width'`, `AGENT_DOCK_OPEN_PREF = 'agent_dock_open'` and `AGENT_DOCK_WIDTH_PREF = 'agent_dock_width'`.
  - `interface DockHalves { assistant: boolean; agents: boolean }`
  - `dockHalves(user: NavUser | null | undefined, assistantAvailable: boolean, loomEnabled: boolean): DockHalves`. `assistant` is `isSystemAdmin(user) && assistantAvailable`; `agents` is `dockAvailable(loomEnabled, user)`.
  - `type DockShown = { kind: 'general' } | { kind: 'item'; item: AssistantItemRef } | { kind: 'agents' }`. `'agents'` is the agent view with no item.
  - `interface DockDisplay { view: DockView; shown: DockShown; switchShown: boolean }`
  - `dockDisplay(halves, kept: DockView, s: TabState, tabs: AssistantTab[], onWorkspace: boolean): DockDisplay`
  - `dockRendered(halves, open: boolean, view: DockView, onWorkspace: boolean): boolean`
  - `agentFallback(last: AssistantItemRef | null, rows: MyAgentSession[] | undefined): AssistantItemRef | null`
  - `activeAgentRow(rows: MyAgentSession[] | undefined, ref: AssistantItemRef | null): MyAgentSession | undefined`: the item's row, with `ended_at` null.
  - `refOfAgentRow(row)`, `dockItemOf(ref): DockItem` and `refOfDockItem(item): AssistantItemRef`
  - `interface SavedDockPrefs { open; view; width; assistantOpen; agentsOpen; assistantWidth; agentsWidth: unknown }`, `interface DockPrefs { open: boolean; view: DockView; width: number | null }` and `dockPrefs(saved: SavedDockPrefs): DockPrefs`
  - `dockLabelKeys(halves): { title: string; close: string; resize: string; list: string; filter: string }`, as i18n keys:
    - both: `dock.title`, `dock.close`, `dock.resize`, `assistant.list.label`, `assistant.list.filter`;
    - the assistant only: `assistant.title`, `assistant.close`, `assistant.resize` and the same list keys;
    - agents only: `agentDock.title`, `agentDock.close`, `agentDock.resize`, `agentDock.yourAgents`, `dock.list.filterAgents`.
- Produces (`assistantList.ts`):
  - `interface ListOptions { live?: LiveTabState | null; general: 'none' | 'listed' | 'shown' }`
  - `listModel(tabs, agents, s, unread, opts: ListOptions)`. `general` is null for `'none'`, and `general.active` is `opts.general === 'shown'`.
  - A row's `active` comes from `shownRef`, so a bare item's row is current.
  - `shownItem(s, tabs, agents)` names a bare item by its agent row's title, else null.

Rules:
- `dockDisplay`:
  - agents only: always `'agent'`; no item gives `agents`;
  - the assistant only: always `'assistant'`; no item gives `general`;
  - both, with an item: `view = s.override ?? kept`, and `switchShown` unless `onWorkspace`;
  - both, with no item: `general` on the assistant view when `s.override === 'assistant'`, or when there is no override and `kept === 'assistant'`; otherwise `agents` on the agent view, with no switch.
- `dockRendered`: `open`, a half, and not `onWorkspace && view === 'agent'`.
- `agentFallback`: `last` while it has an active row; else the first active row that `isWaitingOnUser`; else the first active row; else null (also for `undefined` rows).
- `dockPrefs`:
  - `open`: a boolean `saved.open`, else `agentsOpen === true || assistantOpen === true`;
  - `view`: a valid `saved.view`, else `'agent'` when `agentsOpen === true`, else `'assistant'`;
  - `width`: a finite numeric `saved.width`, else the carried view's old width, then the other's, else null.

- [ ] **Step 1: Write `dock.test.ts`:**
  - the "who gets what" table (an admin with the assistant on and loom on; an admin with loom off; a member with loom on; a customer-only user; anyone with both off; an admin with the assistant setting off);
  - `dockDisplay`: the kept view, each override, General and the agents state, `onWorkspace` hiding the switch, a one-sided user ignoring a saved `'agent'` or `'assistant'`, and "a bare item whose agent ended stays the item";
  - `dockRendered`, including the workspace page;
  - `agentFallback`: a kept last item, a last item whose agent ended, waiting first, the first row, none, `undefined`;
  - `dockPrefs`: nothing saved, the assistant open, the Agents dock open, both open (agent wins, with the agents width), the new keys winning over the old, garbage values;
  - `dockLabelKeys` for each half.

  Then update `assistantList.test.ts` to the `ListOptions` signature, with cases for `general: 'none'`, `'shown'` and a bare item's row being current. Update `agentDock.test.ts` too.
- [ ] **Step 2: Run** `nix develop -c sh -c 'cd web && npx vitest run src/utils/dock.test.ts src/utils/assistantList.test.ts src/utils/agentDock.test.ts'`. Expected: FAIL.
- [ ] **Step 3: Implement `dock.ts`, and the `assistantList.ts` and `agentDock.ts` changes.**
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-475] Dock rules: who gets what, which view, the agent fallback, the preference carry-over`.

### Task 3: One provider and one dock replace the panel and the Agents dock

**Files:**
- Create:
  - `web/src/contexts/DockContext.tsx` (`DockProvider`), `web/src/contexts/dockContext.ts` (`DockContext`, `DockContextValue`, `AssistantPageExtras`, `AssistantPrefill`) and `web/src/hooks/useDock.ts` (`useDock()`, `useAssistantPageExtras()`);
  - `web/src/components/dock/Dock.tsx` and `web/src/components/dock/DockSwitch.tsx`;
  - `web/src/components/assistant/AssistantChatPane.tsx`.
- Move (`git mv`, then edit): `components/assistant/AssistantTopLine.tsx` → `components/dock/DockTopLine.tsx`, and `components/assistant/AssistantList.tsx` → `components/dock/DockList.tsx`.
- Delete:
  - `components/assistant/AssistantPanel.tsx`, `components/agent/AgentDock.tsx` and `components/agent/AgentSessionList.tsx`;
  - `contexts/AssistantContext.tsx`, `contexts/assistantPanelContext.ts`, `contexts/AgentDockContext.tsx` and `contexts/agentDockContext.ts`;
  - `hooks/useAssistantPanel.ts` and `hooks/useAgentDock.ts`.
- Modify:
  - `hooks/useDockWidth.ts`;
  - `components/AppShell.tsx` and `components/KeyboardShortcutsModal.tsx`;
  - `pages/WorkItemDetailPage.tsx`, `pages/AgentWorkspacePage.tsx`, `pages/SystemWorkflowActionsPage.tsx` and `pages/WorkItemListPage.tsx`;
  - `components/agent/AgentWorkspaceLink.tsx` and `components/agent/AgentSessionPane.tsx`;
  - `web/src/i18n/*.json` and `web/src/i18n/i18n.test.ts`.

**Interfaces:**
- Consumes: everything from Tasks 1 and 2.
- Produces:
  - `DockContextValue`. Outside a provider, `useDock()` returns a closed, unavailable value, as both hooks do today. The value holds:
    - `halves`, `open`, `display: DockDisplay`, `rendered: boolean` and `savedWidth: number | null`;
    - `setOpen(v)`, `toggleAssistant()`, `toggleAgents()`, `chooseView(view: DockView)` and `showAgent(item: DockItem | null)`;
    - `listOpen`, `setListOpen(v)` and `toggleList()`;
    - `pickGeneral()`, `pickRow(row: ListRow): Promise<void>`, `closeChat(id: string): Promise<void>` and `adoptDraft(tab)`;
    - `extras`, `setExtras`, `tabs`, `tabState`, `unread`, `generalId`, `tabsError`, `retryTabs()`, `prefill`, `openWithPrefill(text)` and `clearPrefill(seq)`;
    - `agents: MyAgentSession[] | undefined`, `agentsError`, `getDraft(sessionId)` and `saveDraft(sessionId, text)`.
  - `useDockWidth(prefKey: string, saved: number | null)`: the width is `clamp(local ?? saved ?? default)`, and it no longer reads the preference itself.

Provider behaviour (move `AssistantProvider`'s body; the changes follow):
- **Halves:** `dockHalves(user, settings.assistant_available === true, loomEnabled)`.
- **Preferences:** read all seven keys through `usePreference` (one bulk query) and compute `dockPrefs`. `open = (halves.assistant || halves.agents) && (openLocal ?? prefs.open)` and `kept = viewLocal ?? prefs.view`. `setOpen` saves `dock_open`; `chooseView(v)` saves `dock_view` and commits `onViewChosen`.
- **Queries:** chats with `useAssistantTabs(halves.assistant, open)`; agents with `useMyAgentSessions(halves.agents && open)`, undefined while closed.
- **Route:** `dockRouteItem(pathname)`, the item page or the workspace selection. The effect is keyed on the item's key and calls `onRouteChange(state, ref, tabs, { ask: halves.assistant && dockItemFromPath(pathname) !== null, view: displayRef.current.view })`.
- **Effects:**
  - **ask:** while `open && halves.assistant && display.view === 'assistant' && tabState.bare`, commit `onAsk` and look the item up;
  - **agent fallback:** while `open && display.shown.kind === 'agents' && agents`, commit `onPick(state, f, chatIdFor(f), { ask: false, override: null })` for `f = agentFallback(lastAgentRef.current, agents)` when non-null. `chatIdFor(ref)` is a provider-local lookup of the item's open chat in `tabs`;
  - **last agent:** while the shown item has an `activeAgentRow`, keep it in `lastAgentRef`;
  - **orphan:** an active chat missing from the settled list commits `onClose(state, activeId, agentItem)`. `agentItem` is the vanished chat's item when `activeAgentRow(agents, item)` finds it, else null; a ref keeps the active chat's item while it is listed.
- **Toggles:**
  - `toggleAssistant` closes when `open && display.view === 'assistant'`, else calls `chooseView('assistant')` and opens;
  - `toggleAgents` does the same with `'agent'`;
  - `showAgent(item)` calls `chooseView('agent')`, commits `onPick` for the item when given (`ask: false, override: null`) and opens;
  - `toggleList` opens the dock first when it is closed.
- **Picks:**
  - `pickGeneral` commits `onGeneral`;
  - `pickRow` uses `override = row.badge ? null : 'assistant'` and `ask = halves.assistant && (halves.agents ? (override ?? kept) === 'assistant' : true)`, then looks the item up if asked;
  - `closeChat` closes through the API, then commits `onClose(state, id, the item when activeAgentRow(agents, item) else null)`.
- **Prefill:** `openWithPrefill` commits `onGeneral` and opens.
- **Drafts:** the reply drafts move from `AgentDockProvider` unchanged.

Dock (`components/dock/Dock.tsx`; mount only while `rendered`):
- **Frame:** an `<aside>` with `aria-label` from `dockLabelKeys(halves).title`, `data-testid="dock"`, `DOCK_ASIDE_CLASS` and `dockWidthStyle(width)`, where `width` comes from `useDockWidth(DOCK_WIDTH_PREF, savedWidth)`. The `AssistantResizeHandle` takes the `resize` label.
- **Top line (`DockTopLine`):**
  - an item: its display ID and title, with ↗ (`data-testid="dock-open-item"`); the title comes from `shownItem`, else from `useWorkItem` through `paneNamespace`, as `AssistantPanel` does today;
  - General: ✦ and "General", with no ↗;
  - agents with no item: the bot icon and `agentDock.title`;
  - the expand button (`agent-dock-expand`, `agentDock.expand`, to `workspacePath(item)`) while the agent view shows;
  - close, with the `close` label.
- **Errors:** pick and close errors sit in an alert line under the top line.
- **Switch (`DockSwitch`, `data-testid="dock-switch"`):** shown when `display.switchShown`. It is a `role="group"` labelled `dock.switch.label`, holding two `aria-pressed` buttons named `assistant.title` and `dock.switch.agent`. The Agent button carries a dot in `AGENT_DOT[AGENT_BADGE_COLOR[badge]]` for the item's `activeAgentRow`, with the status on `aria-describedby`, so the button's name stays "Agent". Clicking a button calls `chooseView`.
- **List (`DockList`):** over both views, as `AssistantList` lies over the chat today. It is fed `listModel(tabs, agents, tabState, unread, { live, general })`, where `general` is `'none'` without the assistant, else `'shown'` or `'listed'` by `display.shown.kind`. Labels come from `dockLabelKeys`. With no rows and an empty filter it shows `agentDock.empty` in place of "Nothing matches". The busy-close confirm modal moves here.
- **Assistant view:** `AssistantChatPane` is mounted whenever the user has the assistant, `hidden` unless `display.view === 'assistant'`, so a half-typed message survives a switch. Its `active` prop gates `useAssistantConversation` and `useAssistantStatus`, and `onLiveBusy` reports its `LiveTabState` up to the list.
- **Agent view:** mounted only while `display.view === 'agent'`:
  - an item: `AgentSessionPane`, keyed by item;
  - `agents` with no item: the load error if any (`agentDock.loadFailed`), else the empty text when the agents list is loaded with no active row, else a spinner;
  - `useRefreshStaleAgentRows(agent view's DockItem | null, agents)`.

Wiring:
- **AppShell:** one `<DockProvider>`, and `{dock.rendered && <Dock />}`.
  - The agent button shows while `halves.agents`, keeps `data-testid="agent-dock-toggle"` and its count, has `aria-pressed={open && view === 'agent'}` and calls `toggleAgents`.
  - ✦ shows while `halves.assistant`, has `aria-pressed={open && view === 'assistant'}` and calls `toggleAssistant`.
  - Ctrl+. calls `toggleAssistant` (needs the assistant), Ctrl+; calls `toggleAgents` (needs agents), and Ctrl+/ calls `toggleList` (needs either half), all `allowInInput`.
- **WorkItemDetailPage:**
  - `?tab=agent` calls `showAgent(dockItemFromPath(pathname))` once per visit while `halves.agents`;
  - both `AgentButton`s call `onOpen={() => showAgent(pageItem)}`, which a successful Start also calls.
- **Other callers:** the workspace page and link read `halves.agents`; `AgentSessionPane` reads its drafts from `useDock`; `SystemWorkflowActionsPage` reads `halves.assistant` and `openWithPrefill`; `WorkItemListPage` imports `useAssistantPageExtras` from `@/hooks/useDock`.
- **i18n**, in every locale:
  - new keys `dock.title` ("Assistant and agents"), `dock.close` ("Close the assistant and agents panel"), `dock.resize` ("Resize the assistant and agents panel"), `dock.switch.label` ("Assistant or agent"), `dock.switch.agent` ("Agent") and `dock.list.filterAgents` ("Filter your agents");
  - new values for `shortcuts.general.toggleAssistant` ("Show or close the assistant"), `shortcuts.general.toggleAgents` ("Show or close your agents") and `shortcuts.general.assistantList` ("Show the list of chats and agents");
  - exempt `dock.switch.agent` in `i18n.test.ts` (de and fr use "Agent" too).

- [ ] **Step 1: Write the provider, the context and `useDock`, the Dock and its parts,** and the chat pane cut out of `AssistantPanel` (send, approvals, New chat, Temp chat, the context chip, banners). Rewire the callers and delete the old files.
- [ ] **Step 2: Add the i18n keys and values** in all ten files, plus the exemption.
- [ ] **Step 3: Run** `loom job run -d "ADEVT-475 web checks" -- nix develop -c make test-web`. Expected: eslint, Vitest, `tsc -b` and `vite build` all pass.
- [ ] **Step 4: Check by hand on the dev stack** (`docs/claude/worktree-dev-stack.md`), as an admin and as a member: ✦, the agent button, the switch, the list, picks, ↗, close and resize.
- [ ] **Step 5: Commit** `[ADEVT-475] One dock for the assistant and agents, with an Assistant/Agent switch`.

### Task 4: E2E: the existing dock specs on the one dock

**Files:**
- Modify:
  - `test/e2e/lib/api.ts`: add `deletePreference(request, token, key)` (`DELETE /user/preferences/{key}`);
  - `test/e2e/tests/admin/assistant.spec.ts` and `test/e2e/tests/admin/assistant-agentic-workflow.spec.ts`;
  - `test/e2e/tests/workitems/agents-dock.spec.ts`, `agents-dock-namespace.spec.ts`, `agent-session.spec.ts` and `agents-workspace.spec.ts`;
  - `test/e2e/tests/navigation/sticky-chrome.spec.ts`.
  - Read `agents-page.spec.ts` and `feed-need-yous.spec.ts`; they should need no change.

Changes:
- **Helpers:** `openPanel`, `topLine`, `openList`, `row` and the group count use the new test ids, and every `getByTestId('assistant-panel')` becomes `'dock'`.
- **Fresh state:** `freshChat` and the agentic-workflow reset delete `dock_open`, `dock_view` and `dock_width`, and set the old keys closed.
- **Resize test:** the handle is "Resize the assistant and agents panel", and the saved key is `dock_width`.
- **Replace** "the Agents dock and the assistant never show together; on load, Agents wins" with "the dock keeps its view and open state across a reload".
- **`agents-dock.spec.ts`:**
  - hopping and the phone test pick rows from the list (`dock-row`, `data-row-key="default/<id>"`), and the URL stays put;
  - the unsaved-comment check clicks ↗ (`dock-open-item`);
  - the top-bar count test checks the top line shows A;
  - the `?tab=agent` reload waits on `dock_open`.
- **`agents-dock-namespace.spec.ts`:** check the top line names the item, in place of the chip link.
- **Specs that set `agent_dock_open`:** `agent-session.spec.ts`, `agents-workspace.spec.ts` and `sticky-chrome.spec.ts` set `dock_open` and `dock_view: 'agent'` in its place, and wait on `dock_open` saves.

- [ ] **Step 1: Make the changes.**
- [ ] **Step 2: Run each changed spec in the Docker stack** (`docs/claude/e2e-one-spec-docker.md`) with `--lock weaver-e2e --mem 4`. Expected: PASS.
- [ ] **Step 3: Commit** `[ADEVT-475] E2E: the dock specs on the one dock`.

### Task 5: E2E: the switch, who gets what, and the carry-over

**Files:**
- Modify: `test/e2e/tests/admin/assistant.spec.ts` (the admin, with both halves; serial, with the assistant on) and `test/e2e/tests/workitems/agents-dock.spec.ts` (a member, with agents only).

New tests:
1. `assistant.spec.ts`, **"the switch shows an item's agent beside its chat; the view is kept across items, and a Chats row or General shows the assistant without changing it":**
   - an agent waiting on its question (`setUpAgentItem` and `startAgentAndWait`), and a chat item with no agent;
   - ✦ on the agent's item, then Agent shows the Needs you region with the question;
   - picking the Chats row shows the assistant input, and picking General shows no switch;
   - picking the Waiting row shows the agent view again, and the agent view survives a reload.
2. `assistant.spec.ts`, **"✦ and the agent button open their own view; a shortcut whose view shows closes the dock, the other switches":**
   - `aria-pressed` on both buttons;
   - Ctrl+; then Ctrl+. switches the view; Ctrl+. again closes;
   - on General, the agent button shows the last item with an agent.
3. `assistant.spec.ts`, **"with loom off, an admin's dock is the assistant alone":** `page.route('**/api/v1/settings/public')` rewrites `loom_enabled` to false. There is no agent button; the landmark is "Assistant"; there is no switch; the list holds General and the chats only.
4. `assistant.spec.ts`, **"the old docks' keys carry over":**
   - delete the `dock_*` keys, set `assistant_open` and `assistant_width: 600`, and reload: the assistant view, about 600 px wide;
   - set `agent_dock_open` and `agent_dock_width: 500` as well, and reload: the agent view, about 500 px wide.
5. `agents-dock.spec.ts`, **"a member's dock is their agents alone, and opens where their Agents dock was":**
   - set `agent_dock_open` and `agent_dock_width: 520` before the first page load;
   - the dock (landmark "Agents") is open at about 520 px;
   - there is no ✦, no switch and no General row; the rows are the member's agents only.

- [ ] **Step 1: Write the tests.**
- [ ] **Step 2: Run both specs in the Docker stack.** Expected: PASS. Also watch test 3 fail with the `page.route` removed, and test 5 fail against a provider that ignores the old keys.
- [ ] **Step 3: Commit** `[ADEVT-475] E2E: the switch, who gets what, and the preference carry-over`.

### Task 6: Docs

**Files:**
- `docs/ARCHITECTURE.md`:
  - the Loom section's dock sentence;
  - `GET /user/agent-sessions` "the dock's strip and the assistant's list" → the dock's list;
  - the polling line;
  - the assistant as "a right-hand chat panel" → the dock's assistant view;
  - the list paragraph (one dock, the switch, who gets what, design step 2);
  - the actions page's buttons opening General.
- `docs/claude/other-namespace-components.md`: `AgentDock.tsx` → `web/src/components/dock/Dock.tsx`.
- `test/e2e/CLAUDE.md`: the two preference rules name `dock_open` (and `dock_view`).
- `web/CLAUDE.md`: "opening the Agents dock" → "opening the dock".
- `docs/claude/`: a guide if the work taught a lesson worth keeping, listed in `INDEX.md`.

- [ ] **Step 1: Update the docs.**
- [ ] **Step 2: Run** `loom job run -d "ADEVT-475 docs lint" -- nix develop -c make lint-docs`. Expected: PASS.
- [ ] **Step 3: Commit** `[ADEVT-475] Docs: one dock for the assistant and agents`.
