import { randomUUID } from 'crypto';
import type { APIRequestContext, Page, Route } from '@playwright/test';
import { test, expect, getAdminToken, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createLoggedInUser, setUpAgentItem, stubSessions } from '../../lib/loom';
import {
  canvas,
  clickNode,
  createBlockedPair,
  emptyCanvasPoint,
  layoutCount,
  nodePagePoint,
  nodeState,
  findNode,
  selectNode,
  selectedNode,
  selectionCard,
  waitReady,
} from '../../lib/workItemGraph';

// The Graph page's selection card: what it shows, its status moves, its agent control, and the dock
// following the selection. Data is set up through the API; only the selection and the card's
// controls go through the page. The dock's Assistant view needs the assistant on, which only an
// admin-project spec may switch: that case is in tests/admin/assistant.spec.ts.

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const DOUBLE_CLICK_WINDOW_MS = 350;

function graphPath(projectKey: string) {
  return `/d/projects/${projectKey}/graph`;
}

async function openGraph(page: Page, projectKey: string) {
  await page.goto(graphPath(projectKey));
  await waitReady(page);
}

/** The card's status line (not shown while a move is pending). */
const cardStatus = (page: Page) => selectionCard(page).getByTestId('work-item-graph-card-status');

/** Opens the card's Move to menu and returns it. */
async function openMoveMenu(page: Page) {
  await selectionCard(page).getByRole('button', { name: 'Move to', exact: true }).click();
  const menu = selectionCard(page).getByRole('menu');
  await expect(menu).toBeVisible();
  return menu;
}

/** A work item moved to `status` through the default workflow's steps from Backlog. */
async function itemIn(request: APIRequestContext, testUser: TestUser, projectKey: string, title: string, steps: string[]) {
  const item = await api.createWorkItem(request, testUser.token, projectKey, { title, type: 'task' });
  for (const status of steps) await api.updateWorkItem(request, testUser.token, projectKey, item.item_number, { status });
  return item;
}

/** Relates `a` to `b`, so the graph draws both (it hides items with no line). */
async function relate(request: APIRequestContext, testUser: TestUser, projectKey: string, a: { item_number: number }, b: { display_id: string }) {
  await api.createRelation(request, testUser.token, projectKey, a.item_number, { target_display_id: b.display_id, relation_type: 'relates_to' });
}

/** Holds the item's PATCH at the network until the returned function is called with what to do with it. */
async function holdPatch(page: Page, projectKey: string, itemNumber: number) {
  let release!: (handle: (route: Route) => Promise<void>) => void;
  const released = new Promise<(route: Route) => Promise<void>>((resolve) => (release = resolve));
  let seen!: () => void;
  const arrived = new Promise<void>((resolve) => (seen = resolve));
  await page.route(`**/api/v1/default/projects/${projectKey}/items/${itemNumber}`, async (route) => {
    if (route.request().method() !== 'PATCH') return route.fallback();
    seen();
    const handle = await released;
    await handle(route);
  });
  return { arrived, release };
}

/** A workflow of the admin's whose statuses the default workflow lacks; deleted by the caller. */
async function createShipWorkflow(request: APIRequestContext) {
  const adminToken = getAdminToken();
  const created = await api.createWorkflow(request, adminToken, {
    name: `E2E Ship ${randomUUID().slice(0, 8)}`,
    statuses: [
      { name: 'open', display_name: 'Open', category: 'todo', position: 0 },
      { name: 'started', display_name: 'Started', category: 'in_progress', position: 1 },
      { name: 'shipped', display_name: 'Shipped', category: 'done', position: 2 },
      { name: 'dropped', display_name: 'Dropped', category: 'cancelled', position: 3 },
    ],
    transitions: [
      { from_status: 'open', to_status: 'started', name: 'Start' },
      { from_status: 'open', to_status: 'shipped', name: 'Ship' },
      { from_status: 'open', to_status: 'dropped', name: 'Drop' },
      { from_status: 'started', to_status: 'shipped', name: 'Ship' },
    ],
  });
  return api.getWorkflow(request, adminToken, created.id);
}

