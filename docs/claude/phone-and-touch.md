# A page that is janky on a phone though nothing pans sideways

**Symptom:** on a phone a row draws one of its parts over another (a badge over an item's ID), a label wraps one letter onto a second line, a button the desktop shows is nowhere to be found, the page zooms in when a field is tapped and stays zoomed, or a dialog's top or bottom sits under the browser's bars. `scrollWidth - clientWidth` is 0 on every page, so the sideways-pan checks all pass.

**Cause:** four separate things, none of which widens the document.

- **A touch screen has no hover.** Tailwind 4 puts `hover:` and `group-hover:` inside `@media (hover: hover)`, so a control drawn `opacity-0 group-hover/x:opacity-100` never shows on a phone, though a tap on the spot it occupies still works.
- **iOS Safari zooms the page when a focused field's text is under 16px,** and does not zoom back when the field loses focus. The app's fields are `text-sm`, under 16px at the default font size.
- **`vh` is the screen with the browser's bars hidden.** While the address bar shows, `90vh` is taller than what is visible, and a centred dialog that tall has its title and its buttons off the screen.
- **A flex row shrinks whichever child can shrink.** A child that is `min-w-0` beside `shrink-0` siblings is squeezed to nothing when the row runs out of room, and what it holds that can't shrink (a `shrink-0` ID) then draws over the next sibling. A row of fixed parts and one sentence wraps the sentence, and the short labels beside it, into a column a few characters wide.

**Rule:**

- Hide a control that a hover reveals with `can-hover:opacity-0` (the variant is in `web/src/index.css`), never plain `opacity-0`. A hover tooltip keeps plain `opacity-0`: a phone has nothing to show it for. Models: the description's edit and copy buttons in `web/src/pages/WorkItemDetailPage.tsx`, the close buttons in `web/src/components/dock/DockTabs.tsx`.
- Leave field text sizes alone: the rule under `@media (hover: none) and (pointer: coarse)` in `web/src/index.css` makes every `input`, `select` and `textarea` 16px on a touch screen and keeps the class's line height, so a field keeps its height. A field that must be larger carries `text-base` or bigger, which the rule skips. Check that a row of small fields (the overview's activity range) still fits or wraps once they are 16px.
- Size to the window in `dvh`, never `vh` (`web/src/components/ui/Modal.tsx`).
- In a row that scrolls sideways (`web/src/components/ui/ScrollableRow.tsx`), give every child `shrink-0`; the row scrolls instead of squeezing. In a row that can't scroll, give the one flexible part `min-w-0 truncate` and the rest `shrink-0`, and move a sentence to a line of its own (`AgentAssignHint` under the work item page's top row).
- A strip of section links wider than the screen (the admin and preferences pages' phone strips) goes in `ScrollableRow` with `revealCurrentOn={pathname}`: its arrows say the strip goes on, and it scrolls a current link (`aria-current="page"`) that isn't whole in view into the middle. A bare `overflow-x-auto scrollbar-none` row whose links happen to end at the screen's edge looks complete, and a deep link leaves the current section off the edge.
- A positioned child with a `z-index` inside page content competes with the pinned title row (`sticky-page-header`, `z-20`) unless an ancestor makes a stacking context: `ScrollableRow` is `isolate` so its arrows and fades pass under the row.

## Rows and boxes that run out of room

- **Measure at 700, 768 and 1024 as well as 390.** The project sidebar shows from 640px, so the page beside it is narrower on a tablet than on a phone held sideways (the work item page's column is 386px at 700, 454 at 768 and 432 at 1024). A row fixed only below `sm` is still squeezed there. A page that an open dock can narrow switches its layout by its container (`@container` with `@3xl:` and the like), not by `sm:` or `lg:`.
- **Let a row wrap by giving its flexible child a rem basis** (`flex-1 basis-64` in a `flex-wrap` row). With `min-w-0 flex-1` alone the basis is 0, so the row never wraps and squeezes the text instead.
- **A long option widens a `<select>`, and the page with it,** unless the select and its wrapper both have `min-w-0`. `className` on the shared `Input` and `Select` lands on the inner field, while the row's child is their wrapper, so put layout classes on a `div` around the component.
- **`truncate` needs a box that is allowed to be narrow.** On a flex element it draws no dots for the element's own bare text: wrap the text in a span. In an auto-layout table the cell needs `w-full max-w-0` as well.
- **An invisible element still widens the page.** A hover tooltip that is only `opacity-0` near the right edge does, and so does an `sr-only` span (it is `absolute`) in a scroller that isn't positioned: draw the tooltip only while it is open, and give the scroller `relative`.
- **The shared `Tooltip` (`web/src/components/ui/Tooltip.tsx`) opens on a tap only over something that doesn't answer one:** a badge, a date, a disabled button. A tap on a link or an enabled button opens none, or it would lie over the dialog the button opens. So a control's tooltip never tells a phone anything: give the control an `aria-label`, and put what a phone's user must read on the page.
- **Tabs and link strips go in `Tabs` or `ScrollableRow`.** The row's arrows follow what it holds by themselves, but it brings the current link into view only when `revealCurrentOn` changes: put the tab count or the labels in it when a tab joins the row after its data loads, or a deep link to that tab leaves it off the screen. Children that hang over the row's border need `overflow-y-hidden` on it, and a focus ring needs padding inside it.
- **A dialog that overrides `Modal`'s top padding sets `--modal-gap` to match,** the padding plus the room below: `Modal` caps the panel's height by it, and a panel that is too tall ends below the screen where nothing scrolls to it.
- **Clamp a box placed at a text offset** (`left: min(Xpx, max(0px, calc(100% - width)))`). The page clips it instead of panning, so the sideways-pan checks pass while the box is out of reach.
- **Position a fixed menu by `left`, and measure it.** `window.innerWidth - rect.right` is off by the scrollbar gutter, and the root font size is 17.6px, so `w-72` is 317px, not 288.

## Looking at a phone

No test draws the page for you. To see it, run a throwaway spec in the Docker stack ([`e2e-one-spec-docker.md`](e2e-one-spec-docker.md)) that visits each page at 390×844 and 360×640 and saves `page.screenshot` files to a directory mounted into the `playwright` container (`-v /tmp/<you>/shots:/shots`; the mounted `test-results` is wiped at each run), with `-v "$PWD/test/e2e/tests:/e2e/tests"` so a spec edit needs no image build. Then read the pictures.

## Traps

- **Only `hasTouch: true` makes headless Chromium report a phone's `hover: none` and `pointer: coarse`.** `isMobile` alone leaves both at the desktop's values, and so does CDP's `Emulation.setEmulatedMedia` with those features. Assert `matchMedia('(hover: none) and (pointer: coarse)').matches` before relying on it, as the touch case in `test/e2e/tests/navigation/phone-layout.spec.ts` does.
- **`toBeVisible` passes on an `opacity-0` element.** Assert the computed `opacity`.
- **`document.elementFromPoint` skips `pointer-events-none` elements,** so it can't tell whether an arrow or a fade paints over a header. Compare `z-index` values and look for an isolating ancestor.
- **Chromium has no on-screen keyboard and never zooms on focus.** The 16px rule is checked by computed font size only, and nothing here checks what a fixed panel (the dock's reply box) does when a real keyboard opens.
- **Only a mobile context (`isMobile: true`) lets a page that is too wide widen a fixed dialog too.** With just a 360px viewport the dialog still fits.
- **A title squeezed to 0px passes `toBeVisible` and position checks.** Use `toBeInViewport({ ratio: 0.95 })` or a width; `ratio: 1` never passes inside a `ScrollableRow`, which trims a pixel.
- **"Nothing found" can flash for some 20ms** between a debounced search firing and its request starting. Polling misses it; a `MutationObserver` shows it.
- **A flex row's children all stretch to the tallest,** so a wrapped label shows in the height of its own text element, not its link's.

## What the gates won't tell you

Lint, typecheck and Vitest see none of this, and the sideways-pan cases in `test/e2e/tests/navigation/scroll-fit.spec.ts` pass on every fault above. These specs cover the cases they name, at phone sizes and some at tablet sizes too:

- `test/e2e/tests/navigation/phone-layout.spec.ts`: the All-items card, the work item page's top row, the New item dialog's title, the pinned title row, the preferences strip, the overview's page icons, and the description's buttons and comment field on a touch screen;
- `test/e2e/tests/navigation/phone-shell.spec.ts`: the top bar, the menus, the welcome guide and the search dialog;
- `test/e2e/tests/workitems/`: `item-page-phone`, `item-rows-phone`, `item-lists-phone`, `portal-tickets-layout`, `pull-requests-phone` and `agents-phone`;
- `test/e2e/tests/projects/`: `project-pages-phone`, `project-settings-phone`, `namespace-settings-phone` and `repository-pages-phone`;
- `test/e2e/tests/admin/admin-pages-phone.spec.ts`: the administration pages.

A new hover-revealed control, or a new row of badges, has no check until a case is added there. Nothing checks a real phone: the zoom on focus and the keyboard need a device.
