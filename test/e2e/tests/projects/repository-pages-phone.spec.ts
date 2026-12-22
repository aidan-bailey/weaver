import { randomUUID } from 'crypto';
import type { Locator, Page } from '@playwright/test';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

// The repository, memory and CI pages on a phone and a tablet: pages that slid sideways behind tooltips nobody saw,
// columns with no width left, and an open tab that was off the screen (ADEVT-1808).

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

const box = async (target: Locator) => (await target.boundingBox())!;

/** How far the window can pan sideways. */
const sidewaysRange = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

/** Whether an element that cuts its text with an ellipsis shows all of it. */
const showsWhole = (target: Locator) => target.evaluate((el) => el.scrollWidth <= el.clientWidth + 1);

// Each test gets a repository assigned to its project and mirrored from the GitHub stub's git fixture (README.md,
// src/hello.go, docs/guide.md), with one memory file. It is deleted afterwards.
const test = base.extend<{ repo: { id: string; name: string } }>({
  repo: async ({ request, testUser, testProject }, use) => {
    const name = `phone-repo-${randomUUID().slice(0, 8)}`;
    const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', { url: `weaver-e2e/${name}`, name });
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      await expect.poll(() => api.mirrorStatus(request, getAdminToken(), repo.id), { timeout: 30_000 }).toBe('ok');
      const memory = await request.put(`${BASE_URL}/api/v1/repositories/${repo.id}/memories/file?path=notes.md`, {
        headers: { Authorization: `Bearer ${testUser.token}` },
        data: { content: '---\nname: Notes\ndescription: What to remember\n---\nRun the tests first.\n' },
      });
      expect(memory.ok(), `PUT notes.md: ${memory.status()}`).toBe(true);
      await use({ id: repo.id, name });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  },
});

// The wait for the mirror, or for the CI copy, comes out of the test's own time.
test.describe.configure({ timeout: 90_000 });

test.describe('On a phone', () => {
  // hasTouch gives headless Chromium a phone's media features: no hover, a coarse pointer.
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });

  test('no repository page slides sideways', async ({ page, testProject, repo }) => {
    const root = `/d/projects/${testProject.key}/repositories/${repo.id}`;
    const pages: [string, Locator][] = [
      [root, page.getByRole('heading', { name: repo.name, exact: true })],
      [`${root}/pull-requests`, page.getByRole('button', { name: 'Merged', exact: true })],
      [`${root}/memories`, page.getByRole('button', { name: 'Show files', exact: true })],
      [`${root}/memories/notes.md`, page.getByText('Run the tests first.')],
      [`${root}/memories/notes.md?tab=history`, page.getByRole('list', { name: 'File versions' })],
    ];
    for (const [path, landmark] of pages) {
      await page.goto(path);
      await expect(landmark, path).toBeVisible({ timeout: 15000 });
      expect(await sidewaysRange(page), `${path} pans sideways`).toBeLessThanOrEqual(0);
    }
  });

  test('a repository row shows its whole name and most of its clone address, and settings show the open tab', async ({ page, testProject, repo }) => {
    for (const path of ['repositories', 'settings?tab=repositories']) {
      await page.goto(`/d/projects/${testProject.key}/${path}`);
      const row = page.getByRole('listitem').filter({ hasText: repo.name });
      const field = row.getByLabel('Clone URL', { exact: true });
      await expect(field).toBeVisible({ timeout: 15000 });
      expect(await showsWhole(row.getByRole('link', { name: repo.name, exact: true })), `the name is cut on ${path}`).toBe(true);
      expect((await box(field)).width, `the clone field on ${path}`).toBeGreaterThan(0.6 * (await box(row)).width);
    }
    const tab = page.getByRole('button', { name: 'Repositories', exact: true });
    await expect(tab).toHaveAttribute('aria-current', 'page');
    // Not 1: the strip trims a pixel off the tab's underline.
    await expect(tab).toBeInViewport({ ratio: 0.95 });
  });
});

test('between a phone and a desktop, the file and the memory editor keep the page to themselves', async ({ page, testProject, repo }) => {
  const root = `/d/projects/${testProject.key}/repositories/${repo.id}`;
  // The app's own sidebar shows from 640 up, so at 768 a list of files beside the file left it a strip.
  await page.setViewportSize({ width: 768, height: 1024 });
  await page.goto(`${root}/blob/docs/guide.md`);
  const heading = page.getByRole('heading', { level: 1, name: 'Guide' });
  await expect(heading).toBeVisible({ timeout: 15000 });
  const tree = page.getByRole('navigation', { name: 'Files' });
  await expect(tree).not.toBeVisible();
  await page.getByRole('button', { name: 'Show files', exact: true }).click();
  await expect(tree).toBeVisible();
  // Opened, the list sits above the file, not beside it.
  expect((await box(tree)).y + (await box(tree)).height).toBeLessThanOrEqual((await box(heading)).y);

  // 1024 shows the list of memory files beside the editor; the file's facts go below it.
  for (const width of [768, 1024]) {
    await page.setViewportSize({ width, height: 1024 });
    await page.goto(`${root}/memories/notes.md?edit=1`);
    const editor = page.getByLabel('File content', { exact: true });
    await expect(editor).toBeVisible({ timeout: 15000 });
    expect((await box(editor)).width, `the editor at ${width}`).toBeGreaterThan(300);
  }

  await page.setViewportSize({ width: 1024, height: 1024 });
  await page.goto(`${root}/blob/docs/guide.md`);
  await expect(heading).toBeVisible({ timeout: 15000 });
  await expect(tree).toBeVisible();
});

test('a CI run says which repository and branch it is for at every width', async ({ page, request, testUser, testProject }) => {
  await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async (repo) => {
    const row = page.getByRole('row').filter({ has: page.getByRole('link', { name: 'CI #813', exact: true }) });
    for (const width of [390, 768, 1280]) {
      await page.setViewportSize({ width, height: 844 });
      await page.goto(`/d/projects/${testProject.key}/ci`);
      await expect(row.getByRole('link', { name: 'CI #813', exact: true }), `no run at ${width}`).toBeVisible({ timeout: 15000 });
      // One copy shows: in the run's own cell below 1280, in columns from there up.
      await expect(row.getByText(repo.name, { exact: true }).filter({ visible: true }), `the repository at ${width}`).toHaveCount(1);
      await expect(row.getByText('feature/x', { exact: true }).filter({ visible: true }), `the branch at ${width}`).toHaveCount(1);
      expect((await box(row.getByRole('cell').nth(1))).width, `the run's cell at ${width}`).toBeGreaterThan(150);
    }
    // A branch name is typed as it is, not capitalised by the phone.
    await expect(page.getByRole('textbox', { name: 'Branch', exact: true })).toHaveAttribute('autocapitalize', 'none');
  });
});
