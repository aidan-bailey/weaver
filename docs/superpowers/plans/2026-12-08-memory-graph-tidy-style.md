# Memory Graph Tidy, Clustered Look Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Restyle the memories page's Sigma.js Graph view so the overview reads as coloured islands of related entities around named hubs, with visible directed links, readable names and relation labels, and a hover that visibly focuses.

**Architecture:** The layout worker detects clusters (Louvain), lays out each main component with cluster-weighted ForceAtlas2, packs small components into a block to the right, and removes overlaps; it returns positions and clusters. The canvas turns clusters into stable palette slots, paints nodes and links from them per theme, and drives every look change through item states (`focused`, `faded`, `hidden`, plus new `anchor` and `zoomed`), never a function-valued style.

**Tech Stack:** React 19 + TypeScript, Vite module worker, Sigma 4.0.6, Graphology 0.26.0, graphology-layout-forceatlas2 0.10.1, new: graphology-communities-louvain 2.0.2, graphology-layout-noverlap 0.4.2, @sigma/node-border 4.0.0; Vitest; Playwright.

**Spec:** `docs/superpowers/specs/2026-12-08-memory-graph-tidy-style-design.md`

## Global Constraints

- Pins are exact in `web/package.json`: `sigma` 4.0.6, `graphology` 0.26.0, `graphology-layout-forceatlas2` 0.10.1 (unchanged); add `graphology-communities-louvain` 2.0.2, `graphology-layout-noverlap` 0.4.2, `@sigma/node-border` 4.0.0.
- No function-valued Sigma style anywhere: colours come from item attributes, everything state-dependent from `whenState` on item states (`web/CLAUDE.md`; `docs/claude/sigma-v4-styles-and-headless-perf.md`).
- Only the worker imports values from `web/src/utils/memoryGraphLayout.ts`; the canvas imports types from it. Louvain, noverlap and ForceAtlas2 stay out of every main-thread chunk.
- The layout is deterministic: the same input gives the same positions and clusters.
- Unit tests only for pure, client-free modules (`*.test.ts` beside the source, no DOM). Behaviour a user sees is tested in `test/e2e/tests/projects/memory-graph.spec.ts` through the canvas's test handle, which stays read-only.
- The existing guarantees stay green: the canvas never remounts on a filter or theme change, nothing is laid out again on either, a merged node leaves existing ones in place (≤ 1 px), a fit to one node centres it (< 3 px).
- No new UI strings (if one appears, it goes in all nine locales under `web/src/i18n/`).
- Commits: message starts `[ADEVT-386]`; never a `Co-Authored-By` trailer (the commit-msg hook rejects it); stage by path, never `git add -A`/`.`/`commit -a`.
- Tooling on this machine: mise is not installed; run Node and npm through the flake, and anything that builds or tests through loom's queue in the foreground, from the worktree root `$WT` (`/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-386-memory-graph-view_18ef39a1afe68700`):
  - one Vitest file: `loom job run -d "<what>" -- nix develop "$WT" -c sh -c 'cd web && npx vitest run src/utils/<file>.test.ts'`
  - frontend gate: `loom job run -d "<what>" -- nix develop "$WT" -c make test-web`
  - one E2E spec: follow `docs/claude/e2e-dev-server.md`, with compose project `weaver-e2e-adevt386`.

## Review Focus

1. A graph whose clusters are all too small to colour (many tiny clusters): every node and link takes the neutral colours and nothing breaks. Pinned in Task 3 (`assignClusterSlots` returns no slots) and Task 4 (`linkKind` with null slots is `cross`).
2. A theme switch after the first layout: nodes take the new theme's palette shade, borders and label backings follow, and nothing is laid out again. Pinned in Task 5's E2E (node colour changes with the theme, `layoutCount` unchanged).
3. Hovering a hub with many neighbours: only the hovered entity's name is forced on; neighbours follow the density rule. Pinned in Task 5 (`focusAnchors` unit test; E2E name visibility of hovered vs neighbour).
4. Zooming past the threshold while a node is hovered, then leaving: its relation labels stay visible during the hover and fall back to the zoom rule after. Pinned in Task 5's E2E.
5. A backfill merge adding an entity next to coloured ones: it joins its neighbours' cluster, and no existing node changes colour or moves. Pinned in Task 3 (`adoptCluster`) and Task 5's E2E (existing node's colour unchanged across the merge).

---

### Task 1: Node radius, components and the small-component block

**Files:**
- Create: `web/src/utils/memoryGraphPacking.ts`, `web/src/utils/memoryGraphPacking.test.ts`
- Modify: `web/src/utils/memoryGraphModel.ts` (replace `entitySize`, `MIN_NODE_SIZE`, `MAX_NODE_SIZE`; add `facts` to `EntityAttrs`), `web/src/utils/memoryGraphModel.test.ts`

**Interfaces:**
- Produces, in `memoryGraphModel.ts`:
  - `nodeRadius(facts: number): number` = `Math.min(14, 2 + Math.sqrt(facts))` (px)
  - `EntityAttrs` = `{ label: string; size: number; facts: number }`; `graphModel` sets `size: nodeRadius(facts)` and `facts` (a self-loop counts once, as today)
- Produces, in `memoryGraphPacking.ts` (pure; imports only `Point` from `memoryGraphModel`):
  - `interface View { width: number; height: number }`, `DEFAULT_VIEW: View = { width: 1200, height: 600 }`, `STAGE_PADDING = 30`, `MAIN_COMPONENT_MIN = 12`
  - `interface Box { minX: number; minY: number; maxX: number; maxY: number }`
  - `usableView(view: View): View` — a 0×0 (or non-finite) view is `DEFAULT_VIEW`; then each side minus `2 * STAGE_PADDING`, at least 1
  - `connectedComponents(ids: string[], edges: [string, string][]): string[][]` — undirected; IDs sorted within each; components biggest first, ties by first ID
  - `splitComponents(components: string[][]): { main: string[][]; small: string[][] }` — the first (largest) is always main; any other with ≥ `MAIN_COMPONENT_MIN` entities is main
  - `boxOf(positions: Record<string, Point>, ids: string[]): Box`
  - `unitPerPixel(box: Box, view: View): number` — graph units per pixel at the fitted zoom: `max(width / usable.width, height / usable.height)`, with a zero extent counted as 1
  - `placeMainRow(main: string[][], positions: Record<string, Point>): Record<string, Point>` — returns shifted copies: components side by side left to right in the given order, top edges aligned, each gap 4% of the larger extent of the component to its left
  - `packBlock(small: string[][], radiusPx: (id: string) => number, unit: number, main: Box): Record<string, Point>` — the spec's block (Sigma's y axis points up)

