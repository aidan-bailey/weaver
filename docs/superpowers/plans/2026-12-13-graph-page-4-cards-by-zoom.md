# Graph page, piece 4: cards when zoomed in — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Once the owner zooms in past the fitted view onto a few spread-out nodes, every node in view becomes a small HTML card centred on it. The selected card carries the full card's actions in place, and zooming out returns to dots.

**Architecture:** A pure rule (`web/src/utils/workItemGraphZoom.ts`) decides from the zoom against the last fit and the screen points of the nodes in view whether cards show. Each condition has an entering and a leaving threshold. The canvas runs the rule on every frame it already reports, turns Sigma's labels off while cards show, and tells the view the set of carded node IDs only when it changes. `GraphCardLayer` draws a `GraphZoomCard` per carded node by transform writes in its existing `place(locate)`. It draws the current item's unpinned `GraphSelectionCard` in place of its small card. It hands wheel turns and presses on small cards to Sigma's own handlers through a small imperative handle on the canvas.

**Tech Stack:** React 19, TypeScript, Sigma 4.0.6 and `@sigma/utils` 4.0.0, react-router `Link`, i18next, Vitest (pure modules only), Playwright E2E.

**Spec:** `docs/superpowers/specs/2026-12-13-graph-cards-by-zoom-design.md` (approved), which builds on "Piece 4: cards by zoom" in `docs/superpowers/specs/2026-12-10-dedicated-graph-page-design.md` and on ADEVT-701's card layer (`docs/superpowers/specs/2026-12-11-graph-selection-card-design.md`). Piece 5 (merged state) is out of scope.

## Global Constraints

