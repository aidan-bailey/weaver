# Work item type shapes on the graph — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Draw each work item type as its own node shape on the work item graph, and name the type in the legend, the hover tooltip and the zoomed-in cards.

**Architecture:** `nodePaint` (`web/src/utils/workItemGraphPaint.ts`) gains a `shape` from the item's type and scales the node's Sigma `size` so every shape is as deep as the circle. The canvas registers Sigma 4's native SDF shapes plus a custom hexagon and reads `shape` as a node style; `layerBorder` already follows the shape's outline. The agent glyph's box becomes a per-node attribute so it keeps its pixel size.

**Tech Stack:** React, TypeScript, Sigma 4.0.6 (`sigma/rendering`), `@sigma/node-border` 4.0.0, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-14-graph-item-type-shapes-design.md`

## Global Constraints

- Shapes: `task` → circle, `bug` → diamond, `epic` → hexagon, `ticket` → rounded square, `feedback` → pill (stadium, 1.6 wide : 1 tall). Null type (stand-in) or any other string → circle.
- Each shape is as deep (centre to nearest edge, in pixels) as the circle of the same sub-item count: Sigma `size` = `nodeSize(total) × SHAPE_SCALE[shape]`, with `SHAPE_SCALE` = circle 1, square 1, diamond √2, hexagon 2/√3, pill 1.6. (Sigma's SDFs take `size` as: circle radius, square half-side, diamond and hexagon circumradius, rectangle half of the long side.)
- The agent glyph keeps its pixel size: per-node box = `AGENT_MARK_BOX / SHAPE_SCALE[shape]`.
- No Sigma style may be a function value (web/CLAUDE.md): `shape` and the box are read from node attributes.
- No new i18n keys: type names come from the existing `workitems.types.<type>` keys.
- Commits are prefixed `[ADEVT-1206]` and carry no `Co-Authored-By` trailer.
- Run heavy commands through `loom job run` in the foreground, with the pinned toolchain via `nix develop -c` (mise isn't installed here): Vitest/lint/typecheck with `--mem 3`; E2E with `--lock weaver-e2e --mem 4` and `--workers=2`, per `docs/claude/e2e-one-spec-docker.md`.
- Edit only under this worktree: `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-1206-distinguish-work-i_18f12987aecc492f`.

## Review Focus

1. A stand-in (type null) and a type the map doesn't know are circles with today's size — Task 1 tests.
2. Hover and click reach a pill's and a diamond's outer parts, not just a circle around the centre — Task 2 E2E hovers a feedback pill 1.3 × its circle radius right of centre.
3. A theme switch or refetch keeps each node's shape (all three go through `nodePaint`) — Task 2 E2E reads `shape` after toggling the theme.
4. The agent glyph on a scaled shape stays the circle's pixel size — Task 1 tests `agentBox`; Task 2 screenshot.
5. The zoom card's extra badge doesn't push the status or chip out of the 14rem card — Task 3 E2E checks both stay visible on a card with a long status.

---

### Task 1: Shape and size in the paint module

**Files:**
- Modify: `web/src/utils/workItemGraphPaint.ts`
- Test: `web/src/utils/workItemGraphPaint.test.ts`

**Interfaces:**
- Produces:
  - `export type NodeShape = 'circle' | 'diamond' | 'hexagon' | 'square' | 'rectangle'` (names match Sigma's shape names; `rectangle` is the pill).
  - `export function nodeShape(type: string | null): NodeShape`
  - `export const SHAPE_SCALE: Readonly<Record<NodeShape, number>>`
  - `export const TYPE_SHAPES: readonly { type: string; shape: NodeShape }[]` — the five types in the order task, bug, epic, ticket, feedback (for the legend).
  - `NodePaint` gains `shape: NodeShape` and `agentBox: number`; `size` becomes `nodeSize(total) * SHAPE_SCALE[shape]`.

- [ ] **Step 1: Write the failing tests** in a new `describe('nodePaint shape', …)`:

```ts
it('gives each type its shape, and anything else a circle', () => {
  expect(nodeShape('task')).toBe('circle')
  expect(nodeShape('bug')).toBe('diamond')
  expect(nodeShape('epic')).toBe('hexagon')
  expect(nodeShape('ticket')).toBe('square')
  expect(nodeShape('feedback')).toBe('rectangle')
  expect(nodeShape(null)).toBe('circle')
  expect(nodeShape('story')).toBe('circle')
})
it('scales size so every shape is as deep as the circle', () => {
  const sub = { total: 4, completed: 0 }
  expect(nodePaint(colors, node({ type: 'task', subItems: sub })).size).toBe(nodeSize(4))
  expect(nodePaint(colors, node({ type: 'bug', subItems: sub })).size).toBeCloseTo(nodeSize(4) * Math.SQRT2)
  expect(nodePaint(colors, node({ type: 'epic', subItems: sub })).size).toBeCloseTo(nodeSize(4) * 2 / Math.sqrt(3))
  expect(nodePaint(colors, node({ type: 'ticket', subItems: sub })).size).toBe(nodeSize(4))
  expect(nodePaint(colors, node({ type: 'feedback', subItems: sub })).size).toBeCloseTo(nodeSize(4) * 1.6)
  expect(nodePaint(colors, node({ type: null, standIn: true })).shape).toBe('circle')
})
it('shrinks the agent box by the same scale, so the glyph keeps its pixel size', () => {
  for (const type of ['task', 'bug', 'epic', 'ticket', 'feedback']) {
    const p = nodePaint(colors, node({ type }), 'working')
    expect(p.agentBox * p.size).toBeCloseTo(AGENT_MARK_BOX * nodeSize(0))
  }
})
it('lists the five types in legend order', () => {
  expect(TYPE_SHAPES.map((t) => t.type)).toEqual(['task', 'bug', 'epic', 'ticket', 'feedback'])
})
```

- [ ] **Step 2: Run them and see them fail.** `loom job run -d "vitest paint" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/workItemGraphPaint.test.ts'`. Expected: FAIL, `nodeShape` is not exported.

