import { expect } from '@playwright/test';
import type { APIRequestContext, Page } from '@playwright/test';
import * as api from './api';
import type { TestUser } from './fixtures';

// The work item Graph view's E2E helpers, shared by the Items page's Graph view spec and the Graph page's.

/**
 * The canvas's read-only test handle, `workItemGraph` on the element labelled "Work item graph"
 * (`WorkItemGraphTestHandle` in web/src/components/workitems/graph/WorkItemGraphCanvas.tsx;
 * declared here because the specs don't import the web app). Points are `{ x, y }`.
 */
export interface NodeState {
  canStart: boolean;
  blocked: boolean;
  readyToClose: boolean;
  /** Which rule makes the node ready to close (it is drawn with the halo): all sub-items done, or its agent's branch merged and the agent finished. */
  readyRule: 'subItems' | 'merged' | null;
  standIn: boolean;
  fill: string;
  visible: boolean;
  /** The label attribute (it may start with a priority mark). */
  label: string;
  /** The node is selected, which always draws its label. */
  labelForced: boolean;
  /** The agent mark drawn inside the dot, or null for none. */
  agentMark: 'working' | 'waiting' | 'finished' | 'stalled' | null;
  /** The node's shape, from its item type: circle, diamond, hexagon, square or rectangle (the pill). */
  shape: string;
  /** The node's drawn size in viewport pixels at the current camera; the pill's long half-extent. */
  size: number;
}

export interface GraphHandle {
  /** The first layout has been applied and the camera is not animating. */
  ready(): boolean;
  /** Layouts applied since mount. */
  layoutCount(): number;
  /** Nodes that are not hidden. */
  visibleNodeCount(): number;
  /** What a node is drawn with, by display ID, or null if unknown. */
  node(displayId: string): NodeState | null;
  /** The node's position in pixels from the canvas's top-left, or null if unknown or hidden. */
  viewportPoint(displayId: string): { x: number; y: number } | null;
  /** Display IDs of the highlighted nodes, sorted. */
  highlightedNodes(): string[];
  /** The selected node's display ID, or null. */
  selectedNode(): string | null;
  /** Display IDs of the nodes with a card (zoomed in), sorted; [] while dots show. */
  cards(): string[];
  /** Whether Sigma draws node labels: off while cards show. */
  labels(): boolean;
}

type Handle = { workItemGraph?: GraphHandle };

export function canvas(page: Page) {
  return page.getByLabel('Work item graph');
}

/** Waits until the first layout is drawn and the camera is still; a canvas still loading has no handle yet. */
export async function waitReady(page: Page) {
  await expect
    .poll(() => canvas(page).evaluate((el) => (el as unknown as Handle).workItemGraph?.ready() ?? false), {
      timeout: 20_000,
    })
    .toBe(true);
}

export function nodeState(page: Page, displayId: string) {
  return canvas(page).evaluate((el, id) => (el as unknown as Handle).workItemGraph!.node(id), displayId);
}

export function viewportPoint(page: Page, displayId: string) {
  return canvas(page).evaluate((el, id) => (el as unknown as Handle).workItemGraph!.viewportPoint(id), displayId);
}

export function layoutCount(page: Page) {
  return canvas(page).evaluate((el) => (el as unknown as Handle).workItemGraph!.layoutCount());
}

export function visibleNodeCount(page: Page) {
  return canvas(page).evaluate((el) => (el as unknown as Handle).workItemGraph!.visibleNodeCount());
}

export function highlightedNodes(page: Page) {
  return canvas(page).evaluate((el) => (el as unknown as Handle).workItemGraph!.highlightedNodes());
}

export function selectedNode(page: Page) {
  return canvas(page).evaluate((el) => (el as unknown as Handle).workItemGraph!.selectedNode());
}

/** Display IDs of the nodes drawn as cards, sorted; [] while dots show. */
export function cardIds(page: Page) {
  return canvas(page).evaluate((el) => (el as unknown as Handle).workItemGraph!.cards());
}

/** Whether Sigma draws node labels (its renderLabels setting); cards replace them. */
export function labelsDrawn(page: Page) {
  return canvas(page).evaluate((el) => (el as unknown as Handle).workItemGraph!.labels());
}

/** The pointer is over a node: Sigma resolves the hover asynchronously and shows it through the canvas's cursor. */
export function pointerOnNode(page: Page) {
  return canvas(page).evaluate((el) => (el as HTMLElement).style.cursor === 'pointer');
}

/** The page point of a node, from the viewport point the handle reports and the canvas's box. */
export async function nodePagePoint(page: Page, displayId: string) {
  await canvas(page).scrollIntoViewIfNeeded();
  await waitReady(page);
  const point = await viewportPoint(page, displayId);
  expect(point, `node ${displayId} has no position`).not.toBeNull();
  const box = await canvas(page).boundingBox();
  expect(box, 'the graph has no box').not.toBeNull();
  return { x: box!.x + point!.x, y: box!.y + point!.y };
}

export async function hoverNode(page: Page, displayId: string) {
  const { x, y } = await nodePagePoint(page, displayId);
  await page.mouse.move(x, y);
}