test.describe('Graph selection card', () => {
  test('a click shows the card beside the node, and it follows the camera', async ({ request, testUser, testProject, page }) => {
    const { blocker, blocked } = await createBlockedPair(request, testUser.token, testProject.key);
    await api.updateWorkItem(request, testUser.token, testProject.key, blocked.item_number, { priority: 'critical' });
    // Room for the card to follow a pan without meeting the canvas's edge, beside the open dock.
    await page.setViewportSize({ width: 1600, height: 1000 });

    await openGraph(page, testProject.key);
    await clickNode(page, blocked.display_id);
    await expect.poll(() => selectedNode(page)).toBe(blocked.display_id);

    const card = selectionCard(page);
    await expect(card).toBeVisible();
    await expect(card).toHaveAttribute('role', 'group');
    await expect(card).toContainText(blocked.display_id);
    await expect(card).toContainText('Blocked item');
    await expect(cardStatus(page)).toHaveText('Backlog');
    await expect(card.getByText('Blocked', { exact: true })).toBeVisible();
    await expect(card.getByText('Critical', { exact: true })).toBeVisible();
    await expect(card.getByRole('link', { name: 'Open item', exact: true })).toHaveAttribute(
      'href',
      `/d/projects/${testProject.key}/items/${blocked.item_number}`,
    );
    // The ring tells the selected node apart from a hovered one.
    await expect(page.getByTestId('work-item-graph-ring')).toBeVisible();

    // The selection opens the dock beside the page, which narrows the canvas: measure once it settles.
    await expect(page.getByTestId('dock')).toBeVisible();
    await expect
      .poll(async () => {
        const box = await card.boundingBox();
        const point = await nodePagePoint(page, blocked.display_id);
        return box ? Math.hypot(box.x + box.width / 2 - point.x, box.y + box.height / 2 - point.y) : Infinity;
      })
      .toBeLessThan(400);
    const canvasBox = (await canvas(page).boundingBox())!;
    const before = (await card.boundingBox())!;
    expect(before.x).toBeGreaterThanOrEqual(canvasBox.x - 1);
    expect(before.y).toBeGreaterThanOrEqual(canvasBox.y - 1);
    expect(before.x + before.width).toBeLessThanOrEqual(canvasBox.x + canvasBox.width + 1);
    expect(before.y + before.height).toBeLessThanOrEqual(canvasBox.y + canvasBox.height + 1);

    // A drag of the empty canvas pans the camera, and the card goes with the node. The drag goes away
    // from the middle (the card keeps its side) unless the card has no room there to move unshifted;
    // the pointer rests before the release, so Sigma adds no inertia.
    const nodeAt = await nodePagePoint(page, blocked.display_id);
    const away = nodeAt.x > canvasBox.x + canvasBox.width / 2 ? 1 : -1;
    const room = (dir: number) => (dir > 0 ? canvasBox.x + canvasBox.width - (before.x + before.width) : before.x - canvasBox.x);
    const dx = 80 * (room(away) >= 90 ? away : -away);
    const start = await emptyCanvasPoint(page, [blocked.display_id, blocker.display_id]);
    await page.waitForTimeout(DOUBLE_CLICK_WINDOW_MS);
    await page.mouse.move(start.x, start.y);
    await page.mouse.down();
    await page.mouse.move(start.x + dx, start.y, { steps: 8 });
    await page.waitForTimeout(250);
    await page.mouse.up();
    await expect
      .poll(async () => Math.abs(((await card.boundingBox())?.x ?? before.x) - before.x))
      .toBeGreaterThan(70);
    const after = (await card.boundingBox())!;
    expect(Math.abs(after.x - before.x - dx)).toBeLessThanOrEqual(10);
    expect(Math.abs(after.y - before.y)).toBeLessThanOrEqual(10);
    expect(await selectedNode(page)).toBe(blocked.display_id);
    expect(await layoutCount(page)).toBe(1);

    // The priority marks: the legend names them, and a critical item's label carries its mark.
    const legend = page.getByTestId('work-item-graph-legend');
    await expect(legend).toContainText('‼');
    await expect(legend).toContainText('Critical');
    await expect(legend).toContainText('High');
    expect((await nodeState(page, blocked.display_id))!.label.startsWith('‼ ')).toBe(true);
  });

  test('a double-click opens the item though the selection opens the dock and moves the node', async ({ request, testUser, testProject, page }) => {
    const { blocker, blocked } = await createBlockedPair(request, testUser.token, testProject.key);
    // Closed: the first click's selection opens the dock (the user has its Agents half), which narrows
    // the canvas and moves every node before the second click lands.
    await api.setPreference(request, testUser.token, 'dock_open', false);
    await page.setViewportSize({ width: 1440, height: 900 });

    await openGraph(page, testProject.key);
    await expect(page.getByTestId('dock')).toBeHidden();
    // The node farther from the side the dock opens on, so its point stays on the narrowed canvas.
    const points = await Promise.all([blocker, blocked].map(async (item) => ({ item, at: await nodePagePoint(page, item.display_id) })));
    const { item, at } = points.sort((p, q) => p.at.x - q.at.x)[0];
    await page.mouse.click(at.x, at.y);
    await page.waitForTimeout(150);
    await page.mouse.click(at.x, at.y);
    await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/items/${item.item_number}$`));
  });

  test('on a laptop screen with the dock open, the card and its open menu stay reachable inside the canvas', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const item = await itemIn(request, testUser, testProject.key, 'Reach every entry', ['in_progress', 'in_review']);
    const other = await itemIn(request, testUser, testProject.key, 'Beside it', []);
    await relate(request, testUser, testProject.key, item, other);

    await openGraph(page, testProject.key);
    await selectNode(page, item.display_id);
    // The selection opens the dock, which leaves the canvas a few hundred pixels tall.
    await expect(page.getByTestId('dock')).toBeVisible();
    const card = selectionCard(page);
    // The stage: the box that holds the canvas and clips the card to it.
    const stage = page.getByTestId('work-item-graph-selection').locator('..');
    const stageScroll = () => stage.evaluate((el) => el.scrollTop);

    const menu = await openMoveMenu(page);
    const entries = menu.getByRole('menuitem');
    await expect(entries).toHaveCount(2);
    for (let i = 0; i < 3; i++) await page.keyboard.press('ArrowDown');
    expect(await stageScroll()).toBe(0);

    // No taller than the canvas, and inside it.
    const canvasBox = (await canvas(page).boundingBox())!;
    await expect
      .poll(async () => {
        const box = (await card.boundingBox())!;
        return box.y >= canvasBox.y - 1 && box.y + box.height <= canvasBox.y + canvasBox.height + 1;
      })
      .toBe(true);
    // Every entry and Open item can take a click (the card scrolls inside itself if it must).
    await entries.last().click({ trial: true });
    await card.getByRole('link', { name: 'Open item', exact: true }).click({ trial: true });
    expect(await stageScroll()).toBe(0);
  });

  test('Mark done moves the item and restyles the node without a new layout', async ({ request, testUser, testProject, page }) => {
    const item = await itemIn(request, testUser, testProject.key, 'Finish me', ['in_progress', 'in_review']);
    const other = await itemIn(request, testUser, testProject.key, 'Stays open', []);
    await relate(request, testUser, testProject.key, item, other);

    await openGraph(page, testProject.key);
    const fill = (await nodeState(page, item.display_id))!.fill;
    await selectNode(page, item.display_id);
    await expect(cardStatus(page)).toHaveText('In Review');

    const held = await holdPatch(page, testProject.key, item.item_number);
    await selectionCard(page).getByRole('button', { name: 'Mark done', exact: true }).click();
    await held.arrived;
    await expect(selectionCard(page)).toContainText('Moving to Done…');
    held.release((route) => route.fallback());

    await expect.poll(async () => (await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).status).toBe('done');
    await expect(cardStatus(page)).toHaveText('Done', { timeout: 10000 });
    await expect.poll(async () => (await nodeState(page, item.display_id))!.fill).not.toBe(fill);
    expect(await layoutCount(page)).toBe(1);
    expect(await selectedNode(page)).toBe(item.display_id);
  });

  test('a move still pending follows a change of selection', async ({ request, testUser, testProject, page }) => {
    const a = await itemIn(request, testUser, testProject.key, 'First in review', ['in_progress', 'in_review']);
    const b = await itemIn(request, testUser, testProject.key, 'Second in review', ['in_progress', 'in_review']);
    await relate(request, testUser, testProject.key, a, b);

    await openGraph(page, testProject.key);
    await selectNode(page, a.display_id);
    const held = await holdPatch(page, testProject.key, a.item_number);
    await selectionCard(page).getByRole('button', { name: 'Mark done', exact: true }).click();
    await held.arrived;
    await expect(selectionCard(page)).toContainText('Moving to Done…');

    await selectNode(page, b.display_id);
    await expect(cardStatus(page)).toHaveText('In Review');
    await expect(selectionCard(page).getByRole('button', { name: 'Mark done', exact: true })).toBeEnabled();
    await expect(selectionCard(page).getByRole('button', { name: 'Move to', exact: true })).toBeEnabled();

    held.release((route) =>
      route.fulfill({
        status: 422,
        contentType: 'application/json',
        body: JSON.stringify({ error: { code: 'VALIDATION_ERROR', message: 'The graph move was refused.' } }),
      }),
    );
    const alert = page.getByRole('alert').filter({ hasText: 'The graph move was refused.' });
    // Named: the failed item is not the one selected now.
    await expect(alert).toContainText(`${a.display_id}: The graph move was refused.`);
    // Above the canvas, outside it.
    expect((await alert.boundingBox())!.y).toBeLessThan((await canvas(page).boundingBox())!.y);
    expect(await selectedNode(page)).toBe(b.display_id);
    await expect(selectionCard(page)).toContainText(b.display_id);
    expect((await api.getWorkItem(request, testUser.token, testProject.key, a.item_number)).status).toBe('in_review');
  });

  test("the status menu offers the item type's moves, with the Board's guards", async ({ request, testUser, testProject, page }) => {
    const wf = await createShipWorkflow(request);
    try {
      // The Task type's workflow only: the project default stays the built-in one.
      await api.setProjectTypeWorkflow(request, testUser.token, testProject.key, 'task', wf.id);
      const key = testProject.key;
      const plain = await api.createWorkItem(request, testUser.token, key, { title: 'Ship me', type: 'task' });
      const parent = await api.createWorkItem(request, testUser.token, key, { title: 'Parent item', type: 'task' });
      await api.createSubItem(request, testUser.token, key, parent.item_number, { title: 'Unfinished part', type: 'task' });
      const { blocker, blocked } = await createBlockedPair(request, testUser.token, key);
      await relate(request, testUser, key, plain, parent);

      await openGraph(page, key);
      // Five nodes in a small canvas can be drawn over each other: Find picks the right one.

      // The type's workflow's targets, and a move the default workflow could not make.
      await findNode(page, plain.display_id);
      await expect(cardStatus(page)).toHaveText('Open');
      const menu = await openMoveMenu(page);
      const entries = menu.getByRole('menuitem');
      await expect(entries).toHaveCount(3);
      expect((await entries.allTextContents()).sort()).toEqual(['Dropped', 'Shipped', 'Started']);
      // Arrow keys move between the entries, and Escape closes the menu and keeps the selection.
      await expect(entries.nth(0)).toBeFocused();
      await page.keyboard.press('ArrowDown');
      await expect(entries.nth(1)).toBeFocused();
      await page.keyboard.press('ArrowUp');
      await page.keyboard.press('ArrowUp');
      await expect(entries.nth(2)).toBeFocused();
      await page.keyboard.press('Escape');
      await expect(menu).toBeHidden();
      expect(await selectedNode(page)).toBe(plain.display_id);
      await (await openMoveMenu(page)).getByRole('menuitem', { name: 'Shipped', exact: true }).click();
      await expect.poll(async () => (await api.getWorkItem(request, testUser.token, key, plain.item_number)).status).toBe('shipped');

      // A parent with an unfinished sub-item can't be done.
      await findNode(page, parent.display_id);
      await expect(selectionCard(page).getByRole('button', { name: 'Mark done', exact: true })).toBeDisabled();
      const parentMenu = await openMoveMenu(page);
      await expect(parentMenu.getByRole('menuitem', { name: 'Shipped', exact: true })).toBeDisabled();
      await expect(parentMenu.getByRole('menuitem', { name: 'Started', exact: true })).toBeEnabled();
      // A press outside the menu closes it.
      await selectionCard(page).getByText('Parent item', { exact: true }).click();
      await expect(parentMenu).toBeHidden();

      // Starting a blocked item asks first: Cancel leaves it, Continue moves it.
      await findNode(page, blocked.display_id);
      await (await openMoveMenu(page)).getByRole('menuitem', { name: 'Started', exact: true }).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Start a blocked item?', exact: true })).toBeVisible();
      await expect(dialog).toContainText(blocker.display_id);
      await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(dialog).toBeHidden();
      expect((await api.getWorkItem(request, testUser.token, key, blocked.item_number)).status).toBe('open');
      expect(await selectedNode(page)).toBe(blocked.display_id);

      await (await openMoveMenu(page)).getByRole('menuitem', { name: 'Started', exact: true }).click();
      await expect(dialog.getByRole('heading', { name: 'Start a blocked item?', exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Continue', exact: true }).click();
      await expect(dialog).toBeHidden();
      await expect.poll(async () => (await api.getWorkItem(request, testUser.token, key, blocked.item_number)).status).toBe('started');
      // Started is outside the page's open-status filter (the project default workflow's), so the
      // item is now drawn as a stand-in, which names its status as the tooltip does: no workflow is read for it.
      await expect(cardStatus(page)).toHaveText('started', { timeout: 10000 });
    } finally {
      await api.deleteWorkflow(request, getAdminToken(), wf.id).catch(() => {});
    }
  });

  test('a failing transition action shows the banner and the move stands', async ({ request, testUser, testProject, page }) => {
    const adminToken = getAdminToken();
    const created = await api.createWorkflow(request, adminToken, {
      name: `E2E Graph Trigger ${randomUUID().slice(0, 8)}`,
      statuses: [
        { name: 'open', display_name: 'Open', category: 'todo', position: 0 },
        { name: 'in_progress', display_name: 'In Progress', category: 'in_progress', position: 1 },
        { name: 'done', display_name: 'Done', category: 'done', position: 2 },
      ],
      transitions: [
        { from_status: 'open', to_status: 'in_progress', name: 'Start Work' },
        { from_status: 'in_progress', to_status: 'done', name: 'Finish' },
      ],
    });
    const wf = await api.getWorkflow(request, adminToken, created.id);
    let repoId: string | undefined;
    try {
      const transition = wf.transitions.find((x) => x.from_status === 'open' && x.to_status === 'in_progress')!;
      await api.createTransitionAction(request, adminToken, wf.id, transition.id, {
        action_type: 'prompt_session',
        session_policy: 'reuse',
        prompt: 'Review it.',
      });
      await api.setProjectTypeWorkflow(request, testUser.token, testProject.key, 'task', wf.id);
      const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
      repoId = repo.id;
      const other = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Next to it', type: 'task' });
      await relate(request, testUser, testProject.key, other, { display_id: displayId });

      await openGraph(page, testProject.key);
      await selectNode(page, displayId);
      await (await openMoveMenu(page)).getByRole('menuitem', { name: 'In Progress', exact: true }).click();

      const warning = page.getByRole('alert').filter({ hasText: 'Moved from' });
      await expect(warning).toContainText(
        'Moved from Open to In Progress, but action 1 of 1 (Prompt session) failed: This item has no active agent session to prompt.',
      );
      expect((await warning.boundingBox())!.y).toBeLessThan((await canvas(page).boundingBox())!.y);
      expect((await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).status).toBe('in_progress');
      await expect(cardStatus(page)).toHaveText('In Progress', { timeout: 10000 });
    } finally {
      if (repoId) await api.deleteNamespaceRepository(request, adminToken, 'default', repoId);
      await api.deleteWorkflow(request, adminToken, wf.id).catch(() => {});
    }
  });

  test('Start agent starts a session from the card', async ({ request, testUser, testProject, page }) => {
    const { repo, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      const unowned = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Nobody owns this', type: 'task', repository_ids: [repo.id],
      });
      await relate(request, testUser, testProject.key, unowned, { display_id: displayId });

      await openGraph(page, testProject.key);
      await selectNode(page, displayId);
      const card = selectionCard(page);
      await card.getByRole('button', { name: 'Start agent', exact: true }).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: `Start an agent on ${displayId}`, exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Start agent', exact: true }).click();
      await expect(dialog).toBeHidden({ timeout: 15000 });

      await expect
        .poll(async () => (await stubSessions(request)).filter((s) => s.created.title.startsWith(`[${displayId}]`)).length, { timeout: 15000 })
        .toBe(1);
      const dock = page.getByRole('complementary', { name: 'Agents', exact: true });
      await expect(dock).toBeVisible();
      await expect(dock.getByTestId('dock-top-line')).toHaveText(new RegExp(`^${displayId}( |$)`), { timeout: 15000 });
      // The session's badge replaces the button.
      await expect(card.getByRole('button', { name: /Starting|Working|Needs you|Your turn/ })).toBeVisible({ timeout: 15000 });
      await expect(card.getByRole('button', { name: 'Start agent', exact: true })).toHaveCount(0);

      // Someone else's item offers the hint instead of the button.
      await selectNode(page, unowned.display_id);
      await expect(card).toContainText('Assign this item to yourself to start an agent.');
      await expect(card.getByRole('button', { name: 'Start agent', exact: true })).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test("the card's header shows the type, the status and the priority", async ({ request, testUser, testProject, page }) => {
    const { blocked } = await createBlockedPair(request, testUser.token, testProject.key);
    await api.updateWorkItem(request, testUser.token, testProject.key, blocked.item_number, { priority: 'high' });

    await openGraph(page, testProject.key);
    await selectNode(page, blocked.display_id);

    const card = selectionCard(page);
    await expect(card.getByText('Task', { exact: true })).toBeVisible();
    await expect(card.getByText('High', { exact: true })).toBeVisible();
    await expect(cardStatus(page)).toHaveText('Backlog');
  });

  test('Open item opens the item page; Ctrl-click opens a new tab', async ({ request, testUser, testProject, page, context }) => {
    const { blocked } = await createBlockedPair(request, testUser.token, testProject.key);
    const itemUrl = new RegExp(`/d/projects/${testProject.key}/items/${blocked.item_number}$`);

    await openGraph(page, testProject.key);
    await selectNode(page, blocked.display_id);
    const open = selectionCard(page).getByRole('link', { name: 'Open item', exact: true });

    // A modifier key is the browser's: a new tab, and this page stays on the graph.
    const popup = context.waitForEvent('page');
    await open.click({ modifiers: ['Control'] });
    const opened = await popup;
    await opened.waitForURL(itemUrl);
    await opened.close();
    await expect(page).toHaveURL(new RegExp(`${graphPath(testProject.key)}(\\?|$)`));

    await open.click();
    await expect(page).toHaveURL(itemUrl);
  });

  test('a failed workflow load says so, and Retry recovers (ADEVT-692)', async ({ request, testUser, testProject, page }) => {
    const { blocked } = await createBlockedPair(request, testUser.token, testProject.key);
    const failing = (route: Route) => route.fulfill({ status: 500 });
    await page.route('**/type-workflows', failing);

    await openGraph(page, testProject.key);
    await selectNode(page, blocked.display_id);

    const card = selectionCard(page);
    // Queries retry once, so the error shows after about a second.
    await expect(card.getByRole('alert')).toBeVisible({ timeout: 10000 });
    await expect(card.getByRole('button', { name: 'Move to', exact: true })).toHaveCount(0);
    // The header's status badge still shows, from the default workflow.
    await expect(cardStatus(page)).toHaveText('Backlog');

    await page.unroute('**/type-workflows', failing);
    await card.getByRole('button', { name: 'Retry', exact: true }).click();
    await expect(card.getByRole('button', { name: 'Move to', exact: true })).toBeVisible();
    await expect(card.getByRole('alert')).toHaveCount(0);
  });

  test("the status menu's keys: Home, End, Tab and Escape on its toggle (ADEVT-696)", async ({ request, testUser, testProject, page }) => {
    const item = await itemIn(request, testUser, testProject.key, 'Keys of the menu', ['in_progress', 'in_review']);
    const other = await itemIn(request, testUser, testProject.key, 'Beside it', []);
    await relate(request, testUser, testProject.key, item, other);

    await openGraph(page, testProject.key);
    await selectNode(page, item.display_id);
    const card = selectionCard(page);
    const toggle = card.getByRole('button', { name: 'Move to', exact: true });

    const menu = await openMoveMenu(page);
    const entries = menu.getByRole('menuitem');
    expect(await entries.count()).toBeGreaterThan(1);
    await expect(toggle).toHaveAttribute('aria-controls', (await menu.getAttribute('id'))!);

    await page.keyboard.press('End');
    await expect(entries.last()).toBeFocused();
    await page.keyboard.press('Home');
    await expect(entries.first()).toBeFocused();

    await page.keyboard.press('Tab');
    await expect(menu).toBeHidden();

    // Escape on the toggle closes the menu and leaves the selection.
    await toggle.click();
    await expect(menu).toBeVisible();
    await toggle.focus();
    await page.keyboard.press('Escape');
    await expect(menu).toBeHidden();
    await expect(card).toBeVisible();
    expect(await selectedNode(page)).toBe(item.display_id);
  });

  test('the Start agent dialog outlives its card (ADEVT-700)', async ({ request, testUser, testProject, page }) => {
    const { repo, item, displayId } = await setUpAgentItem(request, testUser, testProject);
    try {
      const other = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Next to it', type: 'task' });
      await relate(request, testUser, testProject.key, other, { display_id: displayId });

      await openGraph(page, testProject.key);
      await selectNode(page, displayId);
      await selectionCard(page).getByRole('button', { name: 'Start agent', exact: true }).click();
      const dialog = page.getByRole('dialog');
      const heading = dialog.getByRole('heading', { name: `Start an agent on ${displayId}`, exact: true });
      await expect(heading).toBeVisible();

      // The item goes away; the graph's next refetch (a window focus) drops its node, and the card with it.
      await api.deleteWorkItem(request, testUser.token, testProject.key, item.item_number);
      await expect(async () => {
        await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange', { bubbles: true })));
        await expect(selectionCard(page)).toBeHidden({ timeout: 1500 });
      }).toPass({ timeout: 20000 });
      await expect(heading).toBeVisible();
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('a viewer sees no actions', async ({ browser, request, testUser, testProject }) => {
    const item = await itemIn(request, testUser, testProject.key, 'Look only', ['in_progress', 'in_review']);
    const other = await itemIn(request, testUser, testProject.key, 'Beside it', []);
    await relate(request, testUser, testProject.key, item, other);
    const viewer = await createLoggedInUser(request, getAdminToken(), `e2e-viewer-${randomUUID().slice(0, 8)}@test.local`, 'E2E Viewer');
    await api.addMember(request, testUser.token, testProject.key, viewer.id, 'viewer');
    const context = await browser.newContext({
      storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: viewer.token }] }] },
    });
    try {
      const page = await context.newPage();
      const members = page.waitForResponse(
        (r) => r.request().method() === 'GET' && new URL(r.url()).pathname.endsWith(`/projects/${testProject.key}/members`),
      );
      await openGraph(page, testProject.key);
      await members;
      await selectNode(page, item.display_id);
      const card = selectionCard(page);
      await expect(card).toContainText('Look only');
      await expect(cardStatus(page)).toHaveText('In Review');
      await expect(card.getByRole('link', { name: 'Open item', exact: true })).toBeVisible();
      await expect(card.getByRole('button', { name: 'Mark done', exact: true })).toHaveCount(0);
      await expect(card.getByRole('button', { name: 'Move to', exact: true })).toHaveCount(0);
      await expect(card.getByRole('button', { name: 'Start agent', exact: true })).toHaveCount(0);
    } finally {
      await context.close();
      await api.deactivateUser(request, getAdminToken(), viewer.id).catch(() => {});
    }
  });
});
