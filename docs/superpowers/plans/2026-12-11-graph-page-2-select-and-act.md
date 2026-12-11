# Graph page, piece 2: select and act — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A click on a graph node selects it; a card beside the node moves its status, marks it done, starts an agent and links to the item; the dock follows the selection; critical and high items carry a mark.

**Architecture:** Selection is state of `WorkItemGraphView`, passed to the canvas as a prop and drawn through a `selected` Sigma node state. The canvas reports the selected node's screen point through a callback on every camera update, and the view writes the card's `transform` from it without a render. Status moves run in one view-level hook (so a pending move, its warnings and its error outlive a change of selection), and the dock gains one way in, `showItem`, that never calls the chat lookup. No API change.

**Tech Stack:** React 19, TypeScript, TanStack Query, Sigma 4.0.6 with `@sigma/node-border`, i18next, Vitest (pure modules only), Playwright E2E.

**Spec:** `docs/superpowers/specs/2026-12-10-dedicated-graph-page-design.md`, section "Piece 2: select and act" (approved). Pieces 3 to 5 are out of scope: no agent mark on a dot, no cards by zoom, no merged state.

## Global Constraints

- Commit messages start with `[ADEVT-587]` and carry no `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage and commit by path, never `git add -A` or `git commit -a`.
- Every UI string is a key in `web/src/i18n/en.json` and in the eight other locale files (ar, de, es, fr, ja, ko, pt, zh), translated, with the same `{{var}}` placeholders.
- Vitest has no DOM: unit-test pure modules only, in `*.test.ts` beside the source, free of `@/api/client` (type-only imports of `@/api/*` are fine).
- No Sigma style value is a function. State goes through `whenState`; an inline conditional may nest (`then`/`else` take another conditional).
- A mutation whose result matters is read with `await mutateAsync(...)`.
- Never a `<Modal>` over a `<Modal>`; no native `title` tooltips; no `window.confirm`; no `eslint-disable`.
- Every request, query key and invalidation for an item of another namespace carries that namespace: `paneNamespace(node.namespaceSlug, activeNamespace?.slug)` (`web/src/utils/agentDock.ts`) gives `undefined` for the active one, and keys widen with `namespacedKey` only when it is defined.
- A component that observes a query stays mounted while the query is in error. The lazy canvas stays inside its `ChunkErrorBoundary`.
- The card's moves come from `useProjectWorkflow(projectKey, node.type, ns)`: the item type's workflow, never the project default.
- With the loom integration off, and for a user with neither half of the dock, selection and the card still work.
- Run Node through the pinned toolchain and loom's queue. On this machine:
  - web checks: `loom job run --mem 3 -d "web checks" -- nix develop -c sh -c 'cd web && npm ci --no-audit --no-fund && npx vitest run <files> && npm run lint && npm run typecheck'`
  - one E2E spec: the procedure in `docs/claude/e2e-one-spec-docker.md`, under a compose project name of your own, through `loom job run --mem 4`.
  - the full suite: `loom job run --lock weaver-e2e --mem 4 -d "E2E" -- nix develop -c make test-e2e` (about 6 minutes). Never run `npm ci` while an E2E build is copying `web/`.
  - Run loom jobs in the foreground and wait for the result.

## Calls made in this plan (the spec left them to the builder)

- **How the selected node is drawn:** an indigo HTML ring around the node, moved with the card, plus the `selected` state, which forces the label on and lifts the node to the top layer. No new border band: a band changes every node's size and needs the shader checked by eye.
- **Hover while something is selected:** the highlight follows the hovered node and returns to the selected one when the hover ends. The selected node itself never fades.
- **Priority glyphs:** `‼` (U+203C) for critical, `!` for high, then a space, before the display ID.
- **Dock:** a new `showItem(item)` on the dock context. It keeps the view the dock shows now. On the Assistant view an item with no open chat shows as a draft, with no request: the existing lookup (`POST /assistant/conversations/items/open`) reopens a closed chat, which the spec forbids. An item whose chat was closed therefore shows an empty draft, and the first send brings the chat back with its history.
- **Below `lg`** a selection changes what the dock shows but does not open a closed dock: there the dock covers the page, and would hide the graph on every tap.
- **Status moves run in a view-level hook** that calls `updateWorkItem` with the item's namespace, not in `useUpdateWorkItem` (which is bound to one project and unmounts with the card). The two share one invalidation helper.
- **A finished move also invalidates `['global', 'items']`**, which the All-level graph's key sits under; the update's `['projects', key, 'items']` prefix covers only the project-level graph.
- **The card reuses `AgentButton`**, so an item with a live session shows its status badge there (a click opens the dock on the Agent view), and Start agent opens the dock on the Agent view once the session starts, as on the item page.
- **Escape** closes the innermost thing first: an open status menu or dialog, then the selection.

## Review Focus

- **A move still pending when the selection changes.** Select A, move it, select B before the request returns: A's warnings and failure still show above the canvas, B's card is usable, and A's card (selected again) shows the move as pending. (Task 5 E2E, with the PATCH held by a route.)
- **A double-click must not zoom or leave a half-state.** The two clicks select the node, then the item page opens; Sigma's default double-click zoom does not run. (Task 4 E2E.)
- **A selected item that disappears.** A refresh that drops the item, a filter change, and turning "Show unlinked" off while an unlinked item is selected all clear the selection and the card. (Task 4 E2E for the refresh and the toggle.)
- **An item of a type whose workflow differs from the project default.** The card offers that type's moves, and a move the default workflow lacks succeeds. (Task 5 E2E, with `setProjectTypeWorkflow`.)
- **Selecting on the Assistant view with a closed chat.** The chat stays closed: no `…/items/open` and no `…/conversations/items` request leaves the page while clicking through items. (Task 5 E2E counts requests; Task 2 unit tests pin the state.)

---

### Task 1: The model — priority, assignee, and the card's move rules

**Files:**
- Modify: `web/src/utils/workItemGraphData.ts` (`GraphItem`)
- Modify: `web/src/utils/workItemGraph.ts`, `web/src/utils/workItemGraph.test.ts`
- Modify: `web/src/utils/workItemGraphPaint.ts`, `web/src/utils/workItemGraphPaint.test.ts`
- Create: `web/src/utils/workItemGraphActions.ts`, `web/src/utils/workItemGraphActions.test.ts`

**Interfaces:**
- Produces:
  - `GraphItem` also picks `'priority' | 'assignee_id'` from `WorkItem`.
  - `GraphNode` gains `priority: string | null` and `assigneeId: string | null`; both `null` on a stand-in (related item or parent summary).
  - `priorityMark(priority: string | null): string` in `workItemGraphPaint.ts`: `'‼'` for `critical`, `'!'` for `high`, `''` otherwise.
  - `nodePaint(...).label` is `` `${mark} ${displayId}` `` when the mark is non-empty, else `displayId`.
  - In `workItemGraphActions.ts`:
    ```ts
    export interface CardMove { status: string; category: string; /** A done target while sub-items are unfinished. */ blockedBySubItems: boolean }
    export function cardMoves(
      node: Pick<GraphNode, 'status' | 'subItems'>,
      statuses: { name: string; category: string }[],
      transitions: Record<string, { to_status: string }[]> | undefined,
    ): CardMove[]
    /** The one move to a done-category status, or null when there is none or more than one. */
    export function markDoneMove(moves: CardMove[]): CardMove | null
    /** The start-blocked confirm applies: a blocked item entering in_progress from another category. */
    export function moveNeedsStartConfirm(node: Pick<GraphNode, 'blocked' | 'category'>, to: CardMove): boolean
    ```
    `cardMoves` returns the transitions from `node.status` in workflow order, without the node's own status and without repeats; `category` is `''` for a status the list doesn't hold; `[]` when `transitions` is undefined. `blockedBySubItems` is true only for category `done` while `subItems.total > subItems.completed`.

- [ ] **Step 1: Write the failing tests**

`workItemGraphActions.test.ts`:

```ts
const statuses = [
  { name: 'open', category: 'todo' }, { name: 'in_progress', category: 'in_progress' },
  { name: 'done', category: 'done' }, { name: 'released', category: 'done' }, { name: 'cancelled', category: 'cancelled' },
]
const node = (over = {}) => ({ status: 'in_progress', subItems: { total: 0, completed: 0 }, ...over })

