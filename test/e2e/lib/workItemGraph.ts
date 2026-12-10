import { expect } from '@playwright/test';
import type { APIRequestContext, Page } from '@playwright/test';
import * as api from './api';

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
  standIn: boolean;
  fill: string;
  visible: boolean;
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
