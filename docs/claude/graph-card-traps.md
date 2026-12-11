# Traps in the work item graph's cards

**Symptom:** a card that opens with the wrong Details state right after the user toggled it; focus that falls to `<body>` when a card closes, or a close that steals focus from an input the user moved to; a Markdown block in a card that runs past its clamp.

**Cause:** three browser and library behaviours the cards (`web/src/components/workitems/graph/GraphCardLayer.tsx`, `web/src/components/workitems/graph/GraphCardDetails.tsx`, `web/src/components/workitems/graph/WorkItemGraphView.tsx`) meet:
- `useSetPreference` (`web/src/hooks/usePreferences.ts`) invalidates `['user-preferences']` only after the PUT succeeds, so a read right after `mutate` still sees the old value.
- Chromium can fire `focusout` with a `null` `relatedTarget` when a focused element is removed from the document, and also when focus moves to nowhere.
- `line-clamp` clamps only the lines of inline content; a block child (a rendered Markdown paragraph, list or table) is not clamped by it.

**Rule:**
- A UI that reads a preference right after saving it keeps the toggle in local state until a reload and reads `local ?? preference ?? default`, as `WorkItemGraphView` does with `detailsChosen`.
- Tracking which card holds focus must not forget it on a `null` `relatedTarget` alone: `onBlur` in `GraphCardLayer` judges a move to nowhere after the task ends, and only while the card is still connected and no longer holds `document.activeElement`.
- Clamp rendered Markdown with `max-height` and `overflow-hidden` (`CLAMP` in `web/src/components/workitems/graph/GraphCardDetails.tsx`), and `line-clamp` only for a single plain-text paragraph.

## What the gates won't tell you

Vitest has no DOM, and lint and typecheck see none of these. Only the E2E spec `test/e2e/tests/workitems/graph-cards.spec.ts` (Details across cards, and focus back to the canvas on a close) shows the first two in a browser; no test covers the Markdown block-clamp case, so check a long description by eye.
