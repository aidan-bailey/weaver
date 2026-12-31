# A page that scrolls when it shouldn't, or a pinned region that moves the page

**Symptom:** a page with little content scrolls anyway, often by exactly the footer's height or by however much a sidebar is taller than the window. Or a wheel turn over a pinned region (a sidebar, the work item attributes panel, a dock, the phone menu) scrolls the page behind it. Or something at the bottom of a pinned region can't be reached at all on a short screen.

**Cause:** the window is the page's only scroller, and everything that stays in view is `position: sticky` or `fixed` inside it. Three things follow.

- A sticky element taller than the room it has can't stick: it makes the whole document taller instead. A height written as "window minus top bar minus padding" is still too tall by the footer (`web/src/components/PoweredByFooter.tsx`), which sits under every page.
- A region that scrolls inside the page hands the wheel to the page when it reaches its end, unless it says otherwise.
- An overlay that covers the page (`position: fixed`) doesn't stop the page from scrolling under it.

**Rule:**

- Size anything that fills the window, or is pinned and capped to it, with `--app-fill-h` (`web/src/index.css`): `h-(--app-fill-h)` or `max-h-(--app-fill-h)`. It is the window less the top bar, the page container's `py-6` and the footer. Models: the Agents workspace (`web/src/pages/AgentWorkspacePage.tsx`), the work item attributes panel, the sidebars (`SIDEBAR_COLUMN_CLASS` in `web/src/components/ui/sidebarFrame.ts`), a board page (`BOARD_PAGE_CLASS` in `web/src/components/workitems/WorkItemBoard.tsx`).
- Give every region that scrolls inside the page `overscroll-contain`.
- Hold the page still with `usePageScrollLock` (`web/src/hooks/usePageScrollLock.ts`) while an overlay covers all of it: the dock (`web/src/components/dock/Dock.tsx`) and the phone menu below `sm`, where they are full-width (`<Modal>` holds the same lock through `lockPageScroll`). Never set `document.body.style.overflow` directly: the lock counts its holders, so a dialog opened from the dock and closed again leaves the dock's hold in place.
- Inside a fixed-height column, let one part scroll and give the rest a way to shrink. A part that can't shrink (the reply box under an agent's question) ends up below the column's edge, where nothing scrolls to it. Model: `web/src/components/agent/AgentConversation.tsx`, where the turns keep a minimum height, the needs-you box scrolls inside itself and the reply box stays whole; the dock's agent view scrolls as a last resort.

## Traps

- **A scrolling box clips on both axes.** `overflow-y: auto` computes `overflow-x` to `auto` too, so a tooltip or dropdown that hangs out of the box's side is cut off. In a sidebar, keep dropdowns outside the scrolling list (the scope switcher sits above it) and make the list's tooltips `position: fixed`, placed from the row's rectangle on hover (`SIDEBAR_TOOLTIP_CLASS` and `placeSidebarTooltip`).
- **An ancestor of the top bar, a desktop sidebar or a title row clips with `overflow-x-clip`, never `overflow-hidden`, `overflow-x-hidden` or `overflow-auto`.** Any overflow but `visible` or `clip` makes the ancestor a scroll container, and the sticky region inside it scrolls away again. A sticky title row holds only within its parent, so keep it a direct child of the page's root. A dropdown anchored in any of these can't be scrolled into view by the page: cap its height and scroll it inside, as the scope dropdowns' `max-h-[40dvh] overflow-y-auto` lists do.
- **`overscroll-contain` does nothing for the parts of a region that don't scroll.** A wheel over the dock's top line, or over a chat too short to scroll, still reaches the page from `lg` up, where the dock is a column of the page and that is what a column does.
- **A sticky element inside a scrolling box sticks to that box, not the window.** The board's column names stay in view only because the board itself is the box that scrolls, from `lg` up; below `lg` the page scrolls and the names go with it.
- **`100vh` is taller than the screen on a phone whose address bar shows.** Use `dvh` (`min-h-dvh`, `100dvh`).
- **`focus()` doesn't reliably bring out an element that a pinned row covers.** The element's box is inside the window, so Chromium 145 (the E2E browser) leaves it where it is, whatever its scroll margin; WebKit 26 and current Chromium honour the margin. Do the scrolling yourself, as `PanelHeading` (`web/src/components/repositories/graph/PanelLink.tsx`) does: `focus({ preventScroll: true })`, then `scrollIntoView({ block: 'start' })` only when `document.elementFromPoint` at the middle of its box finds something else, so that an element in full view moves nothing. A pinned row whose height varies also needs `trackStickyHeaderHeight` (`web/src/utils/stickyHeader.ts`) as its `ref` and `below-sticky-header` on what follows it, or the scroll ends under the row. Test it in a phone's window, where the row wraps and is tallest.
- **A scrolled row can sit a fraction of a pixel off the box's edge.** `toBeInViewport({ ratio: 1 })` on a row inside a scrolled list fails at ratio 0.996; assert `0.99`.

## Measuring

Read the numbers in a real browser, in the Docker stack ([`e2e-one-spec-docker.md`](e2e-one-spec-docker.md)): `document.documentElement.scrollHeight - clientHeight` is how far the window scrolls, and `scrollWidth - clientWidth` how far it pans sideways. `html`'s `scrollbar-gutter: stable` keeps both free of the scrollbar's width. To place a fixed box clear of that strip, measure `document.documentElement.offsetWidth`: on a page too short to scroll, `clientWidth` counts the strip, though nothing is painted in it. Check 1280×600 and 1280×720 as well as a tall window, 390×844 and 375×667 for a phone, and the page with namespaces on and a project in scope, which gives the longest sidebar.

## What the gates won't tell you

Lint, typecheck and Vitest see none of this: Vitest has no DOM. `test/e2e/tests/navigation/scroll-fit.spec.ts` covers the cases it names (the project items page, the Agents workspace and Agents pages, a one-line work item, the attributes panel, the dock and the menu on a phone, the items pages' headers, the shortcuts dialog, a long board) and `test/e2e/tests/navigation/sticky-chrome.spec.ts` what stays pinned; the Graph pages' check is `the canvas fills a desktop window and the page does not scroll` in `test/e2e/tests/workitems/graph-page.spec.ts`. A new full-height page, pinned panel or overlay needs its own case in one of them. No other spec asserts that a page does not scroll, so a region 44px too tall passes all of them.
