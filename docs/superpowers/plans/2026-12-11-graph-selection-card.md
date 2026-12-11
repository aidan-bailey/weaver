# The graph's selection card: more to read, several open — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The graph's selection card reads like a short item page: badges up top, and a Details part holding the agent, the latest comment, the description, the repositories, the people and dates, and the labels and milestone. Several cards can be open at once: a pinned card floats where it is, can be dragged, and is tied to its dot by a line.

**Architecture:** A pure module (`workItemGraphCards.ts`) holds the open cards: which item is current, which are pinned and where, and which have Details open. It has one function per event. The view keeps that state, and a new layer component (`GraphCardLayer`) draws every card, the ring and the tie lines. The canvas gives the layer a node locator on every camera frame, and the layer moves the current card and the lines with style writes. Pinned cards stay still. The card's detail comes from the graph rows (copied onto `GraphNode.detail`), the agent session request `AgentButton` already makes, and the item's comments and the project's milestones, which are loaded only while Details is open. No API change.

**Tech Stack:** React 19, TypeScript, TanStack Query, i18next, Sigma 4.0.6 (canvas only), react-markdown with remark-gfm, Vitest (pure modules only), Playwright E2E.

**Spec:** `docs/superpowers/specs/2026-12-11-graph-selection-card-design.md` (approved), ADEVT-701. Parent design: `docs/superpowers/specs/2026-12-10-dedicated-graph-page-design.md`.

**Base:** `main` with ADEVT-588 merged (`aidanb/adevt-588-graph-page-3-agent`, tip `a7a7c9e` or later), merged into this branch before Task 1. The plan names what 588 landed: `NodeAgent` and `nodeAgents` (`web/src/utils/workItemGraphAgents.ts`), `agentStateLines` (`web/src/utils/agentSession.ts`), the view's `agentSessions` prop and `agents` map, and the card's `agent?: NodeAgent` prop.

## Global Constraints

