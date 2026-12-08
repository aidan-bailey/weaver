---
status: approved
item: ADEVT-386
builds_on:
  - docs/superpowers/specs/2026-12-07-memory-graph-view-design.md
---

# Memory graph view on Sigma.js and Graphology (ADEVT-386)

## Intent

The memories page's **Graph** view (ADEVT-385) draws a repository's entities and facts with
`@falkordb/canvas`. On real repositories it is too big and cluttered to read: the largest
repository on the owner's instance holds 5,038 facts over about 1,800 source entities, the next
2,074, where ADEVT-385 assumed a few hundred. Every entity name and every relation label is
drawn at once, and every filter change restarts the force layout.

This item redraws the view with Sigma.js v4 (WebGL), with Graphology holding the graph, so a
graph of thousands of facts is readable and navigable: few labels until you zoom or focus,
an entity's neighbourhood highlighted on hover, a search box to jump to an entity, and filters
that hide things in place instead of rebuilding the picture. What the view is for is unchanged
from ADEVT-385: inspect what was extracted and spot bad, duplicate or stale facts.

## Goals

- The Graph view draws with Sigma.js v4 and Graphology; `@falkordb/canvas` is removed from
  `web/package.json`.
- **Whole graph, decluttered** (the owner's choice over starting from one entity). Every
  entity the filters leave visible is drawn. Entity names are thinned by Sigma's density-based
  label culling, so only the most prominent names show at a given zoom and more appear as you
  zoom in. Relation labels are not drawn on links, except on the links of the focused entity or
  the selected fact.
- **Node size by connectedness.** An entity's size grows with its number of facts in the
  response, so hubs stand out and their names win the label culling.
- **Hover focus.** Hovering an entity highlights it, its 1-hop neighbours and the links between
  it and them; every other node and link fades. Nothing in the graph or the layout changes.
- **Sticky focus on selection.** Clicking an entity selects it (detail panel, as today) and keeps
  its neighbourhood highlighted while nothing is hovered. Clicking a link selects that fact and
  highlights the link and its two entities. Clicking the background clears both.
- **Search.** A text field above the canvas finds visible entities by name (case-insensitive
  substring) and offers matches; choosing one selects that entity and moves the camera to it.
- **Filters hide in place.** The file filter and the **Show invalidated** and **Show older facts**
  toggles hide or show nodes and links through Sigma's state and style layer. Positions never
  change on a toggle; the camera refits to what stays visible.
- **Invalidated facts are dimmed.** A fact with `valid: false` is drawn as a dashed amber link at
  reduced opacity (ADEVT-385's look), and **Show invalidated** off hides it. "Invalidated" stays
  `valid: false`, the facts panel's rule from `computeFactView`; a fact with only `invalid_at`
  set ("Ended <date>") is a normal link. The item's wording "`invalid_at` set" is read this way
  so the graph and the facts panel never disagree (an ADEVT-385 anti-goal).
- **One layout per load, computed off the main thread** (the owner's choice, below).
- **Incremental merge.** When the graph refetches (it polls while facts are being extracted), the
  Graphology instance is updated in place: new entities and facts are added, gone ones dropped,
  changed attributes updated. Existing nodes keep their positions.
- Every ADEVT-385 feature carries over unchanged: the sidebar row and its gate, the URL state
  (`graph=1`, `file=`, `invalid=0`, `older=1`), the summary line and its counts, the detail panel
  and its status lines, **Show in graph** from a file's facts panel, the "Extracting facts…" line
  and polling, light, dark and `system` themes, and the error boundary with Retry when the chunk
  fails to load.
- Pan and zoom stay smooth on a graph with tens of thousands of edges.

## Non-goals

- Any API, repository or database change. The view keeps reading `GET
  /api/v1/repositories/{repoId}/memories/graph` from the Postgres mirror exactly as it is;
  FalkorDB is not read.
- Episodic or Community nodes, or `MENTIONS` edges. The mirror holds entities and facts only, and
  more node types would add the clutter this item removes.
- Expanding one neighbourhood at a time from the server (a new API). The whole graph is already
  in the browser.
- Community detection, colouring by cluster, or collapsing clusters.
- A live, animated layout, or positions computed on the server and stored.
- Editing anything from the graph.
- An MCP or MCPB change.

## Anti-goals

- A graph that disagrees with the facts panel about whether a fact is valid or current.
- Sigma, Graphology or the layout in the main bundle. They load only when the Graph view opens.
- A layout that blocks the page: the browser stays responsive while positions are computed.
- A toggle or a refetch that reshuffles the picture the user has been reading.
- A view unreadable in either theme (labels the same colour as the background).

## Constraints

- npm dependencies are pinned to exact versions (`web/package.json`). Checked on npm on
  2026-12-08, all MIT: `sigma` 4.0.6 (depends on `events`, `graphology-utils`), `@sigma/utils`
  4.0.0 (peer `sigma ^4.0.0`; supplies `fitViewportToNodes`), `graphology` 0.26.0 (peer
  `graphology-types >=0.24.0`), `graphology-layout-forceatlas2` 0.10.1 (peer `graphology-types
  >=0.19.0`), `graphology-types` 0.24.8. No licence constraint beyond MIT-compatible. The
  builder pins anything else the build turns out to need, at an exact version.
- Sigma v4 has no `nodeReducer`/`edgeReducer`; its declarative **styles** with built-in states
  (`isHovered`, `isHighlighted`) and custom states (`customNodeState`, `customEdgeState`,
  `customGraphState`, set with `setNodeState`/`setEdgeState`/`setGraphState` and applied with
  `refresh({ skipIndexation: true })`) replace them. The item's "reducers" criterion is met
  through this layer: dimming and highlighting never mutate the graph or move a node.
- Sigma v4 needs WebGL2. The E2E Docker stack's headless Chromium must render it (software
  WebGL is enough); the builder checks this first, since every graph E2E test depends on it.
  No Content-Security-Policy in `api/`, `docker/` or `web/` restricts workers or WebGL.
  *(My call)* If Chromium gives no WebGL2 context out of the box, the builder may add Chromium
  launch args (such as SwiftShader flags) in `test/e2e/playwright.config.ts`. If that still
  fails, the builder stops and asks: no fallback renderer in the app, and no image change
  without asking.
- Web rules (`web/CLAUDE.md`): every new string in `web/src/i18n/en.json` and every other locale;
  errors through `getLocalizedError`; no native `title` tooltips; a component observing a query
  stays mounted while it errors; the lazy chunk keeps its local error boundary and reload Retry;
  unit tests only for pure, client-free modules; `npm run lint` passes.
- Times: the API sends UTC; the web converts (unchanged).

## Approaches

Rendering on Sigma v4 with Graphology was set by the item. The open choices were what the view
shows first and how positions are computed.

**What the view shows first.**

1. **Whole graph, decluttered (chosen).** Everything visible, labels thinned by zoom, focus on
   hover or click, search to jump. Keeps the overview, which is how an isolated cluster of junk
   or two entities that should be one gets spotted. Zoomed fully out, 5,000 facts are still a
   dense mass, but a navigable one.
2. **Start from one entity, expand neighbours.** Never shows the hairball, but loses the overview
   and needs expansion state. Not chosen.

**How positions are computed.**

1. **One layout per load in a Web Worker, then a still picture (chosen).** Seed positions derived
   from entity IDs, then a fixed number of ForceAtlas2 iterations in a dedicated worker, with a
   spinner meanwhile. The same graph comes out the same shape on every visit, so the user keeps a
   mental map, and E2E positions are stable. Costs a second or two of spinner on a 5,000-fact
   graph and has no settling animation.
2. **Live ForceAtlas2 that animates into place.** Draws at once and drifts into shape; a
   different shape every visit, harder to test. Not chosen.
3. **Positions computed on the server and stored.** Instant and shared, but a migration, a worker
   job and an API change for a few seconds saved. Not chosen.

## Design

### Modules

- **`web/src/utils/memoryGraph.ts`** (pure, unit-tested, stays client-free) keeps
  `graphRefetchInterval`, `readGraphFilters`, `graphFilterParams`, `visibleGraph`,
  `entityFacts`, `graphColors` and `factStatusLines` with their current behaviour.
  `toCanvasData` and its `@falkordb/canvas` type import go. In their place, pure functions that
  the canvas and its tests share. Exact names and signatures are the builder's; what they compute
  is fixed:
  - the node and edge attributes for the whole response: per entity its name and size from its
    fact count; per fact its relation, colour, dashed flag, source and target entity IDs;
  - which entities and facts the filters leave visible, as ID sets, from `visibleGraph`;
  - the focus set for a hovered or selected entity (it, its neighbours through *visible* facts,
    and those facts), and for a selected fact (the fact and its two entities);
  - deterministic seed positions from entity IDs;
  - the diff between the Graphology graph's current contents and a new response (to add, drop,
    update), so the incremental merge is testable without Sigma.
- **`web/src/components/repositories/memories/MemoryGraphCanvas.tsx`** (the lazy module) is the
  only module that imports `sigma`, `graphology` and `@sigma/utils`. It owns one Graphology
  `MultiDirectedGraph` and one Sigma renderer for its lifetime, sizes them to its container,
  merges new data, runs the layout through the worker, applies visibility and focus as states,
  and reports clicks and hover up. It keeps `role="img"` and an `aria-label`; the detail panel
  stays the text alternative.
- **A layout worker module** (for example `web/src/workers/memoryGraphLayout.worker.ts`, loaded
  with Vite's `new Worker(new URL(…, import.meta.url), { type: 'module' })`) imports
  `graphology-layout-forceatlas2`, receives node IDs, seed positions and edges, runs a fixed
  number of iterations with `barnesHutOptimize` and settings from `inferSettings`, and posts
  the positions back. The canvas terminates it on unmount and ignores a stale result (a newer
  layout request, or the component gone).
- **`MemoryGraphView.tsx`** keeps its states, toolbar, summary, error handling, boundary and
  panel, and gains the search field. It passes the canvas the graph, the filters, the colours
  and the selection, instead of prebuilt canvas data.

### Graph model

- Graphology `MultiDirectedGraph`: node key = entity ID, edge key = fact ID, so two facts
  between the same entities are two edges and a fact about one entity is a self-loop.
- The graph holds **every** entity and fact in the response, whatever the filters, and the
  layout runs over all of them. Filters only hide. *(My call)* This keeps positions fixed across
  every toggle (the item's "without re-running the layout"); the cost is that the default view
  can show gaps where entities that only older facts mention sit hidden.
- Node size: from the entity's fact count in the response, log-scaled and clamped to a small
  range, so a hub is clearly larger but never swallows its neighbours. Fixed per load, not
  recomputed per filter.

### Rendering

- Edge primitives: straight paths, curved paths for parallel edges (`parallelPath: "curved"`),
  loop paths for self-loops (`selfLoopPath: "loop"`), arrow heads (facts are directed), and a
  dashed layer for invalid facts. Node primitives: a plain fill.
- Labels: node labels use `labelVisibility: "auto"` (density culling); focused and hovered nodes
  force `"visible"`. `renderEdgeLabels` is on, but edge labels (the `relation`) are `"hidden"`
  except on focused edges. Label font: the app's sans font (`getComputedStyle(document.body)`),
  as today.
- Colours: `graphColors` (ADEVT-385's Tailwind shades for both themes) for background,
  foreground (labels), nodes, links, invalid links and older links. A faded item uses a colour
  near the background. A theme change restyles without a new layout.
- Edge events are on (`enableEdgeEvents`) so a link can be clicked.
- `hideEdgesOnMove` *(builder's call)*, if pan and zoom on the dense-graph check need it.

### States and focus

- Node state: `hidden` (filtered out), `focused`. Edge state: `hidden`, `focused`. Graph state:
  `hasFocus`. Styles: hidden → `visibility: "hidden"`; with `hasFocus`, unfocused visible items
  fade; focused items draw on a top depth layer with labels visible.
- The focus set comes from the hovered entity if any, else the selected entity or fact, else
  none. It counts neighbours through visible facts only, so a hidden fact never lights up.
- Every state change ends with `refresh({ skipIndexation: true })`; positions and the graph
  are not touched.
- A filter change or refetch that hides the selected entity or fact clears the selection, as
  `MemoryGraphView` does today, so the detail panel and the sticky focus go together.

### Layout

- On first data: seed positions (deterministic from entity IDs, so every node starts somewhere
  different and the same graph starts the same way), worker layout, then assign positions and
  draw. The view shows a spinner over the canvas area until the first layout lands.
- Iteration count *(builder's call)*: enough that a 5,038-fact graph settles visibly, within
  the 3-second budget of the dense-graph check (Tests); it may scale with the graph's size.
  Recorded in the closing comment.
- On a refetch: merge. A new entity is placed near the mean position of its already placed
  neighbours with a small deterministic offset, or at a seed position if it has none. No
  re-layout on a refetch.

### Camera

- After the first layout, fit to the visible nodes. After a filter change, animate to fit the
  visible nodes (`fitViewportToNodes`). Choosing a search result animates to that entity.
  Clicking a node or a link does not move the camera.

### Search

- A text input labelled **Find entity** (with a translated placeholder) in the toolbar, enabled
  once a graph is drawn. It lists visible entities whose name contains the typed text,
  case-insensitively, best matches first *(builder's call on ranking and how many are listed)*.
  Choosing one selects the entity (as a click would) and moves the camera to it. *(My call)* The
  builder picks the control: a native `<input list>` + `<datalist>`, or a small listbox
  following the patterns of `web/src/components/ui/`, as long as it is keyboard-operable and
  labelled. The search text is not kept in the URL.

### Tests

- **Vitest** (`web/src/utils/memoryGraph.test.ts`): the existing cases stay; `toCanvasData`'s are
  replaced by cases for the new pure functions: attributes (size from fact count, colours and the
  dashed flag per status), visible ID sets per filter combination, focus sets (an entity's
  neighbours through visible facts only; a self-loop; parallel facts; a selected fact), seed
  positions (deterministic, distinct), the merge diff (add, drop, update, unchanged), and the
  search matching.
- **E2E** (`test/e2e/tests/projects/memory-graph.spec.ts`): every existing test keeps its
  assertions. `clickNode` reads a node's screen position from the Sigma renderer
  (`graphToViewport` on the node's position, offset by the container's box). *(My call)* The
  canvas exposes a minimal, read-only test handle on its container element for this (for
  example a function from entity name to viewport point); the builder names it and documents it
  next to the spec's helper, as ADEVT-385 did for the canvas element's API. The handle ships in
  the production build, ungated: the Docker stack runs the production build, and the handle only
  reads. It also reports whether the first layout has landed and the camera is idle, so the spec
  waits with `expect.poll` and never sleeps. Hover is driven with a real `page.mouse.move` onto
  the node's viewport point. New coverage:
  - the search field finds an entity and selecting a match fills the detail panel with it;
  - hovering an entity focuses its neighbourhood: the handle reports which nodes are focused,
    and the spec checks the hovered entity and its neighbour are and a non-neighbour is not;
  - a filter change leaves an entity still visible at the same graph position (the handle
    reports positions in graph space).
  The chunk-failure test keeps routing the lazy chunk by name (`MemoryGraphCanvas-*.js`). If
  Rollup names or splits the chunks so that glob no longer matches exactly the canvas's own
  chunk, the builder adjusts the glob. Aborting the matched chunk must still show the error and
  Retry, which keeps the `web/CLAUDE.md` lazy-chunk rule enforced by this spec.
- **Dense-graph check** *(my call: one-time, not an automated test, as ADEVT-385's bundle check
  was)*. The builder generates two graph responses shaped like the API's: one at the real
  repository's size (5,038 facts over about 1,800 entities) and one with about 20,000 facts. They
  are served to the Graph view on the dev server with Playwright's `page.route` (a throwaway
  script outside the repo, not a committed spec). For each, the builder records:
  - the time from data to first draw (the layout), with a budget of **3 seconds for the
    5,038-fact graph** on the build machine, which sets the iteration count;
  - frame times during a scripted pan and zoom, via `requestAnimationFrame` intervals. Headless
    software WebGL understates a real GPU, so the numbers are a floor, not a pass mark.
  The results go in the closing comment on ADEVT-386 and in any PR description. The owner
  judges smoothness by eye on the real 5,038-fact repository when reviewing the branch.
- **Bundle** (one-time, as ADEVT-385): build `web/` on `main` and on the branch; confirm Sigma,
  Graphology and ForceAtlas2 appear only in lazy chunks (the canvas chunk and the worker), the
  entry chunk grows by no more than the search field's code, and record the gzip sizes against
  ADEVT-385's 62 KB canvas chunk.

### Docs

- `docs/ARCHITECTURE.md`: the memory graph bullet names Sigma and Graphology instead of
  `@falkordb/canvas`, and mentions the layout worker.
- `docs/claude/lazy-chunk-load-failure.md`: update its reference to the canvas package.
- `RELEASE_NOTES.md` (Unreleased): the Graph view's new renderer, hover focus and search.
- `web/CLAUDE.md`'s lazy-chunk rule names the spec, which stays; no change unless the spec moves.

## Left to the builder

- Exact function names and splits in `memoryGraph.ts`, and the worker's message shape.
- Sizes, faded colours, label thresholds (`labelDensity`, `labelRenderedSizeThreshold`) and
  ForceAtlas2 settings beyond `inferSettings`, as long as the 5,038-fact graph is readable at the
  initial fit with only a minority of names showing, and every name shows on focus.
- The search control's implementation and ranking (above).
- The test handle's name and shape.
- Translations of the new strings into the other locales.