- [ ] **Step 1: Write the failing tests**

In `memoryGraphModel.test.ts`, replace the `entitySize` suite:

```ts
describe('nodeRadius', () => {
  it('grows with the square root of the fact count and caps at 14', () => {
    expect(nodeRadius(0)).toBe(2)
    expect(nodeRadius(1)).toBe(3)
    expect(nodeRadius(9)).toBe(5)
    expect(nodeRadius(100)).toBe(12)
    expect(nodeRadius(10_000)).toBe(14)
  })
})
```

and in the `graphModel` suite assert a node's `facts` (a self-loop counted once) and `size === nodeRadius(facts)`.

`memoryGraphPacking.test.ts`:

```ts
describe('usableView', () => {
  it('falls back to 1200×600 for a 0×0 container, then takes off the stage padding', () => {
    expect(usableView({ width: 0, height: 0 })).toEqual({ width: 1140, height: 540 })
    expect(usableView({ width: 1300, height: 620 })).toEqual({ width: 1240, height: 560 })
  })
})
describe('connectedComponents', () => {
  it('groups undirected, biggest first, ids sorted, an isolated id alone', () => {
    expect(connectedComponents(['e', 'a', 'c', 'b', 'd'], [['b', 'a'], ['c', 'b'], ['d', 'e']]))
      .toEqual([['a', 'b', 'c'], ['d', 'e']])
    expect(connectedComponents(['x'], [])).toEqual([['x']])
  })
})
describe('splitComponents', () => {
  it('always counts the largest as main, others from 12 entities', () => {
    const of = (n: number, p: string) => Array.from({ length: n }, (_, i) => `${p}${String(i).padStart(2, '0')}`)
    expect(splitComponents([of(5, 'a'), of(2, 'b')])).toEqual({ main: [of(5, 'a')], small: [of(2, 'b')] })
    expect(splitComponents([of(20, 'a'), of(12, 'b'), of(11, 'c')]))
      .toEqual({ main: [of(20, 'a'), of(12, 'b')], small: [of(11, 'c')] })
  })
})
describe('packBlock', () => {
  // unit 2: one pixel is two graph units; the main row spans x 0..400, y 0..300
  const main = { minX: 0, minY: 0, maxX: 400, maxY: 300 }
  const r = (id: string) => (id.startsWith('h') ? 6 : 3)
  const small = [['h1', 'p2', 'p3'], ['a1', 'a2'], ['s1']]
  const pos = packBlock(small, r, 2, main)
  it('places every entity right of the main row, starting 40 px out, inside its width', () => {
    const width = Math.max(0.3 * 400, 120 * 2)
    for (const p of Object.values(pos)) {
      expect(p.x).toBeGreaterThanOrEqual(400 + 40 * 2 - 1e-9)
      expect(p.x).toBeLessThanOrEqual(400 + 40 * 2 + width + 1e-9)
      expect(p.y).toBeLessThanOrEqual(300 + 1e-9)
    }
  })
  it('sets a pair 6 px apart edge to edge', () => {
    const d = Math.hypot(pos.a1.x - pos.a2.x, pos.a1.y - pos.a2.y)
    expect(d).toBeCloseTo((3 + 3 + 6) * 2)
  })
  it('overlaps nothing', () => {
    const ids = Object.keys(pos)
    for (const i of ids) for (const j of ids) {
      if (i < j) expect(Math.hypot(pos[i].x - pos[j].x, pos[i].y - pos[j].y)).toBeGreaterThanOrEqual((r(i) + r(j)) * 2 - 1e-9)
    }
  })
  it('wraps into rows going down', () => {
    const many = Array.from({ length: 40 }, (_, i) => [`s${i}`])
    const rows = new Set(Object.values(packBlock(many, () => 3, 2, main)).map((p) => p.y))
    expect(rows.size).toBeGreaterThan(1)
  })
})
describe('placeMainRow', () => {
  it('sets components side by side without overlapping boxes, the first leftmost', () => {
    const positions = { a: { x: 0, y: 0 }, b: { x: 100, y: 50 }, c: { x: 0, y: 0 }, d: { x: 10, y: 10 } }
    const placed = placeMainRow([['a', 'b'], ['c', 'd']], positions)
    const first = boxOf(placed, ['a', 'b'])
    const second = boxOf(placed, ['c', 'd'])
    expect(second.minX).toBeGreaterThan(first.maxX)
    expect(second.maxY).toBeCloseTo(first.maxY)
  })
})
```

