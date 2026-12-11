import type { Page } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { setUpAgentItem } from '../../lib/loom';
import {
  clickNode,
  DOUBLE_CLICK_WINDOW_MS,
  emptyCanvasPoint,
  graphCard,
  itemIn,
  nodePagePoint,
  relate,
  selectNode,
  selectedNode,
  shiftClickNode,
  stage,
  viewportPoint,
  waitReady,
} from '../../lib/workItemGraph';

// Several cards on the Graph page: pinned cards stay where they are put, can be dragged inside the
// canvas and are tied to their dot by a line; Shift-click pins; a click on a pinned card makes its item
// current; Escape and Close all; and the focus going back to the canvas when a card closes (ADEVT-697).
// Data is set up through the API; only the cards go through the page.

// Room for a few cards beside the open dock.
test.use({ viewport: { width: 1600, height: 1000 } });

async function openGraph(page: Page, projectKey: string) {
  await page.goto(`/d/projects/${projectKey}/graph`);
  await waitReady(page);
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
    const heading = [...card.querySelectorAll('p')].find((p) => p.textContent === text);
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

    const card = graphCard(page, b.display_id);
    await card.getByRole('button', { name: 'Mark done', exact: true }).click();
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
});
