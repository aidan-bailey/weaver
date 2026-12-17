import { randomUUID } from 'crypto';
import type { APIRequestContext, Page } from '@playwright/test';
import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';
import {
  canvas,
  clickEmptyCanvas,
  clickNode,
  completeWorkItem,
  createBlockedPair,
  DOUBLE_CLICK_WINDOW_MS,
  doubleClickNode,
  emptyCanvasPoint,
  highlightedNodes,
  hoverNode,
  layoutCount,
  nodePagePoint,
  nodeState,
  pointerOnNode,
  relate,
  selectedNode,
  viewportPoint,
  visibleNodeCount,
  waitReady,
} from '../../lib/workItemGraph';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

type Item = { id: string; item_number: number; display_id: string };

function graphButton(page: Page) {
  return page.getByRole('button', { name: 'Graph', exact: true });
}

async function listItems(request: APIRequestContext, token: string, projectKey: string, query: string) {
  const res = await request.get(`${BASE_URL}/api/v1/default/projects/${projectKey}/items${query}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
  return { status: res.status(), body: await res.json() };
}

test.describe('include=relations', () => {
  // Proves the new SQL against Postgres (Go tests stop at the repository interface).
  test('returns a relation with its off-page end, and drops it once that end is deleted', async ({
    request,
    testUser,
    testProject,
  }) => {
    const task = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'A task', type: 'task' });
    const bug = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'A bug', type: 'bug' });
    await api.createRelation(request, testUser.token, testProject.key, task.item_number, {
      target_display_id: bug.display_id,
      relation_type: 'relates_to',
    });

    // The page holds only the task, so the bug is the relation's off-page end.
    const before = await listItems(request, testUser.token, testProject.key, '?include=relations&type=task');
    expect(before.status).toBe(200);
    expect(before.body.data).toHaveLength(1);
    expect(before.body.data[0].status_category).toBe('todo');
    expect(before.body.relations).toHaveLength(1);
    expect(before.body.relations[0]).toMatchObject({ relation_type: 'relates_to' });
    expect([before.body.relations[0].source_id, before.body.relations[0].target_id].sort()).toEqual([task.id, bug.id].sort());
    expect(before.body.related_items).toHaveLength(1);
    expect(before.body.related_items[0]).toMatchObject({
      display_id: bug.display_id,
      project_key: testProject.key,
      item_number: bug.item_number,
      namespace_slug: 'default',
      type: 'bug',
      status_category: 'todo',
    });

    // From the bug's page the same relation comes back with the task as its off-page end: the
    // relation is stored on the task (its source), so this exercises the query's target_id half.
    const fromBug = await listItems(request, testUser.token, testProject.key, '?include=relations&type=bug');
    expect(fromBug.status).toBe(200);
    expect(fromBug.body.data).toHaveLength(1);
    expect(fromBug.body.relations).toHaveLength(1);
    expect([fromBug.body.relations[0].source_id, fromBug.body.relations[0].target_id].sort()).toEqual([task.id, bug.id].sort());
    expect(fromBug.body.related_items).toHaveLength(1);
    expect(fromBug.body.related_items[0]).toMatchObject({ display_id: task.display_id, type: 'task' });

    await api.deleteWorkItem(request, testUser.token, testProject.key, bug.item_number);
    const after = await listItems(request, testUser.token, testProject.key, '?include=relations&type=task');
    expect(after.status).toBe(200);
    expect(after.body.relations).toEqual([]);
    expect(after.body.related_items).toEqual([]);
  });

  test('leaves the response unchanged without include, and refuses another include', async ({
    request,
    testUser,
    testProject,
  }) => {
    const a = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Item a', type: 'task' });
    const b = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Item b', type: 'task' });
    await api.createRelation(request, testUser.token, testProject.key, a.item_number, {
      target_display_id: b.display_id,
      relation_type: 'relates_to',
    });

    const plain = await listItems(request, testUser.token, testProject.key, '');
    expect(plain.status).toBe(200);
    expect(plain.body).not.toHaveProperty('relations');
    expect(plain.body).not.toHaveProperty('related_items');

    const refused = await listItems(request, testUser.token, testProject.key, '?include=children');
    expect(refused.status).toBe(400);
  });
});

test.describe('Graph view', () => {
  test('Graph draws linked items with their states and hides unlinked ones', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const { blocker, blocked } = await createBlockedPair(request, testUser.token, testProject.key);
    const epic = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'An epic', type: 'epic' });
    for (const title of ['Sub one', 'Sub two']) {
      const sub = await api.createSubItem(request, testUser.token, testProject.key, epic.item_number, { title, type: 'task' });
      await completeWorkItem(request, testUser.token, testProject.key, sub.item_number);
    }
    const loner = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'A loner', type: 'task' });

    await page.goto(`/d/projects/${testProject.key}/items?view=graph`);
    await waitReady(page);

    expect(await nodeState(page, blocker.display_id)).toMatchObject({ canStart: true, blocked: false, visible: true });
    expect(await nodeState(page, blocked.display_id)).toMatchObject({ blocked: true, canStart: false, visible: true });
    expect(await nodeState(page, epic.display_id)).toMatchObject({ readyToClose: true, visible: true });
    expect(await nodeState(page, loner.display_id)).toMatchObject({ visible: false });
    expect(await visibleNodeCount(page)).toBe(5);

    await page.getByLabel('Unlinked items (1)').check();
    await expect.poll(() => visibleNodeCount(page)).toBe(6);
    expect(await nodeState(page, loner.display_id)).toMatchObject({ visible: true });
    expect(await layoutCount(page)).toBe(1);
  });

  test('hovering shows the tooltip, a click selects, and a double-click opens the item', async ({
    request,
    testUser,
    testProject,
    page,
    context,
  }) => {
    const { blocker, blocked } = await createBlockedPair(request, testUser.token, testProject.key);

    await page.goto(`/d/projects/${testProject.key}/items?view=graph`);
    await waitReady(page);

    await hoverNode(page, blocked.display_id);
    const tooltip = page.getByRole('tooltip');
    await expect(tooltip).toBeVisible();
    await expect(tooltip).toContainText(blocked.display_id);
    await expect(tooltip.getByText('Blocked', { exact: true })).toBeVisible();
    await expect(tooltip).toContainText('Blocked by');
    await expect(tooltip).toContainText(blocker.display_id);
    await expect.poll(() => highlightedNodes(page)).toEqual(expect.arrayContaining([blocked.display_id, blocker.display_id]));

    // A middle click opens the item in a new page and leaves this one on the graph.
    const point = await nodePagePoint(page, blocked.display_id);
    const popup = context.waitForEvent('page');
    await page.mouse.click(point.x, point.y, { button: 'middle' });
    const opened = await popup;
    await opened.waitForURL(new RegExp(`/d/projects/${testProject.key}/items/${blocked.item_number}$`));
    await opened.close();
    await expect(page).toHaveURL(/view=graph/);

    // A plain click selects it and stays on the graph; the selected node shows no tooltip.
    await clickNode(page, blocked.display_id);
    await expect.poll(() => selectedNode(page)).toBe(blocked.display_id);
    await expect(page).toHaveURL(/view=graph/);
    expect(await nodeState(page, blocked.display_id)).toMatchObject({ labelForced: true });
    expect(await nodeState(page, blocker.display_id)).toMatchObject({ labelForced: false });
    const lit = [blocked.display_id, blocker.display_id].sort();
    expect(await highlightedNodes(page)).toEqual(lit);
    // The selection opens the dock beside the page, which narrows the canvas and moves the node from
    // under the pointer: point at it again.
    await hoverNode(page, blocked.display_id);
    await expect.poll(() => pointerOnNode(page)).toBe(true);
    await expect(tooltip).toBeHidden();

    // The selection's highlight outlasts the hover.
    const empty = await emptyCanvasPoint(page, [blocked.display_id, blocker.display_id]);
    await page.mouse.move(empty.x, empty.y);
    await expect.poll(() => pointerOnNode(page)).toBe(false);
    expect(await highlightedNodes(page)).toEqual(lit);
    expect(await selectedNode(page)).toBe(blocked.display_id);

    // Escape clears it.
    await page.keyboard.press('Escape');
    await expect.poll(() => selectedNode(page)).toBeNull();
    expect(await highlightedNodes(page)).toEqual([]);
    expect(await nodeState(page, blocked.display_id)).toMatchObject({ labelForced: false });

    // So does a click on the empty canvas.
    await clickNode(page, blocked.display_id);
    await expect.poll(() => selectedNode(page)).toBe(blocked.display_id);
    await clickEmptyCanvas(page, [blocked.display_id, blocker.display_id]);
    await expect.poll(() => selectedNode(page)).toBeNull();
    // The pointer left the node with the click; Sigma resolves that leave a frame or more later.
    await expect.poll(() => pointerOnNode(page)).toBe(false);
    await expect.poll(() => highlightedNodes(page)).toEqual([]);

    // A double-click opens it here.
    await doubleClickNode(page, blocked.display_id);
    await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/items/${blocked.item_number}$`));
  });

  test('each item type draws its own shape, through a theme switch', async ({ request, testUser, testProject, page }) => {
    const key = testProject.key;
    const want = { task: 'circle', bug: 'diamond', epic: 'hexagon', ticket: 'square', feedback: 'rectangle' } as const;
    const items: Record<string, Item> = {};
    for (const type of Object.keys(want)) {
      items[type] = await api.createWorkItem(request, testUser.token, key, { title: `A ${type}`, type });
    }
    // A type the page has no shape for: the API knows only the five, so the graph's load is rewritten to give one
    // item another.
    const unknown = await api.createWorkItem(request, testUser.token, key, { title: 'An unknown type', type: 'task' });
    // Every item is linked to the task, so all six are drawn.
    for (const other of [items.bug, items.epic, items.ticket, items.feedback, unknown]) await relate(request, testUser, key, items.task, other);
    await page.route(
      (url) => url.pathname.endsWith(`/projects/${key}/items`) && url.searchParams.get('include') === 'relations',
      async (route) => {
        const res = await route.fetch();
        const body = await res.json();
        for (const it of body.data) if (it.display_id === unknown.display_id) it.type = 'spike';
        await route.fulfill({ response: res, json: body });
      },
    );

    await page.goto(`/d/projects/${key}/items?view=graph`);
    await waitReady(page);

    for (const [type, shape] of Object.entries(want)) {
      expect(await nodeState(page, items[type].display_id), type).toMatchObject({ shape });
    }
    // The unknown type is a circle as big as the task's (neither has sub-items), not scaled as another shape is.
    const taskSize = (await nodeState(page, items.task.display_id))!.size;
    expect(await nodeState(page, unknown.display_id)).toMatchObject({ shape: 'circle', size: taskSize });
    expect((await nodeState(page, items.bug.display_id))!.size).toBeCloseTo(taskSize * Math.SQRT2, 3);

    // The legend names every type, and a node's tooltip names its own.
    const legend = page.getByTestId('work-item-graph-legend');
    for (const name of ['Task', 'Bug', 'Epic', 'Ticket', 'Feedback']) await expect(legend.getByText(name, { exact: true })).toBeVisible();
    await hoverNode(page, items.bug.display_id);
    await expect(page.getByRole('tooltip').getByText('Bug', { exact: true })).toBeVisible();

    // The pill takes the pointer across its width, not just within a circle of its height.
    const pill = items.feedback.display_id;
    const { size } = (await nodeState(page, pill))!;
    const centre = await nodePagePoint(page, pill);
    await page.mouse.move(centre.x + 0.8 * size, centre.y);
    const tooltip = page.getByRole('tooltip');
    await expect(tooltip).toBeVisible();
    await expect(tooltip).toContainText(pill);
    // Straight below, at the same distance, is outside the pill (half as tall as it is wide over 1.6) but
    // inside a circle of its size: the pointer is on no node there.
    await page.mouse.move(centre.x, centre.y + 0.8 * size);
    await expect.poll(() => pointerOnNode(page)).toBe(false);
    await expect(tooltip).toBeHidden();

    // The diamond takes the pointer out to its tips, its size from the centre (its circumradius), but not on its
    // diagonal at the same distance, which is outside it and inside a circle of its size.
    const bug = items.bug.display_id;
    const tip = (await nodeState(page, bug))!.size;
    const bugCentre = await nodePagePoint(page, bug);
    await page.mouse.move(bugCentre.x + 0.85 * tip, bugCentre.y);
    await expect(tooltip).toBeVisible();
    await expect(tooltip).toContainText(bug);
    await page.mouse.move(bugCentre.x + 0.6 * tip, bugCentre.y - 0.6 * tip);
    await expect.poll(() => pointerOnNode(page)).toBe(false);
    await expect(tooltip).toBeHidden();

    // A theme switch repaints every node and keeps its shape.
    const fill = (await nodeState(page, pill))!.fill;
    await page.evaluate(() => document.documentElement.classList.toggle('dark'));
    await expect.poll(async () => (await nodeState(page, pill))!.fill).not.toBe(fill);
    expect(await nodeState(page, pill)).toMatchObject({ shape: 'rectangle' });
    expect(await nodeState(page, items.bug.display_id)).toMatchObject({ shape: 'diamond' });
  });

  test("Open item from the card saves the list's filter (ADEVT-694)", async ({ request, testUser, testProject, page }) => {
    const { blocked } = await createBlockedPair(request, testUser.token, testProject.key);

    await page.goto(`/d/projects/${testProject.key}/items?view=graph&status=backlog`);
    await waitReady(page);
    await clickNode(page, blocked.display_id);
    await expect.poll(() => selectedNode(page)).toBe(blocked.display_id);

    await page.getByTestId('work-item-graph-card').getByRole('link', { name: 'Open item', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/items/${blocked.item_number}$`));
    const saved = await page.evaluate((k) => sessionStorage.getItem(k), `weaver_listParams_${testProject.key}`);
    expect(saved).toContain('status=backlog');
  });

  test('with Details open the card stays inside the short canvas and scrolls inside it', async ({ request, testUser, testProject, page }) => {
    // A laptop screen: the Items page's canvas is 60% of the window's height.
    await page.setViewportSize({ width: 1280, height: 720 });
    const { blocked } = await createBlockedPair(request, testUser.token, testProject.key);
    const description = Array.from({ length: 40 }, (_, i) => `Paragraph ${i + 1} of a long description.`).join('\n\n');
    await api.updateWorkItem(request, testUser.token, testProject.key, blocked.item_number, { description });
    await api.addComment(request, testUser.token, testProject.key, blocked.item_number, 'A comment beside it');

    await page.goto(`/d/projects/${testProject.key}/items?view=graph`);
    await waitReady(page);
    await clickNode(page, blocked.display_id);
    await expect.poll(() => selectedNode(page)).toBe(blocked.display_id);
    const card = page.getByTestId('work-item-graph-card');
    await card.getByRole('button', { name: 'Details', exact: true }).click();
    const section = card.getByTestId('work-item-graph-card-description');
    await section.getByRole('button', { name: 'Show more', exact: true }).click();
    await expect(section).toContainText('Paragraph 40 of a long description.');

    const stage = page.getByTestId('work-item-graph-stage');
    await expect
      .poll(async () => {
        const s = (await stage.boundingBox())!;
        const c = (await card.boundingBox())!;
        return c.x >= s.x - 1 && c.y >= s.y - 1 && c.x + c.width <= s.x + s.width + 1 && c.y + c.height <= s.y + s.height + 1;
      })
      .toBe(true);
    // Taller than the canvas: it scrolls inside itself.
    expect(await card.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
  });

  test('in a short canvas the hover tooltip lies inside the stage, at a node near the top and one near the bottom', async ({ request, testUser, testProject, page }) => {
    await page.setViewportSize({ width: 1280, height: 600 });
    const key = testProject.key;
    const hub = await api.createWorkItem(request, testUser.token, key, { title: 'Short stage hub', type: 'task' });
    const items = [{ item: hub, title: 'Short stage hub' }];
    for (let i = 1; i <= 5; i++) {
      const title = `Short stage spoke ${i}`;
      const spoke = await api.createWorkItem(request, testUser.token, key, { title, type: 'task' });
      await relate(request, testUser, key, spoke, hub);
      items.push({ item: spoke, title });
    }

    // The Graph page's stage fills the window below the page's header (the Items page's canvas keeps a 20rem
    // minimum): size the window so the stage is about 260 px tall, shorter than twice a tooltip, and fit again.
    await page.goto(`/d/projects/${key}/graph`);
    await waitReady(page);
    const stage = page.getByTestId('work-item-graph-stage');
    const chrome = 600 - (await stage.boundingBox())!.height;
    await page.setViewportSize({ width: 1280, height: Math.round(260 + chrome) });
    await expect.poll(async () => (await stage.boundingBox())!.height).toBeLessThan(300);
    await page.getByRole('button', { name: 'Fit', exact: true }).click();
    await waitReady(page);
    const stageBox = (await stage.boundingBox())!;
    expect(stageBox.height).toBeGreaterThan(200);

    // The highest and the lowest node the fitted view draws.
    const placed = await Promise.all(items.map(async (it) => ({ ...it, at: (await viewportPoint(page, it.item.display_id))! })));
    placed.sort((a, b) => a.at.y - b.at.y);
    const top = placed[0];
    const bottom = placed[placed.length - 1];
    const canvasHeight = (await canvas(page).boundingBox())!.height;
    expect(top.at.y, 'no node near the top').toBeLessThan(canvasHeight / 3);
    expect(bottom.at.y, 'no node near the bottom').toBeGreaterThan((canvasHeight * 2) / 3);

    // Straight from one node to the other: the tooltip follows, measured again, and stays in the stage each time.
    const tooltip = page.getByRole('tooltip');
    for (const node of [top, bottom, top]) {
      await hoverNode(page, node.item.display_id);
      await expect(tooltip).toBeVisible();
      await expect(tooltip).toContainText(node.title);
      await expect
        .poll(async () => {
          const s = (await stage.boundingBox())!;
          const t = (await tooltip.boundingBox())!;
          return t.x >= s.x - 1 && t.y >= s.y - 1 && t.x + t.width <= s.x + s.width + 1 && t.y + t.height <= s.y + s.height + 1;
        }, `${node.item.display_id}'s tooltip lies inside the stage`)
        .toBe(true);
    }
  });

  test('a press on the empty canvas leaves the page where it is, with the stage partly out of view', async ({ request, testUser, testProject, page }) => {
    // A short window: the Items page's canvas is 60% of its height, below the filters, so the page scrolls.
    await page.setViewportSize({ width: 1280, height: 500 });
    const { blocked } = await createBlockedPair(request, testUser.token, testProject.key);

    await page.goto(`/d/projects/${testProject.key}/items?view=graph`);
    await waitReady(page);
    const stage = page.getByTestId('work-item-graph-stage');
    await page.evaluate(() => window.scrollTo(0, 40));
    const scrollY = await page.evaluate(() => window.scrollY);
    const box = (await stage.boundingBox())!;
    const height = await page.evaluate(() => window.innerHeight);
    expect(scrollY, 'the page does not scroll').toBeGreaterThan(0);
    expect(box.y + box.height, 'the stage fits in the window').toBeGreaterThan(height);

    const { x, y } = await emptyCanvasPoint(page, [blocked.display_id]);
    await page.waitForTimeout(DOUBLE_CLICK_WINDOW_MS);
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.up();
    // Give a focus-driven scroll time to happen.
    await page.waitForTimeout(500);
    expect(await page.evaluate(() => window.scrollY)).toBe(scrollY);
    // The press did focus the stage, so the page had a reason to scroll to it.
    expect(await page.evaluate(() => document.activeElement?.getAttribute('data-testid') ?? null)).toBe('work-item-graph-stage');
  });

  test('a selection made in List does not follow the user into Graph', async ({ request, testUser, testProject, page }) => {
    const { blocked } = await createBlockedPair(request, testUser.token, testProject.key);

    await page.goto(`/d/projects/${testProject.key}/items`);
    const row = page.getByRole('row').filter({ hasText: blocked.display_id });
    await expect(row).toBeVisible({ timeout: 10000 });
    await row.getByRole('checkbox').check();
    await expect(page.getByText('1 selected')).toBeVisible();

    await graphButton(page).click();
    await waitReady(page);
    await expect(page.getByText('1 selected')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Clear', exact: true })).toHaveCount(0);
  });

  test('Find moves to a match and shows a hidden unlinked item', async ({ request, testUser, testProject, page }) => {
    await createBlockedPair(request, testUser.token, testProject.key);
    const loner = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'A loner', type: 'task' });

    await page.goto(`/d/projects/${testProject.key}/items?view=graph`);
    await waitReady(page);
    expect(await nodeState(page, loner.display_id)).toMatchObject({ visible: false });

    await page.getByRole('combobox', { name: 'Find an item' }).fill(loner.display_id);
    await page.getByRole('option', { name: new RegExp(loner.display_id) }).click();

    await expect.poll(async () => (await nodeState(page, loner.display_id))?.visible).toBe(true);
    await expect.poll(() => selectedNode(page)).toBe(loner.display_id);
    await expect.poll(() => highlightedNodes(page)).toContain(loner.display_id);

    // Find moves the camera to the match: once it is still, the match lies inside the canvas.
    await waitReady(page);
    const point = await viewportPoint(page, loner.display_id);
    const box = await canvas(page).boundingBox();
    expect(point, 'the match has no position').not.toBeNull();
    expect(box, 'the graph has no box').not.toBeNull();
    expect(point!.x).toBeGreaterThanOrEqual(0);
    expect(point!.x).toBeLessThanOrEqual(box!.width);
    expect(point!.y).toBeGreaterThanOrEqual(0);
    expect(point!.y).toBeLessThanOrEqual(box!.height);

    // Hiding the unlinked items again drops the selection of one.
    await page.getByLabel('Unlinked items (1)').uncheck();
    await expect.poll(() => selectedNode(page)).toBeNull();
    expect(await highlightedNodes(page)).toEqual([]);
  });

  test('view=graph survives a reload, and a saved search made in Graph restores Graph', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    await createBlockedPair(request, testUser.token, testProject.key);

    await page.goto(`/d/projects/${testProject.key}/items?view=graph`);
    await waitReady(page);
    await expect(graphButton(page)).toHaveAttribute('aria-pressed', 'true');

    await page.reload();
    await expect(graphButton(page)).toHaveAttribute('aria-pressed', 'true');
    await waitReady(page);

    // Save the search in Graph, as saved-searches.spec.ts's 'save current filters via UI' does.
    await page.locator('button[aria-label="Save current filters"]').first().click();
    await expect(page.getByRole('heading', { name: 'Save Search' })).toBeVisible({ timeout: 5000 });
    await page.getByPlaceholder('e.g. My open bugs').fill('Graph View');
    await page.getByRole('button', { name: 'Save Search' }).click();
    await expect(page.getByRole('heading', { name: 'Save Search' })).not.toBeVisible({ timeout: 5000 });

    // Leave Graph, then apply the search from the selector.
    await page.getByRole('button', { name: 'List', exact: true }).click();
    await expect(page).not.toHaveURL(/view=graph/);
    await expect(page.getByRole('table')).toBeVisible();

    const selector = page.getByRole('group', { name: 'Saved Searches', exact: true }).getByRole('button', { expanded: false });
    await selector.click();
    await expect(page.getByPlaceholder('Search...')).toBeVisible({ timeout: 5000 });
    // The selector's own button shows the active search's name too; its list entry comes after it.
    await page.getByRole('button', { name: 'Graph View' }).last().click();

    await expect(page).toHaveURL(/view=graph/);
    await expect(graphButton(page)).toHaveAttribute('aria-pressed', 'true');
    await waitReady(page);
  });

  test('a filter that hides the parent draws it as a stand-in', async ({ request, testUser, testProject, page }) => {
    const epic = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'An epic', type: 'epic' });
    await api.createSubItem(request, testUser.token, testProject.key, epic.item_number, { title: 'A sub-item', type: 'task' });

    await page.goto(`/d/projects/${testProject.key}/items?view=graph&type=task`);
    await waitReady(page);

    expect(await nodeState(page, epic.display_id)).toMatchObject({ standIn: true, visible: true, shape: 'circle' });
    // A stand-in carries no type, so its tooltip names none.
    await hoverNode(page, epic.display_id);
    const tooltip = page.getByRole('tooltip');
    await expect(tooltip).toContainText(epic.display_id);
    await expect(tooltip.getByText('Epic', { exact: true })).toHaveCount(0);
  });

  test('a refresh merges changes without a new layout', async ({ request, testUser, testProject, page }) => {
    const a = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Item a', type: 'task' });
    const b = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Item b', type: 'task' });
    const c = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Item c', type: 'task' });
    const d = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Item d', type: 'task' });
    const relate = (from: Item, to: Item) =>
      api.createRelation(request, testUser.token, testProject.key, from.item_number, {
        target_display_id: to.display_id,
        relation_type: 'relates_to',
      });
    await relate(a, b);
    await relate(c, d);

    await page.goto(`/d/projects/${testProject.key}/items?view=graph`);
    await waitReady(page);
    expect(await visibleNodeCount(page)).toBe(4);
    await clickNode(page, d.display_id);
    await expect.poll(() => selectedNode(page)).toBe(d.display_id);

    const fresh = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Fresh item', type: 'task' });
    await relate(a, fresh);
    await api.deleteWorkItem(request, testUser.token, testProject.key, d.item_number);

    await page.getByRole('button', { name: 'Refresh', exact: true }).first().click();

    await expect.poll(async () => (await nodeState(page, fresh.display_id))?.visible).toBe(true);
    await expect.poll(() => nodeState(page, d.display_id)).toBeNull();
    await expect.poll(() => selectedNode(page)).toBeNull();
    expect(await highlightedNodes(page)).toEqual([]);
    expect(await layoutCount(page)).toBe(1);
  });

  test('the global page draws items from two projects joined by a cross-project relation', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const otherKey = `E${randomUUID().slice(0, 4).toUpperCase()}`;
    const other = await api.createProject(request, testUser.token, otherKey, `E2E Project ${otherKey}`);
    try {
      const x = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Item X', type: 'task' });
      const y = await api.createWorkItem(request, testUser.token, other.key, { title: 'Item Y', type: 'task' });
      await api.createRelation(request, testUser.token, testProject.key, x.item_number, {
        target_display_id: y.display_id,
        relation_type: 'blocks',
      });

      await page.goto('/d/items?view=graph');
      await waitReady(page);

      expect(await nodeState(page, x.display_id)).toMatchObject({ canStart: true, visible: true });
      expect(await nodeState(page, y.display_id)).toMatchObject({ blocked: true, visible: true });
    } finally {
      await api.deleteProject(request, testUser.token, other.key).catch(() => {});
    }
  });

  test('a canvas chunk that fails to load shows the error with Retry', async ({ request, testUser, testProject, page }) => {
    await createBlockedPair(request, testUser.token, testProject.key);

    const chunk = '**/assets/WorkItemGraphCanvas-*.js';
    await page.route(chunk, (route) => route.abort());
    await page.goto(`/d/projects/${testProject.key}/items?view=graph`);

    const alert = page.getByRole('alert').filter({ hasText: "Couldn't load the graph view" });
    await expect(alert).toBeVisible();
    const retry = alert.getByRole('button', { name: 'Retry' });
    await expect(retry).toBeVisible();

    await page.unroute(chunk);
    await retry.click();
    await waitReady(page);
  });

  test('the header fits at phone width with three views', async ({ testProject, page }) => {
    await page.setViewportSize({ width: 375, height: 800 });
    await page.goto(`/d/projects/${testProject.key}/items`);

    for (const name of ['List', 'Board', 'Graph']) {
      await expect(page.getByRole('button', { name, exact: true })).toBeVisible();
    }
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
    expect(overflow).toBeLessThanOrEqual(0);
  });
});
