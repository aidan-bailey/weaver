import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { setUpAgentItem, startAgentAndWait } from '../../lib/loom';
import { withSyncedIssues } from '../../lib/githubIssues';
import type { APIRequestContext, Locator, Page } from '@playwright/test';

// The window scrolls only when the content needs it, and a wheel over a pinned
// region (a sidebar, a panel, a dock, a menu) never moves the page behind it.

const sidebarOf = (page: Page) => page.getByTestId('app-sidebar');

/** How far the window can scroll down. */
const scrollRange = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollHeight - document.documentElement.clientHeight);
const scrollY = (page: Page) => page.evaluate(() => window.scrollY);
/** How far the window can pan sideways. */
const sidewaysRange = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

async function dismissWelcome(page: Page) {
  const welcomeHeading = page.getByRole('heading', { name: 'Welcome' });
  if (await welcomeHeading.isVisible({ timeout: 1000 }).catch(() => false)) {
    await page.keyboard.press('Escape');
    await expect(welcomeHeading).not.toBeVisible({ timeout: 3000 });
  }
}

/** A wheel turn over the target, then a bounded wait for whatever it scrolls to settle. */
async function wheelOver(page: Page, target: Locator, deltaY: number) {
  const box = (await target.boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + Math.min(box.height / 2, 150));
  await page.mouse.wheel(0, deltaY);
  await page.waitForTimeout(300);
}

/** An item whose description is long enough to scroll the page at any size here. */
async function openLongWorkItem(page: Page, request: APIRequestContext, token: string, projectKey: string, titleText: string) {
  const description = Array.from({ length: 150 }, (_, i) => `Paragraph ${i + 1}`).join('\n\n');
  const item = await api.createWorkItem(request, token, projectKey, { title: titleText, type: 'task', description });
  await page.goto(`/d/projects/${projectKey}/items/${item.item_number}`);
  await dismissWelcome(page);
  await expect(page.getByRole('heading', { level: 1, name: titleText })).toBeVisible({ timeout: 15000 });
  return item;
}

test.describe('A short window', () => {
  test.use({ viewport: { width: 1280, height: 600 } });

  test('a short page does not scroll, and every sidebar row is in reach', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    await dismissWelcome(page);
    const sidebar = sidebarOf(page);
    await expect(sidebar.getByRole('link', { name: 'Overview', exact: true })).toBeVisible({ timeout: 15000 });
    await expect(page.getByText('No work items found').filter({ visible: true })).toBeVisible({ timeout: 15000 });

    // The sidebar is taller than the room below the top bar, and it must not make the page scroll.
    expect(await scrollRange(page)).toBe(0);

    // Its last rows come into view without the page moving.
    const settings = sidebar.getByRole('link', { name: 'Settings', exact: true });
    await settings.scrollIntoViewIfNeeded();
    // Just under whole: a scrolled list can sit a fraction of a pixel off the row's edge.
    await expect(settings).toBeInViewport({ ratio: 0.99 });
    await expect(sidebar.getByRole('button', { name: 'Collapse sidebar', exact: true })).toBeInViewport({ ratio: 1 });
    expect(await scrollY(page)).toBe(0);

    // The scope dropdowns open over the page, not clipped by the sidebar.
    await sidebar.getByTestId('project-switcher-badge').click();
    await expect(sidebar.getByTestId('scope-project-list')).toBeInViewport({ ratio: 1 });
  });

  test('a collapsed sidebar shows a row\'s tooltip beside it', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    await dismissWelcome(page);
    const sidebar = sidebarOf(page);
    await expect(sidebar.getByRole('link', { name: 'Overview', exact: true })).toBeVisible({ timeout: 15000 });
    await sidebar.getByRole('button', { name: 'Collapse sidebar', exact: true }).click();
    await expect(sidebar.getByRole('button', { name: 'Expand sidebar', exact: true })).toBeVisible();

    const link = sidebar.getByRole('link', { name: 'Overview', exact: true });
    await link.scrollIntoViewIfNeeded();
    await link.hover();
    // Hit-test the tooltip as if it took the pointer: nothing may clip or cover it.
    const placement = await link.locator('span').last().evaluate((el) => {
      el.style.pointerEvents = 'auto';
      const r = el.getBoundingClientRect();
      const row = el.parentElement!.getBoundingClientRect();
      const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
      return { onTop: hit !== null && el.contains(hit), right: r.left >= row.right, level: r.top < row.bottom && r.bottom > row.top };
    });
    expect(placement).toEqual({ onTop: true, right: true, level: true });
  });
});

