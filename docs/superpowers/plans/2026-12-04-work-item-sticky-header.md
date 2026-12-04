# Work item pinned header and attributes panel Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** On a work item page at `lg` and up, the header block and the attributes panel stay in view while the description, sub-items and tabs scroll.

**Architecture:** The window stays the scroller. The page root drops `overflow-x-hidden` for `overflow-x-clip` so `position: sticky` works. The back-link row moves into the left column's header block, which gets `lg:sticky-page-header`. The attributes panel becomes a capped, internally scrolling `sticky-below-header` `<aside>`. A ref callback publishes the pinned header's height as `--page-sticky-h`, which `index.css` adds to `html`'s `scroll-padding-top`.

**Tech Stack:** React 19.2 (ref callbacks may return a cleanup), Tailwind 4.1 (`@utility` classes take variants such as `lg:`), Playwright 1.58.

**Spec:** `docs/superpowers/specs/2026-12-04-work-item-sticky-header-design.md`

## Global Constraints

- Pin only from the `lg` breakpoint up; below `lg` the page scrolls as today.
- No inner scroll pane for the content: the window is the page's scroller.
- Clip with `overflow-x-clip`, never `overflow-hidden`/`overflow-x-hidden`/`overflow-auto` on an ancestor of a sticky element (`web/CLAUDE.md`).
- Commit messages start with `[ADEVT-181]` and carry no `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Stage by path; never `git add -A`/`.` or `git commit -a`.
- Run builds, lints and E2E through `loom job run`/`loom job submit`; mise is absent here, so wrap `make` in `nix develop -c`.
- Never run `npm ci` (or `make test-web`) at the same time as an E2E `docker compose build`: the build copies `web/node_modules`.

## Review Focus

- A title long enough to wrap makes the pinned header taller; jumps must still land below it. Pinned by Task 2's test, which uses a title that wraps.
- Resizing the window below `lg` unpins the header; `--page-sticky-h` must clear or phones get a phantom offset. Pinned by Task 2's test.
- Leaving the page must clear `--page-sticky-h` so other pages' jumps aren't offset. Pinned by Task 2's test.
- Existing specs click controls that Playwright may scroll under the pinned header ("element intercepts pointer events"). Caught by the full `make test-e2e` in Task 2.
- The assignee and visibility dropdowns are absolutely positioned inside the panel's scroll container, so near its bottom they extend its scroll area rather than overflow it. Accepted by design (reachable by scrolling the panel); not tested.

## E2E commands (used by both tasks)

Per `docs/claude/e2e-one-spec-docker.md`, under a project name of this session's own (no lock needed). Each `run --rm` is a fresh container, so `/tmp/e2e-auth-adevt181` carries the login between runs.

```bash
C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-adevt181"
R="$C run --rm --no-deps -v /tmp/e2e-auth-adevt181:/e2e/.auth playwright"
# first time: build everything, start the stack, log in
mkdir -p /tmp/e2e-auth-adevt181 && chmod 777 /tmp/e2e-auth-adevt181
$C build && $C up -d --wait api web worker mailpit loom-stub assistant-stub github-stub \
  && $R --project=setup && $R --project=chromium-setup --no-deps
# after a change: rebuild what changed, restart web
$C build web playwright && $C up -d --wait web
# run the spec
$R --project=chromium --no-deps tests/navigation/sticky-chrome.spec.ts
# at the very end
$C down -v --rmi local --remove-orphans
```

Wrap each line in `loom job run -d "<what>" -- sh -c '<line>'` (with `C` and `R` defined inside the `sh -c`). Remove root-owned results afterwards with `docker run --rm -v "$PWD/test/e2e:/x" alpine rm -rf /x/playwright-report /x/test-results`.

---

### Task 1: Pin the header block and the attributes panel

**Files:**
- Modify: `web/src/pages/WorkItemDetailPage.tsx:337-378` (root, back-link row, header block) and `:708-727` (panel wrapper)
- Test: `test/e2e/tests/navigation/sticky-chrome.spec.ts`

**Interfaces:**
- Produces: the header block is the first child of the left column and carries `lg:sticky-page-header [--page-header-gap:1.5rem]`. The panel is `<aside aria-label={t('workitems.detail.properties')}>`, found in tests as `getByRole('complementary', { name: 'Properties' })`. Spec helpers `openLongWorkItem(page, request, token, projectKey, title)` returns `{ title: Locator }`, and `isTopmost(locator): Promise<boolean>`. Task 2 uses both.

- [ ] **Step 1: Write the failing test**

In `sticky-chrome.spec.ts`:
- Extract the `elementFromPoint` check in `expectTitleStaysPut` into `async function isTopmost(locator: Locator): Promise<boolean>` (same probe: `r.left + 8`, vertical middle) and use it there.
- Change the comment above `expectTitleStaysPut` so the work item page is no longer listed as left out ("a milestone dashboard, a repository viewer"). Add a pointer to the new describe.
- Add the helper and describe below. The description is 150 paragraphs, `Paragraph 1` … `Paragraph 150`, joined by blank lines. That is real long content, independent of the layout under test.

```ts
async function openLongWorkItem(page: Page, request: APIRequestContext, token: string, projectKey: string, titleText: string) {
  const description = Array.from({ length: 150 }, (_, i) => `Paragraph ${i + 1}`).join('\n\n');
  const item = await api.createWorkItem(request, token, projectKey, { title: titleText, type: 'task', description });
  await page.goto(`/d/projects/${projectKey}/items/${item.item_number}`);
  await waitForPageReady(page);
  const title = page.getByRole('heading', { level: 1, name: titleText });
  await expect(title).toBeVisible();
  return { title };
}