- Commit messages start with `[ADEVT-701]` and carry no `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage and commit by path, never `git add -A`, `git add .` or `git commit -a`.
- Edit only under this worktree's absolute path (`/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-701-graph-page-improve_18f0278275591a5c`), never the main checkout.
- Every UI string is a key in `web/src/i18n/en.json` (flat keys, `workitems.graph.card.*`) and in the eight other locale files (ar, de, es, fr, ja, ko, pt, zh), translated, with the same `{{var}}` placeholders and `_one`/`_other` suffixes.
- Vitest has no DOM: unit-test pure modules only, in `*.test.ts` beside the source, free of `@/api/client` (type-only imports of `@/api/*` are fine).
- No Sigma style value is a function. No native `title` tooltips. No `eslint-disable`. Never a `<Modal>` over an open `<Modal>`.
- Every request, query key and invalidation for an item of another namespace carries `paneNamespace(node.namespaceSlug, activeNamespace?.slug)` (`web/src/utils/agentDock.ts`). Keys widen through `namespacedKey` (`web/src/utils/namespacedKey.ts`) only for another namespace.
- A component that observes a query stays mounted while the query is in error. A mutation's result is read with `await mutateAsync(...)`.
- Per camera frame: style and attribute writes only. No React state, no layout read (`offsetWidth`, `getBoundingClientRect`, `scrollHeight`). Sizes come from a `ResizeObserver`.
- Cards stay outside Sigma's container, as today's card does, so Sigma never sees a press, a wheel turn or a double-click on a card.
- A closed card makes the requests today's card makes and no others. Details adds the comments, and the milestones when the item has one. No card polls the agent session faster than 30 s, and no card polls a session that is not live.
- Run Node through the pinned toolchain and loom's queue, in the foreground, and wait for the result:
  - web checks: `loom job run --mem 3 -d "web checks" -- nix develop -c sh -c 'cd web && npm ci --no-audit --no-fund && npx vitest run <files> && npm run lint && npm run typecheck'`
  - one E2E spec: the procedure in `docs/claude/e2e-one-spec-docker.md`, under a compose project name of your own, through `loom job run --mem 4`;
  - the full suite: `loom job run --lock weaver-e2e --mem 4 -d "E2E" -- nix develop -c make test-e2e`. Never run `npm ci` while an E2E build is copying `web/`.
  - `make test`: `loom job run --mem 4 -d "make test" -- nix develop -c env GOFLAGS=-p=2 make test`.

## Calls made in this plan (the spec left them to the builder)

- **Build order:** the cards model, the closed card, several cards, then Details. Details comes after the layer, so each card's Details state lives in the model from the start.
- **`GraphNode.detail`:** the copied row fields sit in one `detail` object, null on a stand-in, not as seven loose fields.
- **The Details Agent section holds the live detail only:** how long, branch, last message. The state words stay on the closed card's state line, where ADEVT-588 put them. An ended session has no Agent section in Details, because its words are already on the card.
- **Pin is one toggle button,** `Pin` with `aria-pressed`. Pressing it on a pinned card unpins it.
- **Only a pinned card is draggable,** by its header. A press that moves less than 4 px is a click.
- **Stacking:** cards render in a stable DOM order (by item ID) with `z-index` from the model's order, so raising a card never moves a focused element in the DOM.
- **A Shift-click's new card** hangs where a card would hang beside the dot, sized as the last closed card measured (320 × 180 before any has been measured).
- **The E2E specs read the cards from the page** (`data-item`, `data-pinned`, `data-current` on each card, and the tie lines' `data-item`), not from the canvas's test handle, which is unchanged.
- **Focus after a close** goes to the canvas's stage, which gets `tabIndex={-1}` and the testid `work-item-graph-stage`.
- **Open item** is a `Link` styled by a new `buttonClass('secondary', 'sm')` export of `Button.tsx`. A plain left click calls the view's `onOpen(node, false)`; any click with a modifier, or a middle click, is left to the browser.
- **The workflow load error (ADEVT-692)** comes from two new fields on `useProjectWorkflow`, `error` and `retry`, so every caller can use it.
- **The Details preference key** is `graphCardDetails` (boolean, default `false`, closed). It is set by `usePreference`/`useSetPreference`, which accept any key.
- **The relative-time helper** is new (`web/src/utils/relativeTime.ts`, `Intl.RelativeTimeFormat` with `numeric: 'auto'`). A due date (`YYYY-MM-DD`) is shown as a local calendar date, never through `Date.parse`, so it never shifts a day.

## Review Focus

1. **A long description or comment (an unbroken URL, a wide table, an image) in a 320 px card.** It wraps or scrolls inside its section and never widens the card. Task 5 tests that the card's `scrollWidth` does not exceed its `clientWidth`.
2. **The canvas shrinks under a pinned card** (the dock opens, the window narrows). The card is pushed back inside the canvas. Task 3 tests it.
3. **The Items page's short canvas (`h-[60vh] min-h-80`) with Details open.** The card stays inside the canvas and scrolls inside. Task 5 tests it at 1280 × 720.
4. **A double-click with Shift held** toggles the pinned card once and never opens the item page. Task 3 tests it.
5. **An open card whose item becomes a stand-in on a refetch** (Mark done on an item linked to an open one, under the default open-items filter). It shows the stand-in's card: no actions, no Details toggle, and no crash from hooks changing order. Task 5 tests it.

---

### Task 1: The cards model

**Files:**
- Create: `web/src/utils/workItemGraphCards.ts`
- Test: `web/src/utils/workItemGraphCards.test.ts`

**Interfaces:**
- Consumes: `Point` from `@/utils/memoryGraphModel` (type only).
- Produces:
  ```ts
  export interface Size { w: number; h: number }
  export interface Rect { x: number; y: number; w: number; h: number }
  /** A node's screen point (px from the stage's top-left) and full radius. */
  export interface NodeAt { point: Point; radius: number }
  /** Where a node is drawn now; null when it is hidden or gone. */
  export type NodeLocator = (id: string) => NodeAt | null
  export interface GraphCard { id: string; pinned: boolean; at: Point | null; details: boolean }
  export interface GraphCards {
    /** Bottom to top: the last is drawn on top. */
    cards: readonly GraphCard[]
    current: string | null
    /** The `layoutKey` the cards were last synced to. */
    loadKey: string | null
  }
  export const NO_CARDS: GraphCards
  export function selectCard(s: GraphCards, id: string, details: boolean): GraphCards
  export function toggleShiftCard(s: GraphCards, id: string, details: boolean, at: Point): GraphCards
  export function pinCard(s: GraphCards, id: string, at: Point): GraphCards
  export function unpinCard(s: GraphCards, id: string): GraphCards
  export function activateCard(s: GraphCards, id: string): GraphCards
  export function raiseCard(s: GraphCards, id: string): GraphCards
  export function closeCard(s: GraphCards, id: string): GraphCards
  export function clearCurrent(s: GraphCards): GraphCards
  export function closePinned(s: GraphCards): GraphCards
  export function moveCard(s: GraphCards, id: string, at: Point): GraphCards
  export function setCardDetails(s: GraphCards, id: string, open: boolean): GraphCards
  export function syncCards(s: GraphCards, loadKey: string, drawn: (id: string) => boolean): GraphCards
  export function hangPosition(node: NodeAt, card: Size, stage: Size): Point
  export function clampPosition(at: Point, card: Size, stage: Size): Point
  export function nearestOnRect(p: Point, rect: Rect): Point
  ```

The rules, from the spec's "Several cards":
- At most one unpinned card exists, and it is the current item's.
- `selectCard` is a click on a dot, or Find:
  - The item becomes current.
  - If the item has a pinned card, that card is raised.
  - Otherwise the unpinned card, if any, is replaced by a new unpinned card for the item (`at: null`, `details` as given), on top.
- `activateCard` is a click on a pinned card. It is `selectCard` for an item that has a card: the other unpinned card closes, and this one is raised and becomes current.
- `toggleShiftCard` is a Shift-click on a dot:
  - *No card:* adds a pinned card at `at`, on top, with `details`. The current item is unchanged.
  - *The current item's unpinned card:* pins it at `at`.
  - *A pinned card:* closes it, as `closeCard` does.
- `pinCard` pins at `at` and keeps the current item.
- `unpinCard`:
  - *On the current item's card:* `pinned: false`, `at: null`.
  - *On another card:* closes it.
- `closeCard` removes the card; on the current item's card it also sets `current: null`.
- `clearCurrent` (Escape, a click on empty canvas) removes the unpinned card and sets `current: null`. Pinned cards stay.
- `closePinned` (Close all) removes every pinned card. It sets `current: null` if the current item's card was pinned, and keeps the unpinned card.
- `syncCards`:
  - A `loadKey` other than `s.loadKey` clears the current item and its unpinned card, and records the new key.
  - Then it drops every card whose item is not `drawn`, and clears `current` if the current item is not drawn.
  - It returns `s` itself, the same object, when nothing changes.
- Every function returns `s` itself when the event changes nothing.
- `hangPosition` is today's `placeSelection` arithmetic (`WorkItemGraphView.tsx`):
  - The card hangs toward the stage's middle: left of the node when `point.x > stage.w / 2`, above it when `point.y > stage.h / 2`.
  - Its near corner is `radius + 10` px from the node's centre on each axis.
  - The result is clamped by `clampPosition`, with the card's height capped at `stage.h`.
- `clampPosition` keeps the card inside the stage: `x ∈ [0, max(0, stage.w − card.w)]`, and `y` likewise.
- `nearestOnRect` returns `p` clamped into `rect`.

- [ ] **Step 1: Write the failing tests** in `workItemGraphCards.test.ts`. One `it` per rule above, at least these:

```ts
const c = (id: string, pinned = false, at: Point | null = null, details = false): GraphCard => ({ id, pinned, at, details })
const S = (cards: GraphCard[], current: string | null): GraphCards => ({ cards, current, loadKey: 'k' })
const P = { x: 10, y: 20 }