- Commit messages start with `[ADEVT-589]` and carry no `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage and commit by path, never `git add -A`, `git add .` or `git commit -a`.
- The rule's values, verbatim from the spec:
  - zoom (fit ratio ÷ camera ratio) enters at ≥ 1.5 and leaves below 1.25;
  - at most 24 nodes in view to enter, and leave past 32, the cap;
  - spread (median nearest-neighbour distance in card units) enters at ≥ 1.0 and leaves below 0.7;
  - the card box is 224 × 64 px, measured centre to centre;
  - "in view" is the canvas grown by half a card on each side;
  - nothing in view keeps the current answer;
  - a resize's frame keeps the answer except past the cap.
- No Sigma style value is a function. Labels switch with `renderer.setSetting('renderLabels', …)`, once per switch, never per frame.
- A camera frame costs style writes and arithmetic only: no React state, no layout read (`clientWidth`, `getBoundingClientRect`). The canvas reads its size from `renderer.getDimensions()`.
- A small card makes no request. Its status comes from the `statuses` the page passes, else from the node's name and category.
- No new i18n keys are expected: the small card reuses `workitems.statuses.*`, `workitems.blocked.badge`, `workitems.graph.legend.canStart`, `workitems.graph.legend.readyToClose` and `agentStateLines`. Any key that turns out to be needed goes into `en.json` and the eight other locales (ar, de, es, fr, ja, ko, pt, zh), translated.
- Vitest has no DOM: unit tests cover pure modules only, free of `@/api/client`.
- No native `title` tooltips; no `eslint-disable`.
- ADEVT-701's card model (`web/src/utils/workItemGraphCards.ts`) and its rules are unchanged.
- Run Node through the pinned toolchain and loom's queue. On this machine:
  - web checks: `loom job run --mem 3 -d "web checks" -- nix develop -c sh -c 'cd web && npm ci --no-audit --no-fund && npx vitest run <files> && npm run lint && npm run typecheck'`
  - E2E specs: the procedure in `docs/claude/e2e-one-spec-docker.md`, under the compose project `weaver-e2e-adevt589`, through `loom job run --mem 4`. Spec paths with `namespace` in them run under `--project=namespace`.
  - the full suite: `loom job run --lock weaver-e2e --mem 4 -d "E2E" -- nix develop -c make test-e2e`.
  - Never run `npm ci` while an E2E build is copying `web/`. Check `df -h /tb` before a Docker build; the disk runs near full.
  - Run loom jobs in the foreground and wait for the result.
  - Edit only under this worktree's absolute path, never the main checkout.

## Review Focus

- **The dock opening on a card's click.** The first click on a small card opens the dock, which narrows the canvas, and the cards must stay on with the full card in place. Task 3's click test asserts that `cardIds` still holds the item once the dock shows.
- **A refresh while cards show.** A move's refetch merges in place. The cards stay, the moved item's card restyles, and nothing is laid out again. Task 3's Mark done test asserts `cardIds` unchanged and `layoutCount` 1 after the move.
- **The second click of a double-click landing on the full card's controls.** The full card's Mark done or Close may sit under the pointer after the swap, and the second click must open the item and press nothing. Task 4's double-click test uses an item that offers Mark done and asserts that no `PATCH` is sent.
- **A wheel over a card on a page that scrolls.** The Items page's Graph view sits in a scrolling page, and a wheel turn over a card must zoom the canvas, not scroll the page. Task 4's wheel test runs there and asserts `window.scrollY` unchanged.
- **Ctrl/Cmd-click on a card.** It opens the item in a new tab, as on a dot, and leaves the selection alone. Task 4 tests it with `context.waitForEvent('page')`.

---

### Task 1: The rule

**Files:**
- Create: `web/src/utils/workItemGraphZoom.ts`, `web/src/utils/workItemGraphZoom.test.ts`
- Modify: `web/src/utils/workItemGraphPaint.ts`, `web/src/utils/workItemGraphPaint.test.ts`

**Interfaces:**
- Consumes: `Point` (`@/utils/memoryGraphModel`); `Size`, `clampPosition` (`@/utils/workItemGraphCards`); `GraphNode` (`@/utils/workItemGraph`).
- Produces, in `workItemGraphZoom.ts`:
  - `ZOOM_CARD: Size = { w: 224, h: 64 }`
  - `CARDS_ENTER_ZOOM = 1.5`, `CARDS_LEAVE_ZOOM = 1.25`, `CARDS_ENTER_COUNT = 24`, `CARDS_CAP = 32`, `CARDS_ENTER_SPREAD = 1.0`, `CARDS_LEAVE_SPREAD = 0.7`
  - `DOUBLE_CLICK_WINDOW_MS = 300`, `DOUBLE_CLICK_SLOP_PX = 5`. These move here from `WorkItemGraphCanvas.tsx`, which imports them in Task 2, so the canvas and the card layer share one definition.
  - `interface CardsInput { showing: boolean; zoom: number; points: readonly Point[]; resize: boolean }`
  - `cardsShow(input: CardsInput): boolean`
  - `needsInView(showing: boolean, zoom: number, resize: boolean): boolean`: whether the canvas must collect the nodes in view this frame. It is `resize ? showing : zoom >= (showing ? CARDS_LEAVE_ZOOM : CARDS_ENTER_ZOOM)`.
  - `spread(points: readonly Point[], card: Size = ZOOM_CARD): number`
  - `inView(point: Point, stage: Size, card: Size = ZOOM_CARD): boolean`: inside `[-card.w/2, stage.w + card.w/2] × [-card.h/2, stage.h + card.h/2]`, edges included.
  - `inPlacePosition(node: Point, card: Size, stage: Size): Point`: the full card's top-left while it stands in for its small card. It is `clampPosition({ x: node.x - card.w / 2, y: node.y - ZOOM_CARD.h / 2 }, { w: card.w, h: min(card.h, stage.h) }, stage)`.
- Produces, in `workItemGraphPaint.ts`: `nodeFaded(node: GraphNode): boolean`, true for a stand-in and for the `done` and `cancelled` categories. `nodePaint` uses it for its fill.

`cardsShow`, in this order:

```text
n > CARDS_CAP                                  → false
resize                                         → showing
zoom < (showing ? LEAVE_ZOOM : ENTER_ZOOM)     → false
n = 0                                          → showing
!showing and n > CARDS_ENTER_COUNT             → false
otherwise                                      → spread(points) >= (showing ? LEAVE_SPREAD : ENTER_SPREAD)
```

`spread`: for each point, its distance to its nearest other point is `max(|dx| / card.w, |dy| / card.h)`. Return the median of those distances: the middle one for an odd count, the mean of the two middle ones for an even count. Fewer than two points give `Infinity`.

- [ ] **Step 1: Write the failing tests** in `workItemGraphZoom.test.ts`. The helper `pair(d)` is `[{x:0,y:0},{x:d*224,y:0}]`, `row(n)` is `n` points 300 px apart on one line (spread 300/224), and `heap(n)` is `n` points 10 px apart (spread 10/224).
  - `spread measures the nearest neighbour in card units`:
    - `pair(1)` → 1;
    - `[{0,0},{112,0}]` → 0.5;
    - `[{0,0},{0,64}]` → 1;
    - `[{0,0},{100,64}]` → 1;
    - `[{0,0},{224,0},{1000,0}]` → 1;
    - `[{0,0},{112,0},{1000,0},{1000,128}]` → 1.25;
    - `[{0,0}]` and `[]` → `Infinity`.
  - `cards show once zoomed 1.5× past the fit, and stop below 1.25×`:
    - `{showing:false, zoom:1.5, points:row(5)}` → true; at zoom 1.49 → false;
    - `{showing:true, zoom:1.3}` → true; at 1.25 → true; at 1.24 → false;
    - `{showing:false, zoom:1.3}` → false.
  - `cards start with 24 nodes in view or fewer and stop past 32, the cap`:
    - not showing, zoom 2: `row(24)` → true, `row(25)` → false;
    - showing: `row(32)` → true, `row(33)` → false;
    - not showing: `row(33)` → false.
  - `cards start at a spread of 1.0 and stop below 0.7`, zoom 2:
    - not showing: `pair(1)` → true, `pair(0.99)` → false, `pair(0.8)` → false;
    - showing: `pair(0.8)` → true, `pair(0.7)` → true, `pair(0.69)` → false.
  - `one node counts as spread out`: `{showing:false, zoom:2, points:[{x:5,y:5}]}` → true.
  - `nothing in view keeps the answer`:
    - zoom 2, `[]`: showing → true, not showing → false;
    - showing at zoom 1.0 with `[]` → false.
  - `a resize keeps the answer except past the cap`:
    - `{showing:false, zoom:2, points:row(3), resize:true}` → false;
    - `{showing:true, zoom:1.0, points:heap(10), resize:true}` → true;
    - `{showing:true, zoom:2, points:row(33), resize:true}` → false.
  - `needsInView`:
    - `(false, 1.49, false)` → false; `(false, 1.5, false)` → true;
    - `(true, 1.25, false)` → true; `(true, 1.24, false)` → false;
    - `(true, 0.5, true)` → true; `(false, 3, true)` → false.
  - `inView takes the canvas grown by half a card`, stage `{w:800,h:600}`:
    - `{x:-112,y:300}` and `{x:400,y:632}` → true;
    - `{x:-113,y:300}` and `{x:400,y:633}` → false.
  - `inPlacePosition centres the card across its node and keeps it inside`, stage `{w:1000,h:600}`, card `{w:320,h:180}`:
    - node `{x:500,y:300}` → `{x:340,y:268}`;
    - node `{x:950,y:300}` → `{x:680,y:268}`;
    - node `{x:500,y:590}` → `{x:340,y:420}`;
    - card `{w:320,h:900}` at node `{x:500,y:300}` → `{x:340,y:0}`.

  In `workItemGraphPaint.test.ts`, `nodeFaded marks stand-ins, done and cancelled`: true for `standIn: true`, `category: 'done'` and `'cancelled'`; false for `'todo'`, `'in_progress'` and `''`. The existing `nodePaint` tests still pass.
- [ ] **Step 2: Run them to see them fail.** Run: the web checks with `src/utils/workItemGraphZoom.test.ts src/utils/workItemGraphPaint.test.ts`. Expected: FAIL, on missing exports.
- [ ] **Step 3: Implement** the module as the Interfaces block and the two algorithms above give it, and `nodeFaded`, with `nodePaint` reading it.
- [ ] **Step 4: Run the web checks again.** Expected: PASS, lint and typecheck clean.
- [ ] **Step 5: Commit** `[ADEVT-589] Graph: the rule for cards by zoom, with its hysteresis and cap`.

### Task 2: The canvas decides and reports the cards

**Files:**
- Modify: `web/src/components/workitems/graph/WorkItemGraphCanvas.tsx`
- Modify: `web/src/components/workitems/graph/WorkItemGraphView.tsx`
- Modify: `web/src/components/workitems/graph/GraphCardLayer.tsx` (the ring only)
- Modify: `test/e2e/lib/workItemGraph.ts`
- Create: `test/e2e/tests/workitems/graph-zoom-cards.spec.ts`

**Interfaces:**
- Consumes: Task 1's `cardsShow`, `needsInView`, `inView`, `DOUBLE_CLICK_WINDOW_MS`, `DOUBLE_CLICK_SLOP_PX`; `getCameraStateToFitViewportToNodes` (`@sigma/utils`).
- Produces:
  - canvas prop `onCards: (ids: readonly string[]) => void`: the node IDs with a card, sorted, `[]` while dots show. It is called only when the set changes, and with `[]` when the renderer stops.
  - `WorkItemGraphTestHandle.cards(): string[]`: the display IDs of the last reported set, sorted.
  - view state `zoomed: readonly string[]`, passed to `GraphCardLayer` as the new prop `zoomed: readonly string[]`.
  - E2E helpers in `test/e2e/lib/workItemGraph.ts`:
    - `GraphHandle.cards(): string[]`;
    - `cardIds(page): Promise<string[]>`;
    - `zoomIntoCards(page, displayId)`: up to 6 times, it moves the pointer to the node's page point, turns the wheel once (`page.mouse.wheel(0, -100)`) and calls `waitReady`. It returns once `cardIds` holds the display ID, else it fails with the IDs it saw. While the set is empty no card covers the canvas, so the wheel always lands on Sigma.
    - `zoomOutOfCards(page, avoid: string[])`: the same, with `wheel(0, 100)` at `emptyCanvasPoint(page, avoid)`, until `cardIds` is `[]`.

- [ ] **Step 1: Write the failing E2E test** in the new spec, on the Graph page at a 1600 × 1000 viewport, data set up through the API (`itemIn`, `relate`). The test is `zooming into a cluster turns the dots into cards, and zooming out turns them back`. Items A to E, each related to A.
  - After `waitReady` at the fitted view, `cardIds` is `[]`.
  - Part 1, nothing selected:
    - after `zoomIntoCards(page, A)`, `cardIds` holds A's display ID and only IDs of A to E;
    - after `zoomOutOfCards`, `cardIds` is `[]`.
  - Part 2, the ring:
    - `findNode(page, A)` selects A, and may already zoom far enough;
    - after `zoomIntoCards(page, A)`, `page.getByTestId('work-item-graph-ring')` is hidden;
    - after `zoomOutOfCards`, it is visible again.
- [ ] **Step 2: Run it to see it fail.** Run: the spec under the E2E procedure. Expected: FAIL, as `cards` is not a function on the handle.
- [ ] **Step 3: Implement in the canvas.**
  - `fitTo` returns the ratio the fit aims for (`getCameraStateToFitViewportToNodes(renderer as unknown as Sigma, nodes).ratio`), or `null` with no nodes. Its three callers (the first layout, the unlinked toggle, Fit) store it in a `fitRatioRef`, which keeps its value on `null`. Find stores nothing.
  - In the main effect, `judgeCards(resize: boolean)`:
    - `zoom` is `fitRatioRef.current / camera.ratio`, or 0 before the first fit.
    - When `needsInView`, it walks every node once and keeps those that `viewportOf` places (it is null for hidden nodes) and that are `inView` of `renderer.getDimensions()`.
    - It calls `cardsShow`.
    - On a change of answer it calls `renderer.setSetting('renderLabels', !showing)`. On turning on, it also clears the hover: `focusRef.current.hovered = null`, then `queueFocus()` and `showHover(null)`.
    - It calls `handlers.current.onCards(ids)` only when the sorted ID list differs from the last one reported.
  - `reportFrame(resize = false)` runs `judgeCards(resize)` and then `onFrame(locate)`. The `ResizeObserver` calls `reportFrame(true)`; every other caller is unchanged.
  - `enterNode` returns early while cards show.
  - The cleanup calls `handlers.current.onCards([])`.
  - The test handle gains `cards()`.
  - The local double-click constants are replaced by Task 1's imports.
- [ ] **Step 4: Implement in the view and the layer.**
  - The view holds `zoomed` (initially a shared empty array) and passes `onCards={setZoomed}` to the canvas and `zoomed` to the layer.
  - The layer keeps a `zoomedRef` set, updated at commit, and `place` hides the ring while the current item is in it.
- [ ] **Step 5: Run the web checks, then the spec.** Run: the web checks with `src/utils/workItemGraphZoom.test.ts`, then the E2E procedure with `tests/workitems/graph-zoom-cards.spec.ts`. Expected: PASS.
- [ ] **Step 6: Commit** `[ADEVT-589] Graph: the canvas decides when cards show, turns its labels off and reports the set`.

### Task 3: The small cards and the card in place

**Files:**
- Create: `web/src/components/workitems/graph/GraphZoomCard.tsx`
- Modify: `web/src/components/workitems/graph/GraphCardLayer.tsx`
- Modify: `web/src/components/workitems/graph/WorkItemGraphView.tsx`
- Modify: `web/src/pages/ProjectGraphPage.tsx`, `web/src/pages/WorkItemListPage.tsx`
- Modify: `test/e2e/lib/workItemGraph.ts`, `test/e2e/tests/workitems/graph-zoom-cards.spec.ts`

**Interfaces:**
- Consumes:
  - Task 1's `ZOOM_CARD`, `inPlacePosition` and `nodeFaded`;
  - Task 2's `zoomed`;
  - `BlockedChip` (`./GraphSelectionCard`), `StatusBadge`, `priorityMark`, `agentMarkImage`, `agentStateLines`, `WorkflowStatus` (`@/api/workflows`).
- Produces:
  - `GraphZoomCard` props: `{ node: GraphNode; agent?: NodeAgent; statuses?: WorkflowStatus[]; href: string; current: boolean; markInk: string; ref?: Ref<HTMLAnchorElement>; onClick: (e: MouseEvent<HTMLAnchorElement>) => void; onPointerDown?: (e: PointerEvent<HTMLAnchorElement>) => void }`. Here `current` means its item is current while its full card is pinned elsewhere.
  - The card's DOM contract for the specs: a react-router `Link` with these attributes:
    - `data-testid="work-item-graph-zoom-card"`, `data-item=<displayId>`;
    - `data-current`, `data-faded` (`nodeFaded`) and `data-ready` (`readyToClose`), each `"true"`/`"false"`;
    - `draggable={false}`;
    - classes `pointer-events-auto absolute left-0 top-0 w-56 touch-none select-none`, with an opaque background.
  - `WorkItemGraphViewProps.statuses?: WorkflowStatus[]`.
  - New `GraphCardLayer` props: `statuses?: WorkflowStatus[]`, `markInk: string` (the view passes `colors.label`), `onSelect: (node: GraphNode) => void` (the view's `select`).
  - E2E helper `zoomCard(page, displayId)`: `[data-testid="work-item-graph-zoom-card"][data-item="<id>"]`.

The card's content:
- Row 1: `priorityMark(node.priority)`, the display ID in mono, `<StatusBadge status statuses category>`, and at the row's end `BlockedChip`, else, for `canStart`, a green chip reading `t('workitems.graph.legend.canStart')`.
- Row 2: the title, `truncate`.
- Row 3, only with `agent`: an `<img alt="">` of `agentMarkImage(agent.mark, markInk)` (left out when `mark` is null) and `agentStateLines(agent.session, t)[0]`, `truncate`.
- Ready: a 2 px amber outline (`outline-amber-500`, `dark:outline-amber-400`) and `t('workitems.graph.legend.readyToClose')` in `sr-only`.
- Faded: the content wrapper at `opacity-50`; the background stays opaque.
- Current: an indigo border, as the ring's.
- Stacking classes: `z-[1] hover:z-[3] focus-visible:z-[3]`, with `z-[2]` in place of `z-[1]` when current.

- [ ] **Step 1: Write the failing E2E tests** in `graph-zoom-cards.spec.ts`. First extend Part 1 of Task 2's test, where nothing is selected: while carded, `zoomCard(page, A)` is visible and holds A's title. (A current item's small card gives way to its full card, so Part 2 has none for A.) Then add three tests.
  - `a card shows what its dot shows`:
    - This test runs on the Items page's Graph view (`/d/projects/<KEY>/items?view=graph`), which loads done items; the Graph page's first visit filters them out.
    - P is an epic with one sub-item S (`api.createSubItem`), completed with `completeWorkItem`. K blocks B (`createBlockedPair`). P is related to K.
    - For each of P, S, B and K: `zoomIntoCards(page, id)`, assert on its card, then click Fit and wait for `cardIds` to be `[]`.
    - P: `data-ready="true"`.
    - S: `data-faded="true"`.
    - B: holds "Blocked".
    - K: holds "Can start".
  - `a click on a card opens its full card in place, and its Mark done moves the item`:
    - Item M is in `in_review` (`itemIn(..., ['in_progress','in_review'])`) and related to N.
    - `zoomIntoCards(page, M)`, then click the centre of `zoomCard(page, M)`.
    - Then:
      - `selectedNode` is M;
      - `selectionCard(page)` holds M and is visible;
      - `zoomCard(page, M)` has count 0;
      - the dock is visible, and `cardIds` still holds M (the Review Focus's resize case);
      - the x of M's `nodePagePoint` lies inside the full card's bounding box (it stands on the node, not beside it).
    - Mark done, awaiting the `PATCH`: the card's status (`work-item-graph-card-status`) reads Done, `layoutCount` is 1, and `cardIds` is unchanged.
    - Escape: `zoomCard(page, M)` is visible with `data-faded="true"`. (Done, M stays on the Graph page as a stand-in through its relation to N, as in `graph-select.spec.ts`'s Mark done test.)
  - `a node hidden by the unlinked toggle has no card`:
    - X is unlinked; A is related to B.
    - Check `page.getByLabel('Unlinked items (1)')`, then `zoomIntoCards(page, X)`.
    - Turn the toggle off: `zoomCard(page, X)` has count 0, `cardIds` never holds X, and `nodeState(page, X).visible` is false.
- [ ] **Step 2: Run the spec to see the new tests fail.** Expected: FAIL, on `work-item-graph-zoom-card` matching nothing.
- [ ] **Step 3: Implement `GraphZoomCard`** to the contract above.
- [ ] **Step 4: Implement in the layer.**
  - `zoomEls` maps ID → anchor, filled by one cached ref callback per ID, as `cardRefs` is.
  - The small cards render for each ID in `zoomed` that `graph.nodes` holds, skipping the current item while its card is unpinned (it is in place).
  - `place` writes `translate(<x>px, <y>px) translate(-50%, -50%)` for each small card from `locate`, and hides one that `locate` gives null.
  - The current unpinned card goes to `inPlacePosition` while its ID is in `zoomed`, and to `hangPosition` otherwise.
  - In the commit effect, a card's `zIndex` becomes `10 + i` (it was `i + 1`), and the current unpinned card in place gets `2`. Small cards then stack under pinned cards and around the in-place card, as the spec orders them.
  - A small card's `onClick`:
    - with Ctrl or Cmd held, returns and leaves the browser its new tab;
    - otherwise calls `preventDefault()` and `onSelect(node)`.
    - (Task 4 adds Shift, the double-click and presses.)
- [ ] **Step 5: Wire the statuses.** The view passes `statuses` through to the layer. `ProjectGraphPage` and `WorkItemListPage` pass `allStatuses ?? statuses`, as their other status consumers do. `GlobalGraphPage` and `GlobalItemsPage` pass none.
- [ ] **Step 6: Run the web checks, the new spec and the existing graph specs.**
  - Under `--project=chromium`: `graph-zoom-cards`, `graph-select`, `graph-cards`, `graph-view`, `graph-agents` and `graph-page`.
  - Under `--project=namespace`: `graph-select-namespace` and `graph-page-namespace`.
  - Expected: PASS.
  - An existing spec that breaks because Find now lands on cards is changed to the new behaviour, not the reverse, and its change is listed in the task report.
- [ ] **Step 7: Look at it.** In both themes, on the Graph page, zoom into a cluster with an agent session and check by eye:
  - the cards read;
  - a faded card hides what is behind it;
  - the amber outline shows;
  - nothing jitters while panning.

  Screenshot the light theme into the task report.
- [ ] **Step 8: Commit** `[ADEVT-589] Graph: small cards on the nodes in view, and the current item's card in place`.