it('offers the transitions from the node status, in order, without repeats or itself', () => {
  const t = { in_progress: [{ to_status: 'done' }, { to_status: 'open' }, { to_status: 'done' }, { to_status: 'in_progress' }] }
  expect(cardMoves(node(), statuses, t).map((m) => m.status)).toEqual(['done', 'open'])
})
it('offers nothing before the workflow loads, or from a status with no transitions', () => {
  expect(cardMoves(node(), statuses, undefined)).toEqual([])
  expect(cardMoves(node({ status: 'done' }), statuses, { in_progress: [{ to_status: 'done' }] })).toEqual([])
})
it('marks done targets while sub-items are unfinished, and only those', () => {
  const t = { in_progress: [{ to_status: 'done' }, { to_status: 'cancelled' }] }
  const moves = cardMoves(node({ subItems: { total: 3, completed: 2 } }), statuses, t)
  expect(moves.map((m) => m.blockedBySubItems)).toEqual([true, false])
  expect(cardMoves(node({ subItems: null }), statuses, t)[0].blockedBySubItems).toBe(false)
})
it('gives an unknown status an empty category', () => {
  expect(cardMoves(node(), statuses, { in_progress: [{ to_status: 'gone' }] })[0].category).toBe('')
})
it('has a Mark done move only with exactly one done target', () => {
  const one = cardMoves(node(), statuses, { in_progress: [{ to_status: 'open' }, { to_status: 'done' }] })
  expect(markDoneMove(one)?.status).toBe('done')
  const two = cardMoves(node(), statuses, { in_progress: [{ to_status: 'done' }, { to_status: 'released' }] })
  expect(markDoneMove(two)).toBeNull()
  expect(markDoneMove(cardMoves(node(), statuses, { in_progress: [{ to_status: 'cancelled' }] }))).toBeNull()
})
it('asks before a blocked item starts, and not otherwise', () => {
  const start = { status: 'in_progress', category: 'in_progress', blockedBySubItems: false }
  expect(moveNeedsStartConfirm({ blocked: true, category: 'todo' }, start)).toBe(true)
  expect(moveNeedsStartConfirm({ blocked: false, category: 'todo' }, start)).toBe(false)
  expect(moveNeedsStartConfirm({ blocked: true, category: 'in_progress' }, start)).toBe(false)
  expect(moveNeedsStartConfirm({ blocked: true, category: 'todo' }, { ...start, status: 'done', category: 'done' })).toBe(false)
})
```

In `workItemGraph.test.ts`: an item with `priority: 'high'`, `assignee_id: 'u1'` builds a node with `priority: 'high'`, `assigneeId: 'u1'`; an item without `assignee_id` gives `assigneeId: null`; a related-item stand-in and a parent stand-in give `priority: null`, `assigneeId: null`.

In `workItemGraphPaint.test.ts`: `priorityMark` for `critical`, `high`, `medium`, `low`, `null` and `'other'` is `'‼'`, `'!'`, `''`, `''`, `''`, `''`; `nodePaint` labels a critical `ADEVT-1` as `'‼ ADEVT-1'`, a high one `'! ADEVT-1'`, a medium one `'ADEVT-1'`.

- [ ] **Step 2: Run them and see them fail**

Run the web checks command with `src/utils/workItemGraphActions.test.ts src/utils/workItemGraph.test.ts src/utils/workItemGraphPaint.test.ts`. Expected: FAIL (missing module, missing fields).

- [ ] **Step 3: Implement** the fields and the three functions as the Interfaces block states. Existing test fixtures that build a `GraphItem` or `GraphNode` gain the new fields.

- [ ] **Step 4: Run the web checks** (the same three files, lint, typecheck). Expected: PASS.

- [ ] **Step 5: Commit** the six files: `[ADEVT-587] Graph model: priority, assignee and the selection card's move rules`.

