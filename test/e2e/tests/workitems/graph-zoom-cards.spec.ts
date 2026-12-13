import { test, expect } from '../../lib/fixtures';
import { cardIds, findNode, itemIn, relate, waitReady, zoomIntoCards, zoomOutOfCards } from '../../lib/workItemGraph';

// Cards by zoom on the Graph page (ADEVT-589): past the fitted view the dots turn into cards, and
// zooming back out turns them into dots; the ring around the current dot hides while cards show.
// Data is set up through the API; only the camera goes through the page.

test.use({ viewport: { width: 1600, height: 1000 } });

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
});
