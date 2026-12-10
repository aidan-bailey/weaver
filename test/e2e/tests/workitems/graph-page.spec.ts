import { randomUUID } from 'crypto';
import type { Page, Response } from '@playwright/test';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createLoggedInUser } from '../../lib/loom';
import { navRows, openPaletteAndType } from '../../lib/palette';
import { canvas, completeWorkItem, createBlockedPair, layoutCount, nodeState, waitReady } from '../../lib/workItemGraph';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

function graphPath(projectKey: string) {
  return `/d/projects/${projectKey}/graph`;
}

/** The search box the page shows at this width (the header's from `lg` up, the filter bar's below). */
function searchBox(page: Page) {
  return page.getByPlaceholder('Search items... ( / )').filter({ visible: true });
}

/** How far the window can scroll down. */
function windowScrollRange(page: Page) {
  return page.evaluate(() => document.documentElement.scrollHeight - document.documentElement.clientHeight);
}

function isGraphStateSave(r: Response) {
  return r.request().method() === 'PUT' && new URL(r.url()).pathname.endsWith('/user-settings/graph_view_state');
}

/** Opens the project Graph page with no params and remembers the search `Blocked` under its own setting. */
async function rememberBlockedSearch(page: Page, projectKey: string) {
  await page.goto(graphPath(projectKey));
  // The first-visit filter is in place once the URL carries it; a change before that is not saved.
  await expect(page).toHaveURL(/[?&]status=/);
  const saved = page.waitForResponse(isGraphStateSave);
  await searchBox(page).fill('Blocked');
  expect((await saved).ok()).toBe(true);
}