- [ ] **Step 2: Run both files and confirm they fail** (missing exports).

- [ ] **Step 3: Implement**

`nodeRadius` and the `EntityAttrs`/`graphModel` change in `memoryGraphModel.ts`; delete `entitySize`, `MIN_NODE_SIZE`, `MAX_NODE_SIZE` (grep `web/src` for other users and switch them to `nodeRadius`). `memoryGraphPacking.ts` as the Interfaces block says. `packBlock`, following the spec's step 3, in graph units with `px = unit`:
- `left = main.maxX + 40·unit`, `width = max(0.3·(main.maxX − main.minX), 120·unit)`, first row's top `y = main.maxY`, rows and items `10·unit` apart.
- One entity: a point at the cell's centre. A pair: side by side, centres `(r0 + r1 + 6)·unit` apart, cell `w = that + r0·unit + r1·unit`, `h = 2·max(r)·unit`. Three or more: on a circle of radius `ring = (2·maxR + 6)·unit · n / (2π) + maxR·unit`, cell `w = h = 2·ring + 2·maxR·unit`, entity `k` at angle `2πk/n`.
- Wrap to a new row when `x + w` passes `left + width` and the row isn't empty; a row's height is its tallest cell; rows go down (`y` decreases).

- [ ] **Step 4: Run both files and confirm they pass.**

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/memoryGraphPacking.ts web/src/utils/memoryGraphPacking.test.ts web/src/utils/memoryGraphModel.ts web/src/utils/memoryGraphModel.test.ts
git commit -m "[ADEVT-386] Graph: square-root node sizes, components and the small-group block" -- web/src/utils/memoryGraphPacking.ts web/src/utils/memoryGraphPacking.test.ts web/src/utils/memoryGraphModel.ts web/src/utils/memoryGraphModel.test.ts
```

(Stage any other file the `entitySize` switch touched, by path.)

---

### Task 2: Clustered, weighted layout in the worker

**Files:**
- Modify: `web/src/utils/memoryGraphLayout.ts`, `web/src/utils/memoryGraphLayout.test.ts`, `web/src/workers/memoryGraphLayout.worker.ts`, `web/package.json`, `web/package-lock.json`
- Modify (request only): `web/src/components/repositories/memories/MemoryGraphCanvas.tsx`

**Interfaces:**
- Consumes: Task 1's `nodeRadius`, `View`, `usableView`, `connectedComponents`, `splitComponents`, `boxOf`, `unitPerPixel`, `placeMainRow`, `packBlock`; `EntityAttrs.facts`.
- Produces, in `memoryGraphLayout.ts`:
  - `interface LayoutNode { id: string; x: number; y: number; facts: number }`
  - `interface LayoutInput { nodes: LayoutNode[]; edges: [string, string][]; view: View }`
  - `type LayoutPositions = Record<string, Point>`; `type LayoutClusters = Record<string, number>`
  - `interface LayoutResult { positions: LayoutPositions; clusters: LayoutClusters }`
  - `interface LayoutRequest { id: number; input: LayoutInput; iterations?: number }`
  - `interface LayoutResponse { id: number; positions: LayoutPositions; clusters: LayoutClusters }`
  - `INTER_CLUSTER_WEIGHT = 0.02`
  - `detectClusters(ids: string[], edges: [string, string][]): LayoutClusters`
  - `computeLayout(input: LayoutInput, iterations: number): LayoutResult`
  - `layoutIterations(nodeCount: number): number`

- [ ] **Step 1: Add the two packages**

`nix develop "$WT" -c sh -c 'cd web && npm install --save-exact graphology-communities-louvain@2.0.2 graphology-layout-noverlap@0.4.2'`; confirm both appear in `web/package.json` without a range prefix.

- [ ] **Step 2: Write the failing tests** (replace the `computeLayout` suite; keep `layoutIterations`'s)

```ts
// Two groups of 20 densely linked inside, one bridge between them.
function twoGroups(): LayoutInput {
  const ids = (p: string) => Array.from({ length: 20 }, (_, i) => `${p}${String(i).padStart(2, '0')}`)
  const a = ids('a'), b = ids('b')
  const edges: [string, string][] = []
  for (const g of [a, b]) for (let i = 0; i < g.length; i++) for (let j = i + 1; j < g.length; j += 3) edges.push([g[i], g[j]])
  edges.push([a[0], b[0]])
  const nodes = [...a, ...b].map((id) => ({ id, ...seedPosition(id, 100), facts: 3 }))
  return { nodes, edges, view: { width: 1300, height: 620 } }
}