- [ ] **Step 3: Implement** `NodeShape`, `nodeShape`, `SHAPE_SCALE`, `TYPE_SHAPES` and the two new `NodePaint` fields with the values in Global Constraints. Update `AGENT_MARK_BOX`'s comment: it's now the box for a circle, divided by the shape's scale per node.

- [ ] **Step 4: Run the file's tests and see them pass** (same command). The existing `nodePaint` size tests use `type: 'task'`, so they still hold.

- [ ] **Step 5: Commit** `[ADEVT-1206] Paint: a shape and a matching size per work item type`.

### Task 2: Draw the shapes on the canvas

**Files:**
- Create: `web/src/utils/workItemGraphShapes.ts` (the hexagon SDF and the shape list; no `@/api/client` import)
- Modify: `web/src/utils/workItemGraphAgentLayer.ts`, `web/src/utils/workItemGraphAgentLayer.test.ts`
- Modify: `web/src/components/workitems/graph/WorkItemGraphCanvas.tsx` (node primitives about lines 228–256, styles about 274–296, `WorkItemGraphTestHandle` about 93–117 and its implementation about 875–895)
- Modify: `test/e2e/lib/workItemGraph.ts` (`NodeState`)
- Test: `test/e2e/tests/workitems/graph-view.spec.ts`

**Interfaces:**
- Consumes: `NodeShape`, `NodePaint.shape`, `NodePaint.agentBox` (Task 1).
- Produces:
  - `export function sdfHexagon(): SDFShape` (`name: 'hexagon'`, `inradiusFactor: Math.sqrt(3) / 2`).
  - `export function nodeShapes(): SDFShape[]`, which returns `[sdfCircle(), sdfDiamond(), sdfHexagon(), sdfSquare({ cornerRadius: 0.25 }), sdfRectangle({ aspectRatio: 1.6, cornerRadius: 1 })]` (circle first, since Sigma's first shape is the default; `cornerRadius: 1` clamps to the short half-extent, which makes a stadium).
  - `layerAgentMark` options: `box: number` is replaced by `boxAttribute: string` (a per-node FLOAT attribute).
  - `NodeState` (test handle and E2E type) gains `shape: string` and `size: number`: the node's drawn size in viewport pixels at the current camera, `renderer.scaleSize(sizeAttribute)` (Sigma 4's `scaleSize(size?, cameraRatio?)`). For the pill that is its long half-extent.

