# Memory Graph on Sigma.js and Graphology Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Redraw the memories page's Graph view with Sigma.js v4 and Graphology so a repository's whole graph of thousands of facts is readable: labels thinned by zoom, hover and selection focus, search, and filters that hide in place without re-running the layout.

**Architecture:** A pure, client-free model module turns the `GET .../memories/graph` response into node and edge attributes, visibility and focus sets, seed positions, a merge diff and search results. A pure layout module runs ForceAtlas2 and is called from a Web Worker. `MemoryGraphCanvas` (the lazy chunk) owns one Graphology `MultiDirectedGraph` and one Sigma renderer, applies filters and focus as Sigma states, and exposes a read-only test handle for the E2E spec.

**Tech Stack:** React 19, TypeScript, Vite 7, TanStack Query, Sigma.js 4.0.6, Graphology 0.26.0, graphology-layout-forceatlas2 0.10.1, Vitest, Playwright 1.58.2.

**Spec:** `docs/superpowers/specs/2026-12-08-memory-graph-sigma-design.md` (builds on `docs/superpowers/specs/2026-12-07-memory-graph-view-design.md`).

## Global Constraints

- Exact pins in `web/package.json`: `sigma` `4.0.6`, `@sigma/utils` `4.0.0`, `graphology` `0.26.0`, `graphology-layout-forceatlas2` `0.10.1`, `graphology-types` `0.24.8`; `@falkordb/canvas` removed. Anything else the build needs is pinned exactly.
- Only `MemoryGraphCanvas.tsx`, `web/src/utils/memoryGraphLayout.ts` and the layout worker import `sigma`, `@sigma/utils`, `graphology` or `graphology-layout-forceatlas2` at runtime; nothing in the main bundle does. `memoryGraphModel.ts` imports none of them.
- "Invalidated" means `valid: false` (the facts panel's rule). A fact with only `invalid_at` set is a normal link.
- No API, repository or database change. No MCP or MCPB change.
- Every new string goes in `web/src/i18n/en.json` and all of `ar`, `de`, `es`, `fr`, `ja`, `ko`, `pt`, `zh` (`web/src/i18n/i18n.test.ts` enforces it).
- Web rules: errors through `getLocalizedError`; no native `title` tooltips; `MemoryGraphView` stays mounted while its query errors; the lazy canvas keeps its local error boundary with a Retry that reloads the page; `npm run lint` passes with no scattered `eslint-disable`.
- Every ADEVT-385 behaviour carries over: URL state (`graph=1`, `file=`, `invalid=0`, `older=1`), the summary line, the detail panel and status lines, Show in graph, "Extracting facts…", polling, both themes, and clearing a selection that a filter or refetch hides.
- Commits: message prefixed `[ADEVT-386]`; never a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it); stage by path, never `git add -A`/`.`/`commit -a`.
- Toolchain: mise is not installed on this machine. Run Node and npm through `nix develop -c …` from the repo root. Run builds, tests, typecheck and lint through `loom job run -d "<what>" -- <cmd>` **in the foreground** (never backgrounded), and E2E stacks with `--mem 4`.
- You may update assertions in existing tests that this plan's changes make stale, in any file.

## Review Focus

1. **Lifecycle edges.** Unmounting while the layout worker is still running (navigating away from a big graph), and a container that is briefly 0 px wide, must neither throw nor touch a killed renderer. Pinned by Task 3's settings (`allowInvalidContainer`) and its unmount step, and by the E2E step that leaves the view mid-layout.
2. **Data arriving before the first layout lands.** A poll while extraction runs can deliver a new response before the first layout returns. The latest request wins, a stale result is dropped, and `layoutCount()` counts only applied layouts. Pinned by Task 3's request-ID rule.
3. **A fact naming an entity missing from `entities`.** Graphology throws when an edge names a missing node. `graphModel` drops the fact. Pinned by a Task 1 test.
4. **Duplicate entity names.** Graphiti can give two entities the same name. Search lists both, keyed and selected by ID. Pinned by a Task 1 test.
5. **No layout re-run on a theme change, filter toggle or refetch.** `layoutCount()` stays 1 and positions stay put. Pinned by the Task 3 and Task 4 E2E assertions.

## File Structure

| File | Responsibility | Task |
|---|---|---|
| `web/src/utils/memoryGraphModel.ts` (new) | Pure: attributes, sizes, merge diff, seed and placement positions, visibility and focus sets, search | 1 |
| `web/src/utils/memoryGraphModel.test.ts` (new) | Vitest for the above | 1 |
| `web/src/utils/memoryGraphLayout.ts` (new) | ForceAtlas2 over a plain node/edge list; worker message types | 2 |
| `web/src/utils/memoryGraphLayout.test.ts` (new) | Vitest for the layout | 2 |
| `web/src/workers/memoryGraphLayout.worker.ts` (new) | Thin worker wrapper around `computeLayout` | 2 |
| `web/src/components/repositories/memories/MemoryGraphCanvas.tsx` (rewrite) | Sigma renderer, Graphology graph, states, camera, worker client, test handle | 3, 4, 5 |
| `web/src/components/repositories/memories/MemoryGraphView.tsx` (modify) | Passes graph, visible set, colours, selection, fit key, focus request; hosts the search | 3, 5 |
| `web/src/components/repositories/memories/MemoryGraphSearch.tsx` (new) | The Find entity combobox | 5 |
| `web/src/utils/memoryGraph.ts` (modify) | Drop `toCanvasData` and the canvas type import; `GraphColors` gains `faded` | 3, 4 |
| `web/src/utils/memoryGraph.test.ts` (modify) | Drop `toCanvasData` cases; add the `faded` case | 3, 4 |
| `web/src/i18n/*.json` | New strings | 3, 5 |
| `test/e2e/tests/projects/memory-graph.spec.ts` (modify) | Test-handle helpers, position, focus and search coverage | 3, 4, 5 |
| `test/e2e/playwright.config.ts` (modify only if needed) | Chromium flags for software WebGL2 | 3 |
| `docs/ARCHITECTURE.md`, `docs/claude/lazy-chunk-load-failure.md`, `RELEASE_NOTES.md` | Docs | 6 |