describe('detectClusters', () => {
  it('finds the two groups, the same way every time', () => {
    const { nodes, edges } = twoGroups()
    const c = detectClusters(nodes.map((n) => n.id), edges)
    expect(new Set(nodes.filter((n) => n.id.startsWith('a')).map((n) => c[n.id])).size).toBe(1)
    expect(c.a00).not.toBe(c.b00)
    expect(detectClusters(nodes.map((n) => n.id), edges)).toEqual(c)
  })
})

describe('computeLayout', () => {
  it('is deterministic for the same input', () => {
    expect(computeLayout(twoGroups(), 200)).toEqual(computeLayout(twoGroups(), 200))
  })
  it('gives every node a finite position and a cluster', () => { /* every id of the input */ })
  it('lays the two groups out apart: each tighter than the gap between them', () => {
    // mean distance of a group's nodes to their centroid < 0.5 × distance between the two centroids
  })
  it('sets a small component to the right of the main one', () => {
    // twoGroups() plus nodes p1, p2 joined by one edge: both x > every a/b node's x
  })
  it('lays out a small graph through ForceAtlas2: connected nodes end closer than unconnected', () => {
    // 5 nodes, path n0-n1-n2-n3-n4 (one component): mean linked distance < mean unlinked distance
  })
  it('copes with a 0×0 view and returns nothing for an empty graph', () => {
    // { ...twoGroups(), view: { width: 0, height: 0 } } → finite positions;
    // { nodes: [], edges: [], view } → { positions: {}, clusters: {} }
  })
})
```

- [ ] **Step 3: Run it and confirm it fails.**

- [ ] **Step 4: Implement `detectClusters` and `computeLayout`**

`detectClusters`: an undirected simple `Graph` (Graphology) with the IDs added in sorted order and each non-loop edge merged; `louvain(graph, { rng, resolution: 1 })` from `graphology-communities-louvain`, `rng` a seeded generator (mulberry32 with seed 1, in this module). Returns the mapping as is.

`computeLayout`, in this order:
1. No nodes → `{ positions: {}, clusters: {} }`.
2. `clusters = detectClusters(...)`; split the components (Task 1).
3. Each main component: a multi graph with self-loops, nodes at their seeds, each edge `weight` 1 inside a cluster and `INTER_CLUSTER_WEIGHT` between; `forceAtlas2(g, { iterations, settings: { ...forceAtlas2.inferSettings(g), linLogMode: false, outboundAttractionDistribution: false, strongGravityMode: false, gravity: 1, scalingRatio: 1, slowDown: 1 + Math.log(n), barnesHutOptimize: n > 200, edgeWeightInfluence: 1 } })`.
4. `placeMainRow`; `unit = unitPerPixel(boxOf(main row), view)`; `packBlock(small, id => nodeRadius(facts(id)), unit, mainBox)`.
5. Two passes: `unit = unitPerPixel(boxOf(everything), view)`; per main component, `noverlap` (`graphology-layout-noverlap`) on a graph of its nodes with `size = (nodeRadius(facts) + 1.2) · unit`, `{ maxIterations: 150, settings: { margin: 0.6 · unit, ratio: 1, speed: 3, gridSize: 40 } }`; then `placeMainRow` again and `packBlock` again.
6. Return positions and clusters.

The worker posts `{ id, ...computeLayout(input, iterations ?? layoutIterations(input.nodes.length)) }`.

- [ ] **Step 5: Run the file and confirm it passes.**

- [ ] **Step 6: Tune `layoutIterations` against the budget**

With a throwaway script outside the repo (never committed), run `computeLayout` in Node through a loom job on synthetic planted-partition graphs of about 1,200 entities / 2,000 links and 3,300 entities / 5,000 links, with community structure (clusters of 20–150 entities, about 10% of links between clusters), and a few hubs of 100+ links. Pick the counts so the 3,300-entity graph lays out in ≤ 3 s in Node (the browser budget is about 4 s), keeping 1,000 iterations wherever the budget allows; a starting point is ≤ 1,500 entities → 1,000, ≤ 3,000 → 500, else 300. Record the timings and chosen counts in the task report. Update the `layoutIterations` test's expectations to the new values (more entities never gives more iterations, never fewer than 1).

- [ ] **Step 7: Send the new request from the canvas**

In `MemoryGraphCanvas.tsx`, the first-layout request's nodes carry `facts` from the model (`next.nodes.get(id)!.facts`) and the input carries `view: { width: container.clientWidth, height: container.clientHeight }` (the container ref's element). The response's `clusters` are unused until Task 4.

- [ ] **Step 8: Run the frontend gate** (`make test-web`): lint, Vitest, typecheck and build pass. Confirm the build's main-thread chunks don't contain louvain or noverlap (grep the emitted `web/dist/assets/*.js` other than the worker chunk for `louvain` and `noverlap`).

- [ ] **Step 9: Commit**

```bash
git add web/package.json web/package-lock.json web/src/utils/memoryGraphLayout.ts web/src/utils/memoryGraphLayout.test.ts web/src/workers/memoryGraphLayout.worker.ts web/src/components/repositories/memories/MemoryGraphCanvas.tsx
git commit -m "[ADEVT-386] Graph: cluster-weighted layout, small groups set aside, no overlaps" -- web/package.json web/package-lock.json web/src/utils/memoryGraphLayout.ts web/src/utils/memoryGraphLayout.test.ts web/src/workers/memoryGraphLayout.worker.ts web/src/components/repositories/memories/MemoryGraphCanvas.tsx
```

---

### Task 3: Stable cluster colour slots

**Files:**
- Create: `web/src/utils/memoryGraphClusters.ts`, `web/src/utils/memoryGraphClusters.test.ts`
- Modify: `web/src/utils/memoryGraphModel.ts` (export its FNV-1a hash)

**Interfaces:**
- Produces, in `memoryGraphModel.ts`: `fnv1a(s: string): number` (the existing private `hash`, exported and renamed; its callers updated).
- Produces, in `memoryGraphClusters.ts` (pure):
  - `PALETTE_SIZE = 10`
  - `clusterHubs(clusters: Record<string, number>, facts: (id: string) => number): Map<number, string>` — per cluster, the entity with the most facts, ties to the smaller ID
  - `assignClusterSlots(clusters: Record<string, number>, facts: (id: string) => number): Map<number, number>` — cluster → slot `0..9`; an ineligible cluster has no entry
  - `clusterSizes(clusters: Record<string, number>): Map<number, number>`
  - `adoptCluster(neighbourClusters: number[], sizes: Map<number, number>): number | null`

- [ ] **Step 1: Write the failing tests**

```ts
// n entities in cluster c, named `${p}NN`; the first has the most facts (it is the hub).
function cluster(c: number, n: number, p: string, into: Record<string, number>, facts: Map<string, number>) {
  for (let i = 0; i < n; i++) { const id = `${p}${String(i).padStart(2, '0')}`; into[id] = c; facts.set(id, i === 0 ? 50 : 1) }
}

describe('assignClusterSlots', () => {
  it('colours a cluster only from max(3, 2% of entities) entities', () => {
    // 1,000 entities: one cluster of 20 (eligible), one of 19, rest in clusters of 1 → only the 20 has a slot
  })
  it('colours at most the ten largest', () => {
    // twelve clusters of 30..41: the two smallest have no slot
  })
  it("gives a cluster its hub's hash slot, or the next free one, wrapping", () => {
    // the slot of the largest = fnv1a(hub) % 10; a second cluster whose hub hashes to the same
    // slot takes (slot + 1) % 10, or the next free after that
  })
  it('keeps a hub its colour when a smaller cluster appears or ranks shuffle below it', () => { /* … */ })
  it('gives nothing when every cluster is too small', () => {
    // 30 entities in ten clusters of 3 with 2% of 30 → max(3, 1) = 3 … use clusters of 2 → empty map
  })
})
describe('adoptCluster', () => {
  it('takes the most common neighbour cluster, ties to the larger cluster then the smaller id', () => {
    expect(adoptCluster([4, 4, 7], new Map([[4, 10], [7, 99]]))).toBe(4)
    expect(adoptCluster([4, 7], new Map([[4, 10], [7, 99]]))).toBe(7)
    expect(adoptCluster([4, 7], new Map([[4, 10], [7, 10]]))).toBe(4)
  })
  it('gives null with no placed neighbour', () => {
    expect(adoptCluster([], new Map())).toBeNull()
  })
})
```

Fill in each test's body with concrete clusters; compute expected slots in the test with `fnv1a` so the test doesn't hard-code hash values.

- [ ] **Step 2: Run it and confirm it fails.**

- [ ] **Step 3: Implement** as the spec's "Cluster colours" says: rank clusters by entity count, ties to the smaller hub ID; eligible = the first `PALETTE_SIZE` with at least `max(3, Math.ceil(0.02 · entityCount))` entities (`entityCount` = keys of `clusters`); in rank order each takes `fnv1a(hub) % PALETTE_SIZE` or the next free slot, wrapping.

- [ ] **Step 4: Run it, and `memoryGraphModel.test.ts`, and confirm both pass.**

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/memoryGraphClusters.ts web/src/utils/memoryGraphClusters.test.ts web/src/utils/memoryGraphModel.ts
git commit -m "[ADEVT-386] Graph: stable cluster colour slots" -- web/src/utils/memoryGraphClusters.ts web/src/utils/memoryGraphClusters.test.ts web/src/utils/memoryGraphModel.ts
```