/**
 * Sigma's double-click window (its `doubleClickTimeout` setting, 300 ms): a click within it of the
 * previous one, anywhere on the canvas, is the second half of a double-click and no click at all.
 */
export const DOUBLE_CLICK_WINDOW_MS = 350;

/** A single left click on a node, which selects it; it waits out the double-click window first. */
export async function clickNode(page: Page, displayId: string) {
  const { x, y } = await nodePagePoint(page, displayId);
  await page.waitForTimeout(DOUBLE_CLICK_WINDOW_MS);
  await page.mouse.click(x, y);
}

/** A double-click on a node, which opens it; it waits out the double-click window first. */
export async function doubleClickNode(page: Page, displayId: string) {
  const { x, y } = await nodePagePoint(page, displayId);
  await page.waitForTimeout(DOUBLE_CLICK_WINDOW_MS);
  await page.mouse.dblclick(x, y);
}

/**
 * A page point on the canvas away from the named nodes: whichever top corner (the legend sits along
 * the bottom) lies farther from all of them, unless the selection card covers it; then the other
 * corner, or the middle of the top edge.
 */
export async function emptyCanvasPoint(page: Page, avoid: string[]) {
  await waitReady(page);
  const box = await canvas(page).boundingBox();
  expect(box, 'the graph has no box').not.toBeNull();
  const points = await Promise.all(avoid.map((id) => viewportPoint(page, id)));
  const inset = 12;
  const clearance = (c: { x: number; y: number }) =>
    Math.min(...points.flatMap((p) => (p ? [Math.hypot(p.x - c.x, p.y - c.y)] : [Infinity])));
  const corners = [
    { x: inset, y: inset },
    { x: box!.width - inset, y: inset },
  ].sort((a, b) => clearance(b) - clearance(a));
  const candidates = [...corners, { x: box!.width / 2, y: inset }].map((c) => ({ x: box!.x + c.x, y: box!.y + c.y }));
  for (const c of candidates) {
    const onCanvas = await canvas(page).evaluate((el, p) => el.contains(document.elementFromPoint(p.x, p.y)), c);
    if (onCanvas) return c;
  }
  return candidates[0];
}

/**
 * Pans the canvas until the node is `to` pixels from its top-left, by a drag that starts on the empty canvas
 * away from `avoid`. The pointer rests before the release, so Sigma adds no inertia; Sigma counts that release
 * as a click, so the pan waits out the double-click window after it.
 */
export async function panNodeTo(page: Page, displayId: string, to: { x: number; y: number }, avoid: string[]) {
  const from = (await viewportPoint(page, displayId))!;
  const start = await emptyCanvasPoint(page, avoid);
  await page.mouse.move(start.x, start.y);
  await page.mouse.down();
  await page.mouse.move(start.x + to.x - from.x, start.y + to.y - from.y, { steps: 8 });
  await page.waitForTimeout(250);
  await page.mouse.up();
  await page.waitForTimeout(DOUBLE_CLICK_WINDOW_MS);
  await expect
    .poll(async () => {
      const now = (await viewportPoint(page, displayId))!;
      return Math.hypot(now.x - to.x, now.y - to.y);
    })
    .toBeLessThan(6);
}

/**
 * Moves the pointer to `at` and returns a click on it that says when it was made, in milliseconds after the
 * first. `mouse.click` stamps a click when it is sent, so on a busy host two of them drift apart.
 */
export async function timedClicks(page: Page, at: { x: number; y: number }) {
  const cdp = await page.context().newCDPSession(page);
  await page.mouse.move(at.x, at.y);
  const start = Date.now();
  return async (afterMs: number) => {
    for (const type of ['mousePressed', 'mouseReleased'] as const) {
      await cdp.send('Input.dispatchMouseEvent', { type, ...at, button: 'left', clickCount: 1, timestamp: (start + afterMs) / 1000 });
    }
  };
}

/** A single left click on the empty canvas, which clears the selection; it waits out the double-click window first. */
export async function clickEmptyCanvas(page: Page, avoid: string[]) {
  const { x, y } = await emptyCanvasPoint(page, avoid);
  await page.waitForTimeout(DOUBLE_CLICK_WINDOW_MS);
  await page.mouse.click(x, y);
}

/** How many wheel steps `zoomIntoCards` and `zoomOutOfCards` take at most. */
const ZOOM_STEPS = 6;

/**
 * Zooms in on a node, one wheel step at a time over it, until it has a card. While the set is empty
 * no card covers the canvas, so the wheel always lands on Sigma.
 */
export async function zoomIntoCards(page: Page, displayId: string) {
  let seen = await cardIds(page);
  for (let i = 0; i < ZOOM_STEPS && !seen.includes(displayId); i++) {
    const { x, y } = await nodePagePoint(page, displayId);
    await page.mouse.move(x, y);
    await page.mouse.wheel(0, -100);
    await waitReady(page);
    seen = await cardIds(page);
  }
  expect(seen, `zooming in never gave ${displayId} a card`).toContain(displayId);
}

