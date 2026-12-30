import { randomUUID } from 'crypto';
import type { APIRequestContext, Page, Route } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createLoggedInUser, setUpAgentItem, stubSessions } from '../../lib/loom';
import {
  canvas,
  clickNode,
  createBlockedPair,
  DOUBLE_CLICK_WINDOW_MS,
  emptyCanvasPoint,
  layoutCount,
  nodePagePoint,
  nodeState,
  panNodeTo,
  findNode,
  itemIn,
  relate,
  selectNode,
  selectedNode,
  selectionCard,
  stage as graphStage,
  timedClicks,
  waitReady,
} from '../../lib/workItemGraph';

// The Graph page's selection card: what it shows, its status moves, its agent control, and the dock
// following the selection. Data is set up through the API; only the selection and the card's
// controls go through the page. The dock's Assistant view needs the assistant on, which only an
// admin-project spec may switch: that case is in tests/admin/assistant.spec.ts.

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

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
    const { blocked } = await createBlockedPair(request, testUser.token, testProject.key);
    // Closed: the first click's selection opens the dock (the user has its Agents half), which narrows
    // the canvas and moves every node before the second click lands.
    await api.setPreference(request, testUser.token, 'dock_open', false);
    await page.setViewportSize({ width: 1440, height: 900 });

    await openGraph(page, testProject.key);
    await expect(page.getByTestId('dock')).toBeHidden();
    const at = await nodePagePoint(page, blocked.display_id);
    const click = await timedClicks(page, at);
    await click(0);
    await click(150);
    await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/items/${blocked.item_number}$`));
  });

  // The dock the first click opens narrows the canvas and pushes it down (the filters wrap), so the second
  // click, on the same screen point, lands on something else. Each case puts the node where it lands on that;
  // the last one stands a disabled button there, which sends no click at all.
  for (const { lands, x, y } of [
    { lands: 'filters', x: 0.3, y: 20 },
    { lands: 'dock', x: 0.95, y: 200 },
    { lands: 'card', x: 0.3, y: 220 },
    { lands: 'canvas', x: 0.3, y: 160 },
    { lands: 'disabled button', x: 0.3, y: 160 },
  ]) {
    test(`a double-click opens the item though its second click lands on the ${lands} and is handled late`, async ({
      request,
      testUser,
      testProject,
      page,
    }) => {
      const { blocker, blocked } = await createBlockedPair(request, testUser.token, testProject.key);
      await api.setPreference(request, testUser.token, 'dock_open', false);
      await page.setViewportSize({ width: 1280, height: 800 });

      await openGraph(page, testProject.key);
      await expect(page.getByTestId('dock')).toBeHidden();
      const width = (await canvas(page).boundingBox())!.width;
      await panNodeTo(page, blocked.display_id, { x: width * x, y }, [blocker.display_id, blocked.display_id]);
      const at = await nodePagePoint(page, blocked.display_id);

      // The second click, made 150 ms after the first, is sent only once the dock and the card stand still,
      // as on a page too busy opening them to handle it sooner.
      const click = await timedClicks(page, at);
      await click(0);
      await expect(page.getByTestId('dock')).toBeVisible();
      await expect(selectionCard(page)).toBeVisible();
      await page.waitForTimeout(DOUBLE_CLICK_WINDOW_MS);
      if (lands === 'disabled button') {
        await page.evaluate((p) => {
          const button = document.body.appendChild(document.createElement('button'));
          button.disabled = true;
          button.style.cssText = `position:fixed;z-index:99;left:${p.x - 20}px;top:${p.y - 20}px;width:40px;height:40px`;
        }, at);
      }
      const under = await page.evaluate((p) => {
        const el = document.elementFromPoint(p.x, p.y);
        const on = (selector: string) => !!el?.closest(selector);
        if (on(':disabled')) return 'disabled button';
        if (on('[data-testid="dock"]')) return 'dock';
        if (on('[data-testid="work-item-graph-card"]')) return 'card';
        return on('[data-testid="work-item-graph-stage"]') ? 'canvas' : 'filters';
      }, at);
      expect(under).toBe(lands);
      await click(150);
      await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/items/${blocked.item_number}$`));
    });
  }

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
    const stage = graphStage(page);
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
      // Started is an open status of a system workflow, so the page's open-status filter (built from
      // the status pool, which holds every system workflow's statuses since ADEVT-869) keeps the item
      // drawn in full, and its card names the status by its display name.
      await expect(cardStatus(page)).toHaveText('Started', { timeout: 10000 });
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
      await expect(card.getByRole('button', { name: /Starting|Working|Needs you|Idle/ })).toBeVisible({ timeout: 15000 });
      await expect(card.getByRole('button', { name: 'Start agent', exact: true })).toHaveCount(0);

      // An unassigned item offers Assign to me in place of the hint, and taking it offers Start agent.
      await selectNode(page, unowned.display_id);
      const assign = card.getByRole('button', { name: 'Assign to me', exact: true });
      await expect(assign).toBeVisible();
      await expect(card).not.toContainText('Assign this item to yourself to start an agent.');
      await expect(card.getByRole('button', { name: 'Start agent', exact: true })).toHaveCount(0);
      await assign.click();
      await expect(card.getByRole('button', { name: 'Start agent', exact: true })).toBeVisible({ timeout: 10000 });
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

    // Tab leaves the menu for the next control after it: the item is unassigned, so that is Assign to me.
    await page.keyboard.press('Tab');
    await expect(menu).toBeHidden();
    await expect(card.getByRole('button', { name: 'Assign to me', exact: true })).toBeFocused();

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

  test('Assign to me takes an unassigned item in one click (ADEVT-922)', async ({ request, testUser, testProject, page }) => {
    const item = await itemIn(request, testUser, testProject.key, 'Free to take', []);
    const other = await itemIn(request, testUser, testProject.key, 'Beside it', []);
    await relate(request, testUser, testProject.key, item, other);

    await openGraph(page, testProject.key);
    await selectNode(page, item.display_id);
    const card = selectionCard(page);
    const assign = card.getByRole('button', { name: 'Assign to me', exact: true });
    const isPatch = (r: { method(): string; url(): string }) =>
      r.method() === 'PATCH' && new URL(r.url()).pathname.endsWith(`/projects/${testProject.key}/items/${item.item_number}`);
    const patches: string[] = [];
    page.on('request', (r) => {
      if (isPatch(r)) patches.push(r.url());
    });

    // Held at the network, the save keeps the button disabled, so a second click, even one forced past
    // the disabled state, sends nothing.
    const patch = page.waitForRequest(isPatch);
    const held = await holdPatch(page, testProject.key, item.item_number);
    await assign.click();
    await held.arrived;
    await expect(assign).toBeDisabled();
    await assign.dispatchEvent('click');
    expect((await patch).postDataJSON()).toEqual({ assignee_id: testUser.id });
    held.release((route) => route.continue());

    // Once the graph has refetched the card says so for a moment, then offers nothing more.
    const assigned = card.getByTestId('work-item-graph-card-assigned');
    await expect(assigned).toHaveText('Assigned to you');
    expect(patches).toHaveLength(1);
    await expect(assigned).toHaveCount(0, { timeout: 5000 });
    await expect(assign).toHaveCount(0);
    await card.getByRole('button', { name: 'Details', exact: true }).click();
    await expect(card.getByTestId('work-item-graph-card-people')).toContainText(testUser.displayName);
    expect((await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).assignee_id).toBe(testUser.id);
  });

  test('a failed Assign to me names the item in the banner and leaves it unassigned (ADEVT-922)', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const item = await itemIn(request, testUser, testProject.key, 'Refused', []);
    const other = await itemIn(request, testUser, testProject.key, 'Beside it', []);
    await relate(request, testUser, testProject.key, item, other);

    await openGraph(page, testProject.key);
    await selectNode(page, item.display_id);
    const card = selectionCard(page);
    const assign = card.getByRole('button', { name: 'Assign to me', exact: true });
    const held = await holdPatch(page, testProject.key, item.item_number);
    await assign.click();
    await held.arrived;
    held.release((route) => route.fulfill({ status: 500, json: { error: 'boom' } }));

    await expect(page.getByRole('alert').filter({ hasText: `${item.display_id}: ` })).toBeVisible();
    await expect(assign).toBeEnabled();
    // The API leaves out an unset assignee.
    expect((await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).assignee_id ?? null).toBeNull();
  });

  test('a refused Assign to me reads the graph and the members again, and the next one goes through', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const item = await itemIn(request, testUser, testProject.key, 'Refused once', []);
    const other = await itemIn(request, testUser, testProject.key, 'Beside it', []);
    await relate(request, testUser, testProject.key, item, other);
    const itemPath = `/projects/${testProject.key}/items/${item.item_number}`;
    // The first PATCH is refused as a stale card's would be (the user may no longer take it); the rest reach the API.
    let refused = false;
    await page.route(`**/api/v1/default${itemPath}`, async (route) => {
      if (route.request().method() !== 'PATCH' || refused) return route.fallback();
      refused = true;
      await route.fulfill({ status: 403, json: { error: { code: 'FORBIDDEN', message: 'forbidden' } } });
    });

    await openGraph(page, testProject.key);
    await selectNode(page, item.display_id);
    const card = selectionCard(page);
    const assign = card.getByRole('button', { name: 'Assign to me', exact: true });

    // What the page sends and hears, in order: only reads sent after the refusal arrived count.
    const log: string[] = [];
    page.on('response', (r) => {
      if (r.request().method() === 'PATCH' && new URL(r.url()).pathname.endsWith(itemPath)) log.push(`patch ${r.status()}`);
    });
    page.on('request', (r) => {
      if (r.method() !== 'GET') return;
      const url = new URL(r.url());
      if (url.pathname.endsWith(`/projects/${testProject.key}/items`) && url.searchParams.get('include') === 'relations') log.push('graph');
      if (url.pathname.endsWith(`/projects/${testProject.key}/members`)) log.push('members');
    });
    await assign.click();
    await expect(page.getByRole('alert').filter({ hasText: `${item.display_id}: ` })).toBeVisible();
    await expect
      .poll(() => {
        const at = log.indexOf('patch 403');
        return at < 0 ? [] : [...new Set(log.slice(at + 1))].sort();
      }, { timeout: 5000 })
      .toEqual(['graph', 'members']);

    // The card drawn from those reads still offers it, and this time it saves.
    await expect(assign).toBeEnabled();
    await assign.click();
    await expect(card.getByTestId('work-item-graph-card-assigned')).toHaveText('Assigned to you');
    expect((await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).assignee_id).toBe(testUser.id);
  });

  test("Assign to me on another member's item asks first; Cancel and Escape keep them, confirm takes it (ADEVT-922)", async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const holder = await createLoggedInUser(request, getAdminToken(), `e2e-holder-${randomUUID().slice(0, 8)}@test.local`, 'E2E Holder');
    try {
      await api.addMember(request, testUser.token, testProject.key, holder.id, 'member');
      const held = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Held by someone', type: 'task', assignee_id: holder.id,
      });
      const other = await itemIn(request, testUser, testProject.key, 'Beside it', []);
      await relate(request, testUser, testProject.key, held, other);
      const itemPath = `/projects/${testProject.key}/items/${held.item_number}`;
      const patches: string[] = [];
      page.on('request', (r) => {
        if (r.method() === 'PATCH' && new URL(r.url()).pathname.endsWith(itemPath)) patches.push(r.url());
      });
      const assigneeOf = async () => (await api.getWorkItem(request, testUser.token, testProject.key, held.item_number)).assignee_id;

      await openGraph(page, testProject.key);
      await selectNode(page, held.display_id);
      const card = selectionCard(page);
      const assign = card.getByRole('button', { name: 'Assign to me', exact: true });
      const dialog = page.getByRole('dialog');

      // Cancel asks nothing of the API.
      await assign.click();
      await expect(dialog.getByRole('heading', { name: 'Take over from E2E Holder?', exact: true })).toBeVisible();
      await expect(dialog).toContainText(`${held.display_id} is assigned to E2E Holder.`);
      await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(dialog).toBeHidden();
      // Unbounded: a PATCH sent late would come after this check; the count after the confirm's save catches it.
      expect(patches).toEqual([]);
      expect(await assigneeOf()).toBe(holder.id);

      // Escape closes the question and leaves the selection alone.
      await assign.click();
      await expect(dialog).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(dialog).toBeHidden();
      await expect(card).toHaveAttribute('data-item', held.display_id);
      // Unbounded too, as after Cancel.
      expect(patches).toEqual([]);

      // Confirming takes the item.
      const saved = page.waitForResponse((r) => r.request().method() === 'PATCH' && new URL(r.url()).pathname.endsWith(itemPath));
      await assign.click();
      await dialog.getByRole('button', { name: 'Assign to me', exact: true }).click();
      await saved;
      // The confirm's PATCH is the only one: Cancel and Escape sent none, however late.
      expect(patches).toHaveLength(1);
      await expect(dialog).toBeHidden();
      await expect(card.getByTestId('work-item-graph-card-assigned')).toHaveText('Assigned to you');
      expect(await assigneeOf()).toBe(testUser.id);
    } finally {
      await api.deactivateUser(request, getAdminToken(), holder.id).catch(() => {});
    }
  });

  test('Assign to me asks first when someone took the item after the graph loaded (ADEVT-922)', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const holder = await createLoggedInUser(request, getAdminToken(), `e2e-late-${randomUUID().slice(0, 8)}@test.local`, 'E2E Late Taker');
    try {
      await api.addMember(request, testUser.token, testProject.key, holder.id, 'member');
      const item = await itemIn(request, testUser, testProject.key, 'Taken meanwhile', []);
      const other = await itemIn(request, testUser, testProject.key, 'Beside it', []);
      await relate(request, testUser, testProject.key, item, other);

      await openGraph(page, testProject.key);
      await selectNode(page, item.display_id);
      const card = selectionCard(page);
      const assign = card.getByRole('button', { name: 'Assign to me', exact: true });
      await expect(assign).toBeVisible();
      // Someone else takes it; the open graph still shows it unassigned.
      await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { assignee_id: holder.id });

      await assign.click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'Take over from E2E Late Taker?', exact: true })).toBeVisible();
      await dialog.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(dialog).toBeHidden();
      expect((await api.getWorkItem(request, testUser.token, testProject.key, item.item_number)).assignee_id).toBe(holder.id);
    } finally {
      await api.deactivateUser(request, getAdminToken(), holder.id).catch(() => {});
    }
  });

  test("the user's own item offers no Assign to me (ADEVT-922)", async ({ request, testUser, testProject, page }) => {
    const mine = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Already mine', type: 'task', assignee_id: testUser.id,
    });
    const other = await itemIn(request, testUser, testProject.key, 'Beside it', []);
    await relate(request, testUser, testProject.key, mine, other);

    const members = page.waitForResponse(
      (r) => r.request().method() === 'GET' && new URL(r.url()).pathname.endsWith(`/projects/${testProject.key}/members`),
    );
    await openGraph(page, testProject.key);
    await members;
    await selectNode(page, mine.display_id);
    const card = selectionCard(page);
    await expect(card).toContainText('Already mine');
    // The edit actions are drawn, so the absence below is a decision, not a card still loading.
    await expect(card.getByRole('button', { name: 'Move to', exact: true })).toBeVisible();
    await expect(card.getByRole('button', { name: 'Assign to me', exact: true })).toHaveCount(0);
  });

  test('a viewer sees no actions', async ({ browser, request, testUser, testProject }) => {
    const item = await itemIn(request, testUser, testProject.key, 'Look only', ['in_progress', 'in_review']);
    await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { description: 'What the viewer reads' });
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
      await expect(card.getByRole('button', { name: 'Assign to me', exact: true })).toHaveCount(0);
      await card.getByRole('button', { name: 'Details', exact: true }).click();
      await expect(card.getByTestId('work-item-graph-card-description')).toContainText('What the viewer reads');
    } finally {
      await context.close();
      await api.deactivateUser(request, getAdminToken(), viewer.id).catch(() => {});
    }
  });
});