it('a click opens the item’s card and replaces an unpinned one', () => {
  expect(selectCard(NO_CARDS, 'a', true)).toEqual({ cards: [c('a', false, null, true)], current: 'a', loadKey: null })
  expect(selectCard(S([c('a')], 'a'), 'b', false)).toEqual(S([c('b')], 'b'))
})
it('a click keeps pinned cards and raises the item’s own pinned card', () => {
  expect(selectCard(S([c('a', true, P)], 'a'), 'b', false)).toEqual(S([c('a', true, P), c('b')], 'b'))
  expect(selectCard(S([c('a', true, P), c('b')], 'b'), 'a', false)).toEqual(S([c('a', true, P)], 'a'))
})
it('activating a pinned card closes the other unpinned card', () => {
  expect(activateCard(S([c('p', true, P), c('a')], 'a'), 'p')).toEqual(S([c('p', true, P)], 'p'))
})
it('Shift-click opens pinned without moving the current item, pins the current card, closes a pinned one', () => {
  expect(toggleShiftCard(S([c('a')], 'a'), 'b', true, P)).toEqual(S([c('a'), c('b', true, P, true)], 'a'))
  expect(toggleShiftCard(S([c('a')], 'a'), 'a', false, P)).toEqual(S([c('a', true, P)], 'a'))
  expect(toggleShiftCard(S([c('a'), c('b', true, P)], 'a'), 'b', false, P)).toEqual(S([c('a')], 'a'))
  expect(toggleShiftCard(S([c('a', true, P)], 'a'), 'a', false, P)).toEqual(S([], null))
})
it('unpin sends the current card back beside its dot and closes another', () => {
  expect(unpinCard(S([c('a', true, P)], 'a'), 'a')).toEqual(S([c('a')], 'a'))
  expect(unpinCard(S([c('a'), c('b', true, P)], 'a'), 'b')).toEqual(S([c('a')], 'a'))
})
it('Escape closes the unpinned card only; Close all closes the pinned ones', () => {
  expect(clearCurrent(S([c('p', true, P), c('a')], 'a'))).toEqual(S([c('p', true, P)], null))
  expect(closePinned(S([c('p', true, P), c('a')], 'a'))).toEqual(S([c('a')], 'a'))
  expect(closePinned(S([c('p', true, P)], 'p'))).toEqual(S([], null))
})
it('closing the current item’s card clears the current item', () => {
  expect(closeCard(S([c('a', true, P)], 'a'), 'a')).toEqual(S([], null))
})
it('raise puts a card on top; a no-op returns the same state', () => {
  const s = S([c('a', true, P), c('b', true, P)], null)
  expect(raiseCard(s, 'a').cards.map((x) => x.id)).toEqual(['b', 'a'])
  expect(raiseCard(s, 'b')).toBe(s)
})
it('a new load clears the current card and keeps drawn pinned cards; an undrawn card closes', () => {
  const s = S([c('p', true, P), c('q', true, P), c('a')], 'a')
  expect(syncCards(s, 'k2', (id) => id !== 'q')).toEqual({ cards: [c('p', true, P)], current: null, loadKey: 'k2' })
  expect(syncCards(s, 'k', () => true)).toBe(s)
  expect(syncCards(s, 'k', (id) => id !== 'a')).toEqual(S([c('p', true, P), c('q', true, P)], null))
})
it('hangs toward the middle and stays inside the stage', () => {
  const stage = { w: 1000, h: 600 }
  const card = { w: 320, h: 200 }
  expect(hangPosition({ point: { x: 100, y: 100 }, radius: 8 }, card, stage)).toEqual({ x: 118, y: 118 })
  expect(hangPosition({ point: { x: 900, y: 500 }, radius: 8 }, card, stage)).toEqual({ x: 562, y: 282 })
  expect(hangPosition({ point: { x: 100, y: 100 }, radius: 8 }, card, { w: 300, h: 250 })).toEqual({ x: 0, y: 50 })
  expect(clampPosition({ x: 900, y: -5 }, card, stage)).toEqual({ x: 680, y: 0 })
  expect(nearestOnRect({ x: 0, y: 50 }, { x: 10, y: 20, w: 100, h: 100 })).toEqual({ x: 10, y: 50 })
})
```

Also cover `moveCard`, `setCardDetails`, `pinCard` and the no-op identity of each function.

- [ ] **Step 2: Run them to see them fail.** `loom job run --mem 3 -d "cards model" -- nix develop -c sh -c 'cd web && npm ci --no-audit --no-fund && npx vitest run src/utils/workItemGraphCards.test.ts'`. Expected: FAIL, the module does not exist.
- [ ] **Step 3: Implement `workItemGraphCards.ts`** with the signatures above. A file comment states the rules list.
- [ ] **Step 4: Run the web checks** with this test file. Expected: PASS, lint and typecheck clean.
- [ ] **Step 5: Commit** `[ADEVT-701] Graph: the cards model (current, pinned, positions, Details) as a pure module`.

### Task 2: The closed card (ADEVT-692, 694, 696, 700)

**Files:**
- Modify: `web/src/components/ui/Button.tsx`, `web/src/components/workitems/StatusBadge.tsx`, `web/src/hooks/useWorkflows.ts`, `web/src/components/agent/AgentButton.tsx`
- Modify: `web/src/components/workitems/graph/GraphSelectionCard.tsx`, `web/src/components/workitems/graph/WorkItemGraphView.tsx`
- Modify: `web/src/i18n/*.json`
- Test: `test/e2e/tests/workitems/graph-select.spec.ts`, `test/e2e/tests/workitems/graph-view.spec.ts`

**Interfaces:**
- Produces:
  - `buttonClass(variant?: 'primary' | 'secondary' | 'danger' | 'ghost', size?: 'sm' | 'md' | 'lg'): string` in `Button.tsx`. `Button` uses it, so its output is unchanged.
  - `StatusBadge` gains `category?: string`, used when `statuses` lacks the status. Without it, it falls back to `'todo'` as today.
  - `useProjectWorkflow` returns two more fields:
    - `error: unknown`: the first error of its project, project-workflows, type-workflows and workflow-detail queries, or `null`;
    - `retry: () => void`: refetches those in error.
  - `AgentButton` gains `onStart?: () => void`. When it is given, Start agent calls it and `AgentButton` renders no `StartAgentModal`. The item page passes none and is unchanged.
  - `GraphSelectionCardProps` gains:
    - `onOpen: () => void`: Open item's plain click;
    - `onStartAgent: () => void`: forwarded to `AgentButton.onStart`.

The closed card, top to bottom (spec, "The card, closed"):
- **Header:** the display ID, `TypeBadge` (not on a stand-in), `StatusBadge` with the workflow's `statuses` and `category={node.category}`, `PriorityBadge`, and Close.
  - The status badge's wrapper keeps `data-testid="work-item-graph-card-status"`.
  - While a move is pending, the badge's place shows today's "Moving to …" line.
  - A stand-in's badge colours by `category` alone.
- **Title,** clamped as today.
- **State line:** the Blocked chip, the sub-item rollup and ADEVT-588's agent lines, as today.
- **Actions row:**
  - Mark done, Move to and `AgentButton`, for editors, as today.
  - **Open item**, for everyone: a `Link` to `href` with `buttonClass('secondary', 'sm')`. A plain left click is prevented and calls `onOpen`; with a modifier key or a middle click it does nothing of its own.
  - **ADEVT-692:** when `!ready && error`, in place of the moves: `getLocalizedError(error, t, 'workitems.graph.card.workflowError')` with a Retry button (`workitems.graph.retry`) that calls `retry`.
- **ADEVT-696, `MoveMenu`:**
  - Home and End focus the first and last enabled entries.
  - Tab closes the menu and lets the focus move on.
  - Escape on the toggle while the menu is open closes it, and stops the key there, so the selection stays.
  - The toggle carries `aria-controls` with the menu's `useId()` ID.
- **ADEVT-700, in the view:**
  - `const [starting, setStarting] = useState<GraphNode | null>(null)`.
  - Beside `move.dialog`, the view renders `StartAgentModal` keyed by `starting.id`, with the node's project, item number, display ID and `paneNamespace` namespace.
  - `onStarted` clears `starting` and calls `showAgent` for that node, as `AgentButton` did.
  - The card's `onStartAgent` is `() => setStarting(node)`.
- **ADEVT-694:** the view passes `onOpen={() => onOpen(node, false)}`. On the Items page that is the path a double-click takes, which saves the list's filter to `weaver_listParams_<KEY>` first.

- [ ] **Step 1: Write the failing E2E tests** in `graph-select.spec.ts`:
  - `the card's header shows the type, the status and the priority`: `selectionCard(page)` contains the type badge `Task` and `High` for a high-priority task. The status testid has the status's text.
  - `Open item opens the item page; Ctrl-click opens a new tab`:
    - a plain click on the link named `Open item` lands on the item's URL;
    - with `Control` held, `context.waitForEvent('page')` resolves, and the first page stays on the graph.
  - `a failed workflow load says so, and Retry recovers (ADEVT-692)`:
    - `page.route('**/type-workflows', r => r.fulfill({ status: 500 }))` before opening the graph;
    - the card shows a `role="alert"` with the error and no `Move to`;
    - `page.unroute`, click `Retry`, and `Move to` appears.
  - `the status menu's keys: Home, End, Tab and Escape on its toggle (ADEVT-696)`:
    - open `Move to`; End focuses the last enabled `menuitem`, Home the first;
    - Tab: the menu is hidden;
    - reopen, focus the toggle, press Escape: the menu is hidden and `selectionCard(page)` is still visible;
    - the toggle's `aria-controls` equals the menu's `id`.
  - `the Start agent dialog outlives its card (ADEVT-700)`:
    - from `setUpAgentItem`'s item, open the dialog from the card;
    - delete the item through the API, then make the graph refetch: dispatch a `visibilitychange` event, which refetches stale queries (`main.tsx` sets `refetchOnWindowFocus`), or use the page's refresh interval;
    - `selectionCard(page)` is hidden, and the dialog's heading `Start an agent on <ID>` is still visible.

  In `graph-view.spec.ts`:
  - `Open item from the card saves the list's filter (ADEVT-694)`:
    - open the Items page in Graph view with a status filter in the URL, select a node, and click `Open item`;
    - `page.evaluate(k => sessionStorage.getItem(k), 'weaver_listParams_' + key)` contains that filter.