/** Zooms out, one wheel step at a time over the empty canvas away from `avoid`, until no node has a card. */
export async function zoomOutOfCards(page: Page, avoid: string[]) {
  let seen = await cardIds(page);
  for (let i = 0; i < ZOOM_STEPS && seen.length > 0; i++) {
    const { x, y } = await emptyCanvasPoint(page, avoid);
    await page.mouse.move(x, y);
    await page.mouse.wheel(0, 100);
    await waitReady(page);
    seen = await cardIds(page);
  }
  expect(seen, 'zooming out left cards').toEqual([]);
}

/** Transition a work item to done through valid workflow steps. */
export async function completeWorkItem(request: APIRequestContext, token: string, projectKey: string, itemNumber: number) {
  await api.updateWorkItem(request, token, projectKey, itemNumber, { status: 'open' });
  await api.updateWorkItem(request, token, projectKey, itemNumber, { status: 'in_progress' });
  await api.updateWorkItem(request, token, projectKey, itemNumber, { status: 'in_review' });
  await api.updateWorkItem(request, token, projectKey, itemNumber, { status: 'done' });
}

/** Two linked items: `blocker` blocks `blocked`. */
export async function createBlockedPair(request: APIRequestContext, token: string, projectKey: string) {
  const blocker = await api.createWorkItem(request, token, projectKey, { title: 'Blocker item', type: 'task' });
  const blocked = await api.createWorkItem(request, token, projectKey, { title: 'Blocked item', type: 'task' });
  await api.createRelation(request, token, projectKey, blocked.item_number, {
    target_display_id: blocker.display_id,
    relation_type: 'blocked_by',
  });
  return { blocker, blocked };
}

/** A work item moved to `status` through the default workflow's steps from Backlog. */
export async function itemIn(request: APIRequestContext, testUser: TestUser, projectKey: string, title: string, steps: string[]) {
  const item = await api.createWorkItem(request, testUser.token, projectKey, { title, type: 'task' });
  for (const status of steps) await api.updateWorkItem(request, testUser.token, projectKey, item.item_number, { status });
  return item;
}

/** Relates `a` to `b`, so the graph draws both (it hides items with no line). */
export async function relate(request: APIRequestContext, testUser: TestUser, projectKey: string, a: { item_number: number }, b: { display_id: string }) {
  await api.createRelation(request, testUser.token, projectKey, a.item_number, { target_display_id: b.display_id, relation_type: 'relates_to' });
}

/** The current item's card (`GraphSelectionCard`), pinned or not. */
export function selectionCard(page: Page) {
  return page.locator('[data-testid="work-item-graph-card"][data-current="true"]');
}

/** The card of an item, current or not, by display ID. */
export function graphCard(page: Page, displayId: string) {
  return page.locator(`[data-testid="work-item-graph-card"][data-item="${displayId}"]`);
}

/** The small card on a node while cards show (zoomed in), by display ID. */
export function zoomCard(page: Page, displayId: string) {
  return page.locator(`[data-testid="work-item-graph-zoom-card"][data-item="${displayId}"]`);
}

/** The box that holds the canvas and its cards, and takes the focus back from a card that closes. */
export function stage(page: Page) {
  return page.getByTestId('work-item-graph-stage');
}

/** A left click on a node with Shift held, which toggles its pinned card; it waits out the double-click window first. */
export async function shiftClickNode(page: Page, displayId: string) {
  const { x, y } = await nodePagePoint(page, displayId);
  await page.waitForTimeout(DOUBLE_CLICK_WINDOW_MS);
  await page.keyboard.down('Shift');
  try {
    await page.mouse.click(x, y);
  } finally {
    await page.keyboard.up('Shift');
  }
}

/**
 * Selects a node with a click and waits for its card. When the open card (or anything else) covers
 * the node, Escape clears the selection first, so the click reaches the canvas.
 */
export async function selectNode(page: Page, displayId: string) {
  const { x, y } = await nodePagePoint(page, displayId);
  const reachable = await canvas(page).evaluate((el, p) => el.contains(document.elementFromPoint(p.x, p.y)), { x, y });
  if (!reachable) {
    await page.keyboard.press('Escape');
    await expect(selectionCard(page)).toBeHidden();
  }
  await clickNode(page, displayId);
  await expect.poll(() => selectedNode(page)).toBe(displayId);
  await expect(selectionCard(page)).toContainText(displayId);
}

/**
 * Selects a node through Find (which also moves the camera to it) and waits for its card to stand still: for
 * a graph whose layout may draw two nodes over each other, where a click could pick the other one. The camera,
 * and the dock a first selection opens, slide the card, and a button that moves away between a press and its
 * release gets the focus but no click.
 */
export async function findNode(page: Page, displayId: string) {
  const find = page.getByRole('combobox', { name: 'Find an item', exact: true });
  await find.fill(displayId);
  await find.press('Enter');
  await expect.poll(() => selectedNode(page)).toBe(displayId);
  await expect(selectionCard(page)).toContainText(displayId);
  await waitReady(page);
  let last = '';
  await expect
    .poll(
      async () => {
        const box = JSON.stringify(await selectionCard(page).boundingBox());
        const still = box === last;
        last = box;
        return still;
      },
      { intervals: [150] },
    )
    .toBe(true);
}