---

### Task 2: The dock shows an item on its kept view, with no chat lookup

**Files:**
- Modify: `web/src/utils/assistantTabs.ts`, `web/src/utils/assistantTabs.test.ts`
- Modify: `web/src/contexts/dockContext.ts`, `web/src/contexts/DockContext.tsx`, `web/src/hooks/useDock.ts` (the no-provider default)

**Interfaces:**
- Produces:
  - `onSelect(s: TabState, item: AssistantItemRef, chatId: string | null, view: DockView): TabState` in `assistantTabs.ts`. Never asks for a lookup.
    - `chatId` not null: shows that chat (`activeId: chatId`, no draft, want or bare).
    - else on `'assistant'`: a draft of `item` with `draftFrom: 'pick'`, `beforeDraft: null`, no want or bare; `activeId` is kept, except that a visit's draft (`draftFrom: 'route'`) hands back `beforeDraft` first, as `wanting` does.
    - else (`'agent'`): the item bare.
    - `override` is `s.override` in every case, so the view shown does not flip.
    - The same item already shown as a draft on `'assistant'` returns a state equal to `s` apart from `draftFrom: 'pick'`, `beforeDraft: null`.
  - `DockContextValue.showItem: (item: DockItem) => void`, documented: "A selection naming an item (the graph): the dock shows it on the view it shows now and opens from `lg` up; never asks for, creates or reopens the item's chat."
    - No-op when the user has neither half.
    - `view` is `displayRef.current.view`; the state is `onSelect(stateRef.current, ref, chatIdFor(ref), view)`.
    - Opens a closed dock (`setOpen(true)`) only when `window.matchMedia('(min-width: 1024px)').matches`; never calls `setOpen` when already open; never calls `chooseView`.

