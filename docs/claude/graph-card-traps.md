# Traps in the work item graph's cards

**Symptom:** a card that opens with the wrong Details state right after the user toggled it; focus that falls to `<body>` when a card closes, or a close that steals focus from an input the user moved to; a Markdown block in a card that runs past its clamp; a small card (`GraphZoomCard`) that the layer still thinks is mounted after it is gone; a double-click on a small card that opens nothing or the wrong item; Enter on a small card that leaves focus on `<body>`; a wheel over a small card that scrolls the page; a drag from a small card that doesn't pan the canvas, or that selects the item.

**Cause:** these browser and library behaviours the cards (`web/src/components/workitems/graph/GraphCardLayer.tsx`, `web/src/components/workitems/graph/GraphCardDetails.tsx`, `web/src/components/workitems/graph/WorkItemGraphView.tsx`) meet:
- `useSetPreference` (`web/src/hooks/usePreferences.ts`) invalidates `['user-preferences']` only after the PUT succeeds, so a read right after `mutate` still sees the old value.
- Chromium can fire `focusout` with a `null` `relatedTarget` when a focused element is removed from the document, and also when focus moves to nowhere.
- `line-clamp` clamps only the lines of inline content; a block child (a rendered Markdown paragraph, list or table) is not clamped by it.
- React Router's `Link` (7.x) merges a `ref` you pass with its own (`mergeRefs`): it calls the merged callback with `null` on detach, drops any cleanup your callback returns, and makes a new merged callback each render, so your callback is detached and attached again at every render.
- The first click on a small card swaps it for the full card (the current item's card in place), which stays `visibility: hidden` until `place` has measured it. The second press of a double-click can land on the card, on the node under it (the canvas's `clickNode`), or on the empty canvas if the dock moved the nodes; a `dblclick` event comes from none of them reliably.
- A card hidden until measured takes no focus: `focus()` on it does nothing, and the small card that held the focus is already gone.
- React's `onWheel` is a passive listener, so `preventDefault` in it does nothing and the page scrolls.
- Sigma reports a click only when the release lands on its own mouse layer, so a press handed over from a card (`press`) pans without a click.

**Rule:**
- A UI that reads a preference right after saving it keeps the toggle in local state until a reload and reads `local ?? preference ?? default`, as `WorkItemGraphView` does with `detailsChosen`.
- Tracking which card holds focus must not forget it on a `null` `relatedTarget` alone: `onBlur` in `GraphCardLayer` judges a move to nowhere after the task ends, and only while the card is still connected and no longer holds `document.activeElement`.
- A callback ref passed to a `Link` (the small card's root) handles `el === null` as its detach, as `zoomRef` in `GraphCardLayer` does; a returned cleanup never runs, and a map of mounted elements keeps the removed one.
- A double-click on a small card is told by the first click's point and time, never by a `dblclick` event: the layer records the first click (`cardClickRef`) and tells the canvas through `noteClick`; its capture-phase `onClickCapture` swallows the second click (`secondClick`) before the full card's controls see it and opens the item, and the canvas opens the first click's node from `clickNode` and `clickStage` too, through `firstClickNode`, when the second press reaches it.
- Focus moves into a full card that replaced a small one once `place` shows it (`focusNextRef` in `GraphCardLayer`), never at the swap.
- A wheel handed to the canvas from a card needs a native listener added with `passive: false` on the layer's root, as the effect on `onWheel` in `GraphCardLayer` does.
- A drag from a small card goes to Sigma's mouse layer as a copy of the press (`GraphCanvasControls.press`) and pans, and no click follows it, since the release lands on the card and not on that layer; the layer records a card's plain click itself and hands it to the canvas through `noteClick`.
- Clamp rendered Markdown with `max-height` and `overflow-hidden` (`CLAMP` in `web/src/components/workitems/graph/GraphCardDetails.tsx`), and `line-clamp` only for a single plain-text paragraph.

## What the gates won't tell you

Vitest has no DOM, and lint and typecheck see none of these. Only the E2E spec `test/e2e/tests/workitems/graph-cards.spec.ts` (Details across cards, and focus back to the canvas on a close) shows the first two in a browser, and `test/e2e/tests/workitems/graph-zoom-cards.spec.ts` shows four more: Enter on a small card moves the focus into the full card in its place, a double-click on a small card opens the item (with the dock closed, so the second click lands on the canvas; no test pins the `clickNode` path alone), a wheel over a card zooms and a drag from a card pans without selecting; no test covers the Markdown block-clamp case, so check a long description by eye.