- [ ] **Step 2: Run** `graph-select.spec.ts` and `graph-view.spec.ts` (one-spec procedure). Expected: the new tests FAIL and the rest PASS.
- [ ] **Step 3: Implement** the interfaces and the card as above. Add the keys `workitems.graph.card.workflowError` ("This item's workflow didn't load.") to all nine locales.
- [ ] **Step 4: Run the web checks**, then both specs, then `graph-select-namespace.spec.ts` and `graph-agents.spec.ts`. Expected: all PASS.
- [ ] **Step 5: Commit** `[ADEVT-701] Graph card: type, status and priority badges, Open item as a button through onOpen, the workflow error with Retry, the menu's keys, and the Start agent dialog in the view`.

### Task 3: Several cards on the canvas (ADEVT-693, 697)

**Files:**
- Create: `web/src/components/workitems/graph/GraphCardLayer.tsx`
- Modify: `web/src/components/workitems/graph/WorkItemGraphCanvas.tsx`, `WorkItemGraphView.tsx`, `GraphSelectionCard.tsx`, `web/src/i18n/*.json`
- Modify: `test/e2e/lib/workItemGraph.ts`, `test/e2e/tests/workitems/graph-select.spec.ts`
- Create: `test/e2e/tests/workitems/graph-cards.spec.ts`

