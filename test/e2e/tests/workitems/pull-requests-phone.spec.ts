import type { APIRequestContext, Locator, Page } from '@playwright/test';
import { test, expect, getAdminToken, type TestProject, type TestUser } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { setUpPullRequestItem, startAgentAndWait } from '../../lib/loom';
import { openThroughApi, pullsUrl } from '../../lib/pullRequests';
import { withCleanup } from '../../lib/cleanup';

// Pull requests on a phone: a list row whose title had no width at all, and a page whose pinned header covered
// half the window with the title in a third of it (ADEVT-1808).

// hasTouch gives headless Chromium a phone's media features: no hover, a coarse pointer.
test.use({ viewport: { width: 390, height: 844 }, hasTouch: true });

const TITLE = 'Keep the query string when the session expires while a comment is being written';

const box = async (target: Locator) => (await target.boundingBox())!;

/** How far the window can pan sideways. */
const sidewaysRange = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

/** Runs body with a pull request opened from an agent's session, on a repository of its own that is deleted afterwards. */
async function withPull(
  request: APIRequestContext,
  testUser: TestUser,
  testProject: TestProject,
  body: (pull: { repoId: string; number: number; path: string; ref: string }) => Promise<void>,
) {
  const { repo, item, suffix } = await setUpPullRequestItem(request, testUser, testProject);
  await withCleanup(
    'pull requests on a phone',
    async () => {
      await startAgentAndWait(request, testUser, testProject.key, item.item_number);
      const pull = await openThroughApi(request, testUser, testProject, item, TITLE);
      await body({ ...pull, ref: `pulls-${suffix}!${pull.number}` });
    },
    () => api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id),
  );
}

test('a row of the list shows the title, the author and the age, and the state buttons scroll in German', async ({ page, request, testUser, testProject }) => {
  test.setTimeout(150_000);
  await withPull(request, testUser, testProject, async ({ ref }) => {
    const row = page.getByRole('row').filter({ hasText: ref });
    // 768 is a tablet, where the fixed columns beside the app's sidebar left the title nothing either.
    for (const width of [390, 768]) {
      await page.setViewportSize({ width, height: 844 });
      await page.goto(`/d/projects/${testProject.key}/pull-requests`);
      const title = row.getByRole('link', { name: TITLE, exact: true });
      await expect(title, `no title at ${width}`).toBeVisible({ timeout: 15000 });
      expect((await box(title)).width, `the title's width at ${width}`).toBeGreaterThan(150);
      // The columns hidden at this width keep a copy in the page.
      await expect(row.getByText(testUser.displayName, { exact: true }).filter({ visible: true })).toHaveCount(1);
      await expect(row.getByText(/ago$/).filter({ visible: true })).toHaveCount(1);
    }

    await api.setPreference(request, testUser.token, 'language', 'de');
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`/d/projects/${testProject.key}/pull-requests`);
    // A time in the page's language, not "1m ago".
    await expect(row.getByText(/^vor (< )?\d+ Min\.$/).filter({ visible: true })).toHaveCount(1, { timeout: 15000 });
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
    const all = page.getByRole('button', { name: 'Alle', exact: true });
    await all.click();
    await expect(all).toHaveAttribute('aria-pressed', 'true');
  });
});

test('the page gives the title its own line, scrolls its header away and shows the open tab', async ({ page, request, testUser, testProject }) => {
  test.setTimeout(150_000);
  await withPull(request, testUser, testProject, async ({ repoId, number, path }) => {
    const comment = await request.post(`${pullsUrl(testProject.key)}/${repoId}/${number}/comments`, {
      headers: { Authorization: `Bearer ${testUser.token}` },
      data: { body: Array.from({ length: 30 }, (_, i) => `Paragraph ${i + 1}`).join('\n\n') },
    });
    expect(comment.ok(), `POST comment: ${comment.status()}`).toBe(true);

    await page.goto(path);
    const title = page.getByRole('heading', { level: 1 });
    await expect(title).toContainText(TITLE, { timeout: 15000 });
    expect((await box(title)).width).toBeGreaterThanOrEqual((await box(title.locator('..'))).width - 1);

    // A comment's actions are big enough to tap.
    const card = page.getByTestId('pull-request-comment');
    await expect(card).toContainText('Paragraph 30');
    for (const name of ['Edit', 'Delete']) {
      expect((await box(card.getByRole('button', { name, exact: true }))).height, `${name}'s height`).toBeGreaterThanOrEqual(24);
    }
    // At the end of a long comment the header is gone, so the window is all conversation.
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    await expect(title).not.toBeInViewport();

    await page.goto(`${path}?tab=files`);
    const files = page.getByRole('button', { name: /^Files changed/ });
    await expect(files).toHaveAttribute('aria-current', 'page', { timeout: 15000 });
    // Not 1: the strip trims a pixel off the tab's underline.
    await expect(files).toBeInViewport({ ratio: 0.95 });
    expect(await sidewaysRange(page)).toBeLessThanOrEqual(0);
  });
});
