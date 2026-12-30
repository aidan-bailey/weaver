import type { Locator, Page } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { setUpAgentItem, startAgentAndWait } from '../../lib/loom';
import { reloadReadingPreferences } from '../../lib/preferences';
import {
  clickNode,
  DOUBLE_CLICK_WINDOW_MS,
  emptyCanvasPoint,
  graphCard,
  itemIn,
  nodePagePoint,
  nodeState,
  relate,
  selectNode,
  selectedNode,
  selectionCard,
  shiftClickNode,
  stage,
  viewportPoint,
  waitReady,
} from '../../lib/workItemGraph';

// Several cards on the Graph page: pinned cards stay where they are put, can be dragged inside the
// canvas and are tied to their dot by a line; Shift-click pins; a click on a pinned card makes its item
// current; Escape and Close all; the focus going back to the canvas when a card closes (ADEVT-697);
// and Details, which a new card opens with as the last card was left.
// Data is set up through the API; only the cards go through the page.

// Room for a few cards beside the open dock.
test.use({ viewport: { width: 1600, height: 1000 } });

async function openGraph(page: Page, projectKey: string) {
  await page.goto(`/d/projects/${projectKey}/graph`);
  await waitReady(page);
}

/** The item's card's Details toggle. */
function detailsButton(page: Page, displayId: string) {
  return graphCard(page, displayId).getByRole('button', { name: 'Details', exact: true });
}

/** Waits for the Details preference's save: a new card, after a reload too, starts from it. */
function detailsSaved(page: Page) {
  return page.waitForResponse(
    (r) => r.request().method() === 'PUT' && new URL(r.url()).pathname.endsWith('/user/preferences/graphCardDetails') && r.ok(),
  );
}

/** Pins the item's card with its Pin button, which a pinned card names Unpin. */
async function pin(page: Page, displayId: string) {
  await graphCard(page, displayId).getByRole('button', { name: 'Pin', exact: true }).click();
  await expect(graphCard(page, displayId)).toHaveAttribute('data-pinned', 'true');
}

/**
 * Drags a pinned card by its header by `dx` pixels, resting before the release. It presses the
 * display ID when nothing covers it, else the first uncovered point of the header off its buttons:
 * the current item's card may hang over part of a pinned one.
 */
async function dragCard(page: Page, displayId: string, dx: number) {
  const start = await graphCard(page, displayId).evaluate((card, id) => {
    const header = card.firstElementChild!;
    const free = (x: number, y: number) => {
      const el = document.elementFromPoint(x, y);
      return !!el && header.contains(el) && !el.closest('button');
    };
    const label = [...header.querySelectorAll('span')].find((s) => s.textContent === id)?.getBoundingClientRect();
    if (label && free(label.left + label.width / 2, label.top + label.height / 2)) {
      return { x: label.left + label.width / 2, y: label.top + label.height / 2 };
    }
    const r = header.getBoundingClientRect();
    for (let y = r.top + 2; y < r.bottom - 1; y += 4) {
      for (let x = r.left + 2; x < r.right - 1; x += 4) if (free(x, y)) return { x, y };
    }
    return null;
  }, displayId);
  expect(start, `no free point on ${displayId}'s header`).not.toBeNull();
  const { x, y } = start!;
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x + dx, y, { steps: 10 });
  await page.waitForTimeout(100);
  await page.mouse.up();
}

/**
 * A click on the item's card where nothing covers it and no control sits: its title when that shows,
 * else the first such point. The current item's card may hang over part of a pinned one.
 */
async function clickCard(page: Page, displayId: string, title: string) {
  const point = await graphCard(page, displayId).evaluate((card, text) => {
    const free = (x: number, y: number) => {
      const el = document.elementFromPoint(x, y);
      return !!el && card.contains(el) && !el.closest('button, a, [role="menu"]');
    };
    const heading = [...card.querySelectorAll('h2')].find((h) => h.textContent === text);
    const h = heading?.getBoundingClientRect();
    if (h && free(h.left + 4, h.top + h.height / 2)) return { x: h.left + 4, y: h.top + h.height / 2 };
    const r = card.getBoundingClientRect();
    for (let y = r.top + 6; y < r.bottom - 4; y += 6) {
      for (let x = r.left + 6; x < r.right - 4; x += 6) if (free(x, y)) return { x, y };
    }
    return null;
  }, title);
  expect(point, `no free point on ${displayId}'s card`).not.toBeNull();
  await page.mouse.click(point!.x, point!.y);
}