### Task 4: Clicks, wheel and drag on the small cards

**Files:**
- Modify: `web/src/components/workitems/graph/WorkItemGraphCanvas.tsx`
- Modify: `web/src/components/workitems/graph/GraphCardLayer.tsx`
- Modify: `web/src/components/workitems/graph/WorkItemGraphView.tsx`
- Modify: `test/e2e/tests/workitems/graph-zoom-cards.spec.ts`

**Interfaces:**
- Consumes: Task 3's small cards and `zoomEls`; Task 1's double-click constants and `ZOOM_CARD`.
- Produces, exported from `WorkItemGraphCanvas.tsx` (the layer imports it with `import type`, so the lazy chunk stays out of the main bundle):

```ts
export interface GraphCanvasControls {
  /** A wheel turn over a card: zooms as the same turn over the canvas would. */
  wheel(e: WheelEvent): void
  /** A left press over a card: Sigma's own press, so a drag from it pans the canvas. */
  press(e: PointerEvent): void
  /** A plain click on a node's card: a second click on the canvas within the double-click window opens that node. */
  noteClick(nodeId: string, clientX: number, clientY: number): void
}
```

  - The canvas takes `ref?: Ref<GraphCanvasControls>` (React 19's ref prop, through `useImperativeHandle`).
  - The view passes one `canvasRef` to the canvas and to the layer's new prop `canvas: RefObject<GraphCanvasControls | null>`.

- [ ] **Step 1: Write the failing E2E tests.**
  - `a wheel turn over a card zooms, and a drag on a card pans without selecting`, on the Items page's Graph view (`/d/projects/<KEY>/items?view=graph`), with A related to B:
    - `zoomIntoCards(page, A)`, then wheel `(0, 100)` with the pointer on `zoomCard(page, A)`'s centre, up to 4 times, until `cardIds` is `[]`;
    - `window.scrollY` is unchanged throughout.
    - Then `zoomIntoCards` again; press on A's card centre, move by 100 px in 10 steps and release.
    - B's `viewportPoint` has moved more than 50 px, and `selectedNode` is null.
  - `a double-click on a card opens the item page and presses nothing on the card that replaced it`:
    - M is in `in_review` and related to N, with the dock closed (`api.setPreference(..., 'dock_open', false)`);
    - `zoomIntoCards(page, M)`, then a request collector for `PATCH`es is armed;
    - after `page.mouse.dblclick` on M's card centre, the URL ends in `/items/<M.item_number>` and the collector is empty.
  - `Shift-click on a card pins its full card; Enter on a focused card makes it current; Ctrl-click opens a new tab`, with A related to B:
    - After `zoomIntoCards(page, A)`, a Shift-click on `zoomCard(page, A)` gives `graphCard(page, A)` `data-pinned="true"`, and `selectedNode` stays null.
    - `zoomCard(page, B).focus()` and Enter: `selectedNode` is B, and the focus is inside `selectionCard(page)`.
    - Escape, then Ctrl-click on `zoomCard(page, A)` (`modifiers: ['ControlOrMeta']`) inside `context.waitForEvent('page')`: a new page opens on A's item URL, and `selectedNode` is still null.
- [ ] **Step 2: Run the spec to see them fail.** Expected: FAIL. The wheel over a card doesn't zoom, the double-click selects, and Shift-click selects.
- [ ] **Step 3: Implement the controls in the canvas.** The handle dispatches on Sigma's mouse layer (`renderer.getMouseCaptor().container`):
  - `wheel` a `new WheelEvent('wheel', …)` copying the original's client and screen coordinates, deltas, `deltaMode` and modifier keys, `bubbles` and `cancelable`;
  - `press` a `new PointerEvent('pointerdown', …)` copying `pointerId`, `pointerType`, `isPrimary`, `button`, `buttons`, the coordinates and the modifiers.

  `noteClick` sets the effect's `lastClick`. The `clickStage` handler first takes `firstClickNode(event.original)`. With a node and no Shift, Ctrl or Cmd, it calls `onOpen(node, false)` and returns, else it clears the selection as now. (A dot's own first click never reaches `clickStage` within the window, since Sigma reports the second click as a double-click.)