// From lg up the work item page pins its header (back link, breadcrumb, ID and
// badges, title) and its attributes panel; only the content scrolls (ADEVT-181).
test.describe('Sticky work item header and attributes panel', () => {
  // Short enough that the attributes panel is taller than the room below the top bar.
  test.use({ viewport: { width: 1280, height: 600 } });

  test('the header and the attributes panel stay in view while the content scrolls', async ({ page, request, testUser, testProject }) => {
    const { title } = await openLongWorkItem(page, request, testUser.token, testProject.key, 'Sticky header item');
    const before = await title.boundingBox();
    await scrollDown(page);

    await expect(title).toBeInViewport();
    expect((await title.boundingBox())!.y).toBeCloseTo(before!.y, 0);
    expect(await isTopmost(title)).toBe(true);

    const bar = (await page.locator('nav').first().boundingBox())!;
    const panel = page.getByRole('complementary', { name: 'Properties' });
    await expect(panel).toBeInViewport();
    const box = (await panel.boundingBox())!;
    expect(box.y).toBeGreaterThanOrEqual(bar.y + bar.height);
    // It fits the window; what doesn't fit scrolls inside it.
    expect(box.y + box.height).toBeLessThanOrEqual(600);
    expect(await panel.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
    const del = panel.getByRole('button', { name: 'Delete Item', exact: true });
    await del.scrollIntoViewIfNeeded();
    await expect(del).toBeInViewport();
    expect((await title.boundingBox())!.y).toBeCloseTo(before!.y, 0);
  });
});
```

Import `Locator` and `APIRequestContext` from `@playwright/test` beside `Page`.

- [ ] **Step 2: Run it to verify it fails**

Run the first-time E2E commands above, then the spec.
Expected: the new test FAILS at `expect(title).toBeInViewport()` (the title scrolled away). Every other test in the file PASSES.

- [ ] **Step 3: Pin the header block and the panel in `WorkItemDetailPage.tsx`**

- Root `div` (line 338): `overflow-x-hidden` → `overflow-x-clip`.
- Move the back-link row (lines 352-372, unchanged inside) to be the first child of the header block (line 378), with `mb-4` added to its classes in place of the root's `space-y-4` gap.
- Header block `div` (line 378): `className="lg:sticky-page-header [--page-header-gap:1.5rem]"` (the left column is `space-y-6`).
- Panel wrapper (line 709): replace the `div` with `<aside aria-label={t('workitems.detail.properties')} className="hidden lg:block sticky-below-header shrink-0 w-54 -mx-1 p-1 max-h-[calc(100dvh-var(--app-header-h)-3rem)] overflow-y-auto">`. `w-54` with `-mx-1 p-1` keeps the fields at today's 208px width and x position, with 4px of room for the inputs' `ring-2` inside the scroll container. The max height leaves the utility's 1.5rem offset above and 1.5rem below.

- [ ] **Step 4: Run the checks and the spec to verify they pass**

Run: `loom job run -d "ADEVT-181 web checks" -- nix develop -c make test-web`
Expected: eslint, Vitest, `tsc -b` and `vite build` pass.
Then rebuild `web playwright` and run the spec (commands above).
Expected: every test in `sticky-chrome.spec.ts` PASSES.

- [ ] **Step 5: Commit**

```bash
git add web/src/pages/WorkItemDetailPage.tsx test/e2e/tests/navigation/sticky-chrome.spec.ts
git commit -m "[ADEVT-181] Pin the work item header and attributes panel"
```

### Task 2: Land jumps below the pinned header

**Files:**
- Create: `web/src/utils/stickyHeader.ts`
- Modify: `web/src/index.css` (the `html` rule's `scroll-padding-top`, and the `:root` comment)
- Modify: `web/src/pages/WorkItemDetailPage.tsx` (header block `ref`)
- Modify: `docs/claude/adding-a-page.md:27`, `web/CLAUDE.md` (the sticky rule's Enforced clause)
- Test: `test/e2e/tests/navigation/sticky-chrome.spec.ts`

**Interfaces:**
- Consumes: `openLongWorkItem`, `isTopmost` and the header block from Task 1.
- Produces: `export function trackStickyHeaderHeight(el: HTMLElement | null): (() => void) | undefined` in `web/src/utils/stickyHeader.ts`, and the CSS variable `--page-sticky-h` on `<html>`.

- [ ] **Step 1: Write the failing test**

Add to the Task 1 describe. The title is long enough to wrap at 1280px, so the test pins that the padding follows the header's real height.

```ts
test('a jump to content lands below the pinned header, and only while it is pinned', async ({ page, request, testUser, testProject }) => {
  const longTitle = 'A work item title long enough to wrap onto a second line in the pinned header, so the header grows taller than one line of text and the scroll padding has to follow it';
  const { title } = await openLongWorkItem(page, request, testUser.token, testProject.key, longTitle);
  const target = page.getByText('Paragraph 60', { exact: true });
  await target.evaluate((el) => el.scrollIntoView({ block: 'start' }));

  const titleBox = (await title.boundingBox())!;
  const box = (await target.boundingBox())!;
  // Just below the header: not under it, and not left further down.
  expect(box.y).toBeGreaterThanOrEqual(titleBox.y + titleBox.height);
  expect(box.y).toBeLessThan(titleBox.y + titleBox.height + 60);
  expect(await isTopmost(target)).toBe(true);

  const stickyH = () => page.evaluate(() => document.documentElement.style.getPropertyValue('--page-sticky-h'));
  // Below lg the header isn't pinned, so nothing is added.
  await page.setViewportSize({ width: 800, height: 600 });
  await expect.poll(stickyH).toBe('');
  await page.setViewportSize({ width: 1280, height: 600 });
  await expect.poll(stickyH).not.toBe('');
  // Leaving the page clears it.
  await page.getByRole('button', { name: /Back to/ }).click();
  await expect(page).toHaveURL(new RegExp(`/projects/${testProject.key}/items`));
  await expect.poll(stickyH).toBe('');
});
```

- [ ] **Step 2: Run it to verify it fails**

Rebuild `playwright` (`$C build playwright`) and run the spec.
Expected: the new test FAILS at `isTopmost(target)` or the first `box.y` assertion (the paragraph lands under the header, 57px from the top). Every other test PASSES.

- [ ] **Step 3: Implement `trackStickyHeaderHeight` and wire it**

- `web/src/utils/stickyHeader.ts`: `trackStickyHeaderHeight(el)` returns `undefined` for `null`. Otherwise it observes `el` with a `ResizeObserver`; the observer fires once on `observe()` and again whenever the header's size changes, which includes crossing `lg`, since the panel appears and the header's width changes. On each callback: if `getComputedStyle(el).position === 'sticky'`, set `--page-sticky-h` on `document.documentElement.style` to `` `${el.offsetHeight}px` ``, else remove the property. It returns a cleanup that disconnects and removes the property. A doc comment says why: `html`'s `scroll-padding-top` covers only the top bar. Being a module-level function makes it a stable ref callback, so React attaches it once.
- `WorkItemDetailPage.tsx`: `ref={trackStickyHeaderHeight}` on the header block.
- `index.css`: the `html` rule becomes `scroll-padding-top: calc(var(--app-header-h) + var(--page-sticky-h, 0px));`, with a comment naming `trackStickyHeaderHeight` as the variable's writer.

- [ ] **Step 4: Update the docs**

- `docs/claude/adding-a-page.md:27`: replace "Detail pages whose header is the item itself (a work item, a milestone dashboard, a repository viewer) don't pin it." with: the work item page pins its whole header block (`lg:sticky-page-header`) and its attributes panel (`sticky-below-header`, capped and scrolling inside); a milestone dashboard and a repository viewer don't pin theirs. A pinned header taller than a title row hides what `scrollIntoView` and anchor jumps land on, because `html`'s `scroll-padding-top` covers only the top bar; pass `trackStickyHeaderHeight` (`web/src/utils/stickyHeader.ts`) as its `ref`.
- `web/CLAUDE.md`, the overflow/sticky rule: the Enforced clause becomes "for the project and preferences pages, the title rows of the pages it lists, and the work item page's header and attributes panel, by …". The line must stay ≤1,200 bytes.

- [ ] **Step 5: Run the checks and the spec to verify they pass**

Run: `loom job run -d "ADEVT-181 web checks" -- nix develop -c make test-web`, then `loom job run -d "ADEVT-181 docs lint" -- nix develop -c make lint-docs`
Expected: both pass.
Then rebuild `web playwright` and run the spec.
Expected: every test in `sticky-chrome.spec.ts` PASSES. Then tear the stack down.

- [ ] **Step 6: Run the full E2E suite**

Run: `loom job run --lock weaver-e2e -d "ADEVT-181 full E2E" -- nix develop -c make test-e2e` (after the per-spec stack is down, and not beside any `npm ci`).
Expected: no failures. A failure in a work item spec showing "intercepts pointer events" from the pinned header is this change's to fix.

- [ ] **Step 7: Commit**

```bash
git add web/src/utils/stickyHeader.ts web/src/index.css web/src/pages/WorkItemDetailPage.tsx test/e2e/tests/navigation/sticky-chrome.spec.ts docs/claude/adding-a-page.md web/CLAUDE.md
git commit -m "[ADEVT-181] Land jumps below the pinned work item header"
```
