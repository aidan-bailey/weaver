---
status: approved
item: ADEVT-589
builds_on:
  - docs/superpowers/specs/2026-12-10-dedicated-graph-page-design.md
  - docs/superpowers/specs/2026-12-11-graph-selection-card-design.md
---

# Graph page 4: cards when zoomed in (ADEVT-589)

## Intent

The owner looks at the work item graph to see where the work stands and acts on it from there
(ADEVT-565). From afar the dots give the picture; up close they say too little, and reading an item
means hovering or clicking each dot in turn. "Dots from afar, cards up close" was the owner's pick of
three mockups: zoomed into a cluster, each dot in view opens into a small card that spells out the
item, and the selected one carries its actions.

The approved design is the section "Piece 4: cards by zoom" of
`docs/superpowers/specs/2026-12-10-dedicated-graph-page-design.md`. It was written before ADEVT-701
replaced the single selection card with a card layer (a current card and pinned, floating cards,
`docs/superpowers/specs/2026-12-11-graph-selection-card-design.md`, on `main`). This document fixes
what that section left to the builder and how piece 4 sits on ADEVT-701's layer.

## Goals

- While the owner is zoomed in, every node in view is a small card, centred on its node, the same
  size at every zoom. Zooming back out returns to dots. No mode button.
- A small card shows the display ID, the priority mark, the status, the title on one line, the
  Blocked or Can start chip and the agent's state; "ready to close" is an amber outline; done,
  cancelled and stand-in cards are faded.
- The selected card carries the full card's actions in place, and no second card is drawn beside it.
- A small card takes the clicks a dot takes, and the canvas still zooms and pans with the pointer
  over cards.

## Non-goals

- A mode button, a setting, or a per-user preference for cards.
- Laying cards out so they never overlap. The layout spaces dots; cards in a dense cluster overlap
  until the owner zooms further (accepted in the approved design).
- Actions or Details on a small card that is not current.
- A hover tooltip over a card, and lighting a hovered card's lines as hovering a dot does (my call:
  the card already says what the tooltip says, and the selected card keeps its lines lit).
- Touch gestures that start on a small card (a pinch or a one-finger pan). They work on the empty
  canvas as today.
- Arrowheads drawn over cards. A line runs under the cards it joins, so a blocking arrow's head is
  hidden under its target's card; the target's Blocked chip says it.
- Any change to the API, the MCP tools or the MCPB bundle.

## Anti-goals

- **A canvas that janks** while panning or zooming with cards on screen. A camera frame costs
  transform writes and arithmetic on positions only: no React state, no layout read.
- **Flicker** at the boundary between dots and cards.
- **A screen of cards the owner can't zoom out of**, because the wheel lands on a card.
- **A card that disagrees with its dot or with the full card:** status, Blocked, Can start, ready
  to close and agent state come from the same node and session the canvas draws.
- **A small card that costs a request.** Thirty cards on screen must not mean thirty workflow or
  member requests, and a pan that mounts new cards must not refetch anything.
- **A small card that names a status differently from the List** on the same page.
- **A surprise on first sight.** The fitted view is always dots, however small the graph (the
  owner's choice, below).

## Constraints

- **Built on `main` as it is:** pieces 1 to 3 (ADEVT-586 to ADEVT-588) and ADEVT-701. The view
  (`web/src/components/workitems/graph/WorkItemGraphView.tsx`) owns the selection as the pure cards
  model (`web/src/utils/workItemGraphCards.ts`); the card layer
  (`web/src/components/workitems/graph/GraphCardLayer.tsx`) draws the current and pinned cards
  (`GraphSelectionCard`) and the ring; the canvas
  (`web/src/components/workitems/graph/WorkItemGraphCanvas.tsx`) reports each camera frame
  synchronously through `onFrame(locate)`.
- **The shared view.** The Graph pages and the Items page's Graph view (a short canvas,
  `h-[60vh] min-h-80`) both get cards.