/**
 * When the pinned card covers the dot, drags the card to the stage's far side from it, so a click on
 * the dot reaches the canvas. The layout, and so where a card hangs, differs from run to run.
 */
async function uncover(page: Page, dotId: string, pinnedId: string) {
  const dot = await nodePagePoint(page, dotId);
  const covered = await graphCard(page, pinnedId).evaluate((card, p) => card.contains(document.elementFromPoint(p.x, p.y)), dot);
  if (!covered) return;
  const s = (await stage(page).boundingBox())!;
  await dragCard(page, pinnedId, dot.x < s.x + s.width / 2 ? 3000 : -3000);
}

/** Whether the control's centre is its own, not under another card. */
function controlReachable(control: Locator) {
  return control.evaluate((el) => {
    const r = el.getBoundingClientRect();
    return el.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2));
  });
}

/**
 * When another card covers a control of the pinned card, drags the pinned card to the stage's far side from
 * the current item's card, as `uncover` does for a dot, and checks the control is reachable after.
 */
async function uncoverControl(page: Page, control: Locator, pinnedId: string) {
  if (await controlReachable(control)) return;
  const over = (await selectionCard(page).boundingBox())!;
  const s = (await stage(page).boundingBox())!;
  await dragCard(page, pinnedId, over.x + over.width / 2 < s.x + s.width / 2 ? 3000 : -3000);
  const boxes = { pinned: await graphCard(page, pinnedId).boundingBox(), current: await selectionCard(page).boundingBox() };
  expect(await controlReachable(control), `still covered after the drag: ${JSON.stringify(boxes)}`).toBe(true);
}

/** The tie line's end at the dot, as the SVG holds it, or null while the line is hidden. */
function tieStart(page: Page, displayId: string) {
  return page
    .getByTestId('work-item-graph-ties')
    .locator(`line[data-item="${displayId}"]`)
    .evaluate((el) =>
      (el as SVGLineElement).style.display === 'none'
        ? null
        : { x: Number(el.getAttribute('x1')), y: Number(el.getAttribute('y1')) },
    );
}

