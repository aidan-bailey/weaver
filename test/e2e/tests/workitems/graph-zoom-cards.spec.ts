import type { Page } from '@playwright/test';
import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  canvas,
  cardIds,
  completeWorkItem,
  createBlockedPair,
  DOUBLE_CLICK_WINDOW_MS,
  findNode,
  graphCard,
  itemIn,
  layoutCount,
  nodePagePoint,
  nodeState,
  relate,
  selectedNode,
  selectionCard,
  viewportPoint,
  waitReady,
  zoomCard,
  zoomIntoCards,
  zoomOutOfCards,
} from '../../lib/workItemGraph';

// Cards by zoom on the Graph page (ADEVT-589): past the fitted view the dots turn into cards, and
// zooming back out turns them into dots; the ring around the current dot hides while cards show.
// Data is set up through the API; only the camera, the clicks and the toggles go through the page.

test.use({ viewport: { width: 1600, height: 1000 } });

/** The centre of an item's small card, in page coordinates. */
async function zoomCardCentre(page: Page, displayId: string) {
  const box = await zoomCard(page, displayId).boundingBox();
  expect(box, `${displayId} has no card`).not.toBeNull();
  return { x: box!.x + box!.width / 2, y: box!.y + box!.height / 2 };
}

/**
 * Pans the canvas with a drag from its centre (a small card there hands the press to the canvas), so the
 * midpoint of the named nodes comes to the centre. A pause before the release ends the pan without
 * Sigma's inertia.
 */
async function centreOn(page: Page, ids: string[]) {
  const box = (await canvas(page).boundingBox())!;
  const centre = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
  const points = await Promise.all(ids.map((id) => nodePagePoint(page, id)));
  const dx = centre.x - points.reduce((sum, p) => sum + p.x, 0) / points.length;
  const dy = centre.y - points.reduce((sum, p) => sum + p.y, 0) / points.length;
  if (Math.hypot(dx, dy) >= 5) await panBy(page, dx, dy);
  return centre;
}

/** Pans the canvas by a drag from its centre, which moves everything drawn by `(dx, dy)`. */
async function panBy(page: Page, dx: number, dy: number) {
  const box = (await canvas(page).boundingBox())!;
  const centre = { x: box.x + box.width / 2, y: box.y + box.height / 2 };
  await page.mouse.move(centre.x, centre.y);
  await page.mouse.down();
  await page.mouse.move(centre.x + dx, centre.y + dy, { steps: 10 });
  await page.waitForTimeout(300);
  await page.mouse.up();
  await waitReady(page);
}

/**
 * Zooms in until every one of `ids` has a card wholly inside the canvas: before each wheel step, and
 * after the last, the nodes' midpoint is panned to the centre, where the step turns, so they stay in
 * view as the camera closes in.
 */
async function zoomIntoCardsOf(page: Page, ids: string[]) {
  let seen = await cardIds(page);
  for (let i = 0; i < 6 && !ids.every((id) => seen.includes(id)); i++) {
    const centre = await centreOn(page, ids);
    await page.mouse.move(centre.x, centre.y);
    await page.mouse.wheel(0, -100);
    await waitReady(page);
    seen = await cardIds(page);
  }
  await centreOn(page, ids);
  seen = await cardIds(page);
  const box = (await canvas(page).boundingBox())!;
  for (const id of ids) {
    expect(seen, `zooming in never gave ${id} a card`).toContain(id);
    const card = (await zoomCard(page, id).boundingBox())!;
    expect(
      card.x >= box.x && card.y >= box.y && card.x + card.width <= box.x + box.width && card.y + card.height <= box.y + box.height,
      `${id}'s card is not wholly on the canvas`,
    ).toBe(true);
  }
}

/** Clicks Fit and waits until the dots are back. */
async function fit(page: Page) {
  await page.getByRole('button', { name: 'Fit', exact: true }).click();
  await waitReady(page);
  await expect.poll(() => cardIds(page)).toEqual([]);
}