---

### Task 4: Cluster colours, borders, arrows and link widths on the canvas

**Files:**
- Modify: `web/src/utils/memoryGraph.ts`, `web/src/utils/memoryGraph.test.ts`, `web/src/components/repositories/memories/MemoryGraphCanvas.tsx`, `web/package.json`, `web/package-lock.json`

**Interfaces:**
- Consumes: Task 2's `LayoutResponse.clusters`; Task 3's `assignClusterSlots`, `clusterSizes`, `adoptCluster`.
- Produces, in `memoryGraph.ts`:
  - `GraphColors` gains `palette: readonly string[]` (10), `neutral: string`, `relationLabel: string`; `invalidLink` becomes a plain hex (light `#d97706`, dark `#f59e0b`); `node` is removed if nothing reads it any more
  - palettes, exactly the spec's: dark `#818cf8 #34d399 #f472b6 #38bdf8 #a3e635 #a78bfa #fb7185 #2dd4bf #e879f9 #22d3ee`, light `#4f46e5 #059669 #db2777 #0284c7 #65a30d #7c3aed #e11d48 #0d9488 #c026d3 #0891b2`; `neutral` dark `#64748b`, light `#94a3b8`; `relationLabel` dark `#9ca3af`, light `#6b7280`
  - `withAlpha(hex: string, alpha: number): string` → `#rrggbbaa` (alpha rounded to the nearest of 255 steps)
  - `type LinkKind = 'cluster' | 'cross' | 'older' | 'invalid'`
  - `linkKind(status: FactStatus, sourceSlot: number | null, targetSlot: number | null): LinkKind` — invalid and older by status; else `cluster` when both slots are equal and not null; else `cross`
  - `NodePaint` = `{ color; fadedColor; labelColor; borderColor; labelBackgroundColor }`; `nodePaint(c: GraphColors, slot: number | null): NodePaint` — `color` is `palette[slot]` or `neutral`; `borderColor` the background; `labelBackgroundColor` the background at 75%
  - `LinkPaint` = `{ color; focusColor; fadedColor; solidColor; focusSolidColor; fadedSolidColor; dashSize; labelColor; labelBackgroundColor }`; `linkPaint(c: GraphColors, kind: LinkKind, clusterColor: string | null): LinkPaint` — base colour `clusterColor` (cluster), `link` (cross), `olderLink` (older), `invalidLink` (invalid); rest alpha 0.49 / 0.30 / 0.30 / 0.60, focus alpha 0.85 / 0.57 / 0.57 / 0.90; `fadedColor` = `faded` at 0.45; every `*SolidColor` is `'transparent'` for invalid; `dashSize` 4 for invalid else 0; `labelColor` = `relationLabel`; `labelBackgroundColor` = background at 0.85
  - `LINK_WIDTH = { rest: 1.08, focus: 1.8, faded: 0.6 }`

