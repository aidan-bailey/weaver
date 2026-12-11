# Graph page, piece 3: agent state on the dots — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every graph node whose item has an agent session carries a glyph inside its dot (working, waiting on you, finished, stalled), and the tooltip, the selection card and the legend say what it means, so the graph answers "which items are working, and which are waiting on me" without a click.

**Architecture:** A pure module joins the sessions map (by work item ID) onto the graph's loaded nodes and maps each session's `agentBadge` to one of four marks. The view takes the sessions beside the items and hands the canvas a map of node ID to mark. The canvas draws the glyph with `@sigma/node-image`'s `layerImage`, a fragment layer added to the node program after `layerBorder`. It reads the glyph's image and ink from style variables, so faded nodes stay a `whenState` concern. When the marks change, the canvas restyles only the nodes whose mark changed, one `mergeNodeAttributes` each, and never lays anything out again. No API change.

**Tech Stack:** React 19, TypeScript, TanStack Query, Sigma 4.0.6 with `@sigma/node-border` 4.0.0 and (new) `@sigma/node-image` 4.0.2, i18next, Vitest (pure modules only), Playwright E2E.

**Spec:** `docs/superpowers/specs/2026-12-10-dedicated-graph-page-design.md`, section "Piece 3: agent state on the dots" (approved), and ADEVT-588. Pieces 4 and 5 are out of scope: no cards by zoom, no merged state, no change to the All level's live-only sessions.

## Global Constraints

