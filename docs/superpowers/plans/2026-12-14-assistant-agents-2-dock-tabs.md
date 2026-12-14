# Assistant agents, item 2: dock tabs, one per chat on an item. Implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The dock finds an item's chat by item and agent, shows a tab per chat in use with a `+` for the other agents, and an admin with only the Assistant sees the dock as it is today.

**Architecture:** Every decision stays in pure modules Vitest can run: `assistantTabs.ts` (the state machine, whose draft becomes an item and an agent), a new `dockTabs.ts` (the tab row's model and "which chat shows") and `assistantList.ts` (one row per item, one mark per chat). `DockContext.tsx` remembers the chat last chosen on each item for the browser session and resolves every "the item's chat" through one function. `DockTabs.tsx` replaces `DockSwitch.tsx`.

**Tech Stack:** React, TanStack Query, i18next and lucide-react 0.574 in `web/`; Vitest (no DOM); Playwright in `test/e2e/` against the stub runner.

**Spec:** `docs/superpowers/specs/2026-12-13-assistant-agents-groundwork-design.md`, section 5 ("The dock"). The epic plan, `docs/superpowers/plans/2026-12-13-assistant-agents-groundwork.md`, fixes this item's files, tests and shared names under "Item 2: The dock".

## Global Constraints

- **The wire (from ADEVT-915, already on `main`):** `GET /api/v1/assistant/agents` answers `{data: [{key, name, description, icon, builtin}]}`, the Assistant first and the rest by name. Every tab in `GET /assistant/conversations` carries `agent: {key, name, icon?}` (`icon` is `omitempty`). `POST /assistant/conversations/items/open` and `POST /assistant/conversations/items` take an optional `agent` (a key) beside `namespace`, `project_key` and `item_number`; without it they mean the Assistant. An unknown or deleted agent answers `assistant_agent_unknown`, which every locale already translates.
- **The Assistant's key is `assistant`**, its default name `Assistant` and its icon `sparkles` (`api/internal/assistant/agents.go`). The icon names are `AgentIcons` in that file: `sparkles`, `pen-tool`, `scale`, `search`, `book-open`, `lightbulb`, `wrench`, `clipboard-list`, `message-circle`, `compass`, `shield-check`, `graduation-cap`. `bot` is not one.
- **The kept view (`dock_view`) keeps its two values**, `'assistant' | 'agent'`, now meaning "the chat side" or "the loom agent". `DockView` doesn't change.
- **The Assistant alone looks as today:** for the agent with key `assistant`, every string the dock shows today stays the same key and text (`assistant.title`, `assistant.placeholder`, `assistant.thinking`, `assistant.empty`, `assistant.list.closeChat`). The new strings are only for other agents and for the `+` menu.
- **Repo rules that apply** (`web/CLAUDE.md`): every UI string goes in `web/src/i18n/en.json` and all eight other locale files, which are flat (`"dock.tabs.add": …`); the `i18n completeness` suite rejects missing, extra and untranslated keys. Read the dock through the narrowest of `useDockActions`, `useDockHalves`, `useDockFrame` and `useDockLists`: callbacks go to the actions, polled data to the lists, rarely changing values to the frame. Keep every module a Vitest suite imports free of `@/api/client`. Use `<Modal>` for a confirmation, never `window.confirm`. Never use the native `title` attribute. A pane that shows another namespace's item gives each request that item's slug (`paneNamespace`).
- **Toolchain:** mise isn't installed on this machine. Run Node and npm through `nix develop -c …`, and run anything that installs, compiles or tests through loom's queue in the foreground (`loom job run -d "<what>" --mem 3 -- nix develop -c sh -c 'cd web && …'`). The worktree has no `web/node_modules`, so the first task runs `npm ci` once.
- **Commits** are prefixed `[ADEVT-916]`, staged by path (`git add <paths>`), and never carry a `Co-Authored-By` trailer. The hook that refuses one is not installed in loom worktrees.
- **Edit only under this worktree,** `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-916-agents-dock-tabs_18f11c15fcf00242`, never the main checkout at `/tb/Source/Personal/weaver`.

## Review Focus

1. **An agent deleted while its tab shows.** Its chat leaves the list on the next refetch, the dock falls back by the "which chat shows" rule to the item's other open chat (else the Assistant's), and nothing throws. Task 2's `onClose` cases, Task 3's `chatAfterClose` case, and Task 8's E2E delete test.
2. **A chat that appears for another agent on the shown item** (a run started by a move). It adds its tab with its marker and leaves the dock where it is, and only a chat for the draft's own item and agent replaces a draft. Task 2's `onTabsListed` cases and Task 3's `dockTabs` case.
3. **A tab whose agent the cached agents list lacks** (made after the list loaded), or an icon name a newer server sends. The tab still renders from the tab's own `agent`, and the icon falls back to one fixed icon. Task 3's `dockTabs` case and Task 1's `agentIcon` cases.
4. **The Assistant renamed by an admin, or a non-English UI.** The Assistant's tab reads `t('assistant.title')` while its name is the default `Assistant`, and its own name once renamed. Task 1's `agentLabel` cases.
5. **A remembered choice that can't be read:** sessionStorage throws (a locked-down browser) or holds garbage. Which chat shows falls back to the item's most recently active open chat, and nothing throws. Task 3's `parseChosenChats` cases.

---

## File structure