- [ ] **Step 1: Write the failing tests** in `assistantTabs.test.ts`, with `A` and `B` two item refs:

```ts
describe('onSelect', () => {
  it('shows an open chat on either view', () => {
    for (const view of ['assistant', 'agent'] as const) {
      expect(onSelect(initialTabState, A, 'c1', view)).toEqual({ ...initialTabState, activeId: 'c1' })
    }
  })
  it('makes a pick draft on the assistant view, keeping the active chat underneath', () => {
    expect(onSelect({ ...initialTabState, activeId: 'c9' }, A, null, 'assistant'))
      .toEqual({ ...initialTabState, activeId: 'c9', draft: A, draftFrom: 'pick' })
  })
  it('replaces a draft, a pending lookup and a bare item of another item', () => {
    const want = { ...initialTabState, want: B, wantFrom: 'pick' as const }
    expect(onSelect(want, A, null, 'assistant')).toEqual({ ...initialTabState, draft: A, draftFrom: 'pick' })
    const visit = { ...initialTabState, activeId: null, draft: B, draftFrom: 'route' as const, beforeDraft: 'c2' }
    expect(onSelect(visit, A, null, 'assistant')).toEqual({ ...initialTabState, activeId: 'c2', draft: A, draftFrom: 'pick' })
  })
  it('shows the item bare on the agent view', () => {
    expect(onSelect({ ...initialTabState, activeId: 'c9' }, A, null, 'agent')).toEqual({ ...initialTabState, bare: A })
  })
  it('keeps the override', () => {
    expect(onSelect({ ...initialTabState, override: 'assistant' }, A, null, 'assistant').override).toBe('assistant')
    expect(onSelect({ ...initialTabState, override: 'agent' }, A, 'c1', 'agent').override).toBe('agent')
  })
  it('never leaves a want behind', () => {
    for (const view of ['assistant', 'agent'] as const) expect(onSelect(initialTabState, A, null, view).want).toBeNull()
  })
})
```

- [ ] **Step 2: Run** the web checks with `src/utils/assistantTabs.test.ts`. Expected: FAIL, `onSelect` is not exported.
- [ ] **Step 3: Implement `onSelect`**, then `showItem` in the provider (beside `showAgent`, in the context value and its dependency list) and in `useDock.ts`'s default as `() => {}`.
- [ ] **Step 4: Run** the web checks (that file, lint, typecheck). Expected: PASS.
- [ ] **Step 5: Commit**: `[ADEVT-587] Dock: showItem shows an item on the kept view without asking for its chat`.

---

### Task 3: Namespace plumbing and the move hook

No unit test: every file here imports the API client. Task 5's E2E exercises all of it; this task's gate is lint and typecheck.

**Files:**
- Modify: `web/src/api/workitems.ts` (`listBlockers`)
- Modify: `web/src/components/workitems/StartBlockedConfirm.tsx`
- Modify: `web/src/components/agent/AgentButton.tsx`
- Modify: `web/src/hooks/useWorkItems.ts`
- Create: `web/src/hooks/useGraphItemMove.ts`

**Interfaces:**
- Consumes: `CardMove`, `moveNeedsStartConfirm` (Task 1); `GraphNode`.
- Produces:
  - `listBlockers(projectKey, itemNumber, namespace?: string)`: the URL uses `nsPrefix(namespace)`.
  - `useStartBlockedConfirm`'s `ConfirmOptions` gains `namespace?: string`; the blockers query passes it and its key is `namespacedKey(['work-item-blockers', projectKey, itemNumber], namespace)`.
  - `AgentButton` gains optional `namespace?: string`, passed to `useAgentSession`'s `opts.namespace` and to `StartAgentModal`. Callers that omit it behave as today.
  - `invalidateWorkItemQueries(qc: QueryClient, projectKey: string, itemNumber: number, namespace?: string, opts?: { itemOnly?: boolean }): void` exported from `useWorkItems.ts`: invalidates `namespacedKey(['projects', projectKey, 'items', itemNumber], namespace)`, and unless `itemOnly`, `namespacedKey(['projects', projectKey, 'items'], namespace)` and `['global', 'items']`. `useUpdateWorkItem` calls it (success: all; error: `itemOnly`), so its behaviour gains only the `['global', 'items']` invalidation.
  - `useGraphItemMove()` in `useGraphItemMove.ts`:
    ```ts
    export interface GraphItemMove {
      /** The status a node is moving to, by node id. */
      pending: ReadonlyMap<string, string>
      /** Transition-action warnings of finished moves, formatted; cleared when a move starts with none in flight. */
      warnings: string[]
      dismissWarnings: () => void
      /** The last failed move's error, until dismissed or the next move starts. */
      error: unknown
      dismissError: () => void
      /** Asks the start-blocked confirm when it applies, then saves. Resolves when the move settles or is cancelled; never rejects. */
      move: (node: GraphNode, to: CardMove) => Promise<void>
      /** The start-blocked dialog; render once. */
      dialog: JSX.Element | null
    }
    ```
    - `move` ignores a node that already has a pending move.
    - `ns = paneNamespace(node.namespaceSlug, activeNamespace?.slug)`; the confirm, `updateWorkItem(node.projectKey, node.itemNumber, { status: to.status }, ns)` and `invalidateWorkItemQueries(..., ns)` all take it. A failure invalidates with `itemOnly`.
    - One `useMutation` whose variables carry the node and target, read with `await mutateAsync(...)`.
    - Warnings: `transitionActionWarnings(data.warnings).map((w) => formatTransitionWarning(w, t, node.displayId))`, appended; the in-flight counter rule is `moveItem`'s in `web/src/components/workitems/BoardView.tsx`.