test.describe('Pages built to fill the window', () => {
  test('the agent workspace does not scroll the page', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await page.goto('/user/agents');
    await dismissWelcome(page);
    await expect(page.getByRole('navigation', { name: 'Your agents', exact: true })).toBeVisible({ timeout: 15000 });
    expect(await scrollRange(page)).toBe(0);
  });

  test('a one-line work item does not scroll the page', async ({ page, request, testUser, testProject }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    const item = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'One-line item', type: 'task' });
    await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
    await dismissWelcome(page);
    await expect(page.getByRole('complementary', { name: 'Properties' })).toBeVisible({ timeout: 15000 });
    await expect(page.getByRole('heading', { level: 1, name: 'One-line item' })).toBeVisible();
    expect(await scrollRange(page)).toBe(0);
  });
});

test.describe('A wheel over a pinned region', () => {
  test('at the end of the attributes panel, the page stays where it is', async ({ page, request, testUser, testProject }) => {
    await page.setViewportSize({ width: 1280, height: 600 });
    await openLongWorkItem(page, request, testUser.token, testProject.key, 'Panel wheel item');
    const panel = page.getByRole('complementary', { name: 'Properties' });
    await expect(panel).toBeVisible();

    await wheelOver(page, panel, 5000);
    expect(await panel.evaluate((el) => Math.ceil(el.scrollTop + el.clientHeight) >= el.scrollHeight)).toBe(true);
    await wheelOver(page, panel, 600);
    await wheelOver(page, panel, 600);
    expect(await scrollY(page)).toBe(0);
  });

  test('on a phone an open dock covers the page, and the page behind it does not scroll', async ({ page, request, testUser, testProject }) => {
    await page.setViewportSize({ width: 375, height: 667 });
    await api.setPreference(request, testUser.token, 'agent_dock_open', true);
    await openLongWorkItem(page, request, testUser.token, testProject.key, 'Dock wheel item');
    const dock = page.getByRole('complementary', { name: 'Agents', exact: true });
    await expect(dock).toBeVisible({ timeout: 15000 });

    await wheelOver(page, dock, 600);
    await wheelOver(page, dock, 600);
    expect(await scrollY(page)).toBe(0);

    // Closed, the page scrolls again.
    await dock.getByRole('button', { name: 'Hide the Agents panel', exact: true }).click();
    await expect(dock).toHaveCount(0);
    await wheelOver(page, page.getByRole('heading', { level: 1, name: 'Dock wheel item' }), 600);
    await expect.poll(() => scrollY(page)).toBeGreaterThan(0);
  });
});