| File | Change | Responsibility |
|---|---|---|
| `web/src/api/assistantTypes.ts` | modify | `ASSISTANT_AGENT_KEY`, `AssistantAgentRef`, `AssistantAgent`, `AssistantTab.agent` |
| `web/src/api/assistant.ts` | modify | `listAssistantAgents()`, the `agent` argument of the two item routes |
| `web/src/hooks/useAssistant.ts` | modify | `useAssistantAgents()`, `useCreateItemConversation()` taking an agent |
| `web/src/utils/agentIcons.ts` (+ test) | create | icon name to lucide component; the agent's label |
| `web/src/utils/assistantTabs.ts` (+ test) | modify | draft as an item and an agent, `chatKey`, `onChooseChat`, `onClose` with a next chat |
| `web/src/utils/dockTabs.ts` (+ test) | create | the tab row's model, "which chat shows", what shows after a close, the remembered choice's parsing |
| `web/src/utils/assistantList.ts` (+ test) | modify | one row per item holding its chats, `markerOf` and `compareAgents` exported |
| `web/src/utils/dock.ts` (+ test) | modify | `switchShown` becomes `loomTabShown` |
| `web/src/contexts/dockContext.ts`, `DockContext.tsx` | modify | `chooseChat`, `closeChats`, `assistantAgents` in the frame, the remembered choice |
| `web/src/components/dock/DockTabs.tsx` | create | the tab row |
| `web/src/components/dock/DockSwitch.tsx` | delete | |
| `web/src/components/dock/Dock.tsx`, `DockList.tsx` | modify | the row in the dock; marks per chat; close every chat of a row |
| `web/src/components/assistant/AssistantChatPane.tsx`, `AssistantInput.tsx`, `AssistantMessageList.tsx` | modify | the pane names its agent; a draft's send names its agent |
| `web/src/i18n/*.json` | modify | the new strings; `dock.switch.*` becomes `dock.tabs.*` |
| `test/e2e/playwright.config.ts` | modify | the `admin-assistant-agents-dock` project |
| `test/e2e/tests/admin/assistant-agents-dock.spec.ts` | create | the dock with two agents |
| `test/e2e/tests/admin/assistant.spec.ts` | modify | `switchOf` reads `dock-tabs`; ADEVT-915's agent test moves out |
| `docs/ARCHITECTURE.md`, `docs/claude/assistant-agents.md` | modify | the dock's tabs, and the E2E trap |

---

### Task 1: Types, client, hook and icons

**Files:**
- Modify: `web/src/api/assistantTypes.ts`, `web/src/api/assistant.ts`, `web/src/hooks/useAssistant.ts`
- Create: `web/src/utils/agentIcons.ts`, `web/src/utils/agentIcons.test.ts`
- Modify (fixtures only, so `tsc -b` passes with `agent` required): the `AssistantTab` builders in `web/src/utils/assistantSkills.test.ts`, `assistantTabs.test.ts`, `approvalBatch.test.ts`, `assistantList.test.ts`, `dock.test.ts`, `needsYou.test.ts`

**Interfaces:**
- Produces, in `assistantTypes.ts`:
  ```ts
  /** The built-in Assistant's key (api/internal/assistant/agents.go AgentKeyAssistant). */
  export const ASSISTANT_AGENT_KEY = 'assistant'
  /** An agent as a tab shows it (model.AssistantAgentRef); icon is absent when the server has none. */
  export interface AssistantAgentRef { key: string; name: string; icon?: string }
  /** One agent a chat can talk to (GET /assistant/agents). */
  export interface AssistantAgent { key: string; name: string; description: string; icon: string; builtin: boolean }
  // AssistantTab gains: agent: AssistantAgentRef   (required; General and temp chats are the Assistant's)
  ```
- Produces, in `assistant.ts`: `listAssistantAgents(): Promise<AssistantAgent[]>`; `openItemConversation(ref: AssistantItemRef, agent?: string)` and `createItemConversation(ref: AssistantItemRef, agent?: string)`. Each puts `agent` in the body only when given, so a call without one sends today's body.
- Produces, in `useAssistant.ts`: `ASSISTANT_AGENTS_KEY = ['assistant', 'agents'] as const`; `useAssistantAgents(enabled: boolean): UseQueryResult<AssistantAgent[]>`; `useCreateItemConversation()`, whose `mutationFn` takes `{ item: AssistantItemRef; agent: string }`.
- Produces, in `agentIcons.ts` (lucide imports only, no `@/api/client`):
  ```ts
  export const FALLBACK_AGENT_ICON: LucideIcon   // MessageSquare: in no agent's set, never Bot
  export function agentIcon(name: string | undefined): LucideIcon
  /** The agent's name as the dock shows it: the Assistant under its default name reads assistantTitle (t('assistant.title')), so a translated UI keeps today's label; any other name shows as typed. */
  export function agentLabel(agent: Pick<AssistantAgentRef, 'key' | 'name'>, assistantTitle: string): string
  ```

- [ ] **Step 1: Install the web dependencies once**

Run: `loom job run -d "web npm ci" --mem 3 -- nix develop -c sh -c 'cd web && npm ci'`
Expected: exit 0.

- [ ] **Step 2: Write the failing test `web/src/utils/agentIcons.test.ts`**

Read the Go list with `import.meta.glob('../../../api/internal/assistant/agents.go', { eager: true, query: '?raw', import: 'default' })`, never an import statement (the same reason `assistantToolset.test.ts` gives). Pull the quoted names out of the `var AgentIcons = []string{ … }` block. Cases:
- `reads AgentIcons from agents.go`: there are 12 names, and `sparkles` is among them. This fails loudly if the glob matches nothing.
- `maps every icon an agent can have`: for each name, `agentIcon(name)` is not `FALLBACK_AGENT_ICON`, and the 12 components are distinct.
- `maps sparkles to Sparkles`: `agentIcon('sparkles') === Sparkles`, the icon today's switch and list show.
- `falls back for an unknown, empty or missing name`: `agentIcon('rocket')`, `agentIcon('')`, `agentIcon(undefined)` and `agentIcon('bot')` are all `FALLBACK_AGENT_ICON`.
- `agentLabel`: `{key:'assistant', name:'Assistant'}` with `'Asistente'` gives `'Asistente'`; `{key:'assistant', name:'Helper'}` gives `'Helper'`; `{key:'reader', name:'Assistant'}` gives `'Assistant'`.

- [ ] **Step 3: Run it to see it fail**

Run: `loom job run -d "vitest agentIcons" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentIcons.test.ts'`
Expected: FAIL, because the module is missing.

- [ ] **Step 4: Implement the types, client, hook and `agentIcons.ts`**

`agentIcons.ts` is a `Record<string, LucideIcon>` of the 12 names (`PenTool`, `Scale`, `Search`, `BookOpen`, `Lightbulb`, `Wrench`, `ClipboardList`, `MessageCircle`, `Compass`, `ShieldCheck`, `GraduationCap`, `Sparkles`), looked up with `Object.hasOwn`. `useAssistantAgents` uses the app's default query options; it never polls. Give the six test files' tab builders a default `agent: { key: 'assistant', name: 'Assistant', icon: 'sparkles' }` that `extra` can override.

