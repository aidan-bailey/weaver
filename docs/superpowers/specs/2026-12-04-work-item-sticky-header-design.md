# Work item page: pinned header and attributes panel (ADEVT-181)

Status: approved 2026-12-04 (short design, small change).

## Intent

On a work item page the header and the right-hand attributes panel scroll away
with the content. Reading a long description, comment thread or activity log
loses the item's title, ID, badges and editable attributes. Pin them; only the
main content (description, sub-items, tabs) scrolls.

## Goals, non-goals, anti-goals

- Goal: from the `lg` breakpoint up, the header block (back link, parent
  breadcrumb, ID/badges row, title) and the attributes panel stay in view while
  the page scrolls.
- Goal: every field of the attributes panel stays reachable when the panel is
  taller than the window.
- Goal: jump-to links (sub-items progress, "add comment", inline threads) land
  below the pinned header, not under it.
- Non-goal: pinning on phones and tablets below `lg`. The panel is a modal
  there, and a pinned header (action buttons, wrapping badges, metadata row,
  wrapping title) would take about a third of a phone screen. Decided by the
  owner.
- Non-goal: pinning the tab bar.
- Anti-goal: an inner scroll pane. The window stays the page's scroller, as on
  every other page.

## Constraints

- Sticky holds only when no ancestor has overflow other than `visible` or `clip`
  (`web/CLAUDE.md`). The page root's `overflow-x-hidden` must become
  `overflow-x-clip`.
- A sticky element holds only within its parent, and the parent must be as tall
  as the content.
- The attributes panel (about 850px) is taller than the space below the top bar
  on a 1280x720 window (about 640px).
- `html` has `scroll-padding-top: var(--app-header-h)` (`web/src/index.css`),
  which covers the top bar but not a page's own sticky header.

## Approaches

1. **Window scroll with `position: sticky` (chosen).** Reuses the existing
   `sticky-page-header` and `sticky-below-header` utilities. Anchor jumps,
   `scrollIntoView`, the top bar and the project sidebar keep working, and
   wheel-scrolling anywhere on the page scrolls the content.
2. **Fixed-height page with an inner scrolling content pane.** Rejected: it
   breaks the repo's rule that the window is the page's scroller. Wheel input
   over the header or panel would not scroll the content, and every
   `scrollIntoView` and scroll-padding assumption would move to the new
   container.

## Design

- Page root (`web/src/pages/WorkItemDetailPage.tsx`): change
  `overflow-x-hidden` to `overflow-x-clip`.
- Move the back-link row (with its mobile action buttons) from the page root
  into the left column, as the first part of the header block. The left column
  then starts at the top of the page container, so `lg:sticky-page-header` on
  the header block sits where it already is: no jump on scroll, level with the
  panel. Below `lg` the left column is full width, so mobile looks the same.
- Attributes panel wrapper: `lg:sticky-below-header`, capped at the window
  height below the top bar (with the utility's 1.5rem offset top and bottom),
  `overflow-y-auto`. Add a little horizontal padding so the inputs' focus rings
  aren't clipped by the scroll container.
- Scroll padding: a small hook measures the header block with a
  `ResizeObserver` while it is sticky and publishes its height as a CSS variable
  on `<html>`. `index.css` adds it to `scroll-padding-top`. The hook resets the
  variable on unmount and when the header is not sticky (below `lg`).
- E2E: add a case to `test/e2e/tests/navigation/sticky-chrome.spec.ts`. On a
  long work item at 1280x720, the title stays put and on top, the panel stays
  in view below the top bar and fits the window, its last control can be
  scrolled into view, and a `scrollIntoView` target lands below the header.
  Update the spec's comment that excluded work item pages.

## Left to the builder

- The hook's name and file, and the CSS variable's name.
- The exact `max-h` expression for the panel.