test.describe('On a phone', () => {
  test('the menu fits a short screen, scrolls inside itself, and holds the page behind it', async ({ page, request, testUser, testProject }) => {
    await page.setViewportSize({ width: 375, height: 667 });
    await openLongWorkItem(page, request, testUser.token, testProject.key, 'Menu wheel item');
    await page.getByRole('button', { name: 'Menu', exact: true }).click();
    const menu = page.getByRole('navigation').filter({ has: page.getByRole('link', { name: 'Inbox', exact: true }) });
    await expect(menu).toBeVisible();

    const box = (await menu.boundingBox())!;
    expect(box.y + box.height).toBeLessThanOrEqual(667);

    const settings = menu.getByRole('link', { name: 'Settings', exact: true });
    await settings.scrollIntoViewIfNeeded();
    // Just under whole: a scrolled list can sit a fraction of a pixel off the row's edge.
    await expect(settings).toBeInViewport({ ratio: 0.99 });

    await wheelOver(page, menu, 600);
    await wheelOver(page, menu, 600);
    expect(await scrollY(page)).toBe(0);
  });

  test('the items pages do not pan sideways', async ({ page, request, testUser, testProject }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    const queue = await api.createQueue(request, testUser.token, testProject.key, { name: 'Phone Queue', queue_type: 'general' });
    const paths = ['/d/items', `/d/projects/${testProject.key}/items`, `/d/projects/${testProject.key}/queues/${queue.id}/items`];
    for (const path of paths) {
      await page.goto(path);
      await dismissWelcome(page);
      const board = page.getByRole('button', { name: 'Board', exact: true });
      await expect(board).toBeVisible({ timeout: 15000 });
      expect(await sidewaysRange(page), path).toBeLessThanOrEqual(0);
      await expect(board, path).toBeInViewport({ ratio: 1 });
    }
  });

  test('the Agents pages do not pan sideways, and on a laptop their table shows every column', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(60_000);
    const { repo, item } = await setUpAgentItem(request, testUser, testProject);
    try {
      // A title longer than its column at any width here: the title must give way, not the columns after it.
      const title = 'Move the session store out of the web process so that deploys stop signing people out';
      await api.updateWorkItem(request, testUser.token, testProject.key, item.item_number, { title });
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      for (const width of [390, 1280]) {
        await page.setViewportSize({ width, height: 844 });
        for (const path of [`/d/projects/${testProject.key}/agents`, '/d/agents']) {
          await page.goto(path);
          await dismissWelcome(page);
          const row = page.getByTestId('agent-row');
          await expect(row).toHaveCount(1, { timeout: 15000 });
          await expect(row.getByTestId('agent-status-badge')).toBeInViewport({ ratio: 1 });
          if (width === 1280) await expect(row.getByRole('button', { name: 'Close session', exact: true })).toBeInViewport({ ratio: 1 });
          expect(await sidewaysRange(page), `${path} at ${width}`).toBeLessThanOrEqual(0);
        }
      }
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('the keyboard shortcuts dialog does not pan sideways', async ({ page, testProject }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`/d/projects/${testProject.key}/items`);
    await dismissWelcome(page);
    await expect(page.getByRole('button', { name: 'Board', exact: true })).toBeVisible({ timeout: 15000 });
    await page.keyboard.press('?');
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Keyboard Shortcuts', exact: true })).toBeVisible();
    expect(await dialog.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
  });

  test('a waiting agent\'s question leaves the reply box and the chat on a short screen', async ({ page, request, testUser, testProject }) => {
    await page.setViewportSize({ width: 375, height: 667 });
    const { repo, item } = await setUpAgentItem(request, testUser, testProject);
    try {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      await api.setPreference(request, testUser.token, 'agent_dock_open', true);
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}`);
      await dismissWelcome(page);

      const dock = page.getByRole('complementary', { name: 'Agents', exact: true });
      await expect(dock).toBeVisible({ timeout: 15000 });
      await expect(dock.getByRole('region', { name: 'Needs you', exact: true })).toBeVisible({ timeout: 15000 });

      await expect(dock.getByRole('textbox', { name: 'Reply', exact: true })).toBeInViewport({ ratio: 1 });
      await expect(dock.getByRole('button', { name: 'Send', exact: true })).toBeInViewport({ ratio: 1 });
      // The conversation keeps room of its own above the question.
      await expect(dock.getByText('I read the item and have a question before I start.')).toBeInViewport();
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});

/** The board fills the window, and the named column's cards scroll inside it, under its name. */
async function expectCardsToScrollUnderHeading(page: Page, name: string, count: number) {
  const column = page.getByRole('region', { name, exact: true });
  const heading = column.getByRole('heading', { name, exact: true });
  await expect(column.getByRole('listitem')).toHaveCount(count, { timeout: 15000 });

  // On a small laptop the board's least height reaches into the page's bottom padding, which leaves nothing to scroll to
  // either.
  for (const [width, height] of [[1366, 665], [1280, 720]]) {
    await page.setViewportSize({ width, height });
    expect(await scrollRange(page), `${width}x${height}`).toBe(0);
  }
  const before = (await heading.boundingBox())!;

  await column.getByRole('listitem').last().scrollIntoViewIfNeeded();
  await expect(column.getByRole('listitem').last()).toBeInViewport({ ratio: 1 });
  expect(await scrollY(page)).toBe(0);
  await expect(heading).toBeInViewport({ ratio: 1 });
  expect((await heading.boundingBox())!.y).toBeCloseTo(before.y, 0);
  // Nothing scrolled over it.
  const onTop = await heading.evaluate((el) => {
    const r = el.getBoundingClientRect();
    const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
    return hit !== null && el.contains(hit);
  });
  expect(onTop).toBe(true);
}

test.describe('A long board', () => {
  test.use({ viewport: { width: 1280, height: 720 } });

  test('scrolls its cards under the column names, and the page stays put', async ({ page, request, testUser, testProject }) => {
    const titles = Array.from({ length: 30 }, (_, i) => `Board card ${String(i + 1).padStart(2, '0')}`);
    for (let i = 0; i < titles.length; i += 10) {
      await Promise.all(
        titles.slice(i, i + 10).map((title) => api.createWorkItem(request, testUser.token, testProject.key, { title, type: 'task' })),
      );
    }

    await page.goto(`/d/projects/${testProject.key}/items?view=board`);
    await dismissWelcome(page);
    // New items start in the workflow's first status.
    await expectCardsToScrollUnderHeading(page, 'Backlog', 30);
  });

  test('the issues board scrolls its cards under the column names, and the page stays put', async ({ page, request, testUser, testProject }) => {
    test.setTimeout(90000);
    await withSyncedIssues(
      request,
      testUser.token,
      testProject.key,
      async () => {
        await page.goto(`/d/projects/${testProject.key}/issues?view=board`);
        await dismissWelcome(page);
        // The first page of the 60 issues, none of them linked to an item.
        await expectCardsToScrollUnderHeading(page, 'No item', 50);
      },
      { many: true },
    );
  });
});