- [ ] **Step 1: Write the failing tests** in `memoryGraph.test.ts` (replace the `nodePaint`/`linkPaint` suites; extend `graphColors`'):

```ts
describe('graphColors', () => {
  it('has ten palette hues per theme, none amber, orange or yellow', () => {
    expect(graphColors('dark').palette).toEqual(['#818cf8', '#34d399', '#f472b6', '#38bdf8', '#a3e635', '#a78bfa', '#fb7185', '#2dd4bf', '#e879f9', '#22d3ee'])
    expect(graphColors('light').palette).toEqual(['#4f46e5', '#059669', '#db2777', '#0284c7', '#65a30d', '#7c3aed', '#e11d48', '#0d9488', '#c026d3', '#0891b2'])
  })
})
describe('withAlpha', () => {
  it('appends the alpha byte', () => {
    expect(withAlpha('#9ca3af', 0.3)).toBe('#9ca3af4d')
    expect(withAlpha('#111827', 1)).toBe('#111827ff')
  })
})
describe('linkKind', () => {
  it('is invalid or older by status, cluster for two ends in one coloured cluster, else cross', () => {
    expect(linkKind('invalid', 1, 1)).toBe('invalid')
    expect(linkKind('older', 1, 1)).toBe('older')
    expect(linkKind('current', 3, 3)).toBe('cluster')
    expect(linkKind('current', 3, 4)).toBe('cross')
    expect(linkKind('current', null, null)).toBe('cross')
  })
})
describe('nodePaint', () => {
  it('fills with the slot hue or the neutral, rings and backs with the background', () => {
    const c = graphColors('dark')
    expect(nodePaint(c, 2)).toEqual({ color: '#f472b6', fadedColor: '#374151', labelColor: '#f3f4f6', borderColor: '#111827', labelBackgroundColor: '#111827bf' })
    expect(nodePaint(c, null).color).toBe('#64748b')
  })
})
describe('linkPaint', () => {
  it('draws a cluster link in its hue at 49%, 85% focused, faded to the faded colour at 45%', () => {
    const p = linkPaint(graphColors('dark'), 'cluster', '#34d399')
    expect(p).toMatchObject({ color: '#34d3997d', focusColor: '#34d399d9', fadedColor: '#37415173', solidColor: '#34d3997d', dashSize: 0 })
  })
  it('draws a cross or older link at 30%, 57% focused', () => { /* link and olderLink colours */ })
  it('draws an invalid link dashed amber at 60%, its solid layers transparent', () => {
    const p = linkPaint(graphColors('light'), 'invalid', null)
    expect(p).toMatchObject({ color: '#d9770699', focusColor: '#d97706e6', solidColor: 'transparent', focusSolidColor: 'transparent', fadedSolidColor: 'transparent', dashSize: 4 })
  })
  it('labels relations in the muted colour on the background at 85%', () => { /* labelColor, labelBackgroundColor */ })
})
```

- [ ] **Step 2: Run it and confirm it fails.**

- [ ] **Step 3: Implement the `memoryGraph.ts` changes** per the Interfaces block.

- [ ] **Step 4: Run it and confirm it passes.**

- [ ] **Step 5: Add `@sigma/node-border`**: `nix develop "$WT" -c sh -c 'cd web && npm install --save-exact @sigma/node-border@4.0.0'`.

- [ ] **Step 6: Paint clusters on the canvas** (`MemoryGraphCanvas.tsx`)

- `NodeAttrs` gains `cluster: number | null` and `slot: number | null`. Two refs hold the first layout's `slots` (`assignClusterSlots(clusters, id => model facts)`) and `sizes` (`clusterSizes(clusters)`).
- First layout: each node takes `cluster = response.clusters[id] ?? null`, `slot = slots.get(cluster) ?? null`.
- `paint(graph, colors)`: each node `nodePaint(colors, slot)`; each link `linkPaint(colors, linkKind(status, slot of source, slot of target), the cluster hue or null)`, computed per link (no longer shared per status). `PAINT_KEYS` follows the new paint shapes.
- `mergeModel`: a new entity's `cluster = adoptCluster(clusters of its placed neighbours, sizes)`, `slot` from `slots`; new and updated links painted per link as above. No existing node's attributes change except through `updateNodes` as today.
- `createRenderer`:
  - settings add `minEdgeThickness: 0.5`.
  - `primitives.nodes`: `variables: { borderColor: { type: 'color', default: 'transparent' } }`, `layers: [layerFill(), layerBorder({ borders: [{ size: 1, mode: 'pixels', color: { attribute: 'borderColor' } }] })]`. A single ring over `layerFill`, so the fill keeps following the `color` style and a faded node greys out.
  - node styles add `borderColor: { attribute: 'borderColor' }`.
  - `primitives.edges.extremities: [extremityArrow({ lengthRatio: 6, widthRatio: 5 })]`.
  - edge styles: `size: { whenState: 'focused', then: LINK_WIDTH.focus, else: { whenState: 'faded', then: LINK_WIDTH.faded, else: LINK_WIDTH.rest } }`; `color` and `solidColor` the same nesting over `focusColor`/`fadedColor`/`color` and `focusSolidColor`/`fadedSolidColor`/`solidColor`.
- Update the comments that describe the renderer and `paint` to match.

- [ ] **Step 7: Run the frontend gate** (`make test-web`) and the memory graph E2E spec on the dev server; both pass unchanged.

- [ ] **Step 8: Commit**

```bash
git add web/package.json web/package-lock.json web/src/utils/memoryGraph.ts web/src/utils/memoryGraph.test.ts web/src/components/repositories/memories/MemoryGraphCanvas.tsx
git commit -m "[ADEVT-386] Graph: cluster colours, ringed nodes, arrowheads and focus link widths" -- web/package.json web/package-lock.json web/src/utils/memoryGraph.ts web/src/utils/memoryGraph.test.ts web/src/components/repositories/memories/MemoryGraphCanvas.tsx
```

---

### Task 5: Names, relation labels and the hover look, with E2E

**Files:**
- Modify: `web/src/utils/memoryGraphModel.ts`, `web/src/utils/memoryGraphModel.test.ts`, `web/src/components/repositories/memories/MemoryGraphCanvas.tsx`, `test/e2e/tests/projects/memory-graph.spec.ts`

**Interfaces:**
- Consumes: Task 4's paint attributes (`labelBackgroundColor`, `labelColor` on nodes and links).
- Produces, in `memoryGraphModel.ts`:
  - `nodeLabelSize(facts: number): number` = `Math.round(Math.min(18, 11 + 0.35 * Math.sqrt(facts)))`; `EntityAttrs` gains `labelSize`
  - `relationText(relation: string): string` — lower-cased, `_` → space; `graphModel` sets `FactAttrs.label = relationText(f.relation)`
  - `focusAnchors(v: VisibleGraph, focus: Focus): Set<string> | null` — an entity focus: that entity; a fact focus: its two entities; null when `focusSet` would be null
- Produces, on `MemoryGraphTestHandle` (read-only):
  - `cameraRatio(): number`
  - `nodeColor(entityName: string): string | null` — the displayed colour (`getNodeDisplayData`), null if unknown or hidden
  - `nodeLabelVisibility(entityName: string): 'auto' | 'visible' | 'hidden' | null` — the displayed value
  - `relationLabelVisibility(sourceName: string, targetName: string): 'auto' | 'visible' | 'hidden' | null` — of the first drawn link from source to target (`getEdgeDisplayData`)
- `RELATION_LABEL_RATIO = 0.5` (in the canvas).

- [ ] **Step 1: Write the failing unit tests** in `memoryGraphModel.test.ts`:

```ts
describe('nodeLabelSize', () => {
  it('grows from 11 px with the square root of the facts and caps at 18', () => {
    expect(nodeLabelSize(0)).toBe(11)
    expect(nodeLabelSize(100)).toBe(15)
    expect(nodeLabelSize(10_000)).toBe(18)
  })
})
describe('relationText', () => {
  it('lower-cases and spaces a relation', () => {
    expect(relationText('DEPENDS_ON')).toBe('depends on')
    expect(relationText('uses')).toBe('uses')
  })
})
describe('focusAnchors', () => {
  it("is the entity for an entity focus, a fact's two entities for a fact focus, null otherwise", () => {
    // with the suite's fixture view: entity focus → Set([id]); fact focus → Set([source, target]);
    // null focus or a hidden target → null
  })
})
```

and in the `graphModel` suite: a node's `labelSize`, an edge's `label` in relation text.

- [ ] **Step 2: Run it and confirm it fails; implement the three functions and the `graphModel` change; run it and confirm it passes.**

- [ ] **Step 3: Names on the canvas**

- `customNodeState` gains `anchor: false`. `syncFocus` sets `anchor` true on `focusAnchors(visible, activeFocus(...))` and false on the previous anchors (only those that change; with no focus, none).
- Node styles: `labelVisibility: { whenState: 'anchor', then: 'visible', else: { whenState: 'faded', then: 'hidden', else: 'auto' } }`; `labelSize: { attribute: 'labelSize' }`; `labelBackgroundColor: { attribute: 'labelBackgroundColor' }`; `labelBackgroundPadding: 3`.
- Settings add `labelRenderedSizeThreshold: 7`, `labelDensity: 0.6`, `labelGridCellSize: 120`.

- [ ] **Step 4: Relation labels on the canvas**

- `customEdgeState` gains `zoomed: false`.
- Edge styles: `labelColor: { attribute: 'labelColor' }`, `labelSize: 11`, `labelBackgroundColor: { attribute: 'labelBackgroundColor' }`, `labelBackgroundPadding: 2`, `labelVisibility: { whenState: 'focused', then: 'visible', else: { whenState: 'faded', then: 'hidden', else: { whenState: 'zoomed', then: 'auto', else: 'hidden' } } }`.
- A camera `updated` listener keeps a `zoomed` flag (`ratio < RELATION_LABEL_RATIO`); when it flips, `setEdgesState` on every link once. Links added by the first layout or a merge take the current flag.

- [ ] **Step 5: The handle**: add the four read-only methods.

- [ ] **Step 6: Write the E2E test** in `memory-graph.spec.ts`, a new test on the first test's fixture (`tests`, `use the dev DB`, `run on a worktree DB`, `commits`, `small`; use the spec's helpers `putMemory`, `reloadUntilSummary`, `waitReady`, `hoverNode`, and add thin helpers for the new handle methods):
  - at the fit: `cameraRatio() >= 0.5`; `relationLabelVisibility('commits', 'small') === 'hidden'`;
  - `hoverNode('tests')`: `nodeLabelVisibility('tests') === 'visible'`, a neighbour's is `'auto'`, `nodeLabelVisibility('commits') === 'hidden'`, `nodeColor('commits')` is the theme's faded colour, a link of `tests` reports `'visible'`;
  - mouse off the canvas: back to `'hidden'`;
  - wheel-zoom over the canvas until `cameraRatio() < 0.5` (poll): `relationLabelVisibility('commits', 'small') === 'auto'`; hover `tests` then leave: its link `'visible'` during, `'auto'` after;
  - toggle the dark theme (as the first test does): `nodeColor('commits')` changes, `layoutCount()` unchanged.
  - In the merge test, record `nodeColor('commits')` before the new version lands and expect it unchanged after.