- **Sigma 4.0.6 facts this design rests on:**
  - `renderLabels` is a renderer setting, so labels turn off and on with `setSetting`, never a
    style function.
  - The mouse captor listens for `pointerdown` and `wheel` on Sigma's mouse canvas, and for
    `pointermove` and `pointerup` on the document. It reports a click only when the release lands on
    its own canvas, so a pan that starts and ends on a card is never a click on the stage.
  - The default wheel step is a zoom of 1.7×.
  - `@sigma/utils` (4.0.0) exports `getCameraStateToFitViewportToNodes`, the camera state a fit
    aims for.
- **Web rules** (`web/CLAUDE.md`) this touches: every string in `en.json` and the eight other
  locales; no function-valued Sigma styles; unit tests on pure modules only, free of
  `@/api/client`; no native `title` tooltips; a component observing an errored query stays mounted;
  every request of another namespace's item carries its namespace (`paneNamespace`).
- **The ADEVT-701 rules stay:** at most one unpinned card, the current item's; pinned cards float;
  Escape, a click on empty canvas, Close all, Find, a refresh and a new load do what they do today.

## Approaches

**When cards show.** I put two readings to the owner:

1. **Only after the owner zooms in past the fitted view (chosen).** The first view is always dots,
   small projects look as they do today, and the existing graph specs (mostly two or three items)
   stay on dots. Find, which zooms to the item, usually lands on cards.
2. **Whatever is on screen.** A project of a handful of items would open straight as cards, on the
   Items page's Graph view too. Dropped by the owner: small projects lose the dot overview, and
   nearly every existing graph spec would need reworking.

**How it is built** (my call; the owner talks in outcomes):

1. **A second layer of small cards beside ADEVT-701's, under a pure rule (chosen).** The canvas
   decides, each camera frame, whether cards show and which nodes have one, with a pure function,
   and tells the view only when that set changes. A small-card layer places the cards from the same
   frame. The current item's ADEVT-701 card is placed in place of its small card.
   - *For:* ADEVT-701's model and its tested rules are untouched; the per-frame work is the same
     kind ADEVT-701 already does; the rule is unit-testable without a DOM.
   - *Against:* a second layer to keep in step with the first, and the double-click must be caught
     across the swap from a small card to the full one (see "Clicks").
2. **Every card in view as an entry in ADEVT-701's cards model.** Dropped: the model's rule of one
   unpinned card breaks, and a pan that changes the set in view would run through it.
3. **Cards drawn by Sigma**, as a node program. Dropped: one-line text, chips and buttons in WebGL,
   with no HTML to click or read.

## Design

### When cards show

The rule is a pure function in a new module beside `workItemGraphCards.ts`. It takes whether cards
show now, the camera's zoom against the last fit, and the screen points of the nodes in view, and
returns whether cards show next. Each condition has an entering and a leaving threshold, and a value
between the two keeps the current answer, so the view never flickers at a boundary.

