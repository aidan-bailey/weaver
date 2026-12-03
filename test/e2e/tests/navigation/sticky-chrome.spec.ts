import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import type { Page } from '@playwright/test';

// The top bar and the desktop sidebar stay in view while a long page scrolls
// (ADEVT-101). The window is the page's scroller, so both are position: sticky.

const SIDEBAR = 'nav.hidden.sm\\:block';

async function waitForPageReady(page: Page) {
  await page.waitForLoadState('domcontentloaded');
  await expect(page.locator(SIDEBAR)).toBeVisible({ timeout: 15000 });
  const welcomeHeading = page.getByRole('heading', { name: 'Welcome' });
  if (await welcomeHeading.isVisible({ timeout: 1000 }).catch(() => false)) {
    await page.keyboard.press('Escape');
    await expect(welcomeHeading).not.toBeVisible({ timeout: 3000 });
  }
}

// Makes the page long the way long content does: a tall block at the end of
// the content column beside the sidebar, inside the same flex row.
async function makePageLong(page: Page) {
  await page.locator(SIDEBAR).locator('xpath=following-sibling::div[1]').evaluate((column) => {
    const filler = document.createElement('div');
    filler.style.height = '4000px';
    column.appendChild(filler);
  });
}

async function scrollDown(page: Page) {
  await page.evaluate(() => window.scrollTo(0, 2500));
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(2000);
}

async function expectChromeInView(page: Page) {
  const topBar = page.locator('nav').first();
  const sidebar = page.locator(SIDEBAR);

  await expect(topBar).toBeInViewport();
  const barBox = await topBar.boundingBox();
  expect(barBox?.y).toBe(0);

  await expect(sidebar).toBeInViewport();
  const sidebarBox = await sidebar.boundingBox();
  // Below the top bar, not under it.
  expect(sidebarBox!.y).toBeGreaterThanOrEqual(barBox!.y + barBox!.height);
}

test.describe('Sticky top bar and sidebar', () => {
  test.use({ viewport: { width: 1280, height: 720 } });

  test('stay in view when a project page scrolls', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    await waitForPageReady(page);
    await makePageLong(page);

    await scrollDown(page);
    await expectChromeInView(page);

    // The sidebar still works from the scrolled position.
    await page.locator(SIDEBAR).getByRole('link', { name: 'Overview', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/projects/${testProject.key}/?$`));
  });

  test('stay in view when the preferences page scrolls', async ({ page }) => {
    await page.goto('/preferences');
    await waitForPageReady(page);
    await makePageLong(page);

    await scrollDown(page);
    await expectChromeInView(page);
  });
});

// A page's title row stays where it is, below the top bar, while its content
// scrolls under it (ADEVT-107). Detail pages whose header is the item itself
// (a work item, a milestone dashboard, a repository viewer) are left out.

const escapeRegExp = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');

async function expectTitleStaysPut(page: Page, path: string, title: string) {
  await page.goto(path);
  await waitForPageReady(page);
  // Anchored at the start: some titles carry a count or scope label after them.
  const heading = page.getByRole('heading', { name: new RegExp(`^${escapeRegExp(title)}`) }).first();
  await expect(heading).toBeVisible();
  const before = await heading.boundingBox();

  // Long content lives in the page's root, beside the title row: a sticky
  // element holds only within its parent.
  await heading.evaluate((el) => {
    const row = el.closest('.sticky-page-header') ?? el;
    const filler = document.createElement('div');
    filler.style.height = '4000px';
    row.parentElement!.appendChild(filler);
  });
  await scrollDown(page);

  await expect(heading).toBeInViewport();
  const box = await heading.boundingBox();
  // Where it sat before the scroll: below the top bar, with no jump.
  expect(box!.y).toBeCloseTo(before!.y, 0);

  // Nothing scrolled over it: the title is the topmost element at its left end.
  const onTop = await heading.evaluate((el) => {
    const r = el.getBoundingClientRect();
    const hit = document.elementFromPoint(r.left + 8, r.top + r.height / 2);
    return hit !== null && el.contains(hit);
  });
  expect(onTop).toBe(true);
}

test.describe('Sticky page title', () => {
  test.use({ viewport: { width: 1280, height: 720 } });

  const pages = [
    // Namespace-level pages
    { path: '/d/items', title: 'Items' },
    { path: '/d/milestones', title: 'Milestones' },
    { path: '/d/repositories', title: 'Repositories' },
    { path: '/d/agents', title: 'Agent sessions' },
    { path: '/d/projects', title: 'Projects' },
    // The user's own pages
    { path: '/user/inbox', title: 'Inbox' },
    { path: '/user/watchlist', title: 'Watchlist' },
    { path: '/preferences/profile', title: 'Profile' },
    { path: '/preferences/general', title: 'General' },
    { path: '/preferences/appearance', title: 'Appearance' },
    { path: '/preferences/notifications', title: 'Notifications' },
    { path: '/preferences/authentication', title: 'Authentication' },
  ];
  for (const { path, title } of pages) {
    test(`${path}: the title stays in view when the page scrolls`, async ({ page }) => {
      await expectTitleStaysPut(page, path, title);
    });
  }

  const projectPages = [
    { path: 'items', title: 'Work Items' },
    { path: 'queues', title: 'Queues' },
    { path: 'milestones', title: 'Milestones' },
    { path: 'repositories', title: 'Repositories' },
    { path: 'agents', title: 'Agents' },
    { path: 'workflows', title: 'Workflows' },
    { path: 'settings', title: 'Settings' },
  ];
  for (const { path, title } of projectPages) {
    test(`project ${path}: the title stays in view when the page scrolls`, async ({ page, testProject }) => {
      await expectTitleStaysPut(page, `/d/projects/${testProject.key}/${path}`, title);
    });
  }

  test('queue and team pages: the title stays in view when the page scrolls', async ({ page, request, testUser, testProject }) => {
    const queue = await api.createQueue(request, testUser.token, testProject.key, { name: 'Sticky Queue', queue_type: 'general' });
    const team = await api.createTeam(request, testUser.token, testProject.key, { name: 'Sticky Team' });
    const base = `/d/projects/${testProject.key}`;
    await expectTitleStaysPut(page, `${base}/queues/${queue.id}`, queue.name);
    await expectTitleStaysPut(page, `${base}/queues/${queue.id}/items`, queue.name);
    await expectTitleStaysPut(page, `${base}/teams/${team.id}`, team.name);
  });
});

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// Read-only visits to the admin pages, as the setup admin.
const adminTest = test.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: getAdminToken() }] }],
    };
    await use(state as never);
  },
});

adminTest.describe('Sticky page title on admin pages', () => {
  adminTest.use({ viewport: { width: 1280, height: 720 } });

  const pages = [
    { path: 'general', title: 'General' },
    { path: 'directory', title: 'Directory' },
    { path: 'workflows', title: 'Workflows' },
    { path: 'integrations', title: 'Integrations' },
    { path: 'repositories', title: 'Repositories' },
    { path: 'authentication', title: 'Authentication' },
    { path: 'features', title: 'Features' },
    { path: 'api-keys', title: 'System API Keys' },
  ];
  for (const { path, title } of pages) {
    adminTest(`/admin/${path}: the title stays in view when the page scrolls`, async ({ page }) => {
      await expectTitleStaysPut(page, `/admin/${path}`, title);
    });
  }
});