- [ ] **Step 1: Implement** the five changes above.
- [ ] **Step 2: Run** the web checks (no test files: `npx vitest run src/utils/dependencies.test.ts` as a smoke run, then lint and typecheck). Expected: PASS.
- [ ] **Step 3: Commit**: `[ADEVT-587] Namespace on the blocker list, the start confirm and AgentButton; a move hook for the graph`.

---

### Task 4: Selection in the canvas and the view

**Files:**
- Modify: `web/src/components/workitems/graph/WorkItemGraphCanvas.tsx`
- Modify: `web/src/components/workitems/graph/WorkItemGraphView.tsx`
- Modify: `test/e2e/lib/workItemGraph.ts`, `test/e2e/tests/workitems/graph-view.spec.ts`

**Interfaces:**
- Produces, on `WorkItemGraphCanvasProps`:
  - `selectedId: string | null` — the selected node; the view owns it.
  - `onSelect: (node: GraphNode | null) => void` — a left click on a node (no Ctrl/Cmd), or `null` for a click on the empty canvas.
  - `onSelectedMove: (at: { point: Point; radius: number } | null) => void` — where the selected node is, in pixels from the canvas's top-left, with its full radius (the `size` attribute). Called synchronously, never through React state: after the selection changes, on every camera `updated` event, after a resize, a merge and a visibility change. `null` when nothing is selected or the node is hidden or gone.
  - `onOpen` keeps its signature and now fires for a double-click (same tab), Ctrl/Cmd-click and middle-click (new tab) only.
- Produces, on the test handle (`WorkItemGraphTestHandle` and `GraphHandle` in `test/e2e/lib/workItemGraph.ts`):
  - `selectedNode(): string | null` — the selected node's display ID.
  - `node(displayId)` gains `label: string` (the label attribute) and `labelForced: boolean` (the node has the `selected` state).
  - E2E helpers `selectedNode(page)`, `clickNode(page, displayId)`, `doubleClickNode(page, displayId)`.

**Canvas behaviour:**
- `customNodeState` gains `selected: false`. Styles: `labelVisibility: { whenState: 'selected', then: 'visible', else: { whenState: 'faded', then: 'hidden', else: 'auto' } }`; `depth` and `labelDepth` use `whenState: ['highlighted', 'selected']`.
- `FocusTracker.pinned` goes; it gains `selected: string | null`. The focus is `hovered ?? selected`. The selected node is always in the lit set (never `faded`), whatever is hovered. `leaveNode` clears only `hovered`; `clickStage` calls `onSelect(null)`.
- An effect on `selectedId` (and `laidOut`) sets the `selected` state on the old and new node only, updates the tracker, runs `syncFocus`, and reports `onSelectedMove`. After a merge the state is applied again (a node added by the merge may be the selected one).
- `clickNode`: button 0 without Ctrl/Cmd calls `onSelect(node)`; with Ctrl/Cmd calls `onOpen(node, true)`.
- `doubleClickNode`: calls `event.preventSigmaDefault()` (no zoom) and `onOpen(node, false)`.
- A focus request no longer pins: it only moves the camera. The view selects.