- [ ] **Step 4: Implement in the layer.**
  - A small card's `onPointerDown`, for button 0 and a pointer that is not touch, records the press point and calls `canvas.current?.press(e.nativeEvent)`.
  - Its `onClick`, in this order:
    1. a click more than `DRAG_SLOP_PX` from the recorded press is the end of a pan: `preventDefault()` and nothing more;
    2. Ctrl or Cmd: return;
    3. `preventDefault()`;
    4. a pointer click (`e.detail !== 0`) records `{ id, x, y, at, shift }` as the layer's last card click;
    5. Shift toggles the pinned card through the handle's `shiftToggle`;
    6. otherwise `onSelect(node)`, and, for a pointer click, `canvas.current?.noteClick(...)`.
  - The root's `onClickCapture` first checks the last card click. A click within `DOUBLE_CLICK_WINDOW_MS` and `DOUBLE_CLICK_SLOP_PX` of it is that click's second half:
    - it clears the record, calls `stopPropagation()` and `preventDefault()`;
    - with neither click shifted and no Ctrl or Cmd, it calls `onOpen` for the first click's node;
    - and it returns before ADEVT-701's handling.
  - A native `wheel` listener on the root, added with `{ passive: false }` (React's `onWheel` is passive), takes a turn over a small card: `preventDefault()` and `canvas.current?.wheel(e)`.
  - `shiftToggle` places a new pinned card for a carded node beside its small card: `hangPosition({ point, radius: ZOOM_CARD.w / 2 }, closedSize, stage)`.
  - Focus:
    - The root's focus tracking also records a small card, with the existing blur rule (a move to nowhere is judged after the task).
    - When the focused small card's element is gone at a commit, and its item's full card now stands in its place, the focus goes to that card's first `button` or `a[href]` once `place` has made it visible. (A card hidden until measured takes no focus.)
    - Otherwise the focus goes to the stage, as for a closing card.
- [ ] **Step 5: Run the web checks, the new spec and the existing graph specs** as in Task 3's Step 6. Expected: PASS.
- [ ] **Step 6: Commit** `[ADEVT-589] Graph: a card takes a dot's clicks, and wheel and drag over cards move the canvas`.

### Task 5: Docs and the full gates

**Files:**
- Modify: `docs/ARCHITECTURE.md` (the Graph page's part, after the paragraph on `GraphCardLayer`)
- Modify: `docs/claude/graph-card-traps.md`, `docs/claude/INDEX.md` (its row for that guide)

- [ ] **Step 1: ARCHITECTURE.md.** Add one paragraph on cards by zoom:
  - the rule and its module (`web/src/utils/workItemGraphZoom.ts`), with the zoom measured against the last fit, and Find not being a fit;
  - the canvas's `onCards`, and `renderLabels` off while cards show;
  - `GraphZoomCard` placed by `place(locate)`, and the current card in place (`inPlacePosition`);
  - wheel, press and the double-click going to Sigma through `GraphCanvasControls`;
  - the statuses the pages pass;
  - the test handle's `cards()`.
- [ ] **Step 2: graph-card-traps.md.** Add the traps this piece met, each with its rule:
  - The first click on a small card swaps it for the full card, so a double-click is told by the first click's point and time, never by a `dblclick` event, and the second click is swallowed before the full card's controls see it.
  - A card hidden until measured takes no focus, so focus moves once `place` shows it.
  - React's `onWheel` is passive, so a wheel handed to the canvas needs a native listener with `passive: false`.
  - Sigma reports a click only when the release lands on its own mouse layer, so a press handed over from a card pans without a click.

  Name `graph-zoom-cards.spec.ts` in its "What the gates won't tell you", and widen the INDEX row's symptoms to match.
- [ ] **Step 3: Run** `loom job run --mem 4 -d "make test" -- nix develop -c env GOFLAGS=-p=2 make test`, then the full E2E suite. Expected: both PASS. A failure in a spec this branch did not touch is checked against `main` (the guide's last trap) before it is called unrelated.
- [ ] **Step 4: Commit** `[ADEVT-589] Docs: cards by zoom on the work item graph, and the traps the small cards meet`.
