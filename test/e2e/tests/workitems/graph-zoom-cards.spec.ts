import type { Page } from '@playwright/test';
import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  cardIds,
  completeWorkItem,
  createBlockedPair,
  findNode,
  itemIn,
  layoutCount,
  nodePagePoint,
  nodeState,
  relate,
  selectedNode,
  selectionCard,
  waitReady,
  zoomCard,
  zoomIntoCards,
  zoomOutOfCards,
} from '../../lib/workItemGraph';

// Cards by zoom on the Graph page (ADEVT-589): past the fitted view the dots turn into cards, and
// zooming back out turns them into dots; the ring around the current dot hides while cards show.
// Data is set up through the API; only the camera, the clicks and the toggles go through the page.

test.use({ viewport: { width: 1600, height: 1000 } });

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
});
