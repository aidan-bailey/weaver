# Sigma v4 styles and measuring the memory graph headless

Lessons from the memory graph on Sigma.js 4 (`web/src/components/repositories/memories/MemoryGraphCanvas.tsx`).

## A hover that restyles every node

**Symptom:** hovering a node, panning or zooming the memory graph janks on a large graph, though each interaction changes only a few items.

**Cause:** in Sigma 4 a style value that is a function makes every style depend on graph state, so any flip of `hasHovered`, `isPanning` or `isZooming` restyles every node and link. A single function-valued style anywhere in `styles` is enough.

**Rule:** no style value is a function. Read colours and sizes from item attributes (`{ attribute: 'color' }`, written once by `paint`) and branch on item state with `whenState` (nodes: `hidden`, `focused`, `faded`, `anchor`; links: `hidden`, `focused`, `faded`, `zoomed`). Sigma then classes the styles as item-state-dependent, and a state change restyles only the items whose state changed. With a focus, put every item in `focused` or `faded` so the diff between two focuses is exact. Nothing enforces this: a function slips in as a one-line style change and every test still passes.

**Zoom-dependent visibility follows the same rule.** Never read the camera in a style, which is graph state. The canvas flips the `zoomed` state on every link once, when the camera ratio crosses `RELATION_LABEL_RATIO`, and the link's `labelVisibility` branches on that state.

## Frame times that can't show a script win

**Symptom:** a change that cuts the script work of a hover or a merge (fewer restyles, fewer state writes) shows no better frame percentiles in a headless Chromium run.

**Cause:** headless Chromium draws with software WebGL, which is draw-bound: about 170 ms per frame at 1,800 nodes and 5,000 links, whatever the script does. The draw hides the script's share.

**Rule:** measure script time with the profiler (a CPU profile, or `performance.measure` around the state writes and `refresh`), not frame percentiles, when judging a change to restyling or merging in a headless run. Use frame times only to catch a draw regression.

## A relation label that never shows

**Symptom:** a link between two entities has a relation label in its data, and no zoom or hover makes it appear.

**Cause:** Sigma drops an edge label that is longer than about twice the link it sits on, so a long relation name on a short link is never drawn, whatever `labelVisibility` says.

**Rule:** do not treat a missing relation label as a visibility bug until the label's length against the link's on-screen length has been checked. A link that carries a long label needs a longer link, or a shorter label; the styles cannot force it.

## A node drawn in the ring colour

**Symptom:** with `@sigma/node-border`, every node draws in the ring's colour (the background) and the cluster colour never shows.

**Cause:** with one border and no `fill: true` entry, `layerBorder` paints the whole disc in that border's colour: the generated shader ends `else { color = borderColor_N }`, which hides `layerFill`.

**Rule:** give the borders a second entry, `{ size: 0, fill: true, color: 'transparent' }` (in `web/src/components/repositories/memories/MemoryGraphCanvas.tsx`), so `layerFill` shows inside the ring. `layerFill` follows the `color` style, so a faded node still greys out. A `fill: true` border that reads the `color` attribute would show the hue but not fade, because it reads the raw attribute.

## A paint defect that every test passes

**Symptom:** the renderer's layers or programs change and Vitest, `make test-web` and the memory-graph E2E spec all pass, while the graph is drawn wrong (every node in one colour, say).

**Cause:** the E2E test handle (`MemoryGraphTestHandle`) reads Sigma's display data (`getNodeDisplayData` colours, label visibility), never pixels. A defect in the shaders, layers or programs lives below that.

**Rule:** before calling a change to the renderer's layers, programs or paint done, render it and look at it. What works:
- A scratch directory outside the repo with an `index.html` and a module that renders `MemoryGraphCanvas` on a graph JSON, and a Vite config there that sets `root` to that directory, aliases `@` to `web/src` and symlinks `node_modules` to `web/node_modules`. Vite then bundles the `new Worker(new URL(...), import.meta.url)` layout worker as the app does.
- `vite build`, serve `dist/`, and screenshot it with `playwright-core` driving the system Chromium (`--use-angle=swiftshader --enable-unsafe-swiftshader`).
- Build from a `git archive <sha>` export, not the live worktree, so no half-made edit reaches the shot.
- The handle's `ready()` turning true, timed from mount, is the first-layout time.