---

### Task 1: Pure graph model

**Files:**
- Create: `web/src/utils/memoryGraphModel.ts`
- Test: `web/src/utils/memoryGraphModel.test.ts`

**Interfaces:**
- Consumes: `MemoryGraph`, `MemoryGraphEntity`, `MemoryGraphFact` (`web/src/utils/memoryTypes.ts`); `VisibleGraph`, `entityFacts` (`web/src/utils/memoryGraph.ts`).
- Produces (all exported from `memoryGraphModel.ts`):
  ```ts
  export interface Point { x: number; y: number }
  export type FactStatus = 'current' | 'invalid' | 'older'
  export interface EntityAttrs { label: string; size: number }
  export interface FactAttrs { source: string; target: string; label: string; status: FactStatus }
  export interface GraphModel { nodes: Map<string, EntityAttrs>; edges: Map<string, FactAttrs> }
  export interface ModelDiff {
    addNodes: string[]; dropNodes: string[]; updateNodes: string[]
    addEdges: string[]; dropEdges: string[]; updateEdges: string[]
  }
  export interface IdSets { entities: Set<string>; facts: Set<string> }
  export type Focus = { kind: 'entity'; id: string } | { kind: 'fact'; id: string } | null
  export const MIN_NODE_SIZE = 4
  export const MAX_NODE_SIZE = 16
  export function factStatus(f: MemoryGraphFact): FactStatus
  export function entitySize(factCount: number): number
  export function graphModel(g: MemoryGraph): GraphModel
  export function diffModels(prev: GraphModel, next: GraphModel): ModelDiff
  export function seedPosition(id: string, scale: number): Point
  export function placeNear(id: string, neighbours: Point[], jitter: number, fallbackScale: number): Point
  export function visibleIds(v: VisibleGraph): IdSets
  export function activeFocus(hoveredEntity: string | null, selected: Focus): Focus
  export function focusSet(v: VisibleGraph, focus: Focus): IdSets | null
  export function searchEntities(entities: MemoryGraphEntity[], query: string, limit: number): MemoryGraphEntity[]
  ```

- [ ] **Step 1: Install web dependencies once for this worktree**

Run: `loom job run -d "npm ci web" -- nix develop -c sh -c 'cd web && npm ci'`
Expected: exits 0 and `web/node_modules` exists.

- [ ] **Step 2: Write the failing tests**

Build the fixture with the same `fact()` helper style as `web/src/utils/memoryGraph.test.ts`. The fixture: entities `E1`–`E4` named `name E1`…; facts `f1` E1→E2 current (`current_in: ['a.md']`), `f2` E1→E2 invalid (`valid: false`, `current_in: ['a.md']`), `f3` E2→E3 older (`current_in: []`), `f4` E3→E3 current self-loop, and `f5` E1→`EX` current, where `EX` is not in `entities`.