- [ ] **Step 5: Run the test, the typecheck and the lint**

Run: `loom job run -d "vitest agentIcons + typecheck + lint" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentIcons.test.ts && npm run typecheck && npm run lint'`
Expected: PASS. The typecheck flags every caller of `useCreateItemConversation` (only `AssistantChatPane.tsx`): pass `{ item: draft, agent: ASSISTANT_AGENT_KEY }` there for now. Task 7 makes it the draft's agent.

- [ ] **Step 6: Commit**

```bash
git add web/src/api/assistantTypes.ts web/src/api/assistant.ts web/src/hooks/useAssistant.ts web/src/utils/agentIcons.ts web/src/utils/agentIcons.test.ts web/src/components/assistant/AssistantChatPane.tsx web/src/utils/*.test.ts
git commit -m "[ADEVT-916] Web: assistant agents' types, client, hook and icons"
```

---

### Task 2: The chat key and drafts per agent (`assistantTabs.ts`)

**Files:**
- Modify: `web/src/utils/assistantTabs.ts`, `web/src/utils/assistantTabs.test.ts`
- Modify, only as far as the typecheck needs (behaviour changes come in Tasks 4 and 6): `web/src/utils/assistantList.ts` (`shownItem` reads `s.draft.item`), `web/src/utils/dock.ts`, `web/src/contexts/DockContext.tsx` (the new signatures, with `chatIdFor` unchanged for now), `web/src/components/assistant/AssistantChatPane.tsx` (`draft` is `tabState.draft?.item ?? null` until Task 7)

**Interfaces:**
- Consumes: `ASSISTANT_AGENT_KEY` (Task 1).
- Produces:
  ```ts
  /** A chat not created yet: an item and the agent it will talk to. */
  export interface ChatDraft { item: AssistantItemRef; agent: string }
  // TabState.draft: ChatDraft | null    (was AssistantItemRef | null)
  export function chatKey(item: AssistantItemRef, agent: string): string      // `${itemKey(item)}#${agent}`
  export function findChat(tabs: AssistantTab[], item: AssistantItemRef, agent: string): AssistantTab | undefined
  export function onRouteChange(s: TabState, item: AssistantItemRef | null, chatId: string | null, opts: { ask: boolean; view: DockView }): RouteStep
  export function onAsk(s: TabState, chatId: string | null): RouteStep
  export function onChooseChat(s: TabState, item: AssistantItemRef, agent: string, chatId: string | null): RouteStep
  export function onClose(s: TabState, id: string, opts: { next: string | null; agentItem: AssistantItemRef | null }): TabState
  ```
  `onPick`, `onSelect`, `onLookup`, `onLookupFailed`, `onTabsListed`, `onDraftCreated`, `onGeneral`, `onViewChosen` keep their signatures. `want` and `bare` stay item refs: a lookup always asks for the Assistant's chat.

**Rules each function now follows:**
- `onRouteChange` takes the chat to show (`chatId`, which the caller resolves by "which chat shows") instead of finding the item's tab itself. A non-null `chatId` shows that chat. Otherwise it behaves as today.
- `onAsk`: a bare item with a `chatId` shows that chat, keeping the override. With none, it asks as today.
- `onChooseChat`, for a tab click or a `+` pick on the shown item:
  - with a `chatId`, it shows that chat (`showing(chatId)`, so the override clears);
  - for the Assistant with none, it asks for the item's chat (`wanting(s, item, 'pick')`, lookup `item`), unless that item is already wanted;
  - for another agent with none, it shows a `'pick'` draft `{ item, agent }`, its `activeId` worked out as `onSelect` does. It returns the state unchanged (override cleared) when that draft already shows.
- `onLookup` turns a lookup that found nothing into the draft `{ item: requested, agent: ASSISTANT_AGENT_KEY }`. `onSelect` drafts the Assistant the same way.
- `onPick` and `onSelect` keep an existing draft of the same item, whatever its agent.
- `onTabsListed`: a draft is replaced only by a chat with the draft's item **and** agent.
- `onClose`, when the closed chat is the one shown: it shows `next` when given, keeping the override. Otherwise it goes to the item's loom agent view when `agentItem` is given, else to General, as today. A chat closed underneath behaves as today.

- [ ] **Step 1: Write the failing cases in `assistantTabs.test.ts`**

Add an `agentRef(key)` fixture. Update the existing cases to the new signatures; their expectations stay. New cases, each asserting the resulting state:
- `chatKey tells two agents' chats on one item apart`: `chatKey(refA,'assistant') !== chatKey(refA,'reader')`, and `findChat` finds each of two tabs on `refA` by its agent.
- `onRouteChange shows the chat it is given` (`showing(id)`), and with `null` and `ask` it looks the item up.
- `onTabsListed: a chat for the draft's item and another agent leaves the draft`: draft `{refA,'reader'}`, tabs hold an `assistant` chat on `refA`, and the same object comes back.
- `onTabsListed: the draft's own agent's chat replaces it`: draft `{refA,'reader'}`, and a `reader` chat on `refA` gets `activeId` set to it.
- `onChooseChat with an open chat shows it and clears the override`.
- `onChooseChat for the Assistant with no chat asks for it`: lookup `refA`, `want` `refA`. Already wanting `refA`, it gives lookup `null`.
- `onChooseChat for another agent with no chat shows its draft`: `draft` `{refA,'reader'}`, `draftFrom` `'pick'`, no lookup.
- `a lookup that answers after a + pick is dropped`: `onChooseChat` Assistant (want), then `onChooseChat` reader (draft), then `onLookup(s, refA, tab)` returns `s` unchanged.
- `onLookup with none drafts the Assistant`: `draft.agent === 'assistant'`.
- `onClose of the shown chat shows next`: `activeId === next`, and the override is kept.
- `onClose of the shown chat with no next` behaves as today (agent view, else General).
- `onAsk with a chat shows it`.

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "vitest assistantTabs" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantTabs.test.ts'`
Expected: FAIL on the new exports and signatures.