## A layout that stays slow however few iterations

**Symptom:** cutting the ForceAtlas2 iteration count on a dense graph does not bring the first layout down, and raising it does not separate the core.

**Cause:** the two noverlap passes cost an amount that `layoutIterations` cannot reduce, and it grows with a dense graph (about 1.8 s at 3,300 entities with a high cap). Past about 300 iterations, more ForceAtlas2 iterations did not pull a densely interlinked core any further apart.

**Rule:** tune `NOVERLAP_MAX_ITERATIONS` and the `layoutIterations` tiers (`web/src/utils/memoryGraphLayout.ts`) together, on real data in a browser, never on one alone and never on a small fixture. Nothing tests the timing.

## A dashed node ring

**Symptom:** a node needs a dashed ring (the work item graph's "ready to close" mark was drawn dashed in its mockup), and no option of `layerBorder` makes one.

**Cause:** `layerBorder` (`@sigma/node-border`) draws only solid concentric borders, each a band between two circles; it has no dash pattern, so a dashed ring is impossible with it.

**Rule:** draw such a mark as a solid outer border, set apart from the node's own ring by a gap border in the canvas colour: halo, gap, ring, then the `fill: true` entry, each colour read from its own attribute (`web/src/components/workitems/graph/WorkItemGraphCanvas.tsx`). Three more traps of the same layer, found by rendering it:
- A border of 2 px or less in `pixels` mode is not drawn: the shader replaces a band no wider than twice the antialiasing width (1 px) with the colour of the band outside it, so a 2 px ring vanishes with no error. Every band is 3 px (`HALO_PX`, `GAP_PX`, `RING_PX` in `web/src/utils/workItemGraphPaint.ts`).
- Layers blend over each other, so a `transparent` band shows `layerFill` through it and the disc fills the whole node, margin included. The work item graph has no `layerFill`: the `fill: true` border reads a `fillColor` variable, which still takes `whenState` and so still fades. Draw an absent ring or halo in the canvas colour, not `transparent`, which would also leave a dark fringe where the shader blends it with the band beside it.
- Each band after the first spends its outer 2 px blending from the band outside it, so only its inner part is solid.

## A bulk attribute update after an addition

**Symptom:** a refetch that adds a node or line to a drawn graph throws `Sigma: edge "…" can't be repaint`, and the view's error boundary replaces the canvas.

**Cause:** Sigma indexes an added node or line on its next render. `updateEachNodeAttributes` and `updateEachEdgeAttributes` make Sigma repaint every item at once, and one it has not indexed yet throws. Only a browser shows it, and only on a merge that adds something.

**Rule:** in a merge, update the items that stay (`updateEach*Attributes`) before adding the new ones (`mergeGraph` in `web/src/components/workitems/graph/WorkItemGraphCanvas.tsx`); an added item already carries its data and colours. `test/e2e/tests/workitems/graph-view.spec.ts` (`a refresh merges changes without a new layout`) fails if the order is reversed. To restyle a few nodes outside a merge (the agent marks' effect in the same file), call `mergeNodeAttributes` per node: it refreshes with indexing, so it is safe right after an addition; `a session's change restyles its node without a new layout` in `test/e2e/tests/workitems/graph-agents.spec.ts` adds an item with a session in the same refetch.

## A glyph inside a node

**Symptom:** with `@sigma/node-image`'s `layerImage` in the node program, no node can be hovered or clicked, whether or not any node shows an image: every pointer test fails, while Find still selects. Chromium logs `GL_INVALID_OPERATION: glDrawArraysInstanced: Feedback loop formed between Framebuffer and active Texture` (collect it with `page.on('console')`).

**Cause:** Sigma 4.0.6 draws each program twice, to the screen and then, with `PICKING_MODE` defined, into its picking framebuffer. It calls a layer's `beforeRender` hook for the first pass only, and the hook's `getUniformLocation` reads the normal program. `layerImage` sets its `u_atlas_<name>` sampler there, so in the picking pass the sampler keeps its default, texture unit 0, where Sigma bound the picking framebuffer's own texture when it made it. Layer code runs in the picking pass too, so the sampler is live and WebGL refuses the draw: nothing reaches the picking buffer. No hook reaches the picking program, so it can't be fixed from outside the package.

**Rule:** give a node layer no texture that a lifecycle hook binds. Draw a glyph as signed-distance shapes in a `FragmentLayer` of your own (`layerAgentMark` in `web/src/utils/workItemGraphAgentLayer.ts`):
- Its GLSL defines `vec4 layer_<name>(…)`, whose parameters are `v_<attribute name>` for each attribute in order, then each uniform by name.
- An attribute's `source` names a variable in `primitives.nodes.variables` that a style fills (`agentGlyph` a `number`, `agentInk` a `color`), so a restyle changes a value, not the program.
- `context.uv` spans the node's whole quad, its bands included, from -1 to 1 with y up.
- `layerBorder`'s `pixels` bands are pixels at the node's unzoomed size: zoomed out, the node shrinks (Sigma's default `zoomToSizeRatioFunction` is `Math.sqrt`) and its bands shrink with it, so a glyph box sized as a share of the node (`AGENT_MARK_BOX`) stays inside the disc at any zoom. Rendered at camera ratios 1 to 4, the ring stayed whole.
- Sigma packs a colour's alpha in 254 steps: multiply it by `255.0 / 254.0`, as `layerBorder` does.
- Write WebGL's type enums as literals (`0x1406` for `FLOAT`), so the module loads under Vitest, which has no `WebGL2RenderingContext`.

The test handle reads attributes, never pixels, so pin a layer with a pointer test on a node that carries it (`each agent state draws its mark, at project and All level` in `test/e2e/tests/workitems/graph-agents.spec.ts` hovers and clicks a marked node), and render it to look at it (A paint defect that every test passes).

## A node shape whose fill vanishes

**Symptom:** a node drawn with a shape other than the circle (`primitives.nodes.shapes`, picked per node by the `shape` style) shows its `layerBorder` bands and almost no fill, and an agent glyph overflows it.

**Cause:** every shape is drawn in the same quad, but each built-in SDF reads `size` differently: the circle as its radius, `sdfSquare` as its half-side, `sdfDiamond` and `sdfTriangle` as their circumradius, `sdfRectangle` as its long half-side. So at one `size` a diamond is 0.71 as deep as the circle, a 1.6 rectangle 0.63, a triangle 0.5, and `pixels` bands of fixed width eat what is left. A shape's `inradiusFactor` doesn't tell you this: `sdfSquare` claims 0.71, but its depth equals the circle's.

**Rule:** multiply a shape's `size` by the inverse of its real depth share, so it is as deep as the circle and keeps the circle's fill, and divide any box drawn as a share of the node by the same factor (`SHAPE_SCALE` and `agentBox` in `web/src/utils/workItemGraphPaint.ts`; the agent layer reads its box per node). A scaled shape still fits its quad, which scales with it. A triangle needs about twice the circle's footprint, which the work item graph rejected because node size already means "many sub-items". `layerBorder` follows any shape's outline, and picking runs the same shader, so hover and click follow the drawn shape. Under Vitest, `sigma/rendering` reads `WebGL2RenderingContext` at import: stub it first (`web/src/utils/workItemGraphShapes.test.ts`).

## A `whenState` list that never matches

**Symptom:** a style written `{ whenState: ['highlighted', 'selected'], then: …, else: … }` to cover either state applies its `then` to almost nothing.

**Cause:** Sigma 4 evaluates a list of state names as AND (`evaluateStatePredicate`: every flag must be true), not OR.

**Rule:** for "either state", nest the conditional: `{ whenState: 'highlighted', then: X, else: { whenState: 'selected', then: X, else: Y } }` (the work item graph's `depth` and `labelDepth` in `web/src/components/workitems/graph/WorkItemGraphCanvas.tsx`).

## Positions read right after a setting changes

**Symptom:** on a slow page, an element placed over a node (a small card, the ring) stands hundreds of pixels from it and stays there until the next pan or zoom.

**Cause:** `setSetting` reloads every node at its raw coordinates at once and frames them only at the next draw. Until then `getNodeDisplayData`, and so everything computed from it (`viewportOf`, and `fitTo` through `@sigma/utils`), answers in the wrong units, with no error. The camera's next frame hides it, unless the setting changed on an animation's last frame.

**Rule:** call `renderer.refresh()` right after `setSetting`, before anything reads a position (`judgeCards` in `web/src/components/workitems/graph/WorkItemGraphCanvas.tsx`). To see such a fault every time, slow the page's frames past the animation's length (`slowFrames` in `test/e2e/tests/workitems/graph-zoom-cards.spec.ts`), and measure once, after the next draw: until then the node is reported at the wrong place too, so a poll finds the two together and passes with the fault there.

## Clicks, double-clicks and hovers in an E2E spec

**Symptom:** a spec that clicks a node to select it and then clicks again soon after (the empty canvas, or the node for a double-click) sees no click at all, or a zoom; or an assertion right after `page.mouse.move` sees the old hover.

**Cause:** Sigma's mouse captor counts clicks: a second click within `doubleClickTimeout` (300 ms), anywhere on the canvas, emits only `doubleClick` (`doubleClickNode` or `doubleClickStage`), never `click`. The first click of a double-click does emit `clickNode`. Hover is resolved asynchronously, from a GPU picking read after a frame, so `enterNode` and `leaveNode` arrive some time after the pointer moves.

**Rule:** wait out the double-click window before each separate click gesture (`clickNode`, `doubleClickNode` and `clickEmptyCanvas` in `test/e2e/lib/workItemGraph.ts` do), and wait for a hover change through something it changes: the work item graph's nodes set `cursor: 'pointer'`, so the canvas's `style.cursor` (`pointerOnNode`) shows when a hover has been resolved.

## A selection that moves the canvas under the pointer

**Symptom:** in a work item graph spec, a point measured right after a node click (the node's, the selection card's, the pointer's hover) is stale, or `pointerOnNode` reads `false` with the pointer never moved; a later click on a node selects the node next to it, or lands on the card.

**Cause:** a selection shows the item in the dock (`showItem`, `web/src/contexts/DockContext.tsx`), which opens a closed dock from `lg` up for any user with a half of it, loom's included; the canvas narrows and Sigma redraws every node elsewhere. The card then covers part of the canvas, and in a small canvas two nodes can be drawn over each other. A double-click survives the move only because the canvas remembers the first click (`lastClick` in `web/src/components/workitems/graph/WorkItemGraphCanvas.tsx`): a second click on its screen point within the window opens the node the first click hit, whatever Sigma resolves under the pointer now.

**Rule:** wait for `getByTestId('dock')` before measuring positions, re-point at a node after a selection before asserting a hover, select through `selectNode` (it clears a card that covers the node) or `findNode` (Find, for crowded graphs) in `test/e2e/lib/workItemGraph.ts`, and give a test that pans and measures the card a wide viewport (`test/e2e/tests/workitems/graph-select.spec.ts`).

## A wide graph drawn too small

**Symptom:** a graph flatter than its canvas is drawn into the canvas's shorter side: in a wide canvas it fills about a third of the width, the nodes touch and the lines are lost. The camera's ratio after the fit is well above 1 (1.48 on a canvas of 800 x 540, 1.97 on one of 1280 x 648).

**Cause:** `fitViewportToNodes` and `getCameraStateToFitViewportToNodes` (`@sigma/utils` 4.0.0) multiply their ratio by `getCorrectionRatio`, which Sigma's projection (`matrixFromCamera`) applies already, so the shapes of the graph and the stage are corrected for twice. The memory graph's layout spaces nodes for a picture that fills the stage (`unitPerPixel`), so in a smaller one they touch.

**Rule:** to fill a canvas, don't use those helpers: take the box of the nodes' display positions and work the camera out from what one framed unit measures at ratio 1 by Sigma's own `framedGraphToViewport` (`fillTo` in `web/src/components/repositories/memories/MemoryGraphCanvas.tsx`, `cameraToFill` in `web/src/utils/memoryGraphPacking.ts`), which `fillStage` turns on. Give the layout the same stage the picture is drawn for, with its sides swapped when the answer is turned upright, or the nodes overlap again. The memory graph without `fillStage` and the work item graph (`web/src/components/workitems/graph/WorkItemGraphCanvas.tsx`) still use the helpers and keep their pictures. No test sees a fit, since the handle reads display data: render it and look (A paint defect that every test passes).