- [ ] **Step 1: Write the failing E2E test** in `graph-view.spec.ts`: `'each item type draws its own shape, through a theme switch'`. Create one linked item of each type (link them with `relate` to one task so all are drawn), go to `?view=graph`, `waitReady`, then:

```ts
const want = { task: 'circle', bug: 'diamond', epic: 'hexagon', ticket: 'square', feedback: 'rectangle' }
for (const [type, shape] of Object.entries(want)) expect(await nodeState(page, items[type].display_id)).toMatchObject({ shape })
```

Then hover the feedback node at its centre (`nodePagePoint`) plus `(0.8 × size, 0)` (inside the pill, whose half-height is `size / 1.6`, so outside the circle of that radius) and expect the tooltip to contain its display ID. Then switch the theme the way existing specs do (search `test/e2e` for the theme toggle helper) and re-read the feedback node's `shape` as `'rectangle'`.

- [ ] **Step 2: Run it and see it fail** (`shape` is undefined): `loom job run -d "e2e graph-view shapes" --lock weaver-e2e --mem 4 -- …` following `docs/claude/e2e-one-spec-docker.md`, with `--workers=2 -g "each item type draws its own shape"`.

- [ ] **Step 3: Write the hexagon SDF** in `workItemGraphShapes.ts`, per Sigma's custom-shape contract (`sdf_{name}(vec2 uv, float size)`, negative inside). `size` is the circumradius; vertices sit left and right, flat edges top and bottom:

```glsl
float sdf_hexagon(vec2 uv, float size) {
  const vec3 k = vec3(-0.866025404, 0.5, 0.577350269);
  float r = size * 0.866025404; // inradius
  vec2 p = abs(uv);
  p -= 2.0 * min(dot(k.xy, p), 0.0) * k.xy;
  p -= vec2(clamp(p.x, -k.z * r, k.z * r), r);
  return length(p) * sign(p.y);
}
```

- [ ] **Step 4: Make the agent layer's box per node.** In `layerAgentMark`, add an attribute `{ name: 'agentMarkBox', size: 1, type: FLOAT, source: boxAttribute }` and use `1.0 / v_agentMarkBox` where the shader now bakes `scale`. Update `workItemGraphAgentLayer.test.ts`'s calls to the new option, and add a case that the layer declares the `agentMarkBox` attribute from `boxAttribute`.

- [ ] **Step 5: Wire the canvas.** Add `shapes: nodeShapes()` to `primitives.nodes`, an `agentBox: { type: 'number', default: AGENT_MARK_BOX }` variable, `boxAttribute: 'agentBox'` in the `layerAgentMark` call, and the styles `shape: { attribute: 'shape' }` and `agentBox: { attribute: 'agentBox' }`. Set `shape` and `size` in the test handle's `node()` from the node's attributes, and add both to `NodeState` in `test/e2e/lib/workItemGraph.ts`.

- [ ] **Step 6: Run the Vitest suite and the E2E test, and see both pass.** Vitest: `loom job run -d "web unit" --mem 3 -- nix develop -c sh -c 'cd web && npm test && npm run lint && npm run typecheck'`. E2E: as in Step 2.

- [ ] **Step 7: Check the drawing by eye.** With a throwaway Playwright script in the scratchpad (not committed), against the same stack, screenshot a graph holding all five types, each in four states (plain, blocked ring, ready halo, with an agent mark), in light and dark. Expected: no shape is clipped at its quad's edge; every fill is at least as deep as the circle's; the glyph sits wholly in each fill as it does in the circle; the bands follow each outline. If something is clipped, fix the scale or shape before committing, and report what changed.