**Interfaces:**
- Consumes: everything Task 1 produces. Task 2's card props.
- Produces:
  - **Canvas props:** `onSelectedMove` is removed, and two props are added:
    - `onFrame: (locate: NodeLocator | null) => void`. It is called synchronously, never through React state:
      - when the renderer starts, with its locator;
      - on every camera `updated` event;
      - after a resize, a merge, a visibility change and a selection change;
      - with `null` when the renderer stops.

      `locate(id)` is `viewportOf(id)` with `radius: g.getNodeAttribute(id, 'size')`.
    - `onPinToggle: (node: GraphNode) => void`: a left click on a node with Shift held and no Ctrl or Cmd. It records `lastClick` as a plain click does.
  - **Canvas, double-clicks:** `doubleClickNode` and `doubleClickStage` do nothing more when Shift is held, as with Ctrl or Cmd now.
  - **`GraphCardLayer`:**
    ```ts
    export interface GraphCardLayerHandle {
      /** The canvas's frame: moves the current card, the ring and the tie lines. */
      place(locate: NodeLocator | null): void
      /** A Shift-click on a dot: `toggleShiftCard` at the place a card would hang beside it. */
      shiftToggle(node: GraphNode): void
    }
    export interface GraphCardLayerProps {
      ref?: Ref<GraphCardLayerHandle>
      graph: WorkItemGraph
      cards: GraphCards                // already synced by the view
      update: (fn: (s: GraphCards) => GraphCards) => void
      agents: ReadonlyMap<string, NodeAgent>
      move: GraphItemMove
      hrefFor: (node: GraphNode) => string
      stageRef: RefObject<HTMLDivElement | null>
      onOpen: (node: GraphNode) => void
      onStartAgent: (node: GraphNode) => void
      /** A card became current by a click on it: the dock shows its item. */
      onActivate: (node: GraphNode) => void
    }
    ```
  - **`GraphSelectionCardProps`** gains:
    - `pinned: boolean`, `current: boolean`, and `onPinToggle: () => void`;
    - `headerProps?: HTMLAttributes<HTMLDivElement>`: the drag handle's listeners, given only to a pinned card;
    - `ref?: Ref<HTMLDivElement>`: the root.

    The root keeps `role="group"` and `data-testid="work-item-graph-card"`, and gains `data-item={displayId}`, `data-pinned` and `data-current`. It drops the anchor classes (`--sel-*`): the layer positions it with `transform`, and its height is capped by `--card-max-h`, the stage's height, which the layer sets.
  - **E2E helpers** (`test/e2e/lib/workItemGraph.ts`):
    - `selectionCard(page)` becomes the current card, `[data-testid="work-item-graph-card"][data-current="true"]`;
    - new `graphCard(page, displayId)`, by `data-item`;
    - new `shiftClickNode(page, displayId)`;
    - new `stage(page)`, by testid `work-item-graph-stage`.

**The view:**
- `selection` becomes `const [cards, setCards] = useState<GraphCards>(NO_CARDS)`.
- **Each render:**
  - while it holds a `graph`, it derives `shown = syncCards(cards, layoutKey, drawn)`, with `drawn(id) = graph.nodes.has(id) && (showUnlinked || !graph.unlinked.has(id))`;
  - an effect commits it when `shown !== cards`, as today's selection is cleared;
  - with no graph it draws no cards and prunes nothing.
- **`selectedId`** for the canvas is `shown.current`.
- **Selecting:**
  - `select(node)` (a click, Find) is `setCards(s => selectCard(s, node.id, false))` plus `showItem`, as today. Task 5 replaces `false` with the preference.
  - A stage click and Escape call `clearCurrent`. Escape keeps today's guards (a text field, an open dialog or menu).
- **The canvas wiring:** `onFrame` calls `layerRef.current?.place(locate)`, and `onPinToggle` calls `layerRef.current?.shiftToggle(node)`.
- **The hover tooltip** is hidden for `shown.current` only, as it is for the selected node today.
- **The stage** gets `tabIndex={-1}`, `data-testid="work-item-graph-stage"` and no outline on focus.
- **Close all:** while any card is pinned, the toolbar shows a button `workitems.graph.card.closeAll` ("Close pinned ({{count}})"), which calls `closePinned`.
- **What goes:** the anchor `div`, `placeSelection`, `measureSelection`, `sizesRef` and every `querySelector('[role="group"]')` (ADEVT-693).

**The layer:**
- **Drawing:** one `GraphSelectionCard` per card in `shown.cards`, rendered in item-ID order, with `zIndex` from its place in `cards`. Then the ring (`data-testid="work-item-graph-ring"`, around `current`) and one SVG of tie lines (`data-testid="work-item-graph-ties"`, a `<line data-item>` per pinned card), all `pointer-events-none`.
- **Refs:** card roots are held in a `Map` by item ID, through ref callbacks.
- **Sizes:** one `ResizeObserver` watches the stage and every card. It caches their sizes, sets `--card-max-h`, writes each pinned card's `clampPosition` transform, and calls `place` with the last locator.
- **`place`:**
  - It writes the current unpinned card's `hangPosition` transform, or hides the card while `locate` gives null.
  - It writes the ring's transform and size (diameter `2 × (radius + 3)`).
  - For each pinned card it writes the line from `locate(id).point` to `nearestOnRect` of the card's drawn rectangle. It hides the line while the dot is not located or lies outside the stage.
  - It never touches a pinned card.