test.describe('Graph page', () => {
  test('the project Graph page draws open items, with a finished one as a stand-in', async ({
    request,
    testUser,
    testProject,
    page,
  }) => {
    const { blocker, blocked } = await createBlockedPair(request, testUser.token, testProject.key);
    await completeWorkItem(request, testUser.token, testProject.key, blocker.item_number);

    await page.goto(graphPath(testProject.key));
    await waitReady(page);

    expect(await nodeState(page, blocked.display_id)).toMatchObject({ standIn: false, visible: true });
    expect(await nodeState(page, blocker.display_id)).toMatchObject({ standIn: true });
    await expect(page).toHaveURL(/[?&]status=/);
    await expect(page).not.toHaveURL(/[?&]view=/);
    expect(await layoutCount(page)).toBe(1);

    await expect(page.getByRole('heading', { name: 'Graph', exact: true })).toBeVisible();
    for (const name of ['List', 'Board', 'Graph']) {
      await expect(page.getByRole('button', { name, exact: true })).toHaveCount(0);
    }
  });

  test('a link that names only a view is not a shared link', async ({ request, testUser, testProject, page }) => {
    await createBlockedPair(request, testUser.token, testProject.key);

    await page.goto(`${graphPath(testProject.key)}?view=list`);
    await waitReady(page);

    // The first-visit filter applies, and the stray view leaves the URL.
    await expect(page).toHaveURL(/[?&]status=/);
    await expect(page).not.toHaveURL(/[?&]view=/);
    expect(await layoutCount(page)).toBe(1);
  });

  test('the Graph page remembers its own filter, apart from the Items page', async ({ testProject, page }) => {
    await rememberBlockedSearch(page, testProject.key);

    await page.goto(`/d/projects/${testProject.key}/items`);
    await expect(page).toHaveURL(/[?&]status=/);
    await expect(searchBox(page)).toHaveValue('');
    await expect(page).not.toHaveURL(/[?&]q=/);

    await page.goto(graphPath(testProject.key));
    await expect(searchBox(page)).toHaveValue('Blocked');
    await expect(page).toHaveURL(/[?&]q=Blocked/);
  });

  test('a saved search that says List keeps the page a graph', async ({ request, testUser, testProject, page }) => {
    await createBlockedPair(request, testUser.token, testProject.key);
    await api.createSavedSearch(request, testUser.token, testProject.key, {
      name: 'Listed bugs',
      filters: { type: ['bug'] },
      view_mode: 'list',
      shared: false,
    });

    await page.goto(graphPath(testProject.key));
    await waitReady(page);

    // Open the selector as graph-view.spec.ts's saved-search test does.
    const selector = page.locator('[class*="relative"]').filter({ has: page.locator('svg.lucide-chevron-down') }).first();
    await selector.click();
    await expect(page.getByPlaceholder('Search...')).toBeVisible({ timeout: 5000 });
    await page.getByRole('button', { name: 'Listed bugs' }).last().click();

    await expect(page).toHaveURL(/[?&]type=bug/);
    await expect(page).not.toHaveURL(/[?&]view=/);
    // Both items are tasks, so the graph has nothing to draw and says so.
    await expect(page.getByText('No work items found', { exact: true })).toBeVisible();
    await expect(page.getByRole('table')).toHaveCount(0);
  });

  test('the canvas fills a desktop window and the page does not scroll', async ({ request, testUser, testProject, page }) => {
    await createBlockedPair(request, testUser.token, testProject.key);

    await page.setViewportSize({ width: 1440, height: 1200 });
    await page.goto(graphPath(testProject.key));
    await waitReady(page);
    const tall = await canvas(page).boundingBox();
    expect(tall, 'the graph has no box').not.toBeNull();
    // Taller than the Items page's cap of 60% of the window.
    expect(tall!.height).toBeGreaterThan(720);
    expect(await windowScrollRange(page)).toBe(0);

    await page.setViewportSize({ width: 1280, height: 720 });
    await expect.poll(() => windowScrollRange(page)).toBe(0);

    // Below lg the page scrolls as any other, and the canvas keeps the Items page's height.
    await page.setViewportSize({ width: 390, height: 844 });
    await expect
      .poll(async () => Math.abs(((await canvas(page).boundingBox())?.height ?? 0) - 0.6 * 844))
      .toBeLessThanOrEqual(2);
  });

  test('the All-level Graph page draws items and starts on open categories', async ({ request, testUser, testProject, page }) => {
    const { blocker, blocked } = await createBlockedPair(request, testUser.token, testProject.key);

    await page.goto('/d/graph');
    await waitReady(page);

    expect(await nodeState(page, blocker.display_id)).toMatchObject({ visible: true });
    expect(await nodeState(page, blocked.display_id)).toMatchObject({ visible: true });
    await expect(page).toHaveURL(/[?&]status_category=todo(%2C|,)in_progress/);
    await expect(page).not.toHaveURL(/[?&]view=/);
    expect(await layoutCount(page)).toBe(1);

    // Clear returns to the open categories, not to everything.
    await searchBox(page).fill('nothing matches this');
    await expect(page).toHaveURL(/[?&]q=/);
    await page.locator('button[aria-label="Clear all filters"]').first().click();
    await expect(page).not.toHaveURL(/[?&]q=/);
    await expect(page).toHaveURL(/[?&]status_category=todo(%2C|,)in_progress/);
  });

  test('an All-level link that names only a view starts on open categories', async ({ request, testUser, testProject, page }) => {
    await createBlockedPair(request, testUser.token, testProject.key);

    await page.goto('/d/graph?view=list');
    await waitReady(page);

    // The first-visit filter applies, and the stray view leaves the URL.
    await expect(page).toHaveURL(/[?&]status_category=todo(%2C|,)in_progress/);
    await expect(page).not.toHaveURL(/[?&]view=/);
    expect(await layoutCount(page)).toBe(1);
  });

  test('a viewer gets no New button', async ({ browser, request, testUser, testProject, page }) => {
    await createBlockedPair(request, testUser.token, testProject.key);

    // The owner's header has the button, so the locator below names it.
    await page.goto(graphPath(testProject.key));
    await expect(page.getByRole('button', { name: 'New Item', exact: true })).toBeVisible();

    const viewer = await createLoggedInUser(request, getAdminToken(), `e2e-viewer-${randomUUID().slice(0, 8)}@test.local`, 'E2E Viewer');
    await api.addMember(request, testUser.token, testProject.key, viewer.id, 'viewer');
    const context = await browser.newContext({
      storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: viewer.token }] }] },
    });
    try {
      const viewerPage = await context.newPage();
      const members = viewerPage.waitForResponse(
        (r) => r.request().method() === 'GET' && new URL(r.url()).pathname.endsWith(`/projects/${testProject.key}/members`),
      );
      await viewerPage.goto(graphPath(testProject.key));
      await members;
      await waitReady(viewerPage);
      await expect(viewerPage.getByRole('button', { name: 'New Item', exact: true })).toHaveCount(0);
    } finally {
      await context.close();
      await api.deactivateUser(request, getAdminToken(), viewer.id).catch(() => {});
    }
  });

  test('a shared link shows its filter, survives a reload, and leaves the remembered filter alone', async ({
    testProject,
    page,
  }) => {
    await rememberBlockedSearch(page, testProject.key);

    // Every save of the Graph page's setting from here on; nothing done on the shared link may make one.
    const saves: string[] = [];
    page.on('request', (r) => {
      if (r.method() === 'PUT' && new URL(r.url()).pathname.endsWith('/user-settings/graph_view_state')) saves.push(r.url());
    });

    await page.goto(`${graphPath(testProject.key)}?type=bug`);
    await expect(page.getByText('No work items found', { exact: true })).toBeVisible();
    await expect(searchBox(page)).toHaveValue('');
    await expect(page).toHaveURL(/[?&]type=bug/);

    await page.reload();
    await expect(page.getByText('No work items found', { exact: true })).toBeVisible();
    await expect(page).toHaveURL(/[?&]type=bug/);
    await expect(searchBox(page)).toHaveValue('');

    // A change on the shared link is not remembered: wait well past the save's 500 ms debounce.
    await searchBox(page).fill('Shared');
    await expect(page).toHaveURL(/[?&]q=Shared/);
    await page.waitForTimeout(2000);
    expect(saves).toEqual([]);

    await page.goto(graphPath(testProject.key));
    await expect(searchBox(page)).toHaveValue('Blocked');
  });

  test('a search saved from the Graph page is stored as a graph search', async ({ request, testUser, testProject, page }) => {
    await page.goto(graphPath(testProject.key));
    await expect(page).toHaveURL(/[?&]status=/);

    await page.locator('button[aria-label="Save current filters"]').filter({ visible: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Save Search', exact: true })).toBeVisible();
    await dialog.getByPlaceholder('e.g. My open bugs').fill('Graph search');
    const created = page.waitForResponse(
      (r) => r.request().method() === 'POST' && new URL(r.url()).pathname.endsWith(`/projects/${testProject.key}/saved-searches`),
    );
    await dialog.getByRole('button', { name: 'Save Search', exact: true }).click();
    expect((await created).ok()).toBe(true);

    const searches = await api.listSavedSearches(request, testUser.token, testProject.key);
    expect(searches.filter((s) => s.name === 'Graph search').map((s) => s.view_mode)).toEqual(['graph']);
  });

  test('the sidebar lists Graph under Overview, for a project and under All', async ({ testProject, page }) => {
    await page.goto(`/d/projects/${testProject.key}`);
    const sidebar = page.getByTestId('app-sidebar');
    const graphLink = sidebar.getByRole('link', { name: 'Graph', exact: true });
    await expect(graphLink).toHaveAttribute('href', new RegExp(`/projects/${testProject.key}/graph$`));
    const names = (await sidebar.getByRole('link').allInnerTexts()).map((name) => name.trim());
    expect(names).toContain('Overview');
    expect(names[names.indexOf('Overview') + 1]).toBe('Graph');

    await graphLink.click();
    await expect(page.getByRole('heading', { name: 'Graph', exact: true })).toBeVisible();
    await expect(graphLink).toHaveAttribute('aria-current', 'page');

    // Under All, Graph is one of the pages that stay enabled.
    await page.goto('/d/items');
    const allGraphLink = sidebar.getByRole('link', { name: 'Graph', exact: true });
    await expect(allGraphLink).toHaveAttribute('href', '/d/graph');
    await expect(allGraphLink).not.toHaveAttribute('aria-disabled', 'true');
    await allGraphLink.click();
    await expect(page).toHaveURL(/\/d\/graph(\?|$)/);
    await expect(page.getByRole('heading', { level: 1, name: /^Graph/ })).toBeVisible();
  });

  test('the palette opens the Graph page, for a project and under All', async ({ testProject, page }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    await expect(page).toHaveURL(/[?&]status=/);
    await openPaletteAndType(page, 'Graph');
    await navRows(page).filter({ hasText: /^Graph$/ }).click();
    await expect(page).toHaveURL(new RegExp(`/projects/${testProject.key}/graph(\\?|$)`));

    await page.goto('/d/items');
    await expect(page.getByRole('heading', { level: 1, name: /items/i })).toBeVisible();
    await openPaletteAndType(page, 'Graph');
    await navRows(page).filter({ hasText: /^Graph$/ }).click();
    await expect(page).toHaveURL(/\/d\/graph(\?|$)/);
  });

  test('a canvas chunk that fails to load shows the error with Retry', async ({ request, testUser, testProject, page }) => {
    await createBlockedPair(request, testUser.token, testProject.key);

    const chunk = '**/assets/WorkItemGraphCanvas-*.js';
    await page.route(chunk, (route) => route.abort());
    await page.goto(graphPath(testProject.key));

    const alert = page.getByRole('alert').filter({ hasText: "Couldn't load the graph view" });
    await expect(alert).toBeVisible();
    const retry = alert.getByRole('button', { name: 'Retry' });
    await expect(retry).toBeVisible();
    // The page around the view stays: its heading and its filter bar.
    await expect(page.getByRole('heading', { name: 'Graph', exact: true })).toBeVisible();
    await expect(page.locator('button[aria-label="Clear all filters"]').first()).toBeVisible();

    await page.unroute(chunk);
    await retry.click();
    await waitReady(page);
  });
});
