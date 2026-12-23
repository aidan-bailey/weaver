import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import type { APIRequestContext, Locator, Page } from '@playwright/test';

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

  test('stay in view when the agent workspace scrolls', async ({ page }) => {
    await page.goto('/user/agents');
    await waitForPageReady(page);
    await makePageLong(page);
    await scrollDown(page);
    await expectChromeInView(page);
  });
});

// A page's title row stays where it is, below the top bar, while its content
// scrolls under it (ADEVT-107). Detail pages whose header is the item itself
// (a milestone dashboard, a repository viewer) are left out; the work item page
// pins its whole header and its attributes panel, tested further down.

// Nothing scrolled over it: the element is the topmost one at its left end, or
// at its centre for content with something positioned over its left edge (the
// work item description's inline-comment gutter).
async function isTopmost(locator: Locator, at: 'left' | 'center' = 'left'): Promise<boolean> {
  return locator.evaluate((el, probe) => {
    const r = el.getBoundingClientRect();
    const x = probe === 'left' ? r.left + 8 : r.left + r.width / 2;
    const hit = document.elementFromPoint(x, r.top + r.height / 2);
    return hit !== null && el.contains(hit);
  }, at);
}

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

  expect(await isTopmost(heading)).toBe(true);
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
    { path: 'issues', title: 'Issues' },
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

async function openLongWorkItem(page: Page, request: APIRequestContext, token: string, projectKey: string, titleText: string) {
  const description = Array.from({ length: 150 }, (_, i) => `Paragraph ${i + 1}`).join('\n\n');
  const item = await api.createWorkItem(request, token, projectKey, { title: titleText, type: 'task', description });
  await page.goto(`/d/projects/${projectKey}/items/${item.item_number}`);
  await waitForPageReady(page);
  const title = page.getByRole('heading', { level: 1, name: titleText });
  await expect(title).toBeVisible();
  return { title };
}

