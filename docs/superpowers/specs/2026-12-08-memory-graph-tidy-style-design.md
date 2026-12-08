---
status: approved
item: ADEVT-386
---

# Memory graph: a tidy, clustered look

## Intent

The Sigma.js Graph view (shipped earlier under ADEVT-386) works, but the owner's verdict was "it works
but it's not very pretty". On the owner's real repository (about 1,260 entities and 1,970 current
facts) the overview is one solid blob: every node is drawn at 12–32 px across, the layout packs them
on top of each other and hides the links, everything is the same indigo, the `User` and `loom` hubs
pull the whole graph into a ball, the small groups with no link to the rest orbit the edge in a ring,
and the few names shown sit unbacked on the clutter. The relation labels on links almost never
appear. The goal is a view that shows the graph's structure instead of its density, and is pleasant to
look at.

The owner compared three versions of their own graph in a throwaway Sigma 4 preview and chose
"tidy + cluster colours" (below), at a link strength of 40%, then asked for relation labels they can
read, hover that visibly works, and arrows that show direction. Those are settled here.

## Goals

- At the overview, the graph reads as coloured islands of related entities around a few named hubs,
  with no overlapping nodes, faint but visible links, and the loose groups set aside neatly.
- Hubs stand out by size; names have a backing and never fight the nodes under them.
- Relation labels are readable: hidden at the overview, shown on a hovered or selected node's links,
  and shown across the view once zoomed in.
- Every link shows its direction.
- Both themes, light and dark, get the same treatment.

## Non-goals