- [ ] **Step 3: Implement the changes in `assistantTabs.ts`, then fix the typecheck in the callers listed under Files**

In `DockContext.tsx`, pass `chatIdFor(item)` to `onRouteChange` and `chatIdFor(bare)` to `onAsk`. Pass `{ next: null, agentItem }` to `onClose` for now.

- [ ] **Step 4: Run the suite, the typecheck and the lint**

Run: `loom job run -d "vitest web utils + typecheck + lint" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils && npm run typecheck && npm run lint'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/assistantTabs.ts web/src/utils/assistantTabs.test.ts web/src/utils/assistantList.ts web/src/utils/dock.ts web/src/contexts/DockContext.tsx web/src/components/assistant/AssistantChatPane.tsx
git commit -m "[ADEVT-916] Web: the dock's draft is an item and an agent; chats are found by item and agent"
```

---

### Task 3: The tab row's model and "which chat shows" (`dockTabs.ts`)

**Files:**
- Create: `web/src/utils/dockTabs.ts`, `web/src/utils/dockTabs.test.ts`
- Modify: `web/src/utils/assistantList.ts`: export `markerOf(tab, unread)`, and add `compareAgents`, which `dockTabs` imports. The import runs one way only: `dockTabs` → `assistantList` → `assistantTabs`.

**Interfaces:**
- Consumes: `ChatDraft`, `TabState`, `findChat`, `itemKey` (Task 2); `AssistantAgent`, `AssistantAgentRef`, `ASSISTANT_AGENT_KEY` (Task 1).
- Produces, in `assistantList.ts`:
  ```ts
  export function markerOf(tab: AssistantTab, unread: ReadonlySet<string>): ChatMarker | null
  /** Orders agents as the agents list does: the Assistant first, then the list's order, then any agent the list lacks, by name. */
  export function compareAgents(agents: AssistantAgent[] | undefined): (a: AssistantAgentRef, b: AssistantAgentRef) => number
  ```
- Produces, in `dockTabs.ts` (pure, no `@/api/client`):
  ```ts
  /** The sessionStorage key holding the agent last chosen on each item: a JSON object of itemKey → agent key. */
  export const DOCK_CHOSEN_CHATS_KEY = 'weaver.dock.chosenChats'
  export function parseChosenChats(raw: string | null): Map<string, string>   // garbage, a non-object or non-string values give an empty map, or skip those entries; never throws
  export function serializeChosenChats(chosen: ReadonlyMap<string, string>): string
  /** Which chat shows on the chat side: the open chat with the chosen agent, else the item's most recently active open chat (last_active_at; a tie goes to the Assistant's, then the list's order), else null: ask for the Assistant's. */
  export function chatToShow(item: AssistantItemRef, tabs: AssistantTab[], chosen: string | undefined): string | null
  /** What shows after the chat `closedId` closes: the item's most recently active other open chat, else null (today's fallback). */
  export function chatAfterClose(item: AssistantItemRef | null, tabs: AssistantTab[], closedId: string): string | null

  export interface ChatTab {
    agent: AssistantAgentRef
    /** The open chat; null for a draft, and for the Assistant's tab while the item has no open chat with it. */
    chatId: string | null
    marker: ChatMarker | null
    selected: boolean
  }
  export interface DockTabsModel {
    chats: ChatTab[]
    /** The agents `+` offers, in the agents list's order; empty hides `+`. */
    plus: AssistantAgent[]
    /** The loom agent's tab shows. */
    loom: boolean
    loomSelected: boolean
    /** False when the row would hold the Assistant's tab alone. */
    shown: boolean
  }
  export interface DockTabsInput {
    item: AssistantItemRef
    tabs: AssistantTab[]
    /** GET /assistant/agents; undefined while it loads. */
    agents: AssistantAgent[] | undefined
    state: TabState
    /** The view that shows (DockDisplay.view). */
    view: DockView
    /** DockDisplay.loomTabShown (Task 5). */
    loom: boolean
    unread: ReadonlySet<string>
    live: LiveTabState | null
  }
  export function dockTabs(input: DockTabsInput): DockTabsModel
  ```

**`dockTabs` rules:**
- **The Assistant's tab is always first.** Its `agent` comes from the item's open Assistant chat, else from the agents list's `assistant` entry, else `{ key: 'assistant', name: 'Assistant', icon: 'sparkles' }`.
- **Then the other agents' tabs,** ordered by `compareAgents(agents)`: one per other agent with an open chat on the item (its `agent` from that tab), plus the draft's agent when the draft is for this item. A draft's `agent` comes from the agents list, else `{ key, name: key }`.
- **A chat tab's marker** is `markerOf` of its tab with `live` applied, as `listModel` applies it. A tab with no chat has none.
- **Which tab is selected:** only while `view === 'assistant'`. A draft for the item selects its agent's tab; a `want` or `bare` of the item selects the Assistant's; otherwise the tab whose `chatId` is `state.activeId` is selected.
- **`plus`** is the agents list without the Assistant and without any agent that has a tab; it is empty while the list loads.
- **The loom tab:** `loom` is `input.loom`, and `loomSelected` is `view === 'agent'`.
- **`shown`** is `chats.length > 1 || plus.length > 0 || loom`.

- [ ] **Step 1: Write the failing tests in `dockTabs.test.ts`**

