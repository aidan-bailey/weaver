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
- A strip of section links wider than the screen (the admin and preferences pages' phone strips) goes in `ScrollableRow` with `revealCurrentOn={pathname}`: its arrows say the strip goes on, and it scrolls the current link (`aria-current="page"`) into the middle. A bare `overflow-x-auto scrollbar-none` row whose links happen to end at the screen's edge looks complete, and a deep link leaves the current section off the edge.
- A positioned child with a `z-index` inside page content competes with the pinned title row (`sticky-page-header`, `z-20`) unless an ancestor makes a stacking context: `ScrollableRow` is `isolate` so its arrows and fades pass under the row.

## Looking at a phone

No test draws the page for you. To see it, run a throwaway spec in the Docker stack ([`e2e-one-spec-docker.md`](e2e-one-spec-docker.md)) that visits each page at 390×844 and 360×640 and saves `page.screenshot` files to a directory mounted into the `playwright` container (`-v /tmp/<you>/shots:/shots`; the mounted `test-results` is wiped at each run), with `-v "$PWD/test/e2e/tests:/e2e/tests"` so a spec edit needs no image build. Then read the pictures.

## Traps

- **Only `hasTouch: true` makes headless Chromium report a phone's `hover: none` and `pointer: coarse`.** `isMobile` alone leaves both at the desktop's values, and so does CDP's `Emulation.setEmulatedMedia` with those features. Assert `matchMedia('(hover: none) and (pointer: coarse)').matches` before relying on it, as the touch case in `test/e2e/tests/navigation/phone-layout.spec.ts` does.
- **`toBeVisible` passes on an `opacity-0` element.** Assert the computed `opacity`.
- **`document.elementFromPoint` skips `pointer-events-none` elements,** so it can't tell whether an arrow or a fade paints over a header. Compare `z-index` values and look for an isolating ancestor.
- **Chromium has no on-screen keyboard and never zooms on focus.** The 16px rule is checked by computed font size only, and nothing here checks what a fixed panel (the dock's reply box) does when a real keyboard opens.
- **A flex row's children all stretch to the tallest,** so a wrapped label shows in the height of its own text element, not its link's.

## What the gates won't tell you

Lint, typecheck and Vitest see none of this, and the sideways-pan cases in `test/e2e/tests/navigation/scroll-fit.spec.ts` pass on every fault above. `test/e2e/tests/navigation/phone-layout.spec.ts` covers the cases it names: the All-items card, the work item page's top row, the New item dialog's title, the pinned title row, the preferences strip, the overview's page icons, and the description's buttons and comment field on a touch screen. A new hover-revealed control, or a new row of badges, has no check until a case is added there. Nothing checks a real phone: the zoom on focus and the keyboard need a device.
