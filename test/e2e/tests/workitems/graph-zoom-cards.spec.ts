import type { Locator, Page } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { setUpAgentItem, startAgentAndWait } from '../../lib/loom';
import {
  canvas,
  cardIds,
  completeWorkItem,
  createBlockedPair,
  DOUBLE_CLICK_WINDOW_MS,
  emptyCanvasPoint,
  findNode,
  graphCard,
  highlightedNodes,
  hoverNode,
  itemIn,
  labelsDrawn,
  layoutCount,
  nodePagePoint,
  nodeState,
  pointerOnNode,
  relate,
  selectedNode,
  selectionCard,
  selectNode,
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

/**
 * How far apart points are in card units, as the canvas judges it (`spread` in
 * `web/src/utils/workItemGraphZoom.ts`): the median over the points of the distance to the nearest other
 * point, each distance being the larger of |dx| / 224 and |dy| / 64.
 */
function spreadOf(points: { x: number; y: number }[]) {
  if (points.length < 2) return Infinity;
  const nearest = points
    .map((p, i) =>
      Math.min(...points.filter((_, j) => j !== i).map((q) => Math.max(Math.abs(p.x - q.x) / 224, Math.abs(p.y - q.y) / 64))),
    )
    .sort((a, b) => a - b);
  const mid = nearest.length >> 1;
  return nearest.length % 2 === 1 ? nearest[mid] : (nearest[mid - 1] + nearest[mid]) / 2;
}

/** The spread of the nodes with a card now, from where the canvas draws them. */
async function cardSpread(page: Page) {
  const points = await Promise.all((await cardIds(page)).map((id) => viewportPoint(page, id)));
  return spreadOf(points.map((p) => p!));
}

/** The nodes in view, as the canvas counts them: drawn inside the canvas grown by half a card on each side. */
async function inViewIds(page: Page, ids: string[]) {
  const box = (await canvas(page).boundingBox())!;
  const points = await Promise.all(ids.map((id) => viewportPoint(page, id)));
  return ids.filter((_, i) => {
    const p = points[i];
    return p !== null && p.x >= -112 && p.x <= box.width + 112 && p.y >= -32 && p.y <= box.height + 32;
  }).sort();
}

/** A page point inside an item's small card where the card itself takes the click (no other card covers it), or null. */
function cardHitPoint(page: Page, displayId: string) {
  return zoomCard(page, displayId).evaluate((el) => {
    const r = el.getBoundingClientRect();
    for (let fy = 0.5; fy > 0.05; fy -= 0.15) {
      for (const fx of [0.5, 0.65, 0.35, 0.8, 0.2, 0.92, 0.08]) {
        for (const y of [r.top + r.height * fy, r.top + r.height * (1 - fy)]) {
          const x = r.left + r.width * fx;
          if (el.contains(document.elementFromPoint(x, y))) return { x, y };
        }
      }
    }
    return null;
  });
}

const SLOW_FRAME_MS = 300;

/**
 * Gives the page one animation frame every 300 ms, as a busy computer does. Over 250 ms, a wheel's zoom
 * goes from its first frame straight to its last, and no later frame puts right what that one got wrong.
 */
async function slowFrames(page: Page) {
  await page.evaluate((wait) => {
    const next = window.requestAnimationFrame.bind(window);
    window.requestAnimationFrame = (draw) => window.setTimeout(() => next(draw), wait);
    window.cancelAnimationFrame = (id) => window.clearTimeout(id);
  }, SLOW_FRAME_MS);
}

/**
 * Turns the wheel once over a page point, which zooms in or out past where cards start and stop, and waits for
 * the switch and the camera. Once only: a second turn's frames would put right what the first got wrong.
 */
async function wheelOnce(page: Page, at: { x: number; y: number }, to: 'cards' | 'dots') {
  await page.mouse.move(at.x, at.y);
  await page.mouse.wheel(0, to === 'cards' ? -100 : 100);
  await expect.poll(async () => (await cardIds(page)).length > 0).toBe(to === 'cards');
  await waitReady(page);
}

/**
 * How far, in pixels, the middle of `mark` is from the node it belongs to, on a page with slow frames. Read once,
 * after the next draws: until then a node read at a wrong position is reported there too, so the two agree.
 */
async function offNode(page: Page, mark: Locator, displayId: string) {
  await page.waitForTimeout(3 * SLOW_FRAME_MS);
  const box = (await mark.boundingBox())!;
  const node = await nodePagePoint(page, displayId);
  return Math.hypot(box.x + box.width / 2 - node.x, box.y + box.height / 2 - node.y);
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

  test('a zoom whose last frame turns the dots into cards puts the card on its node', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Slow A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Slow B', []);
    await relate(request, testUser, testProject.key, a, b);
    await page.goto(`/d/projects/${testProject.key}/graph`);
    await waitReady(page);

    await slowFrames(page);
    await wheelOnce(page, await nodePagePoint(page, a.display_id), 'cards');
    await expect(zoomCard(page, a.display_id)).toBeVisible();
    expect(await offNode(page, zoomCard(page, a.display_id), a.display_id)).toBeLessThan(3);
  });

  test('a zoom whose last frame turns the cards into dots puts the ring on its node', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Slow A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Slow B', []);
    await relate(request, testUser, testProject.key, a, b);
    // Open from the start, so the selection moves nothing.
    await api.setPreference(request, testUser.token, 'dock_open', true);
    await page.goto(`/d/projects/${testProject.key}/graph`);
    await waitReady(page);
    await expect(page.getByTestId('dock')).toBeVisible();
    const ring = page.getByTestId('work-item-graph-ring');
    await selectNode(page, a.display_id);
    await expect(ring).toBeVisible();
    await wheelOnce(page, await nodePagePoint(page, a.display_id), 'cards');
    await expect(ring).toBeHidden();

    await slowFrames(page);
    await wheelOnce(page, await emptyCanvasPoint(page, [a.display_id, b.display_id]), 'dots');
    await expect(ring).toBeVisible();
    expect(await offNode(page, ring, a.display_id)).toBeLessThan(3);
  });

  test("cards take the place of Sigma's labels and of its hover, and the dots get both back", async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const a = await itemIn(request, testUser, testProject.key, 'Label A', []);
    const b = await itemIn(request, testUser, testProject.key, 'Label B', []);
    await relate(request, testUser, testProject.key, a, b);
    const ids = [a.display_id, b.display_id];
    // The canvas's tooltip names the node; a card's type badge has a tooltip of its own.
    const tooltip = page.getByRole('tooltip').filter({ hasText: a.display_id });

    await page.goto(`/d/projects/${testProject.key}/graph`);
    await waitReady(page);
    expect(await labelsDrawn(page)).toBe(true);
    // The dot's own hover, as the cursor shows it once Sigma has resolved it.
    await hoverNode(page, a.display_id);
    await expect.poll(() => pointerOnNode(page)).toBe(true);
    await expect(tooltip).toBeVisible();
    const empty = await emptyCanvasPoint(page, ids);
    await page.mouse.move(empty.x, empty.y);
    await expect.poll(() => pointerOnNode(page)).toBe(false);

    await zoomIntoCardsOf(page, [a.display_id]);
    expect(await labelsDrawn(page)).toBe(false);
    // The pointer on the node is on its card: the canvas never hears of it, so no hover, tooltip or highlight,
    // for a bounded wait longer than Sigma takes to resolve a hover.
    await hoverNode(page, a.display_id);
    await expect(zoomCard(page, a.display_id)).toBeVisible();
    await page.waitForTimeout(1000);
    expect(await pointerOnNode(page)).toBe(false);
    await expect(tooltip).toHaveCount(0);
    expect(await highlightedNodes(page)).toEqual([]);

    await zoomOutOfCards(page, ids);
    expect(await labelsDrawn(page)).toBe(true);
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
    // A card hides its dot's shape, so it names the type.
    await expect(zoomCard(page, parent.display_id).getByText('Epic', { exact: true })).toBeVisible();
    await fit(page);

    await zoomIntoCards(page, sub.display_id);
    await expect(zoomCard(page, sub.display_id)).toHaveAttribute('data-faded', 'true');
    await fit(page);

    await zoomIntoCards(page, blocked.display_id);
    await expect(zoomCard(page, blocked.display_id)).toContainText('Blocked');
    // The type badge shares the header with the status and the Blocked chip; all three still show.
    await expect(zoomCard(page, blocked.display_id).getByText('Task', { exact: true })).toBeVisible();
    await expect(zoomCard(page, blocked.display_id).getByText('Blocked', { exact: true })).toBeVisible();
    await fit(page);

    await zoomIntoCards(page, blocker.display_id);
    await expect(zoomCard(page, blocker.display_id)).toContainText('Can start');
    await fit(page);
  });

  test("a card's type badge leaves its header room for the status and the chip", async ({ request, testUser, testProject, page }) => {
    const key = testProject.key;
    // Feedback is the widest type badge, and Blocked the widest chip.
    const blocker = await api.createWorkItem(request, testUser.token, key, { title: 'Zoom blocker', type: 'task' });
    const blocked = await api.createWorkItem(request, testUser.token, key, { title: 'Zoom feedback', type: 'feedback' });
    await api.createRelation(request, testUser.token, key, blocked.item_number, { target_display_id: blocker.display_id, relation_type: 'blocked_by' });

    await page.goto(`/d/projects/${key}/items?view=graph`);
    await waitReady(page);
    await zoomIntoCards(page, blocked.display_id);

    const card = zoomCard(page, blocked.display_id);
    await expect(card.getByText('Feedback', { exact: true })).toBeVisible();
    const cardBox = (await card.boundingBox())!;
    const status = (await card.getByText('New', { exact: true }).boundingBox())!;
    const chip = (await card.getByText('Blocked', { exact: true }).boundingBox())!;
    // The status shows whole, clear of the chip (its box keeps its width even when its clipping
    // container shrinks to nothing), and the chip ends inside the card.
    expect(status.x + status.width).toBeLessThanOrEqual(chip.x);
    expect(chip.x + chip.width).toBeLessThanOrEqual(cardBox.x + cardBox.width);
  });

  test("a card's type badge tooltip goes when a wheel turn zooms the card out from under the pointer", async ({ request, testUser, testProject, page }) => {
    const key = testProject.key;
    const a = await itemIn(request, testUser, key, 'Badge tip A', []);
    const b = await itemIn(request, testUser, key, 'Badge tip B', []);
    await relate(request, testUser, key, a, b);

    await page.goto(`/d/projects/${key}/items?view=graph`);
    await waitReady(page);
    // Zooming about the node keeps it where the fitted view drew it, often at the canvas's edge, where the
    // stage clips the card and the badge's centre lies outside it: centre the card wholly on the canvas first.
    await zoomIntoCardsOf(page, [a.display_id]);

    const badge = zoomCard(page, a.display_id).getByText('Task', { exact: true });
    const stageBox = (await canvas(page).boundingBox())!;
    const badgeBox = (await badge.boundingBox())!;
    expect(
      badgeBox.x >= stageBox.x && badgeBox.y >= stageBox.y &&
        badgeBox.x + badgeBox.width <= stageBox.x + stageBox.width && badgeBox.y + badgeBox.height <= stageBox.y + stageBox.height,
      'the badge is not wholly on the canvas',
    ).toBe(true);
    await badge.hover();
    const tooltip = page.getByRole('tooltip').filter({ hasText: /^Type$/ });
    await expect(tooltip).toBeVisible();
    const before = (await badge.boundingBox())!;

    // The wheel zooms in about the pointer, so the badge moves away from it with no mouse move, which
    // fires no mouseleave.
    await page.mouse.wheel(0, -100);
    await waitReady(page);
    await expect(zoomCard(page, a.display_id)).toBeVisible();
    const after = (await badge.boundingBox())!;
    expect(Math.hypot(after.x - before.x, after.y - before.y), 'the wheel never moved the badge').toBeGreaterThan(5);
    await expect(tooltip).toHaveCount(0);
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

  test("a full card opens with its top on its small card's top, with and without an agent row", async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    // The start's set-up, the session's first sync and two passes outrun Playwright's 30 s default.
    test.setTimeout(120_000);
    const { repo, item, displayId: agentId } = await setUpAgentItem(request, testUser, testProject);
    try {
      const plain = await itemIn(request, testUser, testProject.key, 'No agent here', []);
      await relate(request, testUser, testProject.key, plain, { display_id: agentId });
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);

      // The dock open from the start, so a selection moves nothing on the canvas.
      await api.setPreference(request, testUser.token, 'dock_open', true);
      // The small card is sized in rem: at the default root font size, then at the large one (the test user's own
      // preference, gone with the user).
      for (const [fontSize, rootPx] of [[null, '17.6px'], ['large', '19.4px']] as const) {
        if (fontSize) await api.setPreference(request, testUser.token, 'fontSize', fontSize);
        await page.goto(`/d/projects/${testProject.key}/graph`);
        await waitReady(page);
        await expect.poll(() => page.evaluate(() => getComputedStyle(document.documentElement).fontSize)).toBe(rootPx);
        await expect(page.getByTestId('dock')).toBeVisible();
        await expect.poll(() => nodeState(page, agentId).then((n) => n?.agentMark ?? null), { timeout: 15_000 }).not.toBeNull();

        const heights: Record<string, number> = {};
        for (const [id, hasAgentRow] of [[plain.display_id, false], [agentId, true]] as const) {
          await zoomIntoCardsOf(page, [id]);
          const small = zoomCard(page, id);
          // The header and the title, and the agent's line under them when it has one.
          await expect.poll(() => small.evaluate((el) => el.firstElementChild!.children.length)).toBe(hasAgentRow ? 3 : 2);
          const before = (await small.boundingBox())!;
          heights[id] = before.height;
          const hit = (await cardHitPoint(page, id))!;
          await page.waitForTimeout(DOUBLE_CLICK_WINDOW_MS);
          await page.mouse.click(hit.x, hit.y);
          await expect.poll(() => selectedNode(page)).toBe(id);
          const card = selectionCard(page);
          await expect(card).toContainText(id);
          await expect
            .poll(async () => Math.abs((await card.boundingBox())!.y - before.y), {
              message: `${id}'s full card is not level with its small card at a ${rootPx} root`,
            })
            .toBeLessThanOrEqual(1);
          await page.keyboard.press('Escape');
          await expect(selectionCard(page)).toHaveCount(0);
          await fit(page);
        }
        // The agent row adds one line to the card.
        expect(heights[agentId]).toBeGreaterThan(heights[plain.display_id]);
      }
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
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

  test.describe('on a canvas the dock narrows', () => {
    // A canvas about as tall as it is wide, with a graph wider than tall: Sigma fits the drawing to the
    // canvas's width, so the dock, which takes 420 px of it, shrinks every distance on the canvas by more
    // than a third while the zoom stays the same.
    test.use({ viewport: { width: 1280, height: 1360 } });

    test('cards stay through the dock opening, and a click on another card still finds them', async ({
      request,
      testUser,
      testProject,
      page,
    }) => {
      // Twelve unlinked items, which the layout packs beside the linked ones in rows of six, a fixed
      // number of pixels apart; a star of twelve beside them makes the graph wider than tall.
      const key = testProject.key;
      const grid = [];
      for (let i = 0; i < 12; i++) grid.push(await itemIn(request, testUser, key, `Grid ${i}`, []));
      const star = [await itemIn(request, testUser, key, 'Hub', [])];
      for (let i = 0; i < 11; i++) {
        star.push(await itemIn(request, testUser, key, `Leaf ${i}`, []));
        await relate(request, testUser, key, star[i + 1], star[0]);
      }
      const ids = [...grid, ...star].map((item) => item.display_id);
      const a = grid[3].display_id;

      await api.setPreference(request, testUser.token, 'dock_open', false);
      await page.goto(`/d/projects/${key}/graph`);
      await waitReady(page);
      await expect(page.getByTestId('dock')).toBeHidden();
      // Laid out on a 946 px canvas, then fitted to one a quarter bigger (the unlinked toggle refits):
      // wheel steps in on A start the cards, and a step back out leaves the unlinked items 0.86 cards
      // apart, under the 1.0 that starts cards and over the 0.7 that stops them.
      const laidOut = (await canvas(page).boundingBox())!.width;
      await page.setViewportSize({ width: 1280 + Math.round(laidOut / 4), height: 1360 + Math.round(laidOut / 4) });
      await expect.poll(async () => (await canvas(page).boundingBox())!.width).toBeGreaterThan(laidOut * 1.2);
      await page.getByLabel('Unlinked items (12)').check();
      await waitReady(page);

      await centreOn(page, [a]);
      const wheelAtCentre = async (deltaY: number) => {
        const box = (await canvas(page).boundingBox())!;
        await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
        await page.mouse.wheel(0, deltaY);
        await waitReady(page);
      };
      for (let i = 0; i < 6 && !(await cardIds(page)).includes(a); i++) await wheelAtCentre(-100);
      expect(await cardIds(page), 'zooming in never gave A a card').toContain(a);
      await wheelAtCentre(100);
      expect(await cardIds(page), 'a step back out turned the cards off').toContain(a);
      const before = await cardSpread(page);
      expect(before, 'the cards are not between 0.7 and 1.0 apart with the dock closed').toBeGreaterThanOrEqual(0.7);
      expect(before).toBeLessThan(1.0);

      // A click on A's card makes it current, which opens the dock and narrows the canvas: the cards stay,
      // though they are now closer than 0.7 cards apart, which a camera move would turn back into dots.
      const closedWidth = (await canvas(page).boundingBox())!.width;
      const aPoint = await cardHitPoint(page, a);
      expect(aPoint, `${a}'s card is covered`).not.toBeNull();
      await page.mouse.click(aPoint!.x, aPoint!.y);
      await expect.poll(() => selectedNode(page)).toBe(a);
      await expect(page.getByTestId('dock')).toBeVisible();
      await waitReady(page);
      await expect.poll(async () => (await canvas(page).boundingBox())!.width).toBeLessThan(closedWidth - 400);
      const carded = await cardIds(page);
      expect(carded.length).toBeGreaterThan(1);
      expect(await cardSpread(page), 'the dock did not bring the cards closer than 0.7').toBeLessThan(0.7);

      // A click on another card, on a node inside the canvas: its full card stands on its node, and the
      // cards stay.
      const docked = (await canvas(page).boundingBox())!;
      let b: string | null = null;
      let bPoint: { x: number; y: number } | null = null;
      for (const id of carded) {
        const p = (await viewportPoint(page, id))!;
        if (id === a || p.x < 0 || p.x > docked.width || p.y < 0 || p.y > docked.height) continue;
        bPoint = await cardHitPoint(page, id);
        if (bPoint) {
          b = id;
          break;
        }
      }
      expect(b, 'no other card can take a click').not.toBeNull();
      await page.waitForTimeout(DOUBLE_CLICK_WINDOW_MS);
      await page.mouse.click(bPoint!.x, bPoint!.y);
      await expect.poll(() => selectedNode(page)).toBe(b);
      await waitReady(page);
      const shown = await cardIds(page);
      expect(shown, 'the cards turned back into dots').not.toEqual([]);
      expect(shown).toEqual(await inViewIds(page, ids));
      expect(shown).toContain(b);
      const card = selectionCard(page);
      await expect(card).toContainText(b!);
      await expect(zoomCard(page, b!)).toHaveCount(0);
      await expect
        .poll(async () => {
          const { x } = await nodePagePoint(page, b!);
          const box = (await card.boundingBox())!;
          return x >= box.x && x <= box.x + box.width;
        })
        .toBe(true);
    });
  });
});