Cases, with the assertions named:
- `chatToShow: the chosen agent's open chat`: the item has `assistant` (newer) and `reader` chats, and `'reader'` is chosen, so the reader chat's id comes back.
- `chatToShow: the most recently active open chat when nothing is chosen`, and also when the chosen agent has no open chat.
- `chatToShow: a tie in last_active_at goes to the Assistant's chat`.
- `chatToShow: null when the item has no open chat`, and other items' chats are ignored.
- `chatAfterClose: the item's other open chat, else null`: closing one of two gives the other, and closing the only one gives null. (Review Focus 1)
- `parseChosenChats: null, '', 'nope', '[1]', '{"a":1}' give empty maps; '{"ns/P-1":"reader","x":2}' keeps only ns/P-1`, and `serializeChosenChats` round-trips. (Review Focus 5)
- `dockTabs: the Assistant alone with the loom half`: `chats` is `[assistant]`, `plus` is `[]`, `loom` is true and `shown` is true. This is today's switch.
- `dockTabs: the Assistant alone with no loom half hides the row`: `shown` is false.
- `dockTabs: a second agent with no chat here is offered by +`: `plus` is `[reader]`, `chats` is `[assistant]`, and `shown` is true.
- `dockTabs: two chats are two tabs in the agents list's order, each with its own marker`: a busy reader and an unread Assistant give `['assistant','reader']` with markers `['unread','busy']`.
- `dockTabs: the draft's agent has a tab, selected, with no chat and no marker`, and `+` leaves that agent out.
- `dockTabs: a chat for another agent appearing on the shown item adds its tab and keeps the selection`: an Assistant chat is shown, a reader chat appears in `tabs`, and the reader tab is added while the Assistant's stays selected. (Review Focus 2)
- `dockTabs: a chat whose agent the agents list lacks still gets a tab`: its name comes from the tab's `agent`, and it sorts after the listed agents. (Review Focus 3)
- `dockTabs: nothing is selected on the agent view, and loomSelected is`.
- `dockTabs: a want or bare item selects the Assistant's tab`.
- `dockTabs: an agent deleted while its tab shows`: before, the reader tab is selected. After, `tabs` lacks it, and `dockTabs` with the state that `onClose(s, readerId, { next: chatAfterClose(…), agentItem: null })` gives selects the Assistant's tab and never throws. (Review Focus 1)

- [ ] **Step 2: Run it to see it fail**

Run: `loom job run -d "vitest dockTabs" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/dockTabs.test.ts'`
Expected: FAIL, because the module is missing.

- [ ] **Step 3: Implement `dockTabs.ts`, `markerOf`'s export and `compareAgents`**

- [ ] **Step 4: Run the utils suites and the lint**

Run: `loom job run -d "vitest web utils + lint" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils && npm run lint'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/dockTabs.ts web/src/utils/dockTabs.test.ts web/src/utils/assistantList.ts
git commit -m "[ADEVT-916] Web: the dock's tab row model and which chat shows on an item"
```

---

### Task 4: The provider resolves every chat by "which chat shows"

**Files:**
- Modify: `web/src/contexts/dockContext.ts`, `web/src/contexts/DockContext.tsx`
- Modify: `web/src/components/dock/Dock.tsx` (it calls `closeChat`; switch it to `closeChats([id])`)

**Interfaces:**
- Consumes: `chatToShow`, `chatAfterClose`, `parseChosenChats`, `serializeChosenChats`, `DOCK_CHOSEN_CHATS_KEY` (Task 3); `onChooseChat`, `onClose` (Task 2); `useAssistantAgents` (Task 1).
- Produces, on `DockActions`:
  ```ts
  /** A chat tab or a `+` pick on the shown item: shows the chat side with that agent's open chat, else the Assistant's (asked for) or a draft, and remembers the choice on the item for the browser session. No-op with no item shown. */
  chooseChat: (agent: string) => void
  /** Closes chats, keeping their history (a tab's close, or a list row's close of every chat on its item); closes what it can and rejects with the first refusal. Replaces closeChat. */
  closeChats: (ids: string[]) => Promise<void>
  ```
- Produces, on `DockFrame`: `assistantAgents: AssistantAgent[] | undefined`, which is `useAssistantAgents(halves.assistant && open)`'s data. It changes rarely, so it goes in the frame, never the lists.

**Rules:**
- **The remembered choice:** a `Map` in a ref, read once from `sessionStorage[DOCK_CHOSEN_CHATS_KEY]` and written on each change. Every storage access sits in `try`/`catch`: a failure leaves the map in memory only.
- **`chatIdFor(ref)`** becomes `chatToShow(ref, tabsRef.current, chosen.get(itemKey(ref)))`. The route effect, `onAsk`, the agent fallback, `showAgent`, `showItem`, `showChat` and `pickRow` (instead of `row.chatId`) all go through it.
- **`chooseChat(agent)`:**
  1. With no item shown (`displayRef.current.shown.kind !== 'item'`), it does nothing.
  2. Otherwise it remembers `agent` for the item.
  3. It calls `chooseView('assistant')`.
  4. It commits `onChooseChat(state, item, agent, findChat(tabsRef.current, item, agent)?.id ?? null)`, then calls `lookUp` when the step asks.
- **`closeChats(ids)`:**
  1. It closes all `ids` with `Promise.allSettled(ids.map(closeAssistantConversation))`.
  2. For each one closed, it commits `onClose(state, id, { next: chatAfterClose(item, remaining tabs, id), agentItem })`. Remaining tabs are the cached tabs minus the closed ids. It forgets the item's remembered agent if it named a closed chat's agent.
  3. It invalidates `ASSISTANT_TABS_KEY`, then rethrows the first rejection.
- **The "active chat missing from the list" effect** passes `next: chatAfterClose(item, tabs, activeId)`. That is how a deleted agent's tab falls back.

- [ ] **Step 1: Implement the provider changes**

Vitest can't render the provider, so Tasks 2 and 3 pinned the rules and Task 8's E2E drives them.

- [ ] **Step 2: Run the typecheck, the lint and the web suite**