- **Pin:**
  - On the current unpinned card: `pinCard(id, its drawn top-left)`.
  - On a pinned card: `unpinCard`.
  - Pin is marked as a card control and does not activate the card.
- **Drag:**
  - On a pinned card's header, a primary-button `pointerdown` that isn't on a button sets pointer capture.
  - Moves write `clampPosition(start + delta)` straight to the card's transform.
  - `pointerup` calls `moveCard` when the press moved 4 px or more, and swallows the click that follows.
- **A press anywhere on a card** calls `raiseCard`.
- **A click on a pinned card that isn't current** calls `activateCard` and `onActivate`, unless the click came from Close or Pin, or ended a drag.
- **Focus (ADEVT-697):** the layer tracks the card that last held the focus. When a commit removes that card, it focuses `stageRef.current` with `{ preventScroll: true }`.

- [ ] **Step 1: Update the E2E helpers** as above. Update `graph-select.spec.ts`'s use of `work-item-graph-selection` (the laptop test) to `stage(page)`.
- [ ] **Step 2: Write the failing E2E tests** in `graph-cards.spec.ts`. Each test builds a small linked graph (the `itemIn` and `relate` helpers of `graph-select.spec.ts`; move them to `test/e2e/lib/workItemGraph.ts` if both specs need them):
  - `Pin keeps a card open when another dot is clicked, and it stays put while the camera pans`:
    - pin A's card, click B: `graphCard(A)` and `graphCard(B)` are both visible, and `selectedNode` is B;
    - record A's `boundingBox()`, pan with a wheel turn over empty canvas: the box is unchanged;
    - the tie line for A ends at A's `viewportPoint` (within 1 px).
  - `a pinned card drags by its header and stays inside the canvas`:
    - drag 200 px right: the card moved about 200 px;
    - drag far past the right edge: the card's right edge is ≤ the stage's.
  - `a pinned card is pushed back inside when the canvas shrinks`:
    - pin a card dragged to the stage's right edge, then `page.setViewportSize` 300 px narrower;
    - the card's box lies inside `stage(page)`'s box.
  - `Shift-click opens a pinned card without changing the selection, and closes it again; Shift-double-click opens nothing`:
    - select A, Shift-click B: `graphCard(B)` has `data-pinned="true"`, and `selectedNode` is A;
    - Shift-click B again: `graphCard(B)` is hidden;
    - a Shift double-click on B leaves the page's URL unchanged.
  - `Escape closes the unpinned card and leaves pinned ones; Close all closes them`:
    - with B pinned and A current, press Escape: A's card is hidden and B's is visible;
    - the button `Close pinned (1)` closes B's card.
  - `a click on a pinned card makes its item current and the dock follows; Close on another pinned card changes nothing`:
    - use `setUpAgentItem` so the Agents dock is on;
    - pin B, click A, then click B's title: `selectedNode` is B, A's card is hidden, and the dock's `dock-top-line` starts with B's ID;
    - Close on a third pinned card C leaves `selectedNode` B.
  - `Mark done on a pinned card that isn't current moves that card's item`: B's status testid reads the done status, and `selectedNode` is B.
  - `a refresh that drops a pinned item closes its card`: delete B through the API and refetch; `graphCard(B)` is hidden.
  - `closing a card with the focus inside returns the focus to the canvas (ADEVT-697)`:
    - focus the card's Close button and press Enter;
    - `document.activeElement` has `data-testid="work-item-graph-stage"`.
- [ ] **Step 3: Run** `graph-cards.spec.ts`. Expected: FAIL, since nothing pins yet.
- [ ] **Step 4: Implement** the canvas, the layer, the card's new props and the view as above. Add `workitems.graph.card.pin` ("Pin") and `workitems.graph.card.closeAll` ("Close pinned ({{count}})") to all nine locales.
- [ ] **Step 5: Run the web checks**, then `graph-cards.spec.ts`, `graph-select.spec.ts`, `graph-select-namespace.spec.ts`, `graph-agents.spec.ts`, `graph-view.spec.ts` and `admin/assistant.spec.ts`. Expected: all PASS. In particular, the existing test "a click shows the card beside the node, and it follows the camera" still passes.
- [ ] **Step 6: Commit** `[ADEVT-701] Graph: several cards, pinned ones floating and draggable with a tie line, Shift-click to pin, Close all, and focus back to the canvas`.

### Task 4: The card's data

**Files:**
- Modify: `web/src/utils/workItemGraphData.ts`, `web/src/utils/workItemGraph.ts`, and every test fixture that builds a `GraphItem` or a `GraphNode` (`grep -rln "GraphItem\|GraphNode" web/src/utils/*.test.ts`)
- Create: `web/src/utils/relativeTime.ts`, `web/src/utils/workItemGraphDetails.ts`
- Test: `web/src/utils/workItemGraph.test.ts`, `web/src/utils/relativeTime.test.ts`, `web/src/utils/workItemGraphDetails.test.ts`