test.describe('Graph cards', () => {
  test('Pin keeps a card open when another dot is clicked, and it stays put while the camera pans', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Card A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Card B', []);
    await relate(request, testUser, testProject.key, a, b);

    await openGraph(page, testProject.key);
    await selectNode(page, a.display_id);
    // The selection opens the dock, which narrows the canvas: pin once it has.
    await expect(page.getByTestId('dock')).toBeVisible();
    await pin(page, a.display_id);
    await uncover(page, b.display_id, a.display_id);
    await clickNode(page, b.display_id);
    await expect.poll(() => selectedNode(page)).toBe(b.display_id);
    await expect(graphCard(page, a.display_id)).toBeVisible();
    await expect(graphCard(page, b.display_id)).toBeVisible();

    const before = (await graphCard(page, a.display_id).boundingBox())!;
    const pointBefore = (await viewportPoint(page, b.display_id))!;
    const empty = await emptyCanvasPoint(page, [a.display_id, b.display_id]);
    await page.waitForTimeout(DOUBLE_CLICK_WINDOW_MS);
    await page.mouse.move(empty.x, empty.y);
    await page.mouse.wheel(0, 200);
    await expect.poll(async () => {
      const p = await viewportPoint(page, b.display_id);
      return p ? Math.hypot(p.x - pointBefore.x, p.y - pointBefore.y) : 0;
    }).toBeGreaterThan(5);
    await waitReady(page);
    const after = (await graphCard(page, a.display_id).boundingBox())!;
    expect(after).toEqual(before);

    // The tie line runs from A's dot.
    const dot = (await viewportPoint(page, a.display_id))!;
    const start = (await tieStart(page, a.display_id))!;
    expect(start).not.toBeNull();
    expect(Math.abs(start.x - dot.x)).toBeLessThanOrEqual(1);
    expect(Math.abs(start.y - dot.y)).toBeLessThanOrEqual(1);
  });

  test('a pinned card drags by its header and stays inside the canvas', async ({ request, testUser, testProject, page }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Card A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Card B', []);
    await relate(request, testUser, testProject.key, a, b);

    await openGraph(page, testProject.key);
    await selectNode(page, a.display_id);
    await expect(page.getByTestId('dock')).toBeVisible();
    await pin(page, a.display_id);
    await expect(graphCard(page, a.display_id).getByRole('button', { name: 'Unpin', exact: true })).toBeVisible();
    // B current, so a click on A's card would make A current: the click that ends a drag must not.
    await uncover(page, b.display_id, a.display_id);
    await clickNode(page, b.display_id);
    await expect.poll(() => selectedNode(page)).toBe(b.display_id);
    const card = graphCard(page, a.display_id);
    const stageBox = (await stage(page).boundingBox())!;
    const before = (await card.boundingBox())!;
    // Right, unless the card has no room for it there.
    const dx = stageBox.x + stageBox.width - (before.x + before.width) >= 210 ? 200 : -200;

    await dragCard(page, a.display_id, dx);
    const moved = (await card.boundingBox())!;
    expect(Math.abs(moved.x - before.x - dx)).toBeLessThanOrEqual(2);
    expect(Math.abs(moved.y - before.y)).toBeLessThanOrEqual(2);
    // The click that ends the drag is not a click on the card: B stays current.
    expect(await selectedNode(page)).toBe(b.display_id);
    await expect(card).toHaveAttribute('data-current', 'false');

    await dragCard(page, a.display_id, 3000);
    const far = (await card.boundingBox())!;
    expect(far.x + far.width).toBeLessThanOrEqual(stageBox.x + stageBox.width + 1);
    expect(far.x + far.width).toBeGreaterThan(stageBox.x + stageBox.width - 5);
  });

  test('a pinned card is pushed back inside when the canvas shrinks', async ({ request, testUser, testProject, page }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Card A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Card B', []);
    await relate(request, testUser, testProject.key, a, b);

    await openGraph(page, testProject.key);
    await selectNode(page, a.display_id);
    await expect(page.getByTestId('dock')).toBeVisible();
    await pin(page, a.display_id);
    await dragCard(page, a.display_id, 3000);

    const viewport = page.viewportSize()!;
    await page.setViewportSize({ width: viewport.width - 300, height: viewport.height });
    const card = graphCard(page, a.display_id);
    await expect
      .poll(async () => {
        const s = (await stage(page).boundingBox())!;
        const c = (await card.boundingBox())!;
        return c.x >= s.x - 1 && c.y >= s.y - 1 && c.x + c.width <= s.x + s.width + 1 && c.y + c.height <= s.y + s.height + 1;
      })
      .toBe(true);
  });

  test('Shift-click opens a pinned card without changing the selection, and closes it again; Shift-double-click opens nothing', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Card A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Card B', []);
    await relate(request, testUser, testProject.key, a, b);

    await openGraph(page, testProject.key);
    await selectNode(page, a.display_id);
    await expect(page.getByTestId('dock')).toBeVisible();
    await pin(page, a.display_id);
    await uncover(page, b.display_id, a.display_id);

    await shiftClickNode(page, b.display_id);
    await expect(graphCard(page, b.display_id)).toHaveAttribute('data-pinned', 'true');
    expect(await selectedNode(page)).toBe(a.display_id);
    await expect(graphCard(page, a.display_id)).toBeVisible();

    await shiftClickNode(page, b.display_id);
    await expect(graphCard(page, b.display_id)).toBeHidden();
    expect(await selectedNode(page)).toBe(a.display_id);

    const url = page.url();
    const { x, y } = await nodePagePoint(page, b.display_id);
    await page.waitForTimeout(DOUBLE_CLICK_WINDOW_MS);
    await page.keyboard.down('Shift');
    await page.mouse.dblclick(x, y);
    await page.keyboard.up('Shift');
    // Past the double-click window: an open would have navigated by now.
    await page.waitForTimeout(1000);
    expect(page.url()).toBe(url);
    // The first click opened B's pinned card; the second, part of the double-click, did not close it.
    await expect(graphCard(page, b.display_id)).toBeVisible();
    await expect(graphCard(page, b.display_id)).toHaveAttribute('data-pinned', 'true');
  });

  test('Escape closes the unpinned card and leaves pinned ones; Close all closes them', async ({ request, testUser, testProject, page }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Card A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Card B', []);
    await relate(request, testUser, testProject.key, a, b);

    await openGraph(page, testProject.key);
    await selectNode(page, b.display_id);
    await expect(page.getByTestId('dock')).toBeVisible();
    await pin(page, b.display_id);
    await uncover(page, a.display_id, b.display_id);
    await clickNode(page, a.display_id);
    await expect.poll(() => selectedNode(page)).toBe(a.display_id);
    await expect(graphCard(page, a.display_id)).toBeVisible();

    await page.keyboard.press('Escape');
    await expect(graphCard(page, a.display_id)).toBeHidden();
    await expect(graphCard(page, b.display_id)).toBeVisible();
    await expect.poll(() => selectedNode(page)).toBeNull();

    await page.getByRole('button', { name: 'Close pinned (1)', exact: true }).click();
    await expect(graphCard(page, b.display_id)).toBeHidden();
    await expect(page.getByRole('button', { name: /^Close pinned/ })).toHaveCount(0);
  });

  test('a click on a pinned card makes its item current and the dock follows; Close on another pinned card changes nothing', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    // An item an agent can work on, so the Agents dock is on.
    const { repo, displayId: b } = await setUpAgentItem(request, testUser, testProject);
    try {
      const a = await itemIn(request, testUser, testProject.key, 'Card A', []);
      const c = await itemIn(request, testUser, testProject.key, 'Card C', []);
      await relate(request, testUser, testProject.key, a, { display_id: b });
      await relate(request, testUser, testProject.key, c, { display_id: b });
      const topLine = page.getByTestId('dock').getByTestId('dock-top-line');

      await openGraph(page, testProject.key);
      await selectNode(page, b);
      await pin(page, b);
      await uncover(page, a.display_id, b);
      await clickNode(page, a.display_id);
      await expect.poll(() => selectedNode(page)).toBe(a.display_id);
      await expect(topLine).toHaveText(new RegExp(`^${a.display_id}( |$)`));

      await clickCard(page, b, 'Fix login redirect');
      await expect.poll(() => selectedNode(page)).toBe(b);
      await expect(graphCard(page, a.display_id)).toBeHidden();
      await expect(topLine).toHaveText(new RegExp(`^${b}( |$)`));

      await uncover(page, c.display_id, b);
      await shiftClickNode(page, c.display_id);
      await expect(graphCard(page, c.display_id)).toHaveAttribute('data-pinned', 'true');
      await graphCard(page, c.display_id).getByRole('button', { name: 'Close', exact: true }).click();
      await expect(graphCard(page, c.display_id)).toBeHidden();
      expect(await selectedNode(page)).toBe(b);
      await expect(topLine).toHaveText(new RegExp(`^${b}( |$)`));
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("Mark done on a pinned card that isn't current moves that card's item", async ({ request, testUser, testProject, page }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Card A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Finish me', ['in_progress', 'in_review']);
    await relate(request, testUser, testProject.key, a, b);

    await openGraph(page, testProject.key);
    await selectNode(page, b.display_id);
    await expect(page.getByTestId('dock')).toBeVisible();
    await pin(page, b.display_id);
    await uncover(page, a.display_id, b.display_id);
    await clickNode(page, a.display_id);
    await expect.poll(() => selectedNode(page)).toBe(a.display_id);

    // A's card opens beside A and can hang over B's Mark done: drag B's card clear of it first.
    const card = graphCard(page, b.display_id);
    const markDone = card.getByRole('button', { name: 'Mark done', exact: true });
    await expect(selectionCard(page)).toContainText(a.display_id);
    await uncoverControl(page, markDone, b.display_id);
    expect(await selectedNode(page), "dragging B's card made it current").toBe(a.display_id);
    await markDone.click();
    await expect.poll(async () => (await api.getWorkItem(request, testUser.token, testProject.key, b.item_number)).status).toBe('done');
    await expect(card.getByTestId('work-item-graph-card-status')).toHaveText('Done', { timeout: 10000 });
    expect(await selectedNode(page)).toBe(b.display_id);
  });

  test('a refresh that drops a pinned item closes its card', async ({ request, testUser, testProject, page }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Card A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Card B', []);
    const c = await itemIn(request, testUser, testProject.key, 'Card C', []);
    // A stays linked once B goes.
    await relate(request, testUser, testProject.key, a, b);
    await relate(request, testUser, testProject.key, a, c);

    await openGraph(page, testProject.key);
    await selectNode(page, b.display_id);
    await pin(page, b.display_id);
    await expect(graphCard(page, b.display_id)).toBeVisible();

    await api.deleteWorkItem(request, testUser.token, testProject.key, b.item_number);
    // The graph's next refetch (a window focus) drops the node, and its card with it.
    await expect(async () => {
      await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange', { bubbles: true })));
      await expect(graphCard(page, b.display_id)).toBeHidden({ timeout: 1500 });
    }).toPass({ timeout: 20000 });
  });

  test('closing a card with the focus inside returns the focus to the canvas (ADEVT-697)', async ({ request, testUser, testProject, page }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Card A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Card B', []);
    await relate(request, testUser, testProject.key, a, b);

    await openGraph(page, testProject.key);
    await selectNode(page, a.display_id);
    const close = graphCard(page, a.display_id).getByRole('button', { name: 'Close', exact: true });
    await close.focus();
    await page.keyboard.press('Enter');
    await expect(graphCard(page, a.display_id)).toBeHidden();
    await expect.poll(() => page.evaluate(() => document.activeElement?.getAttribute('data-testid') ?? null)).toBe('work-item-graph-stage');
  });

  test("Details shows the item's description, latest comment, people, labels and milestone, and the next card opens the same way", async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Card A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Card B', []);
    await relate(request, testUser, testProject.key, a, b);
    // A link with no break in it, which must wrap inside the card, not widen it.
    const url = `https://example.test/${'a'.repeat(280)}`;
    const milestone = await api.createMilestone(request, testUser.token, testProject.key, { name: 'Details milestone' });
    await api.updateWorkItem(request, testUser.token, testProject.key, a.item_number, {
      description: `# Release notes\n\nThe link: ${url}`,
      assignee_id: testUser.id,
      milestone_id: milestone.id,
    });
    await api.createProjectLabel(request, testUser.token, testProject.key, { name: 'details-label', color: '#2563eb' });
    expect((await api.changeItemLabels(request, testUser.token, testProject.key, a.item_number, { add: ['details-label'] })).status).toBe(200);
    // The plain comment is the latest one shown: the reply to an inline comment, though newer, is not.
    await api.addComment(request, testUser.token, testProject.key, a.item_number, 'The plain comment');
    const inline = await api.addInlineComment(request, testUser.token, testProject.key, a.item_number, 'An inline note', {
      start_line: 3,
      end_line: 3,
      snippet: 'The link:',
    });
    await api.addInlineReply(request, testUser.token, testProject.key, a.item_number, 'A reply to the note', inline.id);

    await openGraph(page, testProject.key);
    await selectNode(page, a.display_id);
    const card = graphCard(page, a.display_id);
    // The title heads the card, and Details' sections sit under it.
    await expect(card.getByRole('heading', { level: 2, name: 'Card A', exact: true })).toBeVisible();
    await expect(detailsButton(page, a.display_id)).toHaveAttribute('aria-expanded', 'false');
    await expect(card.getByTestId('work-item-graph-card-description')).toHaveCount(0);

    const saved = detailsSaved(page);
    await detailsButton(page, a.display_id).click();
    await expect(detailsButton(page, a.display_id)).toHaveAttribute('aria-expanded', 'true');
    for (const section of ['Description', 'Latest comment', 'People and dates', 'Labels and milestone']) {
      await expect(card.getByRole('heading', { level: 3, name: section, exact: true })).toBeVisible();
    }
    const description = card.getByTestId('work-item-graph-card-description');
    await expect(description.getByRole('heading', { name: 'Release notes', exact: true })).toBeVisible();
    const comment = card.getByTestId('work-item-graph-card-comment');
    await expect(comment).toContainText('The plain comment');
    await expect(comment).toContainText(testUser.displayName);
    await expect(comment).not.toContainText('A reply to the note');
    await expect(card.getByTestId('work-item-graph-card-people')).toContainText(testUser.displayName);
    const labels = card.getByTestId('work-item-graph-card-labels');
    await expect(labels).toContainText('details-label');
    await expect(labels).toContainText('Details milestone');
    // The link overflows four lines: Show more lifts the clamp, and the card still doesn't widen.
    await description.getByRole('button', { name: 'Show more', exact: true }).click();
    await expect(description.getByRole('button', { name: 'Show less', exact: true })).toBeVisible();
    await expect(description).toContainText(url.slice(-40));
    const width = await card.evaluate((el) => ({ scroll: el.scrollWidth, client: el.clientWidth }));
    expect(width.scroll).toBeLessThanOrEqual(width.client);
    await saved;

    // The next card opens with Details, as this one was left.
    await selectNode(page, b.display_id);
    await expect(detailsButton(page, b.display_id)).toHaveAttribute('aria-expanded', 'true');
    await expect(graphCard(page, b.display_id).getByTestId('work-item-graph-card-people')).toContainText('Unassigned');

    // So does a card after a reload: the choice is the user's preference.
    const prefs = await reloadReadingPreferences(page);
    expect(prefs.find((p) => p.key === 'graphCardDetails')?.value).toBe(true);
    await waitReady(page);
    await selectNode(page, a.display_id);
    await expect(detailsButton(page, a.display_id)).toHaveAttribute('aria-expanded', 'true');
    await expect(card.getByTestId('work-item-graph-card-description')).toContainText('Release notes');
  });

  test('a long latest comment shows Show more, and pressing it reveals its last line', async ({ request, testUser, testProject, page }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Card A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Card B', []);
    await relate(request, testUser, testProject.key, a, b);
    // An agent's Done summary: far more than the four lines the card shows at first.
    const lines = Array.from({ length: 11 }, (_, i) => `Summary line ${i + 1}.`);
    await api.addComment(request, testUser.token, testProject.key, a.item_number, [...lines, 'The very last line.'].join('\n\n'));

    await openGraph(page, testProject.key);
    await selectNode(page, a.display_id);
    const saved = detailsSaved(page);
    await detailsButton(page, a.display_id).click();
    await saved;
    const comment = graphCard(page, a.display_id).getByTestId('work-item-graph-card-comment');
    const last = comment.getByText('The very last line.', { exact: true });
    // The clamp hides it, and says there is more.
    const more = comment.getByRole('button', { name: 'Show more', exact: true });
    await expect(more).toBeVisible();
    await expect(more).toHaveAttribute('aria-expanded', 'false');
    await expect(last).not.toBeInViewport();

    await more.click();
    await expect(last).toBeInViewport();
    await expect(comment.getByRole('button', { name: 'Show less', exact: true })).toHaveAttribute('aria-expanded', 'true');
  });

  test('a changed filter keeps the pinned cards whose items are still drawn, and clears the current item', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Card A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Card B', []);
    await relate(request, testUser, testProject.key, a, b);

    await openGraph(page, testProject.key);
    await selectNode(page, a.display_id);
    await expect(page.getByTestId('dock')).toBeVisible();
    await pin(page, a.display_id);
    await uncover(page, b.display_id, a.display_id);
    await clickNode(page, b.display_id);
    await expect.poll(() => selectedNode(page)).toBe(b.display_id);
    await expect(graphCard(page, b.display_id)).toHaveAttribute('data-pinned', 'false');

    // Emptying the status filter reloads the graph; both items are in it still.
    const reloaded = page.waitForRequest((r) => {
      const url = new URL(r.url());
      return r.method() === 'GET' && url.pathname.endsWith('/items') && url.searchParams.get('include') === 'relations' && !url.searchParams.has('status_category');
    });
    await page.getByRole('button', { name: /^Status/ }).filter({ visible: true }).click();
    await page.getByRole('button', { name: 'None', exact: true }).click();
    await reloaded;
    await waitReady(page);

    await expect(graphCard(page, a.display_id)).toBeVisible();
    await expect(graphCard(page, a.display_id)).toHaveAttribute('data-pinned', 'true');
    await expect(graphCard(page, b.display_id)).toBeHidden();
    await expect.poll(() => selectedNode(page)).toBeNull();
    // The pinned card is tied to its dot again, drawn by the new canvas.
    await expect.poll(() => tieStart(page, a.display_id)).not.toBeNull();
  });

  test("a live agent's branch and last message show in Details; with loom off there is no section and no request", async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    // Agent set-up outruns Playwright's 30 s default.
    test.setTimeout(120_000);
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      const other = await itemIn(request, testUser, testProject.key, 'Card B', []);
      await relate(request, testUser, testProject.key, other, { display_id: displayId });
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);

      await openGraph(page, testProject.key);
      await selectNode(page, displayId);
      const saved = detailsSaved(page);
      await detailsButton(page, displayId).click();
      const agentDetail = graphCard(page, displayId).getByTestId('work-item-graph-card-agent-detail');
      await expect(agentDetail).toContainText('agent/');
      await expect(agentDetail).toContainText('Claude asked a question');
      await saved;

      // The API runs with loom on; the page learns of it from the public settings, rewritten here as off.
      await page.route('**/api/v1/settings/public', async (route) => {
        const response = await route.fetch();
        const body = await response.json();
        await route.fulfill({ response, json: { ...body, data: { ...body.data, loom_enabled: false } } });
      });
      const agentReads: string[] = [];
      page.on('request', (req) => {
        const path = new URL(req.url()).pathname;
        if (path.includes('/agent-session')) agentReads.push(path);
      });
      const settingsRead = page.waitForResponse((r) => new URL(r.url()).pathname.endsWith('/api/v1/settings/public'));
      // The same graph page again, now with loom off; the saved Details choice comes with the reload.
      const prefs = await reloadReadingPreferences(page);
      expect(prefs.find((p) => p.key === 'graphCardDetails')?.value).toBe(true);
      await settingsRead;
      await waitReady(page);
      await selectNode(page, displayId);
      // Details opens, as it was left, with no agent section.
      await expect(detailsButton(page, displayId)).toHaveAttribute('aria-expanded', 'true');
      await expect(graphCard(page, displayId).getByTestId('work-item-graph-card-people')).toBeVisible();
      await expect(graphCard(page, displayId).getByTestId('work-item-graph-card-agent-detail')).toHaveCount(0);
      await page.waitForTimeout(2000);
      expect(agentReads).toEqual([]);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('an item that turns into a stand-in drops its actions and Details', async ({ request, testUser, testProject, page }) => {
    // Under the page's default open-items filter, a done item stays drawn only as a stand-in, while an
    // open item links to it.
    const a = await itemIn(request, testUser, testProject.key, 'Card A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Finish me', ['in_progress', 'in_review']);
    await relate(request, testUser, testProject.key, a, b);

    await openGraph(page, testProject.key);
    await selectNode(page, b.display_id);
    const card = graphCard(page, b.display_id);
    await detailsButton(page, b.display_id).click();
    await expect(card.getByTestId('work-item-graph-card-people')).toBeVisible();

    await card.getByRole('button', { name: 'Mark done', exact: true }).click();
    await expect.poll(async () => (await api.getWorkItem(request, testUser.token, testProject.key, b.item_number)).status).toBe('done');
    await expect(card.getByRole('button', { name: 'Mark done', exact: true })).toHaveCount(0, { timeout: 10000 });
    await expect.poll(async () => (await nodeState(page, b.display_id))?.standIn).toBe(true);
    await expect(card.getByRole('button', { name: 'Details', exact: true })).toHaveCount(0);
    await expect(card.getByTestId('work-item-graph-card-people')).toHaveCount(0);
    await expect(card).toContainText('Finish me');
    await expect(card.getByRole('link', { name: 'Open item', exact: true })).toBeVisible();
  });

  test("a click on Details on a pinned card that isn't current makes its item current", async ({ request, testUser, testProject, page }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Card A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Card B', []);
    await relate(request, testUser, testProject.key, a, b);

    await openGraph(page, testProject.key);
    await selectNode(page, a.display_id);
    await expect(page.getByTestId('dock')).toBeVisible();
    await pin(page, a.display_id);
    // Escape clears the current item and leaves the pinned card, which is then not current.
    await page.keyboard.press('Escape');
    await expect.poll(() => selectedNode(page)).toBeNull();
    const card = graphCard(page, a.display_id);
    await expect(card).toHaveAttribute('data-current', 'false');

    await detailsButton(page, a.display_id).click();
    await expect.poll(() => selectedNode(page)).toBe(a.display_id);
    await expect(card).toHaveAttribute('data-current', 'true');
    await expect(detailsButton(page, a.display_id)).toHaveAttribute('aria-expanded', 'true');
    await expect(card.getByTestId('work-item-graph-card-people')).toBeVisible();
  });
});