Run: `loom job run -d "web typecheck + lint + vitest" --mem 3 -- nix develop -c sh -c 'cd web && npm run typecheck && npm run lint && npx vitest run'`
Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add web/src/contexts/dockContext.ts web/src/contexts/DockContext.tsx web/src/components/dock/Dock.tsx
git commit -m "[ADEVT-916] Web: the dock shows an item's chosen or most recent chat, and closes chats by id"
```

---

### Task 5: The tab row replaces the switch

**Files:**
- Create: `web/src/components/dock/DockTabs.tsx`
- Delete: `web/src/components/dock/DockSwitch.tsx`
- Modify: `web/src/components/dock/Dock.tsx`, `web/src/utils/dock.ts`, `web/src/utils/dock.test.ts`, `web/src/i18n/*.json` (all nine)
- Modify: `test/e2e/tests/admin/assistant.spec.ts`. `switchOf` reads `getByTestId('dock-tabs')`, and the three `dock-switch` `toHaveCount(0)` checks there and in `test/e2e/tests/workitems/agents-dock.spec.ts` read `dock-tabs`.

**Interfaces:**
- Consumes: `dockTabs`, `DockTabsModel` (Task 3); `chooseChat`, `closeChats`, `chooseView`, `assistantAgents` (Task 4); `agentIcon`, `agentLabel` (Task 1).
- Produces: in `dock.ts`, `DockDisplay.switchShown` is renamed `loomTabShown`, with the same value (both halves, an item shown, not the Agents workspace). `pinShown` and `Dock.tsx` read the new name.
  ```ts
  interface DockTabsProps {
    model: DockTabsModel
    /** The item's loom agent's status, for its tab's dot; null with no active agent. */
    badge: AgentBadge | null
    onChooseChat: (agent: string) => void
    onChooseLoom: () => void
    /** A chat tab's close control; Dock asks first when the chat is busy. */
    onCloseChat: (chatId: string) => void
  }
  export function DockTabs(props: DockTabsProps): ReactElement
  ```

**What the row draws:**
- **Placement and shown:** it sits under the top line where `DockSwitch` sat, in a `role="group"` labelled `t('dock.tabs.label')` with `data-testid="dock-tabs"`. Dock renders it when the assistant half shows an item (`halves.assistant && display.shown.kind === 'item'`) and `model.shown`.
- **Chat tabs:** each is a button with `aria-pressed={selected}` whose accessible name is `agentLabel(agent, t('assistant.title'))` alone, shown with `agentIcon(agent.icon)`. Its marker is a dot (`MARKER_CLASS` of `DockList.tsx`, moved into a module both import) described with `aria-describedby`, so the name stays the agent's. The E2E `switchOf` finds the Assistant's tab by the exact name `Assistant`.
- **Close control:** every chat tab with a `chatId` gets one, a separate button after the tab inside a `relative group/tab` wrapper. It is labelled `t('dock.tabs.close', { agent: label })` and shows on hover and focus (`opacity-0 group-hover/tab:opacity-100 focus:opacity-100`, and always on the selected tab).
- **Sideways scroll:** the chat tabs sit in `ScrollableRow` (`web/src/components/ui/ScrollableRow.tsx`), and the selected tab scrolls into view when the selection changes (`scrollIntoView({ block: 'nearest', inline: 'nearest' })`).
- **`+`:** it sits outside the scroller, so its menu is never clipped, and shows only when `model.plus.length > 0`. It is labelled `t('dock.tabs.add')` with `aria-haspopup="menu"` and `aria-expanded`.
  - Its menu is a `role="menu"` labelled `t('dock.tabs.addMenu')`, laid over the content below the row (absolute, `z-30`), with one `role="menuitem"` per agent: its icon, name and description.
  - The menu opens with focus on the first item. ArrowUp and ArrowDown walk the items, Escape and an outside click close it and return focus to `+`, and a pick calls `onChooseChat(agent.key)` and closes it.
- **The loom agent's tab:** it sits on the right, past a divider (`border-l`), outside the scroller, when `model.loom`. It is today's Agent button: `Bot`, `t('dock.tabs.agent')` (the text "Agent", moved from `dock.switch.agent`), `aria-pressed={loomSelected}`, and the status dot with its sr-only status, as `DockSwitch` drew them.
- **Dock's busy check:** `onCloseChat` asks with today's busy-close `<Modal>` when the chat is busy (`liveBusy` for the shown one, else the tab's flags), else calls `closeChats([id])`. `closing` becomes the list of ids to close.

**Strings** (`en.json`, then a real translation in each of `ar`, `de`, `es`, `fr`, `ja`, `ko`, `pt` and `zh`):
- `dock.switch.label` and `dock.switch.agent` are removed. `dock.tabs.label` reads "Chats and agent for this item", and `dock.tabs.agent` reads "Agent" (carry the old translations over).
- `dock.tabs.add` reads "Chat with another agent", and `dock.tabs.addMenu` reads "Agents to chat with".
- `dock.tabs.close` reads "Close the {{agent}} chat".

- [ ] **Step 1: Update `dock.test.ts` for `loomTabShown`, and run it to see it fail**

Run: `loom job run -d "vitest dock" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/dock.test.ts'`
Expected: FAIL on `loomTabShown`.

- [ ] **Step 2: Rename `switchShown`, build `DockTabs.tsx`, wire it into `Dock.tsx`, delete `DockSwitch.tsx`, and add the strings**

- [ ] **Step 3: Run the web gate**

Run: `loom job run -d "make test-web" --mem 4 -- nix develop -c make test-web`
Expected: exit 0 (npm ci, eslint, Vitest including the `i18n completeness` suite, `tsc -b && vite build`).

- [ ] **Step 4: Commit**

```bash
git add web/src/components/dock/DockTabs.tsx web/src/components/dock/Dock.tsx web/src/utils/dock.ts web/src/utils/dock.test.ts web/src/i18n/*.json test/e2e/tests/admin/assistant.spec.ts test/e2e/tests/workitems/agents-dock.spec.ts
git rm web/src/components/dock/DockSwitch.tsx
git commit -m "[ADEVT-916] Web: the dock's tab row, a tab per chat on the item, + and the loom agent's tab"
```

---

### Task 6: The list, one row per item with a mark per chat

**Files:**
- Modify: `web/src/utils/assistantList.ts`, `web/src/utils/assistantList.test.ts`, `web/src/components/dock/DockList.tsx`, `web/src/components/dock/Dock.tsx`, `web/src/i18n/*.json`

**Interfaces:**
- Consumes: `compareAgents`, `markerOf` (Task 3); `closeChats`, `assistantAgents` (Task 4); `agentIcon`, `agentLabel` (Task 1).
- Produces:
  ```ts
  /** One open chat of a list row's item. */
  export interface RowChat { id: string; agent: AssistantAgentRef; marker: ChatMarker | null }
  // ListRow: `chatId` and `marker` go; it gains `chats: RowChat[]` (in compareAgents order; empty for an agent's item with no chat)
  // ListOptions gains `agents?: AssistantAgent[]` (the order of a row's chats)
  ```