**Interfaces:**
- Produces:
  ```ts
  // workItemGraphData.ts: GraphItem's Pick gains
  //   'description' | 'label_details' | 'milestone_id' | 'due_date' | 'created_at' | 'updated_at' | 'repositories'
  // workItemGraph.ts
  export interface GraphNodeDetail {
    description: string | null
    labels: ItemLabel[]
    milestoneId: string | null
    /** `YYYY-MM-DD`, as the API sends it. */
    dueDate: string | null
    createdAt: string
    updatedAt: string
    /** Empty when the row carries none. */
    repositories: WorkItemRepoSummary[]
  }
  // GraphNode gains: detail: GraphNodeDetail | null   (null on a stand-in)
  // relativeTime.ts
  export function relativeTime(iso: string, now: number, language: string): string
  export function localDate(date: string, language: string): string
  // workItemGraphDetails.ts
  export function latestComment(comments: readonly Comment[]): Comment | null
  ```
- **`relativeTime`:** `Intl.RelativeTimeFormat(language, { numeric: 'auto' })`.
  - The unit is chosen by the absolute difference: under 60 s, seconds; under 60 min, minutes; under 24 h, hours; under 30 days, days; under 365 days, months (30 days each); else years.
  - The value is `Math.round` of the difference in that unit, negative for the past.
  - An unparseable `iso` gives `''`.
- **`localDate`:** splits `YYYY-MM-DD`, builds `new Date(y, m - 1, d)` and formats it with `toLocaleDateString(language, { dateStyle: 'medium' })`. A malformed string gives `''`.
- **`latestComment`:** the comment with the latest `created_at` among those with no `anchor` and no `parent_comment_id`. On a tie, the later in the list wins. With none, `null`.

- [ ] **Step 1: Write the failing tests.**

```ts
// relativeTime.test.ts
const now = Date.parse('2026-12-11T10:00:00Z')
it('words a time in the past and the future, in the given language', () => {
  expect(relativeTime('2026-12-11T09:55:00Z', now, 'en')).toBe('5 minutes ago')
  expect(relativeTime('2026-12-11T09:59:40Z', now, 'en')).toBe('20 seconds ago')
  expect(relativeTime('2026-12-10T10:00:00Z', now, 'en')).toBe('yesterday')
  expect(relativeTime('2026-12-14T10:00:00Z', now, 'en')).toBe('in 3 days')
  expect(relativeTime('2026-12-11T09:55:00Z', now, 'de')).toBe('vor 5 Minuten')
  expect(relativeTime('nonsense', now, 'en')).toBe('')
})
it('shows a due date as its own calendar day', () => {
  expect(localDate('2026-12-11', 'en')).toBe('Dec 11, 2026')
  expect(localDate('2026-13', 'en')).toBe('')
})
// workItemGraphDetails.test.ts
it('the latest comment skips replies and inline comments', () => {
  const at = (id: string, created_at: string, extra: Partial<Comment> = {}) => ({ id, created_at, body: id, author_id: 'u', visibility: 'internal', edit_count: 0, updated_at: created_at, ...extra }) as Comment
  const plain = at('plain', '2026-12-10T00:00:00Z')
  expect(latestComment([plain, at('reply', '2026-12-11T00:00:00Z', { parent_comment_id: 'x' }), at('inline', '2026-12-11T01:00:00Z', { anchor: {} as CommentAnchor })])).toBe(plain)
  expect(latestComment([at('a', '2026-12-10T00:00:00Z'), at('b', '2026-12-10T00:00:00Z')])?.id).toBe('b')
  expect(latestComment([])).toBeNull()
})
```

In `workItemGraph.test.ts`:
- a loaded item's node carries `detail` with each copied field;
- `repositories` is `[]` when the row has none;
- every stand-in (an unloaded parent, an unloaded related item) has `detail: null`.
- [ ] **Step 2: Run** the three test files. Expected: FAIL.
- [ ] **Step 3: Implement.** Extend the fixtures of every other test that builds a `GraphItem` or `GraphNode` so typecheck passes. Don't change what any of them asserts.
- [ ] **Step 4: Run the web checks** with all `src/utils/workItemGraph*.test.ts`, `relativeTime.test.ts` and `workItemGraphDetails.test.ts`. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-701] Graph: the card's detail on each node, the latest comment, relative times and local due dates`.

### Task 5: Details on the card