**View behaviour:**
- State `selection: { layoutKey: string; id: string } | null`; the selected node is `graph.nodes.get(id)` when the layout key matches, so a new load or a refresh that drops the item shows none. An effect clears the state when the node is gone, or is unlinked while "Show unlinked" is off.
- Find's `onChoose` selects the node as well as requesting the camera move.
- Escape (a `keydown` listener on `document`, while something is selected) clears the selection, unless the event was already handled (`defaultPrevented`) or a dialog or menu is open (`document.querySelector('[role="dialog"], [role="menu"]')`).
- The hover tooltip is not rendered for the selected node.
- For this task the view only stores the point from `onSelectedMove` in a ref; Task 5 draws from it.

- [ ] **Step 1: Change the E2E helpers and tests first.** In `graph-view.spec.ts`:
  - `hovering shows the tooltip, and clicking opens the item` becomes `hovering shows the tooltip, a click selects, and a double-click opens the item`: after the middle-click part, a plain click leaves the URL on `view=graph`, `selectedNode(page)` is the blocked item's display ID, `nodeState(...).labelForced` is true, `highlightedNodes` holds both ends, and the tooltip is hidden while the pointer is still on the node. Moving the pointer to empty canvas keeps `highlightedNodes` unchanged. `Escape` gives `selectedNode` null and `highlightedNodes` `[]`. A click on empty canvas after selecting again also clears. A double-click navigates to the item page.
  - `Find moves to a match and shows a hidden unlinked item`: also expects `selectedNode` to be the found item, and, after unticking "Show unlinked", null.
  - `a refresh merges changes without a new layout`: select an item, delete it through the API (`api.deleteWorkItem`), refresh; `selectedNode` turns null and `layoutCount` stays 1.
- [ ] **Step 2: Implement** the canvas and view changes.
- [ ] **Step 3: Run** the web checks (lint, typecheck, `npx vitest run src/utils/workItemGraph.test.ts`). Expected: PASS.
- [ ] **Step 4: Run `tests/workitems/graph-view.spec.ts`, `graph-page.spec.ts`** in a per-spec Docker stack (`docs/claude/e2e-one-spec-docker.md`). Expected: PASS. A test in either spec that relied on a click opening an item, or on the Find highlight ending with a hover, is updated to the behaviour above.
- [ ] **Step 5: Commit**: `[ADEVT-587] Graph: a click selects a node, a double-click opens it`.

---

### Task 5: The selection card, its actions, the dock and the priority marks

**Files:**
- Create: `web/src/components/workitems/graph/GraphSelectionCard.tsx`
- Modify: `web/src/components/workitems/graph/WorkItemGraphView.tsx`
- Modify: `web/src/pages/ProjectGraphPage.tsx`, `web/src/pages/GlobalGraphPage.tsx`, `web/src/pages/WorkItemListPage.tsx`, `web/src/pages/GlobalItemsPage.tsx`
- Modify: `web/src/i18n/en.json` and the eight other locale files
- Create: `test/e2e/tests/workitems/graph-select.spec.ts`

**Interfaces:**
- Consumes: `cardMoves`, `markDoneMove`, `CardMove` (Task 1); `showItem` (Task 2); `useGraphItemMove`, `AgentButton`'s `namespace` (Task 3); `onSelectedMove` (Task 4).
- Produces:
  - `WorkItemGraphViewProps.hrefFor: (node: GraphNode) => string`. Each of the four pages moves the href it builds inside `onOpen` into a function, passes it as `hrefFor`, and has `onOpen` use it.
  - `GraphSelectionCard({ node, graph, href, move, onClose })` where `move: GraphItemMove`.