```ts
describe('factStatus', () => {
  it('is invalid for valid:false, even when no current file states it', () => {
    expect(factStatus(fact('x', { valid: false, current_in: [] }))).toBe('invalid')
  })
  it('is older for a valid fact no current file states', () => {
    expect(factStatus(fact('x', { current_in: [] }))).toBe('older')
  })
  it('is current otherwise, even with invalid_at set', () => {
    expect(factStatus(fact('x', { current_in: ['a.md'], invalid_at: '2026-01-01T00:00:00Z' }))).toBe('current')
  })
})

describe('entitySize', () => {
  it('grows with the log of the fact count and caps', () => {
    expect(entitySize(0)).toBe(MIN_NODE_SIZE)
    expect(entitySize(1)).toBe(6)
    expect(entitySize(3)).toBe(8)
    expect(entitySize(1000)).toBe(MAX_NODE_SIZE)
    for (let n = 1; n < 40; n++) expect(entitySize(n + 1)).toBeGreaterThanOrEqual(entitySize(n))
  })
})

describe('graphModel', () => {
  it('makes a node per entity, sized by its facts, a self-loop counted once', () => {
    const m = graphModel(fixture)
    expect([...m.nodes.keys()]).toEqual(['E1', 'E2', 'E3', 'E4'])
    expect(m.nodes.get('E1')).toEqual({ label: 'name E1', size: entitySize(2) })
    expect(m.nodes.get('E3')!.size).toBe(entitySize(2))
    expect(m.nodes.get('E4')!.size).toBe(entitySize(0))
  })
  it('makes an edge per fact, parallel facts kept, a fact with a missing entity dropped', () => {
    const m = graphModel(fixture)
    expect([...m.edges.keys()]).toEqual(['f1', 'f2', 'f3', 'f4'])
    expect(m.edges.get('f2')).toEqual({ source: 'E1', target: 'E2', label: 'REL_f2', status: 'invalid' })
    expect(m.edges.get('f4')).toMatchObject({ source: 'E3', target: 'E3', status: 'current' })
  })
})

describe('diffModels', () => {
  it('is empty for the same model', () => { /* every list toEqual([]) */ })
  it('adds, drops and updates nodes and edges', () => {
    // next: f3 removed; f6 E4→E1 added; f1 now valid:false; E2 renamed 'renamed'.
    const d = diffModels(graphModel(fixture), graphModel(next))
    expect(d.addEdges).toEqual(['f6'])
    expect(d.dropEdges).toEqual(['f3'])
    expect(d.updateEdges).toEqual(['f1'])
    expect(d.addNodes).toEqual([])
    expect(d.dropNodes).toEqual([])
    expect(d.updateNodes.sort()).toEqual(['E1', 'E2', 'E3', 'E4']) // E2 renamed; E1, E3, E4 sizes changed
  })
  it('drops and re-adds an edge whose endpoints changed', () => {
    // next2: f1 now E1→E4.
    const d = diffModels(graphModel(fixture), graphModel(next2))
    expect(d.dropEdges).toEqual(['f1'])
    expect(d.addEdges).toEqual(['f1'])
    expect(d.updateEdges).toEqual([])
  })
})

describe('seedPosition', () => {
  it('is deterministic, inside the square, and distinct across ids', () => {
    expect(seedPosition('abc', 10)).toEqual(seedPosition('abc', 10))
    const pts = Array.from({ length: 1000 }, (_, i) => seedPosition(`id-${i}`, 10))
    for (const p of pts) { expect(Math.abs(p.x)).toBeLessThanOrEqual(10); expect(Math.abs(p.y)).toBeLessThanOrEqual(10) }
    expect(new Set(pts.map((p) => `${p.x},${p.y}`)).size).toBe(1000)
  })
})

describe('placeNear', () => {
  it('places a node within jitter of its neighbours mean, not on it, deterministically', () => {
    const p = placeNear('n', [{ x: 0, y: 0 }, { x: 10, y: 0 }], 1, 100)
    const d = Math.hypot(p.x - 5, p.y)
    expect(d).toBeGreaterThan(0)
    expect(d).toBeLessThanOrEqual(1)
    expect(placeNear('n', [{ x: 0, y: 0 }, { x: 10, y: 0 }], 1, 100)).toEqual(p)
  })
  it('falls back to the seed position with no neighbours', () => {
    expect(placeNear('n', [], 1, 100)).toEqual(seedPosition('n', 100))
  })
})

describe('focus', () => {
  const all = visibleGraph(fixture, { file: '', showInvalid: true, showOlder: true })
  it('lets a hovered entity win over the selection', () => {
    expect(activeFocus('E3', { kind: 'fact', id: 'f1' })).toEqual({ kind: 'entity', id: 'E3' })
    expect(activeFocus(null, { kind: 'fact', id: 'f1' })).toEqual({ kind: 'fact', id: 'f1' })
  })
  it('focuses an entity, its neighbours and the visible facts between them', () => {
    expect(focusSet(all, { kind: 'entity', id: 'E1' })).toEqual({ entities: new Set(['E1', 'E2']), facts: new Set(['f1', 'f2']) })
    const noInvalid = visibleGraph(fixture, { file: '', showInvalid: false, showOlder: true })
    expect(focusSet(noInvalid, { kind: 'entity', id: 'E1' })!.facts).toEqual(new Set(['f1']))
  })
  it('focuses a self-loop entity alone when its other fact is hidden', () => {
    const current = visibleGraph(fixture, { file: '', showInvalid: true, showOlder: false })
    expect(focusSet(current, { kind: 'entity', id: 'E3' })).toEqual({ entities: new Set(['E3']), facts: new Set(['f4']) })
  })
  it('focuses a fact and its two entities', () => {
    expect(focusSet(all, { kind: 'fact', id: 'f2' })).toEqual({ entities: new Set(['E1', 'E2']), facts: new Set(['f2']) })
  })
  it('gives null for no focus or a hidden target', () => {
    expect(focusSet(all, null)).toBeNull()
    const current = visibleGraph(fixture, { file: '', showInvalid: true, showOlder: false })
    expect(focusSet(current, { kind: 'fact', id: 'f3' })).toBeNull()
  })
})

describe('searchEntities', () => {
  const es = [
    { id: 'b', name: 'Postgres' }, { id: 'r', name: 'Redis' }, { id: 'm', name: 'My Postgres' },
    { id: 'p', name: 'postgres-replica' }, { id: 'a', name: 'Postgres' },
  ]
  it('ranks exact, then prefix, then substring, case-insensitively; duplicates by id', () => {
    expect(searchEntities(es, 'postgres', 10).map((e) => e.id)).toEqual(['a', 'b', 'p', 'm'])
  })
  it('honours the limit', () => { expect(searchEntities(es, 'postgres', 2).map((e) => e.id)).toEqual(['a', 'b']) })
  it('returns nothing for a blank or unmatched query', () => {
    expect(searchEntities(es, '   ', 10)).toEqual([])
    expect(searchEntities(es, 'zzz', 10)).toEqual([])
  })
})
```

Also add one `visibleIds` case: for `visibleGraph(fixture, defaults)`, the sets hold exactly that view's entity and fact IDs.

- [ ] **Step 3: Run the tests to verify they fail**

Run: `loom job run -d "vitest memoryGraphModel" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/memoryGraphModel.test.ts'`
Expected: FAIL, because the module does not exist.

- [ ] **Step 4: Implement `memoryGraphModel.ts`**