- Commit messages start with `[ADEVT-588]` and carry no `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage and commit by path, never `git add -A` or `git commit -a`.
- Every UI string is a key in `web/src/i18n/en.json` and in the eight other locale files (ar, de, es, fr, ja, ko, pt, zh), translated, with the same `{{var}}` placeholders.
- Vitest has no DOM: unit-test pure modules only, in `*.test.ts` beside the source, free of `@/api/client` (type-only imports of `@/api/*` are fine).
- No Sigma style value is a function. State goes through `whenState`.
- The lazy canvas stays inside its `ChunkErrorBoundary`; `@sigma/node-image` is imported only by `WorkItemGraphCanvas.tsx`, so it stays in the canvas's lazy chunk.
- Pin the new dependency exactly (`"@sigma/node-image": "4.0.2"`), as `@sigma/node-border` is pinned.
- The graph model (`web/src/utils/workItemGraph.ts`) stays free of sessions: `buildWorkItemGraph` is unchanged, and a session poll never produces a new `WorkItemGraph`.
- Loom off: no marks, no legend entries for them, and no session list request. A failed session query draws no marks and never changes what the graph view shows (loading, error, empty, graph).
- No native `title` tooltips; no `eslint-disable`.
- Run Node through the pinned toolchain and loom's queue. On this machine:
  - web checks: `loom job run --mem 3 -d "web checks" -- nix develop -c sh -c 'cd web && npm ci --no-audit --no-fund && npx vitest run <files> && npm run lint && npm run typecheck'`
  - one E2E spec: the procedure in `docs/claude/e2e-one-spec-docker.md`, under a compose project name of your own, through `loom job run --mem 4`.
  - the full suite: `loom job run --lock weaver-e2e --mem 4 -d "E2E" -- nix develop -c make test-e2e`. Never run `npm ci` while an E2E build is copying `web/`.
  - Run loom jobs in the foreground and wait for the result.
  - Edit only under this worktree's absolute path, never the main checkout.

## Calls made in this plan (the spec left them to the builder)

- **How the mark is drawn:** `@sigma/node-image` 4.0.2's `layerImage` in the canvas's existing node program, not HTML marks. Checked against Sigma 4.0.6:
  - it declares `sigma ^4.0.0` as its peer;
  - Sigma's node factory calls the `lifecycle`, `getAttributeData` and `regenerate` hooks the layer uses;
  - fragment layers are blended in order (`blendOver`), so the glyph draws over the disc and its bands;
  - v4 style variables may be `string`;
  - its other import, `events`, is already in the lockfile.

  HTML marks would need their own per-frame placement and their own copies of the hidden and faded states.
- **Glyphs:** single-colour SVGs in a 64 × 64 box, as base64 `data:` URLs, which the layer colours (`drawingMode: 'color'`):
  - working: a play triangle;
  - waiting on you: a question mark;
  - finished: a check;
  - stalled: pause bars.

  They are told apart by shape, not colour.
- **Ink:** each glyph is near-black (`#111827`) or white, whichever contrasts more with the dot's drawn fill (WCAG relative luminance). "Drawn muted" means the ink mixed halfway toward the fill. A node faded by the hover focus draws its glyph muted against the faded colour.
- **The glyph's size:** the image layer's `padding` is a fraction of the whole node, bands included. At `AGENT_MARK_PADDING = 0.3` the glyph box is as wide as a leaf node's disc (12 px), so the glyph is about 9 px. Bigger nodes get a bigger glyph, inside a disc that has grown more. Tune the value by eye in Task 2.
- **Words:** the tooltip and the card show the first two lines of the List/Board indicator's tooltip:
  - `Agent: <status>`;
  - `Waiting: <reason>`, for a live session with a wait reason.

  They come from one new helper that `agentIndicatorTooltip` also uses. An ended session gets "Agent: Ended" in words and no mark, as List and Board show it.
- **The card keeps `AgentButton`.** Editors still get its status badge, which opens the dock on the Agent view. The new agent lines sit in the card's state block, which viewers see too.
- **The legend's agent entries show only while loom is on.** Their swatch is an in-progress dot carrying the glyph.
- **All level:** a new hook pages `useGlobalAgentSessions` to the end and returns the map. Both the global Items page (replacing its inline copy) and the All Graph page use it.
- **A refetch that fails** after a success keeps the last marks (TanStack Query keeps the last data); a first load that fails draws none.

## Review Focus

- **A mark change in the same commit as a merge.** A refetch adds an item that already has a session, and the marks change in the same React commit. The new node draws its mark and nothing throws (a bulk `updateEach*` here would throw, see `docs/claude/sigma-v4-styles-and-headless-perf.md`). Task 2: the marks effect runs before the data effect, and the E2E change test adds an item with a session (item R) and nudges both queries.
- **Stand-ins.** An item drawn only because a line reaches it carries no mark even when the sessions map has its ID (a parent the filter hides, with its own agent). Task 1 unit tests `nodeAgents` and `nodePaint` with a stand-in.
- **The faded focus.** Hovering another node fades this one: its glyph must fade too, not stay at full contrast on a faded dot, and must come back after. Task 2's look-at-it step checks it in both themes. The style is a `whenState` pin, read by eye because the handle reads no pixels.
- **A dot whose fill changes under its glyph.** A move to done fades the fill, and the ink must follow (dark ink on a light faded fill in the light theme). Task 1 unit tests the ink against a done node's faded fill. The canvas recomputes the ink on every merge, since `nodeColors` takes the mark.
- **Loom off, and a session list that fails.** No mark, no legend entries, no request, and the graph draws as before. Task 2 E2E, with the request collector watched catching a request once first.

---

### Task 1: The marks model, the words and the ink

**Files:**
- Create: `web/src/utils/workItemGraphAgents.ts`, `web/src/utils/workItemGraphAgents.test.ts`
- Modify: `web/src/utils/agentSession.ts`, `web/src/utils/agentSession.test.ts`
- Modify: `web/src/utils/workItemGraphPaint.ts`, `web/src/utils/workItemGraphPaint.test.ts`

**Interfaces:**
- Consumes: `agentBadge`, `AgentBadge`, `isLive` (`web/src/utils/agentSession.ts`); `WorkItemGraph`, `GraphNode` (`web/src/utils/workItemGraph.ts`); `AgentSession` (type only, `@/api/agentSessions`).
- Produces, in `web/src/utils/workItemGraphAgents.ts`:
  - `type AgentMark = 'working' | 'waiting' | 'finished' | 'stalled'`
  - `const AGENT_MARKS: readonly AgentMark[] = ['working', 'waiting', 'finished', 'stalled']` (the legend's order)
  - `agentMark(badge: AgentBadge): AgentMark | null`
  - `interface NodeAgent { session: AgentSession; badge: AgentBadge; mark: AgentMark | null }`
  - `nodeAgents(graph: WorkItemGraph, sessions: ReadonlyMap<string, AgentSession>): Map<string, NodeAgent>`: one entry per non-stand-in node whose ID is in `sessions`.
  - `marksByNode(agents: ReadonlyMap<string, NodeAgent>): Map<string, AgentMark>`: the entries with a mark.
  - `agentMarkImage(mark: AgentMark, color = '#000000'): string`: `data:image/svg+xml;base64,…` of a 64 × 64 SVG (`width="64" height="64" viewBox="0 0 64 64"`, `color="<color>"`, shapes in `currentColor`).
- Produces, in `web/src/utils/agentSession.ts`: `agentStateLines(s: AgentSession, t: Translate): string[]`. These are `agentIndicatorTooltip`'s status line and, for a live session with a `wait_reason`, its waiting line; `agentIndicatorTooltip` builds on it and its output is unchanged.
- Produces, in `web/src/utils/workItemGraphPaint.ts`:
  - `agentInk(fill: string, muted: boolean): string` (`#rrggbb` in and out)
  - `AGENT_MARK_PADDING = 0.3`
  - `nodePaint(colors, node, mark: AgentMark | null = null)`: `NodePaint` gains `agentMark: AgentMark | null`, `agentImage: string` (`''` for none) and `agentInk: string` (`'transparent'` for none). A stand-in never gets a mark.

The mapping (the spec's, verbatim):

| badge | mark |
|---|---|
| `starting`, `working`, `closing` | `working` |
| `needs_you`, `your_turn` | `waiting` |
| `done` | `finished` |
| `paused`, `sync_error` | `stalled` |
| `ended` | `null` |

Initial glyphs, inside the `<svg>` (Task 2 may adjust the geometry by eye; no test pins it):

```text
working:  <path d="M20 8 L56 32 L20 56 Z" fill="currentColor"/>
waiting:  <path d="M19 22 A13 13 0 1 1 38.5 33.3 C35 35.5 32 37.5 32 42 V44" fill="none" stroke="currentColor" stroke-width="10" stroke-linecap="round" stroke-linejoin="round"/><circle cx="32" cy="55" r="6" fill="currentColor"/>
finished: <path d="M10 34 L25 49 L54 16" fill="none" stroke="currentColor" stroke-width="10" stroke-linecap="round" stroke-linejoin="round"/>
stalled:  <rect x="14" y="8" width="13" height="48" rx="3" fill="currentColor"/><rect x="37" y="8" width="13" height="48" rx="3" fill="currentColor"/>
```

- [ ] **Step 1: Write the failing tests.**
  - `workItemGraphAgents.test.ts`:
    - `agentMark maps every badge as the spec groups them`: the nine badges map as in the table above.
    - `nodeAgents joins sessions to loaded nodes by ID`: build a graph with loaded items A and B and a stand-in parent P. Sessions for A (a live `working` session), B (ended), P (live), and an ID not in the graph. The result has exactly A (`mark: 'working'`, `badge: 'working'`, the same session object) and B (`mark: null`, `badge: 'ended'`). It has no P.
    - `marksByNode keeps the nodes with a mark`: the result has A only.
    - `agentMarkImage gives each mark its own SVG`: four distinct strings, each starting with `data:image/svg+xml;base64,`. Each decoded with `atob` holds `width="64"` and `height="64"`. `agentMarkImage('working', '#123456')` decodes to a string holding `#123456`.
  - `agentSession.test.ts`, `agentStateLines` with a `t` that echoes its key and options:
    - a live `needs_you` session with `wait_reason: 'Claude asked a question'` gives the `agent.indicator.label` line (status `agent.status.needs_you`) and the `agent.indicator.waiting` line;
    - an ended session with a stale `wait_reason` gives the label line alone;
    - the existing `agentIndicatorTooltip` tests still pass unchanged.
  - `workItemGraphPaint.test.ts`:
    - `agentInk picks the ink that contrasts more`: `agentInk('#9ca3af', false)` is `'#111827'`, `agentInk('#3b82f6', false)` is `'#111827'`, `agentInk('#6b7280', false)` is `'#ffffff'`, `agentInk('#111827', false)` is `'#ffffff'`.
    - `agentInk mutes halfway toward the fill`: `agentInk('#9ca3af', true)` is `'#575e6b'`.
    - `nodePaint draws a mark with its image and ink`: `nodePaint(colors, node(), 'working')` has `agentMark: 'working'`, `agentImage: agentMarkImage('working')` and `agentInk: agentInk(colors.todo, false)`.
    - Its `stalled` variant has `agentInk: agentInk(colors.todo, true)`.
    - A done node's ink is `agentInk(fadeColor(colors, colors.done), false)`.
    - `nodePaint draws no mark without one, or on a stand-in`: no third argument, `null`, and a `standIn: true` node with `'working'` all give `agentMark: null`, `agentImage: ''`, `agentInk: 'transparent'`.
- [ ] **Step 2: Run them to see them fail.** Run: the web checks with `src/utils/workItemGraphAgents.test.ts src/utils/agentSession.test.ts src/utils/workItemGraphPaint.test.ts`. Expected: FAIL, on missing exports.
- [ ] **Step 3: Implement.**
  - `agentInk` uses WCAG relative luminance and contrast ratio.
  - Muting mixes the ink toward the fill with the rounding `fadeColor` uses (`Math.round(c + (to - c) * 0.5)`). Extract that mix into one helper both functions call.
  - `nodePaint` computes the ink against the colour it returns as `color` (the faded fill for done, cancelled and stand-in nodes).
- [ ] **Step 4: Run the tests again.** Expected: PASS, with lint and typecheck green.
- [ ] **Step 5: Commit**: `[ADEVT-588] Graph: the agent marks model, their words and their ink`.

---

### Task 2: The canvas draws the marks; the four pages pass the sessions

**Files:**
- Modify: `web/package.json`, `web/package-lock.json`
- Modify: `web/src/components/workitems/graph/WorkItemGraphCanvas.tsx`
- Modify: `web/src/components/workitems/graph/WorkItemGraphView.tsx`
- Modify: `web/src/hooks/useGlobal.ts`, `web/src/pages/GlobalItemsPage.tsx`, `web/src/pages/GlobalGraphPage.tsx`, `web/src/pages/ProjectGraphPage.tsx`, `web/src/pages/WorkItemListPage.tsx`
- Modify: `test/e2e/lib/workItemGraph.ts`, `test/e2e/lib/loom.ts`
- Create: `test/e2e/tests/workitems/graph-agents.spec.ts`

**Interfaces:**
- Consumes (Task 1): `nodeAgents`, `marksByNode`, `AgentMark`, `NodeAgent`, `nodePaint(colors, node, mark)`, `agentInk`, `AGENT_MARK_PADDING`.
- Produces:
  - `WorkItemGraphViewProps.agentSessions: ReadonlyMap<string, AgentSession>`, required: the sessions by work item ID, empty while loom is off. The view computes `agents = nodeAgents(graph, agentSessions)` and `marks = marksByNode(agents)` in `useMemo`s keyed on `graph` and `agentSessions`. Task 3 reads `agents`.
  - `WorkItemGraphCanvasProps.agentMarks: ReadonlyMap<string, AgentMark>`: a node not in it draws no mark.
  - `WorkItemGraphTestHandle.node(displayId)` gains `agentMark: AgentMark | null`, the node's attribute. `NodeState` in `test/e2e/lib/workItemGraph.ts` gains the same field, typed as a string-literal union of the four marks or `null`.
  - `useGlobalAgentSessionsByItem(scope: GlobalScope): ReadonlyMap<string, AgentSession>` in `web/src/hooks/useGlobal.ts`. It reads `useLoomSettings().enabled` and runs `useGlobalAgentSessions(scope, enabled)`. It fetches the next page while `hasNextPage && !isFetchingNextPage`, and returns `sessionsByItem(pages.flatMap((p) => p.data))`, memoised on the query's `data`.
  - In `test/e2e/lib/loom.ts`:
    - `LOOM_STUB_TOKEN = 'e2e-loom-token'`;
    - `driveAgent(request, testUser, projectKey, itemNumber, to: 'working' | 'finished' | 'paused')` moves a started session:
      - `'working'`: `sendAgentReply` with `[e2e] busy`;
      - `'finished'`: `sendAgentReply` with `[e2e] finish`;
      - `'paused'`: `POST ${LOOM_STUB_URL}/api/v1/sessions/<loom_session_id>/pause` with `Authorization: Bearer ${LOOM_STUB_TOKEN}`, taking the ID from the item's `GET …/agent-session`.

      Then it polls that GET as `testUser` (each read stores loom's state on the row) until the session reads `session_group: 'working'`, `verdict: 'done'` or `session_group: 'paused'`, for at most 15 s. The pattern is `waitForAgent` in `tests/admin/assistant.spec.ts`, which is local to that spec and reads as its own admin.

**The canvas:**
- `import { layerImage } from '@sigma/node-image'`, and name it in the header comment's list of imports kept out of the main bundle.
- Node `variables` gain `agentImage: { type: 'string', default: '' }` and `agentInk: { type: 'color', default: NO_COLOR }`.
- `layers` gains, after `layerBorder`: `layerImage({ name: 'agentMark', drawingMode: 'color', padding: AGENT_MARK_PADDING, imageAttribute: 'agentImage', colorAttribute: 'agentInk' })`.
- Styles: `agentImage: { attribute: 'agentImage' }`, and `agentInk: { whenState: 'faded', then: { attribute: 'fadedAgentInk' }, else: { attribute: 'agentInk' } }`.
- `NodeExtras` gains `fadedAgentInk`: `NO_COLOR` for a node with no mark, else `agentInk(colors.faded, true)`.
- `nodeColors(colors, node, mark)` passes the mark to `nodePaint`.
- A `marksRef` holds the latest `agentMarks`. The first layout, `mergeGraph` (a new `marks` parameter) and the theme's `paint` (likewise) give each node `marksRef.current.get(id) ?? null`.
- **The marks effect**, declared before the data effect, so a merge in the same commit paints the new marks as it adds nodes:
  - it sets `marksRef.current`;
  - once a graph is drawn, it collects the drawn nodes whose `agentMark` attribute differs from `agentMarks.get(id) ?? null`;
  - it gives each one `g.mergeNodeAttributes(id, nodeColors(colorsRef.current, node, mark))`.

  Never `updateEachNodeAttributes` here: a single-node update repaints with indexation, so it is safe on a node a merge has just added, and it lays nothing out.

**The pages:**
- `ProjectGraphPage` passes `useProjectAgentSessions(projectKey)`.
- `WorkItemListPage` passes the `agentSessions` it already has.
- `GlobalItemsPage` replaces its inline paging block (the `useLoomSettings`/`useGlobalAgentSessions`/`useEffect`/`useMemo` lines) with `useGlobalAgentSessionsByItem(scope)`, and passes the result to the columns, as now, and to the graph view.
- `GlobalGraphPage` passes `useGlobalAgentSessionsByItem(scope)`.

- [ ] **Step 1: Add the dependency.** Run `nix develop -c sh -c 'cd web && npm install --save-exact @sigma/node-image@4.0.2'`. Check that `web/package.json` reads `"@sigma/node-image": "4.0.2"` and that `package-lock.json` gained only that package.
- [ ] **Step 2: Write `graph-agents.spec.ts`** (chromium project; helpers from `test/e2e/lib/workItemGraph.ts` and `lib/loom.ts`; delete the repository in `finally`, as `agent-session.spec.ts` does).
  - **The spec's own set-up helper:**
    - `setUpAgentItem` once, then more items linked to the same repository and assigned to `testUser`;
    - each item `relates_to` the next (`api.createRelation`), so every node draws without the unlinked toggle;
    - `startAgentAndWait` on each item that needs a session.
  - **The tests:**
    1. **`each agent state draws its mark, at project and All level`.**
       - Set-up: items W, Q, F and S with sessions, and N with none. Drive W to `'working'`, F to `'finished'` and S to `'paused'`; Q stays at `needs_you`.
       - On `/d/projects/<KEY>/graph`, after `waitReady`, `expect.poll` each `nodeState(...).agentMark`: W `'working'`, Q `'waiting'`, F `'finished'`, S `'stalled'`, N `null`.
       - On `/d/projects/<KEY>/items?view=graph`, Q is `'waiting'`.
       - On `/d/graph`, Q is `'waiting'` and W is `'working'`.
    2. **`a session's change restyles its node without a new layout`.**
       - On the project graph, Q reads `'waiting'`. Record `layoutCount` (1) and `viewportPoint(Q)`.
       - `driveAgent(Q, 'finished')`, then `page.evaluate(() => window.dispatchEvent(new Event('visibilitychange')))` to refetch now.
       - `expect.poll` Q's mark to `'finished'` (timeout 45 s, the 30 s poll being the fallback). `layoutCount` is still 1, and `viewportPoint(Q)` equals the recorded point.
       - Then create item R (linked to the repository, assigned to `testUser`, `relates_to` Q), `startAgentAndWait` on it, and nudge again. R draws with `'waiting'`, `layoutCount` is still 1, `viewportPoint(Q)` is unchanged, and no `Couldn't load the graph view` text shows (the error boundary's). This is the Review Focus case: a refetch adds a node that already has a session, in whichever order the two queries land.
    3. **`with loom off the graph draws no marks and asks for no sessions`.**
       - Set-up: Q at `needs_you`. Rewrite `**/api/v1/settings/public` to `loom_enabled: false` (the `with loom off, an admin's dock is the assistant alone` pattern in `tests/admin/assistant.spec.ts`).
       - Before the `goto`, collect requests whose `new URL(url).pathname` ends with `/agent-sessions`.
       - On the project graph: Q's mark is `null`. Then on `/d/graph`: Q's mark is `null`.
       - Two seconds after each page's graph is ready, the collector is empty.
       - First watch the collector catch the project request in a throwaway run without the route.
    4. **`a failed session list draws the graph without marks`.**
       - Set-up: Q at `needs_you`. Fulfil `**/projects/<KEY>/agent-sessions` with a 500.
       - Arm `waitForResponse` for that 500 before the `goto`, and await it. Allow for the query's one retry: await the second 500 too.
       - Then: `waitReady`; Q's mark is `null`; `visibleNodeCount` is the number of items; no `Couldn't load the graph` alert.
- [ ] **Step 3: Run the spec to see it fail.** Run it in the per-spec Docker stack. Expected: FAIL on `agentMark` being `undefined`.
- [ ] **Step 4: Implement** the canvas, the view's `agentSessions` and `marks`, the hook, the four pages, and `NodeState.agentMark`.
- [ ] **Step 5: Run** the web checks (lint, typecheck, and the Task 1 tests), then `graph-agents.spec.ts`, `graph-view.spec.ts`, `graph-page.spec.ts` and `graph-select.spec.ts` in the per-spec stack. Expected: PASS. A shader that fails to compile fails every graph spec here, not only the new one.
- [ ] **Step 6: Look at it.** The test handle reads attributes, never pixels (`docs/claude/sigma-v4-styles-and-headless-perf.md`, "A paint defect that every test passes").
  - Set-up: the per-spec stack, or the worktree dev stack (`docs/claude/worktree-dev-stack.md`), with the four states.
  - Screenshot in the light and dark themes, both:
    - with nothing hovered;
    - with another node hovered, so the marked nodes are faded.
  - Check:
    - each glyph sits centred inside the disc, clear of the ring, and reads at a leaf node's size;
    - the stalled glyph is visibly quieter;
    - a faded node's glyph fades with it.
  - If the glyph is too small, too big or off-centre, change `AGENT_MARK_PADDING` or the glyph geometry and look again.
- [ ] **Step 7: Commit**: `[ADEVT-588] Graph: agent marks inside the dots, restyled in place, from the sessions each page already polls`.

---

### Task 3: The words in the tooltip and the card, and the legend

**Files:**
- Modify: `web/src/components/workitems/graph/WorkItemGraphView.tsx` (`NodeTooltip`, `Legend`, the card's props)
- Modify: `web/src/components/workitems/graph/GraphSelectionCard.tsx`
- Modify: `web/src/i18n/en.json` and the eight other locale files
- Modify: `test/e2e/tests/workitems/graph-agents.spec.ts`

**Interfaces:**
- Consumes: `agents` (Task 2's view memo), `agentStateLines` (Task 1), `AGENT_MARKS`, `agentMarkImage`, `agentInk` (Task 1), `useLoomSettings` (`web/src/hooks/useAgentSession.ts`).
- Produces:
  - `GraphSelectionCardProps.agent?: NodeAgent` (the view passes `agents.get(selectedNode.id)`);
  - `NodeTooltip`'s `agent: NodeAgent | undefined`;
  - `Legend`'s `showAgents: boolean` (the view passes `useLoomSettings().enabled`).

**What shows:**
- **Tooltip:** below the identity row, one line per `agentStateLines(agent.session, t)` entry, in a block with `data-testid="work-item-graph-tooltip-agent"`, the waiting line in the tooltip's muted grey.
- **Card:**
  - The card passes `agent` to `CardActions`, which hands it to `CardState`. A stand-in's card renders `CardState` without it.
  - `CardState` shows a full-width block, `data-testid="work-item-graph-card-agent"`. It holds a lucide `Bot` icon (`aria-hidden`) and the lines, the waiting line muted.
  - Viewers see it.
- **Legend**, only when `showAgents`, after the priority entries: one entry per `AGENT_MARKS` value.
  - Swatch: a `DOT` filled with `colors.inProgress`, holding `<img alt="" src={agentMarkImage(mark, agentInk(colors.inProgress, mark === 'stalled'))} className="h-full w-full" />`.
  - Label: `workitems.graph.legend.agent.<mark>`.

**Strings** (new; en values): `workitems.graph.legend.agent.working` "Agent working", `.waiting` "Agent waiting on you", `.finished` "Agent finished", `.stalled` "Agent stalled". The status and waiting lines reuse `agent.indicator.label`, `agent.indicator.waiting` and `agent.status.*`.

- [ ] **Step 1: Extend the spec.**
  - In test 1:
    - hover Q: the tooltip holds "Agent: Needs you" and "Waiting: Claude asked a question";
    - hover W: "Agent: Working" and no "Waiting:";
    - `selectNode` Q: `work-item-graph-card-agent` holds both of Q's lines;
    - the legend (`work-item-graph-legend`) holds "Agent working", "Agent waiting on you", "Agent finished" and "Agent stalled".
  - In test 3: the legend holds none of them, and the selected Q's card has no agent block.
- [ ] **Step 2: Run the spec to see the new assertions fail.** Expected: FAIL on the missing tooltip lines.
- [ ] **Step 3: Implement** the tooltip, the card and the legend, and add the strings to all nine locale files.
- [ ] **Step 4: Run** the web checks with `src/i18n/i18n.test.ts`, lint and typecheck, then `graph-agents.spec.ts` and `graph-select.spec.ts` in the per-spec stack. Expected: PASS.
- [ ] **Step 5: Look at it.** Screenshot the legend and a selected node's card in both themes. Check that the legend wraps cleanly at 1280 px and that each swatch matches its canvas glyph.
- [ ] **Step 6: Commit**: `[ADEVT-588] Graph: the agent's state in words on the tooltip and the card, and the marks in the legend`.