- **Zoomed in.** The canvas records the zoom ratio each fit aims for (the first layout's fit, Fit,
  and the unlinked toggle's refit), from `getCameraStateToFitViewportToNodes`. Find is not a fit.
  - Cards may show once the camera is at least **1.5×** closer than that ratio, and stop below
    **1.25×**. One wheel step (1.7×) from the fit crosses into the band; a trackpad's small steps
    don't flicker in it.
- **In view.** A node is in view when it is not hidden and its centre lies inside the canvas grown
  by half a card on each side, so a card partly on screen is drawn.
- **Few: the cap.** Cards show with at most **24** nodes in view and stop past **32**. No more than
  32 cards are ever drawn; past 32 the view stays on dots.
- **Spread out.** For each node in view, the distance to its nearest neighbour in card units: the
  larger of the horizontal centre-to-centre offset over the card's width and the vertical one over
  its height, so 1 means the two cards just touch. The rule uses a fixed card box of **224 × 64 px**
  (a card without an agent row), never a measured height, so it stays a pure function. Cards show
  when the median of those distances is at least **1.0** and stop below **0.7**. One node in view
  counts as spread out.
- **Nothing in view** keeps the current answer.
- Cards show while all three hold; they stop when any one crosses its leaving threshold.
- **A resize holds the answer** (my call). A click on a card opens the dock, which narrows the
  canvas; that must not turn the cards off under the card just clicked. A frame reported for a
  resize keeps cards showing, or not showing, as they were, and only the cap still applies to it.
  The next camera move judges everything again.
- **Find is unchanged** (my call). It zooms to the item as piece 2 built it, and lands on cards
  when that zoom passes the threshold; it is not made to aim for cards.

The rule runs on every camera frame, and after a resize, a merge, a visibility change and a fit,
which already report a frame. While the camera is not zoomed in past the leaving threshold the canvas
skips the in-view pass. While it is, the pass walks every node once (the graph is capped at 1,000
items) and the spread is computed over at most 32 points.

### What the canvas does

- **Reports the set.** With cards showing, the set is the IDs of the nodes in view; otherwise none.
  The canvas calls a new `onCards` callback only when the set changes, so a card mounts or unmounts
  only then. A pan within a cluster costs no render.
- **Labels off.** While cards show, `renderLabels` is off; it is back on when they stop. That is one
  setting change at each switch, never per frame.
- **The ring** (ADEVT-701's, around the current dot) is hidden while cards show: the card shows the
  selection.
- **The test handle** gains `cards()`: the display IDs of the nodes with a card, sorted, `[]` while
  dots show.

### The small card

About **224 px** wide (my call), its height set by its content. It is centred on its node by its
transform. From the top:

1. The priority mark (‼ or !, as the label draws it), the display ID, the status, and at the row's
   end the Blocked chip or, for an item that can start, a green Can start chip.
   - The status is a `StatusBadge` named and coloured as the List names it, from statuses the page
     already loads: the view gains an optional `statuses` prop. The project Graph page and the Items
     page's Graph view pass the project's statuses (`useAvailableStatuses`, as the List does); the
     All-level Graph page passes none, and the badge reads the status by name and category, as the
     global Items page does (`categoryStatus`).
2. The title on one line, cut with an ellipsis.
3. With an agent: the agent's mark glyph (`agentMarkImage`) and the first line of
   `agentStateLines`, on one line. No agent, no row.

- **Ready to close:** an amber 2 px outline, with "Ready to close" for screen readers.
- **Faded:** done, cancelled and stand-in cards keep an opaque background and draw their content
  at reduced opacity (my call), so a faded card still hides the dot, the lines and any card behind
  it.
- **A stand-in** shows its ID, status and title.
- **The current item's small card**, while its full card is pinned elsewhere, has the indigo
  outline the ring has.
- **Requests:** none. Everything comes from the node, the view's agent map and the statuses the page
  passes. (A workflow read per card was ruled out: the app's queries go stale at once, so every card
  that mounts during a pan would refetch it.)

### The selected card

- **In place.** While cards show, the current item's unpinned card is ADEVT-701's card, drawn in
  place of its small card: centred across the node, its top where the small card's top would be,
  then kept inside the canvas. The small card is not drawn beside it. It has everything it has
  today: Pin, Close, the actions, Open item and Details.
- **Switching.** When cards stop, that card goes back beside its dot; when they start, it moves onto
  its node.
- **Pin** pins it where it is drawn, as today; its small card then shows again on the node.
- **Pinned cards** float as they do today, unaffected by the switch. A tie line runs to the node's
  centre, so it meets the small card.

### Clicks

A small card is an anchor to the item page, so the browser handles Ctrl/Cmd-click, middle-click and
"open in a new tab" as it does for any link. The rest mirror a dot:

- **A click** makes the item current, as a click on its dot does (the card opens in place, the dock
  follows).
- **A Shift-click** toggles its pinned card, as on a dot, opening one beside the small card.
- **A double-click** opens the item page. The first click has already replaced the small card with
  the full card under the pointer, so the layer recognises the second click by the first one's
  point and time, as the canvas does for a dot whose canvas moved under it. That second click is
  the double-click's alone: it never reaches a control of the full card (Pin, Close, Mark done)
  that now sits under the pointer.
- **Keyboard:** a small card takes the focus; Enter makes it current, and the focus moves to the
  full card drawn in its place.
- **Wheel and drag.** A wheel turn over a small card zooms the canvas, and a press that moves past a
  few pixels pans it: the layer hands both to Sigma's own handlers, so they zoom and pan exactly as on
  the empty canvas. A press that ends without moving is a click. The anchor is not draggable and
  takes no browser touch gesture (`touch-action: none`). The full card keeps today's behaviour (its
  content scrolls; the canvas doesn't move).
- **Hover.** While cards show, the canvas ignores Sigma's hover: every node on screen is under a
  card, and no tooltip or lit neighbourhood is drawn for one.

### Overlap and order

- Small cards and the in-place card share one stack. The hovered card is on top, then the selected
  one, then the rest.
- Pinned cards sit above that stack, in ADEVT-701's order.

### Hidden nodes

A node hidden by the unlinked toggle is never in view, so it gets no card. Turning the toggle on
gives it one on the next frame if it is in view.

### Strings

The card reuses existing words: statuses, `workitems.blocked.badge`, the legend's Can start and
Ready to close, and `agentStateLines`. A key is added only if the builder needs one (an accessible
name, say), in `en.json` and the eight other locales.

### Docs

- `docs/ARCHITECTURE.md`: the Graph page's part gains cards by zoom: the rule, the small-card layer
  and the in-place card.
- `docs/claude/graph-card-traps.md`: the double-click across the swap, if it proves a trap.
- `web/CLAUDE.md`: no change expected; its Sigma rule already names the work item graph.

## Testing

- **Unit** (the pure rule): each condition's entering and leaving thresholds; a value between
  them keeps the current answer, for each condition; the cap (33 nodes in view never show cards,
  however spread); one node; no nodes; a resize's frame keeping the answer except past the cap; the
  placement of the in-place card, kept inside the canvas.
- **E2E**, a new spec through the test handle:
  - zooming into a cluster shows cards (`cards()` lists the cluster, the cards show their titles)
    and zooming back out returns to dots (`cards()` is empty, no card in the page); a wheel turn with
    the pointer over a card zooms;
  - a click on a small card opens the full card in place, and its Mark done moves the item: the card
    turns faded, with no new layout;
  - an unlinked node in view gets no card while the toggle is off, and gets one when it is on;
  - a double-click on a small card opens the item page.
- **Existing specs** stay on dots at the fitted view. A spec that uses Find may land on cards: the
  in-place card is still the `work-item-graph-card` with `data-current="true"`, and a click on a
  node's point lands on its small card, which selects as the dot does. Any spec that still breaks is
  fixed to the new behaviour, not the behaviour to the spec.

## Calls I made (for the owner to check)

1. Cards need a zoom of at least 1.5× past the last fit, and stop below 1.25×.
2. At most 24 nodes in view to start, 32 to stop; 32 is the cap.
3. "Spread out" means the median nearest-neighbour distance is at least one card (start) and 0.7
   of one (stop), measured centre to centre against a fixed 224 × 64 px box.
4. A small card is about 224 px wide and makes no request. Its status reads as the List's: the
   project's statuses at project level, the name and category at the All level, as the global
   Items page reads it.
5. The selected card in card mode is ADEVT-701's full card, Details and Pin included, drawn on its
   node.
6. Hovering a card raises it but neither lights its lines nor shows a tooltip.
7. Wheel and drag over small cards zoom and pan the canvas; over the full card they don't.
8. Arrowheads are hidden under cards.
9. A resize (the dock opening on a click) never switches between dots and cards by itself; only the
   cap applies to it.
10. Find keeps its zoom; it lands on cards only when that zoom is past the threshold.
11. A faded card is still opaque: only its content fades.

## Left to the builder

- Module, component and callback names; how the layer reaches Sigma's handlers for the wheel and
  the drag.
- The card's exact spacing, opacity and font sizes.
- The accessible name of a small card.
- Where beside the small card a Shift-click's pinned card opens.