Read the edge directions from the fixture's facts before writing the assertions (the spec's comments name them); use a link that exists in that direction.

- [ ] **Step 7: Run the memory graph spec on the dev server, then the frontend gate; both pass.**

- [ ] **Step 8: Commit**

```bash
git add web/src/utils/memoryGraphModel.ts web/src/utils/memoryGraphModel.test.ts web/src/components/repositories/memories/MemoryGraphCanvas.tsx test/e2e/tests/projects/memory-graph.spec.ts
git commit -m "[ADEVT-386] Graph: backed names, relation labels by zoom and focus" -- web/src/utils/memoryGraphModel.ts web/src/utils/memoryGraphModel.test.ts web/src/components/repositories/memories/MemoryGraphCanvas.tsx test/e2e/tests/projects/memory-graph.spec.ts
```

---

### Task 6: Docs

**Files:**
- Modify: `docs/ARCHITECTURE.md`, `RELEASE_NOTES.md`, `docs/claude/sigma-v4-styles-and-headless-perf.md`

- [ ] **Step 1: Update the docs**
  - `docs/ARCHITECTURE.md`, the memory graph section: clusters (Louvain) and cluster-weighted ForceAtlas2 in the worker, small components set aside, noverlap, stable cluster colours, the new packages.
  - `RELEASE_NOTES.md`: fold into the existing unreleased memory-graph entry if there is one, else a new entry: a tidier, colour-clustered graph with directed links, relation labels on zoom and hover.
  - `docs/claude/sigma-v4-styles-and-headless-perf.md`: Sigma drops an edge label longer than about twice its link; drive zoom-dependent label visibility through an item state flipped once at a threshold, never a graph-state style; a `@sigma/node-border` ring over `layerFill` keeps the fill on the `color` style (a `fill: true` border reading the raw attribute would not fade).
- [ ] **Step 2: Run `make lint-docs` through a loom job; it passes.**
- [ ] **Step 3: Commit**

```bash
git add docs/ARCHITECTURE.md RELEASE_NOTES.md docs/claude/sigma-v4-styles-and-headless-perf.md
git commit -m "[ADEVT-386] Docs: the tidy, clustered memory graph" -- docs/ARCHITECTURE.md RELEASE_NOTES.md docs/claude/sigma-v4-styles-and-headless-perf.md
```

---

## After the tasks (the session that holds the design, not an implementer)

- Full `make test-web` and `make test-e2e` (`--lock weaver-e2e --mem 4`).
- The live check from the spec: read-only exports of the owner's two large repositories into a temp directory, laid out with the branch's `computeLayout` and painted with its paint values; screenshots show islands; the 3,303-entity graph's first layout within about 4 s. Nothing from the exports is committed.