- A legend or names for clusters (the hubs' names do that job).
- Collapsing clusters into bubbles, or any summarised overview: the owner chose the whole graph,
  decluttered, in the first design.
- A link-strength control in the product: the slider was a preview tool; the owner picked 40%.
- Colouring by memory file (the owner's repository has 282) or by an entity type (entities carry only
  an ID and a name).
- Any API change.

## Anti-goals

- A function-valued Sigma style: one makes every style depend on graph state, so each hover, pan or
  zoom restyles every node and link (`web/CLAUDE.md`; guide
  `docs/claude/sigma-v4-styles-and-headless-perf.md`). Hover must stay cheap on the largest graph.
- Relation labels piling into a knot at the overview.
- A cluster colour that reads as "invalid": amber is the invalid colour across the memories UI.
- Moving the picture when the filters change, the theme changes or a backfill merges new facts: the
  guarantees the current canvas and its E2E spec already pin.

## Constraints

- Sigma 4.0.6 and Graphology 0.26.0, pinned exactly in `web/package.json`, as today. New packages
  are pinned exactly too.
- The layout runs in the existing module worker (`web/src/workers/memoryGraphLayout.worker.ts`), once
  per load, deterministic for one input; ForceAtlas2 and the new layout code stay out of every
  main-thread chunk.
- The canvas stays a lazy chunk behind its error boundary.
- Unit tests only for pure, client-free modules; behaviour a user sees is tested in
  `test/e2e/tests/projects/memory-graph.spec.ts` through the canvas's test handle.

## Approaches

Three versions of the owner's graph were drawn with the real Sigma 4 and compared side by side:

1. **Today**: the shipped settings. The blob described above.
2. **Tidy, one colour**: smaller nodes sized by the square root of the fact count, a layout that pulls
   related entities together, no overlaps, loose groups set aside, faint links, labels on a backing.
   Clumps are visible but have to be looked for.
3. **Tidy + cluster colours** (chosen): as 2, with each large cluster of related entities in its own
   colour and links inside a cluster in its tint. It needs the same cluster detection as 2 (the layout
   uses the clusters), so it costs nothing more to build; colour is what makes the structure readable at
   a glance. Its cost: a colour means "these belong together", not a fixed category, and can shift
   when new facts reshape a cluster (mitigated below).

Rejected on the way:

- **ForceAtlas2 in LinLog mode, or with hubs dissuaded**: both tried in the preview. LinLog weakens
  the community weighting until clusters mix like confetti; dissuading hubs flings `User` to a corner
  with a long fan of links.
- **Clusters as bubbles at the overview**: contradicts the earlier decision to show the whole graph.
- **Colour by memory file**: far too many colours.

## The design

### Layout (in the worker)

1. **Clusters first.** Louvain community detection (`graphology-communities-louvain`) on an
   undirected, simple projection of every fact the layout sees (all facts, older ones too, as today).
   Nodes go in in sorted ID order and the random source is a seeded generator, so the same graph
   gives the same clusters. Resolution 1.
2. **Weighted ForceAtlas2.** A link inside a cluster has weight 1, a link between clusters 0.02, with
   `edgeWeightInfluence: 1`. From `inferSettings`, then: `linLogMode: false`,
   `outboundAttractionDistribution: false`, `strongGravityMode: false`, `gravity: 1`,
   `scalingRatio: 1`, `slowDown: 1 + ln(n)`, Barnes-Hut above 200 nodes. Seeds stay
   `seedPosition(id, seedScale(n))`.
3. **Components apart.** The largest connected component, and any other of at least 12 entities, is
   a main component, laid out on its own. The largest always counts, so a small graph (every E2E
   fixture has 7 entities or fewer) is still laid out by ForceAtlas2 and there is always a main row
   for the block below to sit beside *(my call, after review)*. Main components sit side by side,
   biggest first, 4% of the larger one's extent apart.
   Smaller components never enter ForceAtlas2: a single entity is a point, a pair sits side by side
   6 px apart, three or more sit on a small circle. They fill a block to the right of the main row
   (the canvas is wide and short), starting 40 px right of it, max(30% of its width, 120 px) wide,
   in rows 10 px apart, from its top down, biggest component first.
4. **No overlaps.** `graphology-layout-noverlap` on each main component, sizing each node at its
   drawn radius plus 1.2 px and a margin of 0.6 px, converted to graph units for the zoom at which the
   camera first fits the graph; `ratio: 1`, `speed: 3`, `gridSize: 40`, at most 150 iterations; two
   passes, re-estimating the conversion after the first, and the main row then the small-component
   block re-placed after each pass, since the expansion can eat the gaps between main components
   *(my call, after review)*.
5. The pixel-to-graph-unit conversion needs the container's size: the layout request carries the
   container's width and height and each entity's fact count. Sigma's stage padding (30 px) comes off
   both before converting. A container measuring 0×0 at that moment (Sigma's `allowInvalidContainer`
   is on) counts as 1,200×600 *(my call, after review)*.

**Budget.** In the preview, 1,000 iterations on the owner's 1,224-entity main component took 2.9 s in
Node on fresco. The first layout of the largest live repository (3,303 entities, 5,038 facts) must
finish within about 4 s there; iteration counts per graph size are the builder's to pick.

**Checking it on real data** *(my call, after review)*. A builder works from synthetic graphs: the
unit suite pins determinism and that two communities separate, and iteration counts are tuned on
synthetic graphs of about 1,200 and 3,300 entities with community structure. The check on the owner's
two live repositories (screenshots showing islands, and the first-layout time on fresco) runs once at
the end, by the session that holds the design, from the same read-only export the preview used; the
export stays in a temp directory and is never committed. It is a final check, not a gate on any
task.

The worker's response adds each entity's cluster to its positions.

### Cluster colours

- The **hub** of a cluster is its entity with the most facts (ties: the smaller ID).
- **Eligible clusters** are the 10 largest by entity count (ties: the smaller hub ID) with at least
  max(3, ⌈2% of all entities⌉) entities. The rest are neutral.
- Each eligible cluster, largest first, takes palette slot `hash(hub ID) mod 10`, or the next free
  slot after it (wrapping). A cluster keeps its colour across loads while its hub stays its biggest
  entity and no larger cluster claims the slot first.
- Palette, ten hues with no amber, orange or yellow (amber means invalid). Dark theme, Tailwind 400s:
  indigo `#818cf8`, emerald `#34d399`, pink `#f472b6`, sky `#38bdf8`, lime `#a3e635`, violet
  `#a78bfa`, rose `#fb7185`, teal `#2dd4bf`, fuchsia `#e879f9`, cyan `#22d3ee`. Light theme, the
  same hues in Tailwind 600: `#4f46e5`, `#059669`, `#db2777`, `#0284c7`, `#65a30d`, `#7c3aed`,
  `#e11d48`, `#0d9488`, `#c026d3`, `#0891b2`. Neutral: slate-500 `#64748b` (dark), slate-400
  `#94a3b8` (light).
- This assignment is a pure function, unit-tested.

### Nodes

- Radius `min(14, 2 + √facts)` px (screen-sized, as today), replacing the log scale of `entitySize`;
  `entitySize`, `MIN_NODE_SIZE`, `MAX_NODE_SIZE` and their tests go.
- Fill in the cluster's colour; a 1 px ring in the background colour (`@sigma/node-border`), which
  separates touching nodes.
- Faded (outside a focus): the theme's `faded` colour, as today.

### Links

- Inside an eligible cluster: the cluster's colour. Between clusters, or in a neutral one: the theme's
  `link` colour. Older (shown only with "show older" on): the theme's `olderLink` colour. Invalid:
  amber, dashed, as today.
- At rest, 40% strength: opacity 49% inside a cluster, 30% between clusters or older, 60% invalid;
  1.08 px wide, `minEdgeThickness: 0.5`.
- Focused (the hovered or selected node's links): opacity 85% inside a cluster, 57% otherwise, 90%
  invalid; 1.8 px wide; drawn on the top layer.
- Faded: the theme's `faded` colour at 45%, 0.6 px.
- Every link has an arrowhead at its target: `extremityArrow({ lengthRatio: 6, widthRatio: 5 })`, so
  the head grows with the link's width.

### Names

- Label size `round(min(18, 11 + 0.35·√facts))` px; a backing in the background colour at 75%,
  3 px padding.
- `labelRenderedSizeThreshold: 7`, `labelDensity: 0.6`, `labelGridCellSize: 120`: at the overview the
  hubs are named; zooming in names more.
- In a focus: the focused entity's name (or both of a focused fact's entities) always shows; the
  other focused entities' names follow the density rule; faded names are hidden. (Today every focused
  name is forced on, which floods the view when a hub is hovered.)

