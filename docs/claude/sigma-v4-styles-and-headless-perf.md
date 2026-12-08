# Sigma v4 styles and measuring the memory graph headless

Two lessons from the memory graph on Sigma.js 4 (`web/src/components/repositories/memories/MemoryGraphCanvas.tsx`).

## A hover that restyles every node

**Symptom:** hovering a node, panning or zooming the memory graph janks on a large graph, though each interaction changes only a few items.

**Cause:** in Sigma 4 a style value that is a function makes every style depend on graph state, so any flip of `hasHovered`, `isPanning` or `isZooming` restyles every node and link. A single function-valued style anywhere in `styles` is enough.

**Rule:** no style value is a function. Read colours and sizes from item attributes (`{ attribute: 'color' }`, written once by `paint`) and branch on item state with `whenState` (`focused`, `faded`, `hidden`). Sigma then classes the styles as item-state-dependent, and a state change restyles only the items whose state changed. With a focus, put every item in `focused` or `faded` so the diff between two focuses is exact. Nothing enforces this: a function slips in as a one-line style change and every test still passes.

## Frame times that can't show a script win

**Symptom:** a change that cuts the script work of a hover or a merge (fewer restyles, fewer state writes) shows no better frame percentiles in a headless Chromium run.

**Cause:** headless Chromium draws with software WebGL, which is draw-bound: about 170 ms per frame at 1,800 nodes and 5,000 links, whatever the script does. The draw hides the script's share.

**Rule:** measure script time with the profiler (a CPU profile, or `performance.measure` around the state writes and `refresh`), not frame percentiles, when judging a change to restyling or merging in a headless run. Use frame times only to catch a draw regression.