Fixed rules, beyond what the tests pin:
- `entitySize(n) = Math.min(MAX_NODE_SIZE, MIN_NODE_SIZE + 2 * Math.log2(1 + n))`.
- `graphModel` counts a fact for its source and, if different, its target; it counts only facts whose two entities exist.
- `diffModels` lists IDs in the iteration order of `next` (adds, updates) and of `prev` (drops). A node update means its label or size differs. An edge update means its label or status differs with the same endpoints.
- `seedPosition` hashes with 32-bit FNV-1a: x from `hash(id)`, y from `hash(id + '#y')`, each mapped to `[-scale, scale]` as `(h / 2**32) * 2 * scale - scale`.
- `placeNear`: the neighbours' mean plus an offset whose angle comes from `hash(id)` and whose length is `jitter * (0.5 + 0.5 * (hash(id + '#r') / 2**32))`.
- `searchEntities`: trim and lower-case the query. Rank 0 is an exact name match, 1 a prefix match, 2 a substring match. Ties sort by name with `localeCompare`, then by ID.
- `focusSet` and `visibleIds` count only facts whose two entities are in `v.entities`. `visibleGraph` keeps a fact naming a missing entity (the fixture's `f5`), but the canvas never draws one.

The file header says the module is client-free and imports no rendering library.

- [ ] **Step 5: Run the tests to verify they pass**

Run: the Step 3 command. Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add web/src/utils/memoryGraphModel.ts web/src/utils/memoryGraphModel.test.ts
git commit -m "[ADEVT-386] Memory graph model: attributes, merge diff, focus and search"
```

---

### Task 2: Dependencies and the layout worker

**Files:**
- Modify: `web/package.json`, `web/package-lock.json`
- Create: `web/src/utils/memoryGraphLayout.ts`, `web/src/utils/memoryGraphLayout.test.ts`, `web/src/workers/memoryGraphLayout.worker.ts`

**Interfaces:**
- Consumes: `Point` (Task 1).
- Produces:
  ```ts
  // web/src/utils/memoryGraphLayout.ts
  export interface LayoutInput { nodes: { id: string; x: number; y: number }[]; edges: [source: string, target: string][] }
  export type LayoutPositions = Record<string, Point>
  export interface LayoutRequest { id: number; input: LayoutInput; iterations: number }
  export interface LayoutResponse { id: number; positions: LayoutPositions }
  export function layoutIterations(nodeCount: number): number
  export function computeLayout(input: LayoutInput, iterations: number): LayoutPositions
  ```
  The worker module `web/src/workers/memoryGraphLayout.worker.ts` answers each `LayoutRequest` message with a `LayoutResponse` carrying the same `id`.

- [ ] **Step 1: Add the pinned dependencies**

Run: `loom job run -d "npm install sigma" -- nix develop -c sh -c 'cd web && npm install --save-exact sigma@4.0.6 @sigma/utils@4.0.0 graphology@0.26.0 graphology-layout-forceatlas2@0.10.1 graphology-types@0.24.8'`
Expected: all five appear in `web/package.json` `dependencies` without `^`. `@falkordb/canvas` is still there; Task 3 removes it.

- [ ] **Step 2: Write the failing tests** (`memoryGraphLayout.test.ts`)

```ts
const clique = (p: string) => ['1', '2', '3', '4', '5'].map((n) => `${p}${n}`)
const input = (): LayoutInput => {
  const ids = [...clique('a'), ...clique('b')]
  const edges: [string, string][] = []
  for (const g of ['a', 'b']) for (const s of clique(g)) for (const t of clique(g)) if (s < t) edges.push([s, t])
  edges.push(['a1', 'a1'], ['a1', 'a2']) // a self-loop and a parallel edge
  return { nodes: ids.map((id) => ({ id, ...seedPosition(id, 10) })), edges }
}

it('is deterministic for the same input', () => {
  expect(computeLayout(input(), 100)).toEqual(computeLayout(input(), 100))
})
it('gives every node a finite position', () => {
  const pos = computeLayout(input(), 100)
  expect(Object.keys(pos).sort()).toEqual(input().nodes.map((n) => n.id).sort())
  for (const p of Object.values(pos)) { expect(Number.isFinite(p.x)).toBe(true); expect(Number.isFinite(p.y)).toBe(true) }
})
it('pulls connected nodes closer than unconnected ones', () => {
  const pos = computeLayout(input(), 200)
  const mean = (pairs: [string, string][]) => pairs.reduce((s, [u, v]) => s + Math.hypot(pos[u].x - pos[v].x, pos[u].y - pos[v].y), 0) / pairs.length
  const within = clique('a').flatMap((u) => clique('a').filter((v) => u < v).map((v) => [u, v] as [string, string]))
  const across = clique('a').flatMap((u) => clique('b').map((v) => [u, v] as [string, string]))
  expect(mean(within)).toBeLessThan(mean(across))
})
it('returns nothing for an empty graph', () => { expect(computeLayout({ nodes: [], edges: [] }, 100)).toEqual({}) })
it('uses fewer iterations for bigger graphs, never none', () => {
  expect(layoutIterations(10)).toBeGreaterThanOrEqual(layoutIterations(5000))
  expect(layoutIterations(100000)).toBeGreaterThan(0)
})
```

- [ ] **Step 3: Run the tests to verify they fail**

Run: `loom job run -d "vitest layout" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/memoryGraphLayout.test.ts'`
Expected: FAIL, because the module does not exist.

- [ ] **Step 4: Implement `memoryGraphLayout.ts` and the worker**

- `computeLayout` builds `new Graph({ multi: true, allowSelfLoops: true })` from `graphology`, adding nodes in input order with their seeds. It runs `forceAtlas2(graph, { iterations, settings: { ...forceAtlas2.inferSettings(graph), barnesHutOptimize: true } })` from `graphology-layout-forceatlas2` and returns the positions.
- `layoutIterations(n)` starts at `n <= 500 ? 500 : n <= 2000 ? 300 : 150`. Task 6's dense-graph check may tune these values.
- The worker calls `computeLayout` and posts the response. Type `self` locally, so `tsc -b` passes without adding the `webworker` lib to the app's tsconfig.
- The header comment says only the worker imports this module, so ForceAtlas2 stays out of every main-thread chunk.

- [ ] **Step 5: Run the tests to verify they pass, then typecheck and lint**

Run: the Step 3 command, then `loom job run -d "web typecheck+lint" -- nix develop -c sh -c 'cd web && npm run typecheck && npm run lint'`
Expected: PASS; both checks exit 0.

- [ ] **Step 6: Commit**

```bash
git add web/package.json web/package-lock.json web/src/utils/memoryGraphLayout.ts web/src/utils/memoryGraphLayout.test.ts web/src/workers/memoryGraphLayout.worker.ts
git commit -m "[ADEVT-386] Sigma and Graphology dependencies; ForceAtlas2 layout in a worker"
```

---

### Task 3: The Sigma canvas

**Files:**
- Rewrite: `web/src/components/repositories/memories/MemoryGraphCanvas.tsx`
- Modify: `web/src/components/repositories/memories/MemoryGraphView.tsx`, `web/src/utils/memoryGraph.ts`, `web/src/utils/memoryGraph.test.ts`, `web/package.json`, `web/package-lock.json`, `web/src/i18n/*.json`, `test/e2e/tests/projects/memory-graph.spec.ts`
- Modify only if needed: `test/e2e/playwright.config.ts`

**Interfaces:**
- Consumes: everything Task 1 produces; `LayoutRequest`, `LayoutResponse`, `layoutIterations` (Task 2, type-only imports apart from `layoutIterations`); `GraphColors`, `VisibleGraph` (`memoryGraph.ts`).
- Produces:
  ```ts
  // MemoryGraphCanvas.tsx (default export, lazy-loaded)
  export interface MemoryGraphCanvasProps {
    graph: MemoryGraph
    visible: VisibleGraph
    colors: GraphColors
    selected: Focus
    /** Changes when the filters change; the camera refits to the visible nodes then. */
    fitKey: string
    label: string
    onFactClick: (factId: string) => void
    onEntityClick: (entityId: string) => void
    onBackgroundClick: () => void
  }
  /** Read-only, on the canvas container element as `memoryGraph`; for the E2E spec. */
  export interface MemoryGraphTestHandle {
    /** The first layout has been applied and the camera is not animating. */
    ready(): boolean
    /** Layouts applied since mount (a dropped, stale result doesn't count). */
    layoutCount(): number
    /** The node's position in pixels from the container's top-left, or null if unknown or hidden. */
    viewportPoint(entityName: string): Point | null
    /** The node's position in graph space, or null if unknown. */
    graphPosition(entityName: string): Point | null
    /** Names of the focused entities, sorted (Task 4; [] until then). */
    focusedEntities(): string[]
  }
  ```
  New i18n key: `memories.graph.layingOut` = `"Laying out the graph…"`.

- [ ] **Step 1: Update the E2E spec first (the failing test)**

In `memory-graph.spec.ts`:
- Add helpers that evaluate on `page.getByLabel('Memory graph')`, read its `memoryGraph` property, and declare the handle's shape inline (as `clickNode` does today for the old element's API): `graphPosition(page, name)`, `layoutCount(page)`, `focusedEntities(page)` and `viewportPoint(page, name)`, each returning the handle method's result.
- Add `waitReady(page)` = `expect.poll(() => <handle>.ready(), { timeout: 20_000 }).toBe(true)`.
- Rewrite `clickNode` to call `waitReady`, take `viewportPoint(name)`, add the container's bounding box, and click.
- In the first test, after `reloadUntilSummary(page, '5 entities · 3 facts')`:
  ```ts
  await waitReady(page)
  const before = await graphPosition(page, 'tests')
  // …after unticking Show invalidated and its summary assertion:
  expect(await graphPosition(page, 'tests')).toEqual(before)
  // …after selecting db-setup.md and its summary assertion:
  expect(await graphPosition(page, 'tests')).toEqual(before)
  await page.evaluate(() => document.documentElement.classList.toggle('dark'))
  expect(await graphPosition(page, 'tests')).toEqual(before)
  expect(await layoutCount(page)).toBe(1)
  ```