**Rules:**
- **One row per item, as today:** `listModel` groups the item chats by `itemKey`.
- **Waiting:** a row is waiting when its agent waits (`isWaitingOnUser`) or any of its chats waits (`chatWaitsOnYou`).
- **Order:** inside Chats, rows keep the order of each item's first chat in the list. `live` overrides the flags of the one chat whose id it names.
- **`DockList`:** it draws one mark per chat, each the agent's icon (`agentIcon`) with that chat's marker dot. Each mark's sr-only text is `agentLabel(…)` for a non-Assistant agent, then the marker's label as today, so a row with only the Assistant's chat reads as it does today.
- **The close control** shows when `row.chats.length > 0`. It is labelled `assistant.list.closeChat` (unchanged, "Close the {{item}} chat") with one chat, and the new `assistant.list.closeChats`, "Close the {{item}} chats", with more.
- **Dock's `onCloseChat(row)`** asks once, with the busy-close `<Modal>`, when any of the row's chats is busy, then calls `closeChats(row.chats.map((c) => c.id))`.
- **Picking a row** goes through `pickRow`, which since Task 4 shows the item by "which chat shows". A Chats row keeps its `'assistant'` override.

- [ ] **Step 1: Write the failing cases in `assistantList.test.ts`**

Update the existing cases from `chatId` and `marker` to `chats`. New cases:
- `two chats on one item make one row with two chats in agent order`: the chats are `[assistant, reader]` with their own ids.
- `each chat of a row carries its own marker`: an approval on the reader chat, and none on the Assistant's.
- `a row waits when any of its chats waits`.
- `live overrides only the chat it names`.
- `an agent's item with no chat has chats []`.

- [ ] **Step 2: Run it to see it fail**

Run: `loom job run -d "vitest assistantList" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantList.test.ts'`
Expected: FAIL on `chats`.

- [ ] **Step 3: Implement `listModel`'s rows, `DockList`'s marks and close label, and Dock's close-all; add `assistant.list.closeChats` to every locale**

- [ ] **Step 4: Run the web gate**