### Relation labels

- Text: the relation lower-cased, underscores as spaces (`DEPENDS_ON` → `depends on`).
- Muted: gray-400 `#9ca3af` (dark) or gray-500 `#6b7280` (light), 11 px, a backing in the background
  colour at 85%, 2 px padding.
- When they show:
  - a focused link's label always shows;
  - with no focus, while the camera ratio is 0.5 or more (the overview), none show. The ratio is
    Sigma's own, measured against the frozen frame of the first layout (`setCustomBBox`), so it says
    how much of the whole graph is in view. A fit to a small filtered subset that lands below 0.5
    counts as zoomed in, and its relation labels can show at once: few entities are in view, so
    they have room *(my call, after review)*;
  - below 0.5 (zoomed in past 2×), Sigma's `auto` rule: a label shows when both its ends' names are
    showing;
  - a faded link's label never shows.
- Crossing the 0.5 threshold flips one state or attribute on every link, once; no style depends on
  graph state.
- Sigma still drops a label longer than about twice its link; the longer links of this layout make
  that rarer, and zooming in reveals the rest. Accepted.

### Focus

Hover and selection keep the current machinery: `activeFocus`, `focusSet`, the `focused`, `faded` and
`hidden` item states, and the no-focus-while-pressed rules. Only what a state looks like changes, as
above. A hover still restyles only the items whose state changes.

### Merging

New facts from a backfill still merge into the frozen frame without a new layout (`placeNear` and
`placementScales`). A new entity joins the cluster most of its already-placed neighbours are in
(ties: the larger cluster), or the neutral group if none is placed. Sizes and colours follow; no
existing node moves or changes colour.

### Theme change

Repaints every node and link once, as today; nothing is laid out again.

## Left to the builder

- Iteration counts per graph size, within the budget above.
- Whether colours, strengths and the zoom-threshold flag live as Sigma item states or as attributes
  (`paint` today), within the no-function-style rule.
- How the focused entity is told apart from its neighbours for the name rule.
- What the test handle adds so the spec can check the label rule and the clusters (for instance an
  entity's cluster or colour, and how many relation labels are allowed to show).
- Module boundaries: the cluster colouring, shelf packing and paint values are pure and get Vitest
  suites; the layout pipeline gets a determinism test and a test that a synthetic graph of two
  communities lays out as two separate groups.

## Tests

- **Vitest:** node radius and label size; relation text; colour slots (eligibility, the stable
  hash-plus-next-free rule, a rank change that keeps a hub's colour); link paint per kind, focus state
  and theme; the small-component block (inside its width, to the right of the main row, nothing
  overlapping); layout determinism; two communities separating.
- **E2E**, in `memory-graph.spec.ts`, on the spec's existing fixtures (7 entities or fewer, seeded
  through real extraction): no relation label shows at the overview; hovering a node shows its links'
  labels and fades the rest; zooming in past the threshold allows labels; the theme, filter, merge
  and remount guarantees the spec already pins still pass. Cluster colours, which need a graph larger
  than any fixture, are covered by the unit suite *(my call, after review)*.

## Docs

`docs/ARCHITECTURE.md`'s memory graph section (clusters, weighted layout, new packages);
`RELEASE_NOTES.md`; `docs/claude/sigma-v4-styles-and-headless-perf.md` gains what this work teaches
(the edge-label length rule, attribute-driven label visibility).