test.describe('Graph cards by zoom', () => {
  test('zooming into a cluster turns the dots into cards, and zooming out turns them back', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Zoom A', []);
    const others = [];
    for (const title of ['Zoom B', 'Zoom C', 'Zoom D', 'Zoom E']) {
      const item = await itemIn(request, testUser, testProject.key, title, []);
      await relate(request, testUser, testProject.key, item, a);
      others.push(item);
    }
    const ids = [a, ...others].map((i) => i.display_id);

    await page.goto(`/d/projects/${testProject.key}/graph`);
    await waitReady(page);
    expect(await cardIds(page)).toEqual([]);

    // Nothing selected.
    await zoomIntoCards(page, a.display_id);
    const carded = await cardIds(page);
    expect(carded).toContain(a.display_id);
    for (const id of carded) expect(ids).toContain(id);
    await expect(zoomCard(page, a.display_id)).toBeVisible();
    await expect(zoomCard(page, a.display_id)).toContainText('Zoom A');
    await zoomOutOfCards(page, ids);
    expect(await cardIds(page)).toEqual([]);

    // The ring around the current dot hides while cards show. Find may already zoom far enough.
    const ring = page.getByTestId('work-item-graph-ring');
    await findNode(page, a.display_id);
    await waitReady(page);
    await zoomIntoCards(page, a.display_id);
    await expect(ring).toBeHidden();
    await zoomOutOfCards(page, ids);
    await expect(ring).toBeVisible();
  });

  test('a card shows what its dot shows', async ({ request, testUser, testProject, page }) => {
    const key = testProject.key;
    const parent = await api.createWorkItem(request, testUser.token, key, { title: 'Zoom parent', type: 'epic' });
    const sub = await api.createSubItem(request, testUser.token, key, parent.item_number, { title: 'Zoom sub', type: 'task' });
    await completeWorkItem(request, testUser.token, key, sub.item_number);
    const { blocker, blocked } = await createBlockedPair(request, testUser.token, key);
    await relate(request, testUser, key, parent, blocker);

    // The Items page's Graph view loads done items; the Graph page's first visit filters them out.
    await page.goto(`/d/projects/${key}/items?view=graph`);
    await waitReady(page);

    await zoomIntoCards(page, parent.display_id);
    await expect(zoomCard(page, parent.display_id)).toHaveAttribute('data-ready', 'true');
    await fit(page);

    await zoomIntoCards(page, sub.display_id);
    await expect(zoomCard(page, sub.display_id)).toHaveAttribute('data-faded', 'true');
    await fit(page);

    await zoomIntoCards(page, blocked.display_id);
    await expect(zoomCard(page, blocked.display_id)).toContainText('Blocked');
    await fit(page);

    await zoomIntoCards(page, blocker.display_id);
    await expect(zoomCard(page, blocker.display_id)).toContainText('Can start');
    await fit(page);
  });

  test('a click on a card opens its full card in place, and its Mark done moves the item', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const key = testProject.key;
    const item = await itemIn(request, testUser, key, 'Finish me', ['in_progress', 'in_review']);
    const other = await itemIn(request, testUser, key, 'Stays open', []);
    await relate(request, testUser, key, item, other);
    const id = item.display_id;

    await page.goto(`/d/projects/${key}/graph`);
    await waitReady(page);
    await zoomIntoCards(page, id);
    await zoomCard(page, id).click();

    await expect.poll(() => selectedNode(page)).toBe(id);
    const card = selectionCard(page);
    await expect(card).toBeVisible();
    await expect(card).toContainText(id);
    await expect(zoomCard(page, id)).toHaveCount(0);
    // The selection opens the dock, which narrows the canvas: a resize keeps the cards.
    await expect(page.getByTestId('dock')).toBeVisible();
    await waitReady(page);
    const carded = await cardIds(page);
    expect(carded).toContain(id);
    // The full card stands on its node, not beside it.
    await expect
      .poll(async () => {
        const { x } = await nodePagePoint(page, id);
        const box = (await card.boundingBox())!;
        return x >= box.x && x <= box.x + box.width;
      })
      .toBe(true);

    const patched = page.waitForResponse(
      (res) => res.request().method() === 'PATCH' && new URL(res.url()).pathname.endsWith(`/projects/${key}/items/${item.item_number}`),
    );
    await card.getByRole('button', { name: 'Mark done', exact: true }).click();
    await patched;
    await expect(card.getByTestId('work-item-graph-card-status')).toHaveText('Done', { timeout: 10000 });
    expect(await layoutCount(page)).toBe(1);
    expect(await cardIds(page)).toEqual(carded);

    // Done, it stays on the Graph page as a stand-in through its relation, and its small card fades.
    await page.keyboard.press('Escape');
    await expect(zoomCard(page, id)).toBeVisible();
    await expect(zoomCard(page, id)).toHaveAttribute('data-faded', 'true');
  });

  test('a node hidden by the unlinked toggle has no card', async ({ request, testUser, testProject, page }) => {
    const key = testProject.key;
    const loner = await itemIn(request, testUser, key, 'Zoom loner', []);
    const a = await itemIn(request, testUser, key, 'Linked A', []);
    const b = await itemIn(request, testUser, key, 'Linked B', []);
    await relate(request, testUser, key, a, b);
    const id = loner.display_id;

    await page.goto(`/d/projects/${key}/graph`);
    await waitReady(page);
    const toggle = page.getByLabel('Unlinked items (1)');
    await toggle.check();
    await waitReady(page);
    await zoomIntoCards(page, id);
    await expect(zoomCard(page, id)).toBeVisible();

    await toggle.uncheck();
    await expect(zoomCard(page, id)).toHaveCount(0);
    expect(await cardIds(page)).not.toContain(id);
    await waitReady(page);
    expect(await cardIds(page)).not.toContain(id);
    await expect(zoomCard(page, id)).toHaveCount(0);
    expect((await nodeState(page, id))!.visible).toBe(false);
  });
  test('a wheel turn over a card zooms, and a drag on a card pans without selecting', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const key = testProject.key;
    const a = await itemIn(request, testUser, key, 'Wheel A', []);
    const b = await itemIn(request, testUser, key, 'Wheel B', []);
    await relate(request, testUser, key, a, b);

    await page.goto(`/d/projects/${key}/items?view=graph`);
    await waitReady(page);
    await zoomIntoCards(page, a.display_id);
    const scrollY = () => page.evaluate(() => window.scrollY);
    const startY = await scrollY();
    // Whether each wheel turn over a card had its default prevented, as the window sees it: this page
    // has nothing to scroll at this size, so the scroll position alone can't tell.
    await page.evaluate(() => {
      const w = window as unknown as { cardWheels: boolean[] };
      w.cardWheels = [];
      window.addEventListener('wheel', (e) => {
        if (e.target instanceof Element && e.target.closest('[data-testid="work-item-graph-zoom-card"]')) w.cardWheels.push(e.defaultPrevented);
      });
    });

    // The wheel over a card zooms the canvas as over the canvas itself, and never scrolls the page.
    let seen = await cardIds(page);
    let turns = 0;
    for (; turns < 4 && seen.length > 0; turns++) {
      const { x, y } = await zoomCardCentre(page, a.display_id);
      await page.mouse.move(x, y);
      await page.mouse.wheel(0, 100);
      await waitReady(page);
      expect(await scrollY()).toBe(startY);
      seen = await cardIds(page);
    }
    expect(seen, 'the wheel over a card never zoomed out of the cards').toEqual([]);
    expect(await scrollY()).toBe(startY);
    const prevented = await page.evaluate(() => (window as unknown as { cardWheels: boolean[] }).cardWheels);
    expect(prevented, 'a wheel turn over a card kept its default (a page scroll)').toEqual(Array(turns).fill(true));

    // A press on a card that moves pans the canvas, and its release selects nothing.
    await zoomIntoCards(page, a.display_id);
    const { x, y } = await zoomCardCentre(page, a.display_id);
    const from = (await viewportPoint(page, b.display_id))!;
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x + 100, y, { steps: 10 });
    await page.mouse.up();
    await waitReady(page);
    const to = (await viewportPoint(page, b.display_id))!;
    expect(Math.hypot(to.x - from.x, to.y - from.y)).toBeGreaterThan(50);
    expect(await selectedNode(page)).toBeNull();
  });

  test('a double-click on a card opens the item page and presses nothing on the card that replaced it', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const key = testProject.key;
    const m = await itemIn(request, testUser, key, 'Double M', ['in_progress', 'in_review']);
    const n = await itemIn(request, testUser, key, 'Double N', []);
    await relate(request, testUser, key, m, n);
    const itemUrl = new RegExp(`/d/projects/${key}/items/${m.item_number}$`);
    const patches: string[] = [];
    page.on('request', (r) => {
      if (r.method() === 'PATCH') patches.push(new URL(r.url()).pathname);
    });

    // Closed: the first click's selection opens the dock, which narrows the canvas and moves the nodes,
    // and the full card that replaced the small one, before the second click lands. M is brought to the
    // middle first, so the second click's point stays on the narrowed canvas.
    await api.setPreference(request, testUser.token, 'dock_open', false);
    await page.goto(`/d/projects/${key}/graph`);
    await waitReady(page);
    await expect(page.getByTestId('dock')).toBeHidden();
    await zoomIntoCardsOf(page, [m.display_id]);
    patches.length = 0;
    let { x, y } = await zoomCardCentre(page, m.display_id);
    await page.mouse.dblclick(x, y);
    await expect(page).toHaveURL(itemUrl);
    await page.waitForTimeout(2000);
    expect(patches).toEqual([]);

    // Open: nothing moves, so the second click, a moment after the first (as a hand's is), lands on the
    // full card standing in place of the small one. M sits near the canvas's right edge, so that card is
    // clamped inside the stage and its Pin lies under the small card: the second click stops before it.
    await api.setPreference(request, testUser.token, 'dock_open', true);
    await page.goto(`/d/projects/${key}/graph`);
    await waitReady(page);
    await expect(page.getByTestId('dock')).toBeVisible();
    await zoomIntoCardsOf(page, [m.display_id]);
    const box = (await canvas(page).boundingBox())!;
    await panBy(page, box.x + box.width - 60 - (await nodePagePoint(page, m.display_id)).x, 0);
    const small = (await zoomCard(page, m.display_id).boundingBox())!;

    // Where the full card's Pin lands: one click shows it, and Escape brings the small card back.
    ({ x, y } = await nodePagePoint(page, m.display_id));
    await page.mouse.click(x, y);
    const pin = selectionCard(page).locator('[data-card-control]').first();
    await expect(pin).toBeVisible();
    const pinBox = (await pin.boundingBox())!;
    const at = { x: pinBox.x + pinBox.width / 2, y: pinBox.y + pinBox.height / 2 };
    const inside = (r: { x: number; y: number; width: number; height: number }) =>
      at.x > r.x && at.x < r.x + r.width && at.y > r.y && at.y < r.y + r.height;
    expect(inside(small) && inside(box), `the full card's Pin (${at.x}, ${at.y}) is not on the small card`).toBe(true);
    await page.keyboard.press('Escape');
    await expect(selectionCard(page)).toHaveCount(0);
    await expect(zoomCard(page, m.display_id)).toBeVisible();
    await page.waitForTimeout(DOUBLE_CLICK_WINDOW_MS);

    // Each click's target, as the document's capture sees it first, and whether it went on past the
    // layer: a click stopped there never reaches its target or bubbles back to the document.
    await page.evaluate(() => {
      const w = window as unknown as { clicks: { control: boolean; bubbled: boolean }[] };
      w.clicks = [];
      document.addEventListener(
        'click',
        (e) => w.clicks.push({ control: e.target instanceof Element && e.target.closest('[data-card-control], button') !== null, bubbled: false }),
        true,
      );
      document.addEventListener('click', () => {
        w.clicks[w.clicks.length - 1].bubbled = true;
      });
    });
    patches.length = 0;
    await page.mouse.click(at.x, at.y);
    await page.waitForTimeout(100);
    await page.mouse.click(at.x, at.y);
    await expect(page).toHaveURL(itemUrl);
    const clicks = await page.evaluate(() => (window as unknown as { clicks: { control: boolean; bubbled: boolean }[] }).clicks);
    expect(clicks, 'the second click was not on a control of the full card, or reached it').toEqual([
      { control: false, bubbled: true },
      { control: true, bubbled: false },
    ]);
    await page.waitForTimeout(2000);
    expect(patches).toEqual([]);
  });

  test('Enter on a focused card makes it current; Shift-click on a card pins its full card; Ctrl-click opens a new tab', async ({
    request,
    testUser,
    testProject,
    page,
    context,
  }) => {
    const key = testProject.key;
    const a = await itemIn(request, testUser, key, 'Pin A', []);
    const b = await itemIn(request, testUser, key, 'Pin B', []);
    await relate(request, testUser, key, a, b);
    const id = a.display_id;

    await page.goto(`/d/projects/${key}/graph`);
    await waitReady(page);
    // A in the middle: the selection opens the dock, which narrows the canvas, and A stays in view.
    await zoomIntoCardsOf(page, [id]);

    // Enter on a focused card makes its item current, and the focus moves into the full card in its place.
    await zoomCard(page, id).focus();
    await page.keyboard.press('Enter');
    await expect.poll(() => selectedNode(page)).toBe(id);
    await expect(selectionCard(page)).toBeVisible();
    await expect.poll(() => selectionCard(page).evaluate((el) => el.contains(document.activeElement))).toBe(true);
    await page.keyboard.press('Escape');
    await expect(selectionCard(page)).toHaveCount(0);
    await expect(zoomCard(page, id)).toBeVisible();

    // Shift-click toggles its pinned card, beside the small card, and selects nothing.
    await zoomCard(page, id).click({ modifiers: ['Shift'] });
    await expect(graphCard(page, id)).toHaveAttribute('data-pinned', 'true');
    expect(await selectedNode(page)).toBeNull();

    // A modifier key is the browser's: a new tab, and nothing is selected here. Out of the Shift-click's
    // double-click window first: a second click there is the double-click's, and does nothing more.
    await page.waitForTimeout(DOUBLE_CLICK_WINDOW_MS);
    const popup = context.waitForEvent('page');
    await zoomCard(page, id).click({ modifiers: ['ControlOrMeta'] });
    const opened = await popup;
    await opened.waitForURL(new RegExp(`/d/projects/${key}/items/${a.item_number}$`));
    await opened.close();
    expect(await selectedNode(page)).toBeNull();
  });
});