// From lg up the work item page pins its header (back link, breadcrumb, ID and
// badges, title) and its attributes panel; only the content scrolls (ADEVT-181).
test.describe('Sticky work item header and attributes panel', () => {
  // Short enough that the attributes panel is taller than the room below the top bar.
  test.use({ viewport: { width: 1280, height: 600 } });

  test('the header and the attributes panel stay in view while the content scrolls', async ({ page, request, testUser, testProject }) => {
    const { title } = await openLongWorkItem(page, request, testUser.token, testProject.key, 'Sticky header item');
    const before = await title.boundingBox();
    await scrollDown(page);

    await expect(title).toBeInViewport();
    expect((await title.boundingBox())!.y).toBeCloseTo(before!.y, 0);
    expect(await isTopmost(title)).toBe(true);

    const bar = (await page.locator('nav').first().boundingBox())!;
    const panel = page.getByRole('complementary', { name: 'Properties' });
    await expect(panel).toBeInViewport();
    const box = (await panel.boundingBox())!;
    expect(box.y).toBeGreaterThanOrEqual(bar.y + bar.height);
    // It fits the window; what doesn't fit scrolls inside it.
    expect(box.y + box.height).toBeLessThanOrEqual(600);
    expect(await panel.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
    // Flush with the page's right edge, which clips anything past it (the panel's scrollbar).
    expect(await panel.evaluate((el) => el.getBoundingClientRect().right - el.parentElement!.getBoundingClientRect().right)).toBeLessThanOrEqual(0);
    const del = panel.getByRole('button', { name: 'Delete Item', exact: true });
    await del.scrollIntoViewIfNeeded();
    await expect(del).toBeInViewport();
    expect((await title.boundingBox())!.y).toBeCloseTo(before!.y, 0);
  });

  test('with the dock open on its agent view, the header, the attributes panel and the dock stay in view', async ({ page, request, testUser, testProject }) => {
    await api.setPreference(request, testUser.token, 'dock_open', true);
    await api.setPreference(request, testUser.token, 'dock_view', 'agent');
    const { title } = await openLongWorkItem(page, request, testUser.token, testProject.key, 'Sticky dock item');
    // The dock mounts after the preferences, settings and user load; check nothing before it is there.
    const dock = page.getByRole('complementary', { name: 'Agents', exact: true });
    await expect(dock).toBeVisible();
    await scrollDown(page);

    await expect(title).toBeInViewport();
    expect(await isTopmost(title)).toBe(true);
    await expect(page.getByRole('complementary', { name: 'Properties' })).toBeInViewport();

    const bar = (await page.locator('nav').first().boundingBox())!;
    await expect(dock).toBeInViewport();
    const box = (await dock.boundingBox())!;
    expect(box.y).toBeGreaterThanOrEqual(bar.y + bar.height);
    expect(box.y + box.height).toBeLessThanOrEqual(600);
  });

  test('a jump to content lands below the pinned header, and only while it is pinned', async ({ page, request, testUser, testProject }) => {
    const longTitle = 'A work item title long enough to wrap onto a second line in the pinned header, so the header grows taller than one line of text and the scroll padding has to follow it';
    const { title } = await openLongWorkItem(page, request, testUser.token, testProject.key, longTitle);
    const target = page.getByText('Paragraph 60', { exact: true });
    await target.evaluate((el) => el.scrollIntoView({ block: 'start' }));

    const titleBox = (await title.boundingBox())!;
    const box = (await target.boundingBox())!;
    // Just below the header: not under it, and not left further down.
    expect(box.y).toBeGreaterThanOrEqual(titleBox.y + titleBox.height);
    expect(box.y).toBeLessThan(titleBox.y + titleBox.height + 60);
    // The pinned header spans the column, so a centre probe still sees it.
    expect(await isTopmost(target, 'center')).toBe(true);

    const stickyH = () => page.evaluate(() => document.documentElement.style.getPropertyValue('--page-sticky-h'));
    // Below lg the header isn't pinned, so nothing is added.
    await page.setViewportSize({ width: 800, height: 600 });
    await expect.poll(stickyH).toBe('');
    await page.setViewportSize({ width: 1280, height: 600 });
    await expect.poll(stickyH).not.toBe('');
    // Leaving the page clears it.
    await page.getByRole('button', { name: /Back to/ }).click();
    await expect(page).toHaveURL(new RegExp(`/projects/${testProject.key}/items`));
    await expect.poll(stickyH).toBe('');
  });

  test('focusing the pinned header or the panel leaves the page where it is', async ({ page, request, testUser, testProject }) => {
    // A wrapping title makes the header tall enough to reach the panel's first field.
    const longTitle = 'A work item title long enough to wrap onto a second line in the pinned header, so the header reaches down beside the first field of the attributes panel';
    const { title } = await openLongWorkItem(page, request, testUser.token, testProject.key, longTitle);
    await scrollDown(page);
    const scrollY = () => page.evaluate(() => window.scrollY);
    const before = await scrollY();

    const panel = page.getByRole('complementary', { name: 'Properties' });
    await panel.locator('input, select, textarea').first().focus();
    expect(await scrollY()).toBe(before);

    // Renaming: the title's input takes focus as it appears. The header changes
    // height as it does (the wrapped title becomes a one-line input), and
    // scroll anchoring then moves scrollY by that much, so check what the
    // reader sees: the first paragraph below the header stays where it was.
    const reading = await page.evaluate(() => {
      const header = document.querySelector('[class*="sticky-page-header"]')!.getBoundingClientRect();
      const p = [...document.querySelectorAll('p')].find((el) => /^Paragraph \d+$/.test(el.textContent ?? '') && el.getBoundingClientRect().top > header.bottom);
      return p?.textContent ?? '';
    });
    expect(reading).not.toBe('');
    const para = page.getByText(reading, { exact: true });
    const paraBefore = (await para.boundingBox())!.y;
    await title.click();
    await expect(page.locator('input:focus')).toHaveValue(longTitle);
    expect(Math.abs((await para.boundingBox())!.y - paraBefore)).toBeLessThanOrEqual(1);
  });

  test('the tooltips in the row under the pinned header show over it', async ({ page, request, testUser, testProject }) => {
    await openLongWorkItem(page, request, testUser.token, testProject.key, 'Sticky tooltip item');
    const descriptionRow = page.locator('.group\\/desc');
    const edit = descriptionRow.getByRole('button', { name: 'Edit', exact: true });
    const copy = descriptionRow.getByRole('button', { name: 'Copy to clipboard', exact: true });
    // The Edit button draws its label inside itself; the copy button's is the shared Tooltip, drawn at the end of the page.
    const labels = [
      { button: edit, label: edit.locator('span') },
      { button: copy, label: page.getByRole('tooltip').filter({ hasText: 'Copy to clipboard' }) },
    ];
    for (const { button, label } of labels) {
      await button.hover();
      await expect(label).toBeVisible();
      // Hit-test the tooltip as if it took the pointer: nothing may paint over it.
      const onTop = await label.evaluate((el) => {
        el.style.pointerEvents = 'auto';
        const r = el.getBoundingClientRect();
        const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
        return hit !== null && el.contains(hit);
      });
      expect(onTop).toBe(true);
    }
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