- [ ] **Step 8: Commit** `[ADEVT-1206] Graph: draw each work item type as its own node shape`.

### Task 3: Legend, tooltip and zoom card name the type

**Files:**
- Modify: `web/src/components/workitems/graph/WorkItemGraphView.tsx` (`Legend` about 245–295, `NodeTooltip` about 320–345)
- Modify: `web/src/components/workitems/graph/GraphZoomCard.tsx` (header row about 68–83)
- Test: `test/e2e/tests/workitems/graph-view.spec.ts`, `test/e2e/tests/workitems/graph-zoom-cards.spec.ts`

**Interfaces:**
- Consumes: `TYPE_SHAPES`, `NodeShape` (Task 1).
- Produces: `ShapeSwatch({ shape, color }: { shape: NodeShape; color: string })` in `WorkItemGraphView.tsx`: a 12×12 inline SVG (`aria-hidden`) of the shape filled with `color`, the pill drawn 12×8.

- [ ] **Step 1: Write the failing E2E tests.**
  - `graph-view.spec.ts`, in the shapes test from Task 2 or beside it: the legend (`getByTestId('work-item-graph-legend')`) contains `Task`, `Bug`, `Epic`, `Ticket` and `Feedback`; hovering the bug node shows a tooltip containing `Bug`; hovering a stand-in shows no type word (reuse `'a filter that hides the parent draws it as a stand-in'`'s setup, or assert in that test).
  - `graph-zoom-cards.spec.ts`, `'a card shows what its dot shows'`: `zoomCard(page, parent.display_id)` contains `Epic`, and `zoomCard(page, blocked.display_id)` still shows `Blocked` with the type badge present (Review Focus 5).
- [ ] **Step 2: Run them and see them fail** (same E2E command, `-g` on the test names).
- [ ] **Step 3: Implement.** Legend: after the status fills, one `LegendItem` per `TYPE_SHAPES` entry with `<ShapeSwatch shape={…} color={colors.todo} />` and `t(\`workitems.types.${type}\`)`. Tooltip: after the display ID, `{node.type && <span className="text-gray-300">{t(\`workitems.types.${node.type}\`, { defaultValue: node.type })}</span>}`. Zoom card: a `TypeBadge` (`web/src/components/workitems/TypeBadge.tsx`) as a `shrink-0` item between the display ID and the status, only when `node.type` is set.
- [ ] **Step 4: Run the tests and see them pass,** plus `npm run lint && npm run typecheck` (as Task 2 Step 6).
- [ ] **Step 5: Commit** `[ADEVT-1206] Graph: legend, tooltip and zoom card name the item type`.

### Task 4: Docs

**Files:**
- Modify: `docs/ARCHITECTURE.md` (the "Work item graph" section, the paragraph ending "keeping positions and the camera", about line 1580)
- Modify: `docs/claude/sigma-v4-styles-and-headless-perf.md` (the `layerBorder` traps, about lines 61–90)

- [ ] **Step 1:** In ARCHITECTURE, add a short paragraph after the one ending "keeping positions and the camera": a node's shape shows its type (the mapping), drawn with Sigma's native shapes plus a custom hexagon (`web/src/utils/workItemGraphShapes.ts`), each sized to the circle's depth (`SHAPE_SCALE`), and named in the legend, tooltip and zoom card.
- [ ] **Step 2:** In the Sigma guide, add a trap: Sigma's SDFs read `size` differently per shape (circle radius, square half-side, diamond, triangle and hexagon circumradius, rectangle long half-side), so fixed-pixel `layerBorder` bands eat a diamond, triangle or rectangle at the same `size`. Scale `size` by 1/inradius share, and scale any box drawn as a share of the node back down. A triangle needs about 2× and was rejected for that reason.
- [ ] **Step 3:** Run `loom job run -d "lint docs" --mem 3 -- nix develop -c make lint-docs`. Expected: PASS.
- [ ] **Step 4: Commit** `[ADEVT-1206] Docs: node shapes on the work item graph`.