- In the "version written after the repository caught up" test, call `waitReady` after the `4 entities · 2 facts` assertion. After the `6 entities · 3 facts` assertion, add `expect(await layoutCount(page)).toBe(1)`, since the new fact is merged, not laid out again.
- In the chunk-failure part, keep the `**/assets/MemoryGraphCanvas-*.js` glob. If the build names or splits chunks so it no longer matches exactly the canvas's own chunk, adjust the glob; aborting the match must still show the error and Retry.
- Add a step to the "Show in graph" test: right after the view opens, before `waitReady`, click the sidebar's MEMORY.md row (leaving the view mid-layout), then `page.goBack()`. Assert the summary still reads `4 entities · 2 facts` and no `pageerror` fired (`page.on('pageerror')` collected into an array, expected empty).

- [ ] **Step 2: Write the canvas, view and model changes**

The canvas:
- **Mount:** create a `MultiDirectedGraph` (`graphology`) and `new Sigma(graph, container, …)` once. Settings: `allowInvalidContainer: true`, `renderEdgeLabels: true`, `enableEdgeEvents: true`, and the label font from `getComputedStyle(document.body).fontFamily`.
  - Edge primitives (`sigma/rendering`): `pathLine()`, `pathCurved()`, `pathLoop()`, `extremityArrow()`, `layerPlain()` and `layerDashed()`.
  - Styles: `path: 'straight'`, `parallelPath: 'curved'`, `selfLoopPath: 'loop'`, `head: 'arrow'`.
  - Node size from the `size` attribute, label from `label`.
  - Edge colour by the `status` attribute: `colors.link`, `colors.invalidLink` or `colors.olderLink`. Dashed only when `invalid`.
  - Edge label (`label` = relation) with `labelVisibility: 'hidden'`.
  - Node `labelVisibility: 'auto'`; label colour `colors.foreground`.
  - Custom state `hidden` on nodes and edges, styled `visibility: 'hidden'`.
  - Style functions read colours from a ref, so a theme change only needs a refresh.
  - Check every option name against Sigma 4.0.6 (Context7 `/websites/sigmajs`, and `web/node_modules/sigma`'s types). If a name differs, use the real one and keep the behaviour.
- **First data:** post a `LayoutRequest` to a module worker (`new Worker(new URL('../../../workers/memoryGraphLayout.worker.ts', import.meta.url), { type: 'module' })`).
  - The nodes are `graphModel(graph)`'s nodes with `seedPosition(id, 10 * Math.sqrt(nodeCount))`, its edges as pairs, and `layoutIterations(nodeCount)` iterations.
  - Request IDs increase. A response whose ID isn't the latest is dropped, and if `graph` changes before the first layout lands, a new request replaces the old.
  - When the latest response arrives: add the nodes with their positions, add the edges, apply visibility, fit the camera to the visible nodes, and add 1 to `layoutCount`.
  - Until then, show a spinner over the container, labelled with `memories.graph.layingOut`.
- **Later data:** `diffModels(lastModel, graphModel(graph))`.
  - Drop edges, then nodes. Add new nodes at `placeNear(id, positionsOfPlacedNeighbours, jitter, 10 * Math.sqrt(nodeCount))`, where `jitter` is 5% of the current graph's bounding-box diagonal.
  - Merge updated attributes, keeping `x`/`y`. Add new edges, re-apply visibility, refresh.
  - No layout and no camera move.
- **`visible` change:** `visibleIds(visible)`, then `setNodeState`/`setEdgeState` `{ hidden }` for every item, then `refresh({ skipIndexation: true })`.
- **`fitKey` change** (not the first render): `fitViewportToNodes(renderer, [...visible entity IDs], { animate: true })` from `@sigma/utils`.
- **`colors` change:** update the ref, set the container's background to `colors.background`, refresh.
- **Events:** `clickNode` calls `onEntityClick(node)`, `clickEdge` calls `onFactClick(edge)`, `clickStage` calls `onBackgroundClick()`. Handlers go through a ref, as today.
- **Resize:** a `ResizeObserver` on the container resizes and refreshes the renderer.
- **Unmount:** terminate the worker, kill the renderer, disconnect the observer, and delete the handle. A late worker message after unmount does nothing.
- **Test handle:** `MemoryGraphTestHandle`, assigned to the container element as `memoryGraph`. `viewportPoint` uses `renderer.graphToViewport` on the node's display position. `ready` is false while the camera animates.
- **Container:** keeps `role="img"`, `aria-label={label}` and today's `h-[60vh] min-h-80 w-full overflow-hidden rounded-lg`.

The view:
- Replace its local `Selection` type with `Focus`. Drop `toCanvasData`.
- Pass `graph`, `visible`, `colors`, `selected` and `fitKey = \`${file}|${showInvalid}|${showOlder}\``.
- Everything else stays.

`memoryGraph.ts`: delete `toCanvasData`, the `@falkordb/canvas` type import and the header's mention of it. `memoryGraph.test.ts`: delete the `toCanvasData` block.

`package.json`: remove `@falkordb/canvas` with `npm uninstall` through `loom job run`, as in Task 2 Step 1.

i18n: add `memories.graph.layingOut` to all nine locale files.

- [ ] **Step 3: Unit gates**

Run: `loom job run -d "web unit+lint+typecheck" -- nix develop -c sh -c 'cd web && npx vitest run && npm run lint && npm run typecheck'`
Expected: all exit 0.

- [ ] **Step 4: Run the graph spec in its own Docker stack**

Follow `docs/claude/e2e-one-spec-docker.md` with `C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-adevt386"`. Run each command through `loom job run --mem 4 -d "<what>" -- sh -c '<cmd>'` in the foreground, ending with `$R --project=chromium --no-deps tests/projects/memory-graph.spec.ts`. Keep the stack up for Tasks 4 and 5 (rebuild `web` and `playwright` as that guide says).
Expected: all five tests pass.

If the handle never becomes ready, or the page logs a WebGL2 or context error, Chromium has no WebGL2. Add `launchOptions: { args: ['--enable-unsafe-swiftshader', '--use-angle=swiftshader'] }` to the top-level `use` in `test/e2e/playwright.config.ts`, rebuild `playwright` and rerun. If it still fails, **stop and report BLOCKED**: no fallback renderer, no image change.

- [ ] **Step 5: Commit**

```bash
git add web/src/components/repositories/memories/MemoryGraphCanvas.tsx web/src/components/repositories/memories/MemoryGraphView.tsx web/src/utils/memoryGraph.ts web/src/utils/memoryGraph.test.ts web/package.json web/package-lock.json web/src/i18n/ test/e2e/tests/projects/memory-graph.spec.ts
# plus test/e2e/playwright.config.ts if Step 4 changed it
git commit -m "[ADEVT-386] Draw the memory graph with Sigma.js and Graphology"
```

---

### Task 4: Hover and selection focus

**Files:**
- Modify: `web/src/components/repositories/memories/MemoryGraphCanvas.tsx`, `web/src/utils/memoryGraph.ts`, `web/src/utils/memoryGraph.test.ts`, `test/e2e/tests/projects/memory-graph.spec.ts`

**Interfaces:**
- Consumes: `activeFocus`, `focusSet`, `Focus` (Task 1); the canvas and handle (Task 3).
- Produces: `GraphColors.faded: string`, with LIGHT `'#e5e7eb'` (gray-200) and DARK `'#374151'` (gray-700). `focusedEntities()` on the handle now reports the focus.

- [ ] **Step 1: Write the failing tests**

Vitest, in the `graphColors` block of `memoryGraph.test.ts`:
```ts
it('fades towards the background in each theme', () => {
  for (const t of ['light', 'dark'] as const) {
    const c = graphColors(t)
    expect(c.faded).not.toBe(c.background)
    expect(c.faded).not.toBe(c.node)
  }
})
```

E2E, in "older facts and the entity detail panel", right after the `clickNode(page, 'tests')` block and before `const items = …`. Hovering doesn't change the selection, so the panel assertions after it still hold. Add a `hoverNode(page, name)` helper beside `clickNode`, doing a `page.mouse.move` to the same point.
```ts
expect(await focusedEntities(page)).toEqual(['run on a worktree DB', 'tests', 'use the dev DB'])
await hoverNode(page, 'quotes')
await expect.poll(() => focusedEntities(page)).toEqual(['double', 'quotes'])
await page.mouse.move(0, 0) // off the canvas
await expect.poll(() => focusedEntities(page)).toEqual(['run on a worktree DB', 'tests', 'use the dev DB'])
expect(await layoutCount(page)).toBe(1)
```

- [ ] **Step 2: Run them to verify they fail**

Run: `loom job run -d "vitest memoryGraph" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/memoryGraph.test.ts'`. Then the graph spec, as in Task 3 Step 4, after rebuilding `web` and `playwright`.
Expected: the `faded` case fails, and the E2E fails at the first `focusedEntities` assertion with `[]`.

- [ ] **Step 3: Implement focus**

- Track the hovered node from `enterNode`/`leaveNode` in a ref.
- On a hover change, a `selected` change or a `visible` change, compute `focusSet(visible, activeFocus(hovered, selected))`.
- Set custom states: `focused` on nodes and edges, `hasFocus` on the graph. Then `refresh({ skipIndexation: true })`.
- Styles: with `hasFocus`, an unfocused visible node or edge takes `colors.faded` and its node label is hidden. A focused node or edge draws on a top depth layer (`primitives.depthLayers`), with node `labelVisibility: 'visible'` and edge `labelVisibility: 'visible'`. Edge labels get `labelColor: colors.foreground` and `labelBackgroundColor: colors.background`.
- `focusedEntities()` returns the focused entities' names, sorted.

- [ ] **Step 4: Run the tests to verify they pass**

Run: the Step 2 commands, then the Task 3 Step 3 unit gates.
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/components/repositories/memories/MemoryGraphCanvas.tsx web/src/utils/memoryGraph.ts web/src/utils/memoryGraph.test.ts test/e2e/tests/projects/memory-graph.spec.ts
git commit -m "[ADEVT-386] Graph: highlight an entity's neighbourhood on hover and selection"
```

---

### Task 5: Find entity

**Files:**
- Create: `web/src/components/repositories/memories/MemoryGraphSearch.tsx`
- Modify: `web/src/components/repositories/memories/MemoryGraphView.tsx`, `web/src/components/repositories/memories/MemoryGraphCanvas.tsx`, `web/src/i18n/*.json`, `test/e2e/tests/projects/memory-graph.spec.ts`

**Interfaces:**
- Consumes: `searchEntities` (Task 1); the canvas props (Task 3).
- Produces:
  ```ts
  export function MemoryGraphSearch(props: { entities: MemoryGraphEntity[]; disabled: boolean; onSelect: (entityId: string) => void }): JSX.Element
  // MemoryGraphCanvasProps gains:
  focusRequest: { entityId: string; seq: number } | null
  ```
  New i18n keys: `memories.graph.find` = `"Find entity"`, `memories.graph.findPlaceholder` = `"Entity name"`, `memories.graph.noEntityMatch` = `"No matching entities"`.

- [ ] **Step 1: Write the failing E2E test**

Put it in the first test, after the `Graph details` hint assertion that follows the `db-setup.md` filter, and before the chunk-failure part. Two entities are visible there: `tests` and `run on a worktree DB`. A search changes the selection, so this doesn't go in the detail-panel test.
```ts
const details = page.getByRole('complementary', { name: 'Graph details' })
const find = page.getByRole('combobox', { name: 'Find entity' })
await find.fill('zzz')
await expect(page.getByText('No matching entities')).toBeVisible()
await find.fill('work')
await page.getByRole('option', { name: 'run on a worktree DB', exact: true }).click()
await expect(details.getByRole('heading', { name: 'run on a worktree DB', exact: true })).toBeVisible()
await expect.poll(() => focusedEntities(page)).toEqual(['run on a worktree DB', 'tests'])
```
The stub (`test/e2e/stubs/graphiti/server.mjs`) makes the line `- tests: run on a worktree DB` a fact from entity `tests` to entity `run on a worktree DB`. The spec's `WORKTREE_DB` constant is the whole line, not an entity name.

- [ ] **Step 2: Run it to verify it fails**

Run: rebuild `playwright`, then the graph spec, as in Task 3 Step 4.
Expected: FAIL; there is no `Find entity` combobox.

- [ ] **Step 3: Implement**

- `MemoryGraphSearch` follows `web/src/components/ui/WorkItemPicker.tsx`'s keyboard and click-outside pattern, with no query or debounce.
  - The `<input>` has `role="combobox"`, `aria-expanded`, `aria-controls` and an `id` tied to a `<label>` reading `memories.graph.find`.
  - Results are `searchEntities(entities, query, 10)` in a `role="listbox"` of `role="option"` buttons, keyed by ID.
  - Enter picks the highlighted option, or the first when none is highlighted. Choosing one sets the input to the name, closes the list and calls `onSelect(id)`.
  - It shows `memories.graph.noEntityMatch` when the trimmed query is non-empty and nothing matches.
- The view puts it in the toolbar, with `entities={visible.entities}` and `disabled` until a graph is drawn. `onSelect` calls `setSelected({ kind: 'entity', id })` and bumps a `focusRequest` `{ entityId: id, seq: prev.seq + 1 }`.
- On a new `focusRequest.seq` for a visible node, the canvas animates the camera to the node's display position. It zooms in to at most ratio `0.3`, keeping the current ratio if it is already closer, with a duration of 500 ms.
- i18n: add the three keys to all nine locale files.

- [ ] **Step 4: Run the tests to verify they pass**

Run: the Task 3 Step 3 unit gates; rebuild `web` and `playwright`; run the graph spec.
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/components/repositories/memories/MemoryGraphSearch.tsx web/src/components/repositories/memories/MemoryGraphView.tsx web/src/components/repositories/memories/MemoryGraphCanvas.tsx web/src/i18n/ test/e2e/tests/projects/memory-graph.spec.ts
git commit -m "[ADEVT-386] Graph: find an entity by name"
```

---

### Task 6: Docs, bundle and dense-graph measurements

**Files:**
- Modify: `docs/ARCHITECTURE.md` (the memory graph bullet), `docs/claude/lazy-chunk-load-failure.md` (its canvas-package reference), `RELEASE_NOTES.md` (Unreleased)
- Modify, only if the iteration counts need tuning: `web/src/utils/memoryGraphLayout.ts`
- Throwaway, never committed: a dense-graph spec, and the `main` build tree under `/tmp`

**Interfaces:**
- Consumes: the test handle (Task 3); `layoutIterations` (Task 2).
- Produces: a report of the numbers below, returned to the controller for the closing comment on ADEVT-386.

- [ ] **Step 1: Docs**

- `ARCHITECTURE.md`: the memory graph bullet names Sigma.js and Graphology instead of `@falkordb/canvas`, and mentions the ForceAtlas2 layout worker.
- `lazy-chunk-load-failure.md`: replace the canvas-package reference.
- `RELEASE_NOTES.md` (Unreleased): one entry covering the new renderer, hover focus, Find entity, and filters that keep positions.
- If Task 3 needed Chromium flags, add a line to `docs/claude/e2e-one-spec-docker.md`'s Traps saying why.

Run: `loom job run -d "lint-docs" -- nix develop -c make lint-docs`. Expected: exit 0.

- [ ] **Step 2: Bundle check**

- Build `main`: `git archive main | tar -x -C /tmp/adevt386-main`, then `npm ci && npx vite build` in its `web/`.
- Build the branch: `npx vite build` in `web/`.
- Both through `loom job run`.
- Record: the entry chunk's raw and gzip size on each; the gzip size of the canvas chunk (`MemoryGraphCanvas-*.js`) and of the worker chunk; and confirm with `grep -l` over `dist/assets` that no chunk but those two contains Sigma, Graphology or ForceAtlas2 code.
Expected: the entry chunk grows by no more than the search field's own code.

- [ ] **Step 3: Dense-graph check**

Write a throwaway spec at `test/e2e/tests/projects/zz-dense-graph.spec.ts`. Delete it after the run; it never goes in a commit.
- It creates a repository as the graph spec does, with one memory file so facts are on.
- It routes `**/memories/graph` to a generated response shaped like `MemoryGraph`: (a) 1,800 entities and 5,038 facts, and (b) 5,000 entities and 20,000 facts. Entity degrees are skewed (a few hubs), with a mix of statuses and some parallel facts and self-loops.
- For each, it records the time from navigation to `ready()`, and frame intervals from a `requestAnimationFrame` loop during a scripted drag and ten wheel zooms.

Run it in the Task 3 stack. If (a) takes more than 3 seconds to become `ready()`, lower `layoutIterations`' counts until it fits, rerun the graph spec and the layout tests, and commit that change alone (`[ADEVT-386] Tune the graph layout's iteration counts`).

- [ ] **Step 4: Tear down and report**

Run `$C down -v --rmi local --remove-orphans` for the `weaver-e2e-adevt386` project. Remove `/tmp/adevt386-main` and the throwaway spec.

Report: the entry and chunk sizes against ADEVT-385's 62 KB gzip canvas chunk, the layout times, the frame-interval median and p95 for (a) and (b), the iteration counts used, and whether Chromium flags were needed. Note that headless software WebGL understates a real GPU.

- [ ] **Step 5: Commit the docs**

```bash
git add docs/ARCHITECTURE.md docs/claude/lazy-chunk-load-failure.md RELEASE_NOTES.md
# plus docs/claude/e2e-one-spec-docker.md if Step 1 changed it
git commit -m "[ADEVT-386] Docs: memory graph on Sigma.js and Graphology"
```

Final gate (controller, after Task 6): the full `make test-web`, then the full `make test-e2e` with `loom job submit --lock weaver-e2e --mem 4`.

---

### Task 7: Pan and hover without full restyles (added during execution, ruling R4)

Task 6's dense-graph check, run headless with software WebGL, found:
- Wheel zoom is smooth at 1,800 entities / 5,038 facts (frame p95 16.7 ms), so drawing the scene fits in a frame.
- Drag p95 is 130–170 ms and hover p95 170–200 ms at that size, rising to 430 ms and 650 ms at 5,000 / 20,000.

Task 4's profile: each change of hovered node restyles every node and edge (~13–14 ms of script, plus native buffer work). That happens because every style value is a function, which makes Sigma 4.0.6 class all styles as graph-state dependent. Sigma's own `isHovered` then flips the graph state `hasHovered` on each node enter/leave, and with `hasFocus` flipping as well, `refreshState` restyles everything. A drag that crosses nodes pays that on every crossing. This works against the spec's "Pan and zoom stay smooth on a graph with tens of thousands of edges".

**Files:**
- Modify: `web/src/components/repositories/memories/MemoryGraphCanvas.tsx`
- Modify, if the theme colours move into attributes or rules: `web/src/utils/memoryGraph.ts` and its test
- Throwaway, never committed: a dense-graph spec, as in Task 6 Step 3

**Interfaces:**
- Consumes: the canvas, focus and test handle from Tasks 3–5.
- Produces: no new exports. The canvas's behaviour, props and test handle are unchanged.

- [ ] **Step 1: Confirm the cause.** In the throwaway dense spec (1,800 / 5,038), measure drag frame intervals over an empty region versus across nodes, and the script time per hover change. Record both.
- [ ] **Step 2: Make the styles item-state dependent.**
  - No style value is a function. Use attribute bindings and `whenState`/`whenData` rules.
  - Fading becomes a per-item custom state (`faded`) that `syncFocus` sets by diff, beside `focused`. A hover move from one neighbourhood to another then touches only the items whose state changes. Entering or leaving focus from nothing may still touch every visible item once.
  - Theme colours reach the styles without function values. Options: per-theme attributes set on a theme change (a one-time pass), or replacing the styles on a theme change if 4.0.6 allows it; check the installed sources. A theme change may cost one full pass.
- [ ] **Step 3: No hover focus while the stage is dragged.** While the user drags the stage (pointer down on the stage until up), ignore `enterNode`/`leaveNode` for focus. Recompute focus on release. Sigma's own `isHovered` must then cost only the hovered item (it will, once no style is graph-state dependent).
- [ ] **Step 4: Gates.** The web unit gates (vitest, lint, typecheck), and `tests/projects/memory-graph.spec.ts` in a fresh `weaver-e2e-adevt386` stack (Task 3 Step 4's procedure; Task 6 tore the old one down). The spec's focus, hover, search, theme-toggle and position assertions must all still pass.
- [ ] **Step 5: Re-measure.** Rerun the Step 1 measurements on 1,800 / 5,038 and 5,000 / 20,000: drag, hover and zoom frame-interval median and p95, plus script time per hover change.
  - Target at 1,800 / 5,038: drag p95 no more than twice zoom's p95, and at most 5 ms of script per hover move between neighbourhoods.
  - If headless software WebGL can't reach the target, report the numbers and the remaining cost's cause.
  - Tear the stack down, delete the throwaway spec, and remove the scratch files.
- [ ] **Step 6: Commit.** `[ADEVT-386] Graph: restyle only changed items on hover and pan`. Stage `MemoryGraphCanvas.tsx`, plus `memoryGraph.ts` and its test if changed.