**Files:**
- Create: `web/src/components/workitems/graph/GraphCardDetails.tsx`
- Modify: `web/src/api/workitems.ts` (`listComments`), `web/src/hooks/useWorkItems.ts` (`useComments`), `web/src/utils/needsYou.ts` (`entryReason`'s first parameter)
- Modify: `GraphSelectionCard.tsx`, `GraphCardLayer.tsx`, `WorkItemGraphView.tsx`, `web/src/i18n/*.json`
- Test: `test/e2e/tests/workitems/graph-cards.spec.ts`, `graph-select.spec.ts` (viewer test), `graph-select-namespace.spec.ts`, `graph-view.spec.ts`

**Interfaces:**
- Consumes:
  - `GraphNode.detail`, `relativeTime`, `localDate` and `latestComment` (Task 4);
  - `setCardDetails` and the `details` flag (Task 1);
  - `NodeAgent` and `isLive` (`web/src/utils/agentSession.ts`).
- Produces:
  - `listComments(projectKey, itemNumber, namespace?: string)` uses `nsPrefix(namespace)`. `useComments(projectKey, itemNumber, namespace?: string)` keys `namespacedKey(['projects', projectKey, 'items', itemNumber, 'comments'], namespace)`. Callers passing none are unchanged. The comment mutations are not touched.
  - `entryReason(row: Pick<NeedsYouSession, 'wait_reason'>, loom: Session | null)` is a type-only widening.
  - `GraphCardDetails({ node, agent, ns }: { node: GraphNode; agent?: NodeAgent; ns: string | undefined })`, rendered by the card below its actions row while its card's `details` is true. Never for a stand-in.
  - `GraphSelectionCardProps` gains `details: boolean` and `onDetailsToggle: () => void`. The Details button (`workitems.graph.card.details`, "Details", `aria-expanded`) sits at the actions row's end, and a stand-in has none.

**`GraphCardDetails`'s sections**, in this order. Each is its own component in the file, with the testid `work-item-graph-card-<name>`, and is left out when it has nothing to show:
1. **`agent-detail`**, only when `agent` and `isLive(agent.session)`:
   - Its data comes from `useAgentSession(node.projectKey, node.itemNumber, { enabled: loomEnabled, tabOpen: false, namespace: ns })`: `AgentButton`'s options, so one shared query.
   - It shows `workitems.graph.card.agentChanged` ("State changed {{time}}") from `loom.since`, the branch in monospace, and `entryReason(agent.session, view.loom)` clamped to two lines.
   - A loading placeholder while it loads; the error and a Retry on failure.
2. **`comment`:**
   - Data: `useComments(projectKey, itemNumber, ns)` and `latestComment`.
   - It shows the author's name as `CommentList` resolves it (`useMembers(projectKey, ns)`, else `common.unknown`), `relativeTime(created_at)`, and the body through `react-markdown` + `remark-gfm` + `getMarkdownComponents()`, clamped to four lines.
   - Placeholder and error with Retry, as above.
3. **`description`:**
   - `detail.description` as Markdown (same components), clamped to four lines with a fade.
   - Show more / Show less (`workitems.graph.card.showMore` / `showLess`) appears only when the clamped text overflows. Measure once, after the description renders and on each card resize, never per frame.
4. **`repositories`:** each `repositories[]` name, a link to its `url` (`target="_blank" rel="noopener noreferrer"`).
5. **`people`:**
   - the assignee's name from `useMembers`, or Unassigned (reuse an existing key if one says it), or `common.unknown`;
   - Updated and Created as relative times;
   - Due as `localDate`, when set.
6. **`labels`:**
   - a `LabelChip` per `detail.labels`;
   - the milestone's name, from `useMilestones(projectKey, ns)`, in a child component that mounts only when `milestoneId` is set.

The section headings are new keys under `workitems.graph.card.*`.

**The preference:**
- The view reads `usePreference<boolean>('graphCardDetails')` (default `false`). It passes it to `selectCard`, and to the layer as a new prop, `detailsDefault: boolean`, which `shiftToggle` passes to `toggleShiftCard` (Task 3 passed `false`).
- A card's Details toggle calls `setCardDetails` and `useSetPreference().mutate({ key: 'graphCardDetails', value })`.
- Details re-measures the card through the layer's `ResizeObserver`, which already watches it.

- [ ] **Step 1: Write the failing E2E tests.**
  - `graph-cards.spec.ts`, `Details shows the item's description, latest comment, people, labels and milestone, and the next card opens the same way`:
    - Setup through the API: a description with a Markdown heading and a 300-character unbroken URL; a plain comment, then a reply to an inline comment; an assignee (testUser); a label; a milestone.
    - Open Details on A:
      - `card-description` shows the heading's text;
      - `card-comment` shows the plain comment's text and testUser's display name;
      - `card-people` shows testUser's display name;
      - `card-labels` shows the label's name and the milestone's name;
      - the card's `scrollWidth` ≤ its `clientWidth`.
    - Select B: its card has Details open.
    - Reload: a new card has Details open.
  - Same spec, `a live agent's branch and last message show in Details; with loom off there is no section and no request`:
    - `startAgentAndWait`, then open Details: `card-agent-detail` contains `agent/` and `Claude asked a question`;
    - with loom off (as `graph-agents.spec.ts` turns it off), collect requests: none matches `/agent-session`, and there is no `card-agent-detail`.
  - Same spec, `an item that turns into a stand-in drops its actions and Details`: under the default open-items filter, Mark done on an item linked to an open one; the card shows no `Mark done` and no `Details` button.
  - `graph-select.spec.ts`, the viewer test: the viewer's card has a `Details` button, and Details shows the description.
  - `graph-select-namespace.spec.ts`: open Details on the other namespace's item. The spec's existing request check (every request under `/api/v1/<slug>/projects/<KEY>/`) covers the comments and milestones requests; assert that both were made.
  - `graph-view.spec.ts`, at 1280 × 720 on the Items page's Graph view: with Details open, the card's box lies inside the stage's box.
- [ ] **Step 2: Run** those specs. Expected: the new tests FAIL.
- [ ] **Step 3: Implement** as above, with the new keys in all nine locales.
- [ ] **Step 4: Run the web checks**, then every spec Task 3 ran plus `graph-view.spec.ts`. Expected: all PASS.
- [ ] **Step 5: Commit** `[ADEVT-701] Graph card: Details with the agent, latest comment, description, repositories, people and dates, labels and milestone`.

### Task 6: Docs and the full gates

**Files:**
- Modify: `docs/ARCHITECTURE.md` ("Work item graph"), `docs/claude/other-namespace-components.md` ("The Graph page's selection card")

- [ ] **Step 1: Update the docs.**
  - **ARCHITECTURE:** the selection paragraph describes:
    - the cards model and `GraphCardLayer`;
    - pinned cards, Shift-click and Close all;
    - the canvas's `onFrame` locator replacing `onSelectedMove`;
    - where Details' data comes from (graph rows, `useAgentSession`, `useComments` and `useMilestones` only while Details is open);
    - the `graphCardDetails` preference.
  - **The guide:** comments and milestones join the requests a card makes with the item's namespace; `useComments` now takes one.
  - Add anything else this build taught to `docs/claude/`, listed in `docs/claude/INDEX.md`.
- [ ] **Step 2: Run** `make test` (it runs the docs lint), then the full E2E suite. Expected: both PASS. A failure outside the graph specs is reported with its output, not fixed silently.
- [ ] **Step 3: Commit** `[ADEVT-701] Docs: the graph's card layer, pinned cards and the card's detail`.