**The card:**
- **Anchor.** The view renders, inside the stage `div`, one absolutely positioned wrapper at `left: 0; top: 0` holding the ring and the card. `onSelectedMove` writes the wrapper's `transform: translate(x, y)` and its `display` (`none` for `null`) straight to the element. It also sets `data-left` / `data-above` from the point against the stage's middle, as the tooltip's side is chosen; the card's own offset reads those attributes in CSS classes (it hangs toward the middle, `radius + 10` px from the node's centre). No React state changes per frame.
- **Ring.** A circle of diameter `2 * (radius + 3)` centred on the point, `2px` indigo-500 border, `pointer-events-none`.
- **Card.** `role="group"`, `aria-label` `workitems.graph.card.label`, `data-testid="work-item-graph-card"`, `z-10`, width `w-72`, the app's panel colours (white / gray-800, border, shadow). Pointer and wheel events on it do not reach the canvas (`stopPropagation` on `mousedown`, `wheel`, `dblclick`, `touchstart`).
- **Identity:** display ID (mono), a close button (`common.close`, calls `onClose`), title (wrapping, at most three lines), status (translated as the tooltip does), `PriorityBadge` when `priority` is set, the Blocked chip as in the tooltip, and the `progressLine` rollup when the node has sub-items.
- **Stand-in:** identity (what it holds: no priority, no rollup) and Open item only. The actions component is not mounted, so no workflow, member or session request is made for it.
- **Actions** (a child component mounted only for a non-stand-in; `ns = paneNamespace(node.namespaceSlug, activeNamespace?.slug)`):
  - `canEdit = agentRoleCanManage(myRole, globalAdmin)` from `useMembers(node.projectKey, ns)`, as `AgentSessionPane` computes `canManage`. Not `canEdit`, or members not loaded and not a global admin: no status menu, no Mark done, no agent control.
  - `moves = cardMoves(node, statuses, transitionsMap)` from `useProjectWorkflow(node.projectKey, node.type ?? undefined, ns)`.
  - **Mark done** (`workitems.graph.card.markDone`), a primary button, when `markDoneMove(moves)` is not null. Disabled with the `subItems.incompleteHint` text shown as a styled tooltip when `blockedBySubItems`.
  - **Status menu:** a button labelled `workitems.graph.card.moveTo` opening a `role="menu"` list of `role="menuitem"` buttons, one per move, labelled with the translated status (`workitems.statuses.<name>`, default the workflow's `display_name`). A `blockedBySubItems` item is disabled with the same hint. Hidden when `moves` is empty. Arrow keys move, Escape closes it (and stops there), a click outside closes it.
  - A click on either calls `void move.move(node, target)`.
  - **Pending:** while `move.pending.has(node.id)`, the status line reads `workitems.graph.card.moving` with the target status and a small `Spinner`, and Mark done and the menu button are disabled.
  - **Agent:** `<AgentButton projectKey itemNumber displayId namespace={ns} canStart={canEdit} isAssignee={node.assigneeId === user?.id} onOpen={() => showAgent({ namespace: node.namespaceSlug, projectKey, itemNumber })} />`. It renders nothing with loom off.
- **Open item:** `<Link to={href}>` labelled `workitems.graph.card.open`, always shown.

**The view:**
- Calls `useGraphItemMove()` once. Above the toolbar it renders `move.dialog`, the red dismissible alert for `move.error` (`getLocalizedError(move.error, t, 'workitems.detail.updateError')`, the Board's markup) and `<TransitionWarningsBanner messages={move.warnings} onDismiss={move.dismissWarnings} />`.
- **Dock:** the select handler (a node click and Find, not an effect, so a refresh never re-fires it) calls `showItem({ namespace: node.namespaceSlug, projectKey: node.projectKey, itemNumber: node.itemNumber })` for every selected node, stand-ins included. Clearing the selection calls nothing.
- **Tooltip:** shows `PriorityBadge`'s label text for a node with a priority (plain text in the tooltip's own style, since the tooltip takes no pointer).
- **Legend:** gains two entries, the glyph as the swatch: `‼` `workitems.priorities.critical`, `!` `workitems.priorities.high`.

**Strings** (new, under `workitems.graph.card`): `label` "Selected item", `markDone` "Mark done", `moveTo` "Move to", `moving` "Moving to {{status}}…", `open` "Open item".

- [ ] **Step 1: Write `graph-select.spec.ts`** (chromium project; helpers from `test/e2e/lib/workItemGraph.ts`, `lib/loom.ts`, `lib/assistant.ts`; the card is `page.getByTestId('work-item-graph-card')`):
  1. **`a click shows the card beside the node, and it follows the camera`** — on `/d/projects/<KEY>/graph` with `createBlockedPair`: click the blocked item; the card shows its display ID, title, status, the Blocked chip and "Open item" linking to the item page. Its box is inside the canvas's box and within 400 px of `nodePagePoint`. Drag the empty canvas by 80 px: the card's box moves by about 80 px (±10) and `layoutCount` stays 1. The legend shows the two priority entries; a critical item's `nodeState(...).label` starts with `‼ `.
  2. **`Mark done moves the item and restyles the node without a new layout`** — an in-progress item whose workflow has one done target: record `nodeState.fill`, click Mark done, the card reads "Moving to" while a `page.route` holds the PATCH, then after release the API reports the done status, `fill` differs, `layoutCount` is 1 and the card's status reads the new status.
  3. **`a move still pending follows a change of selection`** — hold item A's PATCH, select B: B's card has enabled controls; fulfil the PATCH with a 422: the red alert shows above the canvas while B stays selected.
  4. **`the status menu offers the item type's moves, with the Board's guards`** — map the type to a custom workflow with `setProjectTypeWorkflow` (leave the project default alone): the menu lists that workflow's targets, and choosing one the default workflow lacks succeeds. A parent with an unfinished sub-item has its done target disabled. A blocked item moved to in progress shows the start-blocked dialog; Cancel leaves the status, Continue moves it.
  5. **`a failing transition action shows the banner and the move stands`** — the set-up of `a failing action shows the banner and the move stands` in `transition-actions-trigger.spec.ts`, moved from the card; the amber alert (`hasText: 'Moved from'`) shows above the canvas.
  6. **`Start agent starts a session from the card`** — `setUpAgentItem`, select the item, Start agent, confirm in the modal; `stubSessions` gains the session, the dock opens on the Agent view showing the item, and the card shows the status badge in place of the button. A user who is not the assignee sees "assign" text, no button.
  7. **`the dock follows the selection, keeps its view, and creates no chat`** — as a `createAssistantAdmin` user after `resetDock`, with the item's chat created and then closed through the API for one of three items: count requests to `/assistant/conversations/items` (any suffix). With the dock closed, select item 1: the dock opens on the Assistant view showing item 1 as a draft. Select items 2 and 3: the dock's top line follows. Switch the dock to Agent, select item 1: still the Agent view. Escape: the dock still shows item 1. Zero counted requests; the user's chat list (API) holds no new chat and the closed one is still closed.
  8. **`a viewer sees no actions`** — a second user added as `viewer` (the pattern in `agent-session.spec.ts`, `a viewer sees no Start button`): the card shows identity and Open item; no "Mark done", no "Move to", no Start agent.
- [ ] **Step 2: Implement** the card, the view changes, the four pages' `hrefFor`, and the strings in all nine locale files.
- [ ] **Step 3: Run** the web checks with `src/i18n/i18n.test.ts`, lint and typecheck. Expected: PASS.
- [ ] **Step 4: Run** `graph-select.spec.ts`, `graph-view.spec.ts` and `graph-page.spec.ts` in the per-spec Docker stack. Expected: PASS.
- [ ] **Step 5: Look at it.** In the per-spec stack (or the dev stack of `docs/claude/worktree-dev-stack.md`), screenshot a selected node with the card at light and dark theme and at a node near each canvas edge; check the ring sits on the node and the card stays inside the canvas. The test handle reads no pixels.
- [ ] **Step 6: Commit**: `[ADEVT-587] Graph: the selection card with status moves, Mark done, Start agent and the dock following the selection`.

---

### Task 6: Another namespace's item at `/d/graph`, and the docs

**Files:**
- Create: `test/e2e/tests/workitems/graph-select-namespace.spec.ts` (the `namespace` project matches on the file name)
- Modify: `docs/ARCHITECTURE.md`, `web/CLAUDE.md`
- Modify: `docs/claude/other-namespace-components.md`

- [ ] **Step 1: Write the spec**, on the pattern of `agents-dock-namespace.spec.ts` (enable namespaces, a new namespace and project, clean up in `finally`): two linked items in the other namespace; at `/d/graph` select one. Assert, with `page.waitForRequest`:
  - the workflow and members requests for the card go to `/api/v1/<slug>/projects/<KEY>/…`;
  - Mark done sends `PATCH /api/v1/<slug>/projects/<KEY>/items/<n>`, the API then reports the item done in that namespace, and the node's `fill` changes with `layoutCount` still 1 (the global graph query was invalidated);
  - a blocked item moved to in progress asks the blocker list at `/api/v1/<slug>/…/blockers`.
- [ ] **Step 2: Run it** in the per-spec stack with `--project=namespace --no-deps`. Expected: PASS. A failure here is a missing namespace in Task 3 or Task 5: fix it there.
- [ ] **Step 3: Docs.**
  - `docs/ARCHITECTURE.md`: the Graph view's selection, the card, `useGraphItemMove`, and the dock's `showItem`.
  - `web/CLAUDE.md`: the other-namespace rule's **Enforced** clause names `graph-select-namespace.spec.ts` for the graph card; the `mutateAsync` rule's models gain `useGraphItemMove`. Check the file's budget first (`cd tools && go run ./claudemd -root .. -v`, through `nix develop -c`).
  - `docs/claude/other-namespace-components.md`: a short section on the card, and the trap this piece found: `POST /assistant/conversations/items/open` reopens a closed chat, so a way in that must not change chats uses `showItem`, never `pickRow`.
- [ ] **Step 4: Run** `loom job run --mem 4 -d "make test" -- nix develop -c env GOFLAGS=-p=2 make test`, then the full E2E suite. Expected: both PASS.
- [ ] **Step 5: Commit**: `[ADEVT-587] E2E: a move from /d/graph goes to the item's namespace; docs`.