Run: `loom job run -d "make test-web" --mem 4 -- nix develop -c make test-web`
Expected: exit 0.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/assistantList.ts web/src/utils/assistantList.test.ts web/src/components/dock/DockList.tsx web/src/components/dock/Dock.tsx web/src/i18n/*.json
git commit -m "[ADEVT-916] Web: the dock's list keeps one row per item with a mark per chat, and closes them all"
```

---

### Task 7: The chat pane names its agent

**Files:**
- Modify: `web/src/components/assistant/AssistantChatPane.tsx`, `AssistantInput.tsx`, `AssistantMessageList.tsx`, `web/src/i18n/*.json`

**Interfaces:**
- Consumes: `ChatDraft`, `chatKey` (Task 2); `assistantAgents` (Task 4); `agentLabel` (Task 1); `ASSISTANT_AGENTS_KEY` (Task 1).
- Produces: `AssistantInput` and `AssistantMessageList` each gain an optional `agentName?: string`. Unset (the Assistant, the temp chat), they render today's strings. Set, the box's label and placeholder read `assistant.agentPlaceholder`, its busy placeholder and the transcript's working line read `assistant.agentThinking`, and the empty chat's line reads `assistant.agentEmpty`.

**Rules:**
- **The shown agent:** the draft's agent for a draft, the Assistant for a `want` or `bare` item, else `shownTab.agent`. Its ref comes from the tab, else `useDockFrame().assistantAgents`, else the key. `agentName` is `agentLabel(ref, t('assistant.title'))` for any agent but the Assistant, and `undefined` for the Assistant.
- **A draft's first message** calls `createItemChat.mutateAsync({ item: draft.item, agent: draft.agent })`.
  - On `assistant_agent_unknown` (the agent was deleted under the draft), it invalidates `ASSISTANT_AGENTS_KEY` so `+` drops the agent. The error shows under the box as any send error does.
- **Keys:** `draftPending` and `errorsFor` key an item chat by `chatKey(item, agent)` (a draft and the chat its first send creates are one), and General by its id. `skillContextFor` takes `draft?.item ?? null`.

**Strings** (`en.json`, then a real translation in every other locale):
- `assistant.agentPlaceholder` reads "Message {{agent}}…".
- `assistant.agentThinking` reads "{{agent}} is working…".
- `assistant.agentEmpty` reads "Start a chat with {{agent}}."

- [ ] **Step 1: Implement the pane's agent, the two props and the strings**

The behaviour is visible only in the UI: Task 8's E2E checks the placeholder and the transcripts.

- [ ] **Step 2: Run the web gate**

Run: `loom job run -d "make test-web" --mem 4 -- nix develop -c make test-web`
Expected: exit 0.

- [ ] **Step 3: Commit**

```bash
git add web/src/components/assistant/AssistantChatPane.tsx web/src/components/assistant/AssistantInput.tsx web/src/components/assistant/AssistantMessageList.tsx web/src/i18n/*.json
git commit -m "[ADEVT-916] Web: the chat pane names its agent, and a draft's first message starts that agent's chat"
```

---

### Task 8: E2E, the dock with two agents

**Files:**
- Create: `test/e2e/tests/admin/assistant-agents-dock.spec.ts`
- Modify: `test/e2e/playwright.config.ts`, `test/e2e/tests/admin/assistant.spec.ts` (move ADEVT-915's test `an agent made through the admin API gets its own chat on an item, and its process starts with its tool set and instructions` into the new spec, unchanged)
- Modify, if a helper is missing: `test/e2e/lib/api.ts`. `createAssistantAgent` and `deleteAssistantAgent` already exist.

**Why a project of its own:** an agent is global, so while a test holds a second agent every admin's dock changes. A `+` appears, and the tab row shows for an Assistant-only admin. That breaks `assistant.spec.ts`'s loom-off check (`dock-tabs` `toHaveCount(0)`), which runs in parallel inside `admin`. So:
- Add the project `admin-assistant-agents-dock` with `testMatch: /tests\/admin\/assistant-agents-dock\.spec\.ts$/`, `dependencies: ['admin-item-checks']` and `fullyParallel: false` (each test makes its own agent, and the tests must not see each other's).
- Add `chromium-setup`'s dependency on it.
- Add the same anchored regex to `admin`'s `testIgnore`.
- Anchor to the file name with its directory. This worktree's own path contains `agents-dock`, so a bare word matches every spec (`test/e2e/CLAUDE.md`).

**The spec:** model its setup on `test/e2e/tests/admin/assistant-waiting.spec.ts`: an admin of its own from `createAssistantAdmin`, the assistant switched on, and a project through `itemIn`. Each test creates its agent with `api.createAssistantAgent` (key `reader-${Date.now()}`, name `Reader`, description `Reads and explains`, icon `search`, tool set `reader`, instructions holding a marker) and deletes it in `finally`. Find the tabs with `getByTestId('dock-tabs').getByRole('button', { name, exact: true })`. Tests:
1. **`+ starts a chat with the second agent, and its turn carries the agent's tool set and instructions`:**
   - On the item page, the `Assistant` tab is pressed, and `+` (`Chat with another agent`) opens a menu listing `Reader` with `Reads and explains`.
   - Picking `Reader` presses the `Reader` tab, and the box's placeholder reads `Message Reader…`.
   - A sent message gives a stub turn with `toolset === 'reader'` whose `system_prompt` contains the marker.
   - The tab gains its close control (`Close the Reader chat`), and `+` hides.
2. **`an item's two chats are two tabs with their own transcripts and markers`:**
   - A message in each tab, and each tab's transcript holds only its own (`assistant-user-message`).
   - A reply that ends while the other tab shows gives its tab the `New reply` description: use the stub's `ask me` reply and check the tab's `aria-describedby` text.
   - Switching to that tab clears it.
3. **`the item keeps the chat last chosen on it`:**
   - The `Reader` tab is chosen; after going to another item and back, `Reader` is still pressed, and after a `reload` too.
   - A fresh item shows the `Assistant` tab, as today.
4. **`closing a tab leaves the other chat, and the list row closes both`:**
   - The `Reader` tab's close control leaves the `Assistant` tab pressed, with its transcript, and `+` offers `Reader` again.
   - After a new Reader chat, the list's row for the item shows two marks, and its close control (`Close the <ID> chats`) closes both: no row is left for the item, and the tab row shows only the Assistant's tab.
5. **`deleting the agent removes its tab and the dock falls back`** (Review Focus 1):
   - With the `Reader` tab shown, `api.deleteAssistantAgent` deletes it.
   - Picking the item's row in the list refetches the chats: the `Reader` tab goes, and the `Assistant` tab is pressed with its transcript. No error shows.
6. **`an admin with only the Assistant sees today's dock`:** with no second agent, and the list read awaited with `page.waitForResponse` before the absence checks, the tab row holds the `Assistant` and `Agent` tabs and no `+`, and the box's placeholder is today's.
7. **`a chat that appears for another agent adds its tab and leaves the dock where it is`** (Review Focus 2; it stands in for a run's chat, which `run_agent` will make):
   - The `Assistant` tab is chosen and its chat shows.
   - A Reader chat is made through the API (`POST /assistant/conversations/items` with `agent`), and a message is sent in the Assistant's chat, which refetches the chat list.
   - The `Reader` tab appears, and the `Assistant` tab stays pressed with its transcript.

- [ ] **Step 1: Add the project and the spec, and move ADEVT-915's test**

- [ ] **Step 2: Check the project split**

Run: `loom job run -d "playwright list" --mem 2 -- nix develop -c sh -c 'cd test/e2e && npm ci && npx playwright test --list --project admin-assistant-agents-dock'`
Expected: the new spec's eight tests, and none of another file's.

- [ ] **Step 3: Run the new spec and `assistant.spec.ts` in the Docker stack**

Follow `docs/claude/e2e-one-spec-docker.md`, with `--workers=2`, as a loom job with `--lock weaver-e2e --mem 4`.
Expected: all pass.

- [ ] **Step 4: Commit**

```bash
git add test/e2e/playwright.config.ts test/e2e/tests/admin/assistant-agents-dock.spec.ts test/e2e/tests/admin/assistant.spec.ts test/e2e/lib/api.ts
git commit -m "[ADEVT-916] E2E: two agents' chats on one item are two tabs; + starts the second agent's chat"
```

---

### Task 9: Docs and the full gates

**Files:**
- Modify: `docs/ARCHITECTURE.md` (the AI assistant section's two dock bullets), `docs/claude/assistant-agents.md`

- [ ] **Step 1: Update the docs**

- **`docs/ARCHITECTURE.md`:**
  - The list bullet: one row per item with a mark per open chat, and a close that closes all of them.
  - The drafts: a draft is an item and an agent, and only its own agent's chat replaces it.
  - The dock bullet:
    - the tab row (`DockTabs`, `web/src/utils/dockTabs.ts`) replaces the switch, with the Assistant's tab, one per other agent's open chat, `+`, and the loom agent's tab;
    - which chat shows: the chat last chosen on the item, kept in sessionStorage for the browser session, else the most recently active, else the Assistant's;
    - `dock_view` means the chat side or the loom agent.
- **`docs/claude/assistant-agents.md`:**
  - Under "Traps": an agent is global, so an E2E spec that creates one runs in the `admin-assistant-agents-dock` project, serially, after every other admin spec.
  - Under "Traps": `agentIcons.ts`'s map is held to `AgentIcons` by `agentIcons.test.ts`, so a new icon name lands in both.
  - Under "Adding a built-in agent": its tab, its `+` entry and its list mark come with no web change, and its default name reaches the UI as typed, since only the Assistant's default name is translated (`agentLabel`).

- [ ] **Step 2: Run the docs lint**

Run: `loom job run -d "make lint-docs" --mem 3 -- nix develop -c make lint-docs`
Expected: exit 0.

- [ ] **Step 3: Run the full suite and the full E2E**

Run: `loom job run -d "make test" --mem 4 -- nix develop -c env GOFLAGS=-p=2 make test`, then `make test-e2e` as a loom job with `--lock weaver-e2e --mem 4`.
Expected: both exit 0. The existing dock tests pass with the Assistant alone.

- [ ] **Step 4: Commit**

```bash
git add docs/ARCHITECTURE.md docs/claude/assistant-agents.md
git commit -m "[ADEVT-916] Docs: the dock's tabs per chat, which chat shows, and the agents E2E project"
```