---

### Task 4: Docs and the full gates

**Files:**
- Modify: `docs/ARCHITECTURE.md` (the work item graph section)
- Modify: `docs/claude/sigma-v4-styles-and-headless-perf.md`

- [ ] **Step 1: `docs/ARCHITECTURE.md`.** In the paragraph on the canvas, cover:
  - the agent marks: the sessions each page passes (`useProjectAgentSessions`, `useGlobalAgentSessionsByItem`);
  - the join in `web/src/utils/workItemGraphAgents.ts`;
  - the glyph drawn by `@sigma/node-image`'s `layerImage`;
  - the per-node restyle when sessions change;
  - no marks with loom off.
- [ ] **Step 2: The Sigma guide.** Add a section, "A glyph inside a node", in the file's symptom / cause / rule shape:
  - `layerImage` reads its image and ink from style variables (a `string` and a `color` in `primitives.nodes.variables`), and `''` draws nothing;
  - an SVG image needs a definite `width` and `height`;
  - a `data:` URL avoids the loader's `.svg` sniffing;
  - a per-node `mergeNodeAttributes` restyle is safe right after an addition, where a bulk update throws.

  Add anything else this build taught. Check the doc lint with `make lint-docs` (in the next step's run).
- [ ] **Step 3: Run** `loom job run --mem 4 -d "make test" -- nix develop -c env GOFLAGS=-p=2 make test`, then the full E2E suite. Expected: both PASS.
- [ ] **Step 4: Commit**: `[ADEVT-588] Docs: agent marks on the work item graph, and drawing a glyph inside a Sigma node`.
