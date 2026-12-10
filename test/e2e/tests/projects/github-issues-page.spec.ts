import { test, expect, getAdminToken } from '../../lib/fixtures';
import type { APIRequestContext } from '@playwright/test';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

async function waitForPageReady(page: import('@playwright/test').Page) {
  await page.waitForLoadState('domcontentloaded');
  await expect(page.locator('nav.hidden.sm\\:block')).toBeVisible({ timeout: 15000 });
  const welcomeHeading = page.getByRole('heading', { name: 'Welcome' });
  if (await welcomeHeading.isVisible({ timeout: 1000 }).catch(() => false)) {
    await page.keyboard.press('Escape');
    await expect(welcomeHeading).not.toBeVisible({ timeout: 3000 });
  }
}

// The state buttons sit in a labelled group: other buttons on the page start with "Open" ("Open the assistant").
const states = (page: import('@playwright/test').Page) => page.getByRole('group', { name: 'State', exact: true });

// Creates weaver-e2e/issues-<id> (the GitHub stub serves #1 open with label bug, assignee octo and
// comments First and Second; #2 closed with comment Late; #3 a pull request), assigns it to the
// project, and waits until the copy has caught up and #2's thread has been reconciled.
async function withSyncedIssues(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  run: (repo: { id: string; name: string }) => Promise<void>,
): Promise<void> {
  const name = `issues-${randomUUID().slice(0, 8)}`;
  const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', {
    url: `weaver-e2e/${name}`,
    name,
  });
  try {
    await api.assignProjectRepository(request, token, projectKey, repo.id);
    const path = `${BASE_URL}/api/v1/default/projects/${projectKey}/issues`;
    const get = (route: string) => request.get(`${path}${route}`, { headers: { Authorization: `Bearer ${token}` } });
    await expect
      .poll(
        async () => {
          const body = await (await get('/summary')).json();
          const r = body.data.repositories.find((x: { id: string }) => x.id === repo.id);
          return r && r.sync.caught_up ? r.sync.status : 'waiting';
        },
        { timeout: 30000 },
      )
      .toBe('ok');
    await expect
      .poll(
        async () => {
          const two = await (await get(`/${repo.id}/2`)).json();
          return (two.data?.comments ?? []).map((c: { body: string }) => c.body);
        },
        { timeout: 30000 },
      )
      .toEqual(['Late']);
    await run({ id: repo.id, name });
  } finally {
    await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
  }
}

test.describe('GitHub issues page', () => {
  test('lists open issues; Closed and All show the rest, never the pull request', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
      // The API's list response, not the page's own document, whose address ends the same way.
      const listed = page.waitForResponse((r) => /\/api\/v1\/[^/]+\/projects\/[^/]+\/issues(\?|$)/.test(r.url()));
      await page.goto(`/d/projects/${testProject.key}/issues`);
      await waitForPageReady(page);
      await listed;
      await expect(page.getByRole('heading', { name: 'Issues', exact: true })).toBeVisible();
      const row = page.getByRole('row').filter({ hasText: 'Login returns 500 on expired token' });
      await expect(row).toContainText(`${repo.name}#1`);
      await expect(row).toContainText('bug');
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toHaveCount(0);

      await states(page).getByRole('button', { name: /^Closed/ }).click();
      await expect(page).toHaveURL(/state=closed/);
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toBeVisible();
      await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toHaveCount(0);

      await states(page).getByRole('button', { name: 'All', exact: true }).click();
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toBeVisible();
      await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toBeVisible();
      await expect(page.getByText('Fix login')).toHaveCount(0);
      await expect(states(page).getByRole('button', { name: /^Open/ })).toContainText('1');
      await expect(states(page).getByRole('button', { name: /^Closed/ })).toContainText('1');
    });
  });

  test('search and the label and assignee filters narrow the list and survive a reload', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async () => {
      await page.goto(`/d/projects/${testProject.key}/issues?state=all`);
      await waitForPageReady(page);
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toBeVisible();

      await page.getByRole('textbox', { name: 'Search issues', exact: true }).fill('expired');
      await expect(page).toHaveURL(/q=expired/);
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toHaveCount(0);
      await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toBeVisible();

      await page.getByRole('textbox', { name: 'Search issues', exact: true }).fill('');
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toBeVisible();
      await page.getByRole('combobox', { name: 'Label', exact: true }).selectOption('bug');
      await expect(page).toHaveURL(/label=bug/);
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toHaveCount(0);

      await page.reload();
      await waitForPageReady(page);
      await expect(page.getByRole('combobox', { name: 'Label', exact: true })).toHaveValue('bug');
      await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toBeVisible();

      await page.getByRole('combobox', { name: 'Label', exact: true }).selectOption('');
      await page.getByRole('combobox', { name: 'Assignee', exact: true }).selectOption('octo');
      await expect(page).toHaveURL(/assignee=octo/);
      await expect(page.getByRole('link', { name: 'Dark mode toggle', exact: true })).toHaveCount(0);
      await expect(page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true })).toBeVisible();
    });
  });

  test('the sync line shows the last sync, and Sync now asks the API', async ({ page, request, testUser, testProject }) => {
    await withSyncedIssues(request, testUser.token, testProject.key, async () => {
      await page.goto(`/d/projects/${testProject.key}/issues`);
      await waitForPageReady(page);
      await expect(page.getByText(/^Synced /)).toBeVisible();
      const asked = page.waitForResponse((r) => r.url().endsWith(`/projects/${testProject.key}/issues/sync`) && r.request().method() === 'POST');
      await page.getByRole('button', { name: 'Sync now', exact: true }).click();
      expect((await asked).status()).toBe(202);
    });
  });

  test('a project with no GitHub repository gets the empty state and a way to add one', async ({ page, testProject }) => {
    const summary = page.waitForResponse((r) => r.url().includes(`/projects/${testProject.key}/issues/summary`));
    await page.goto(`/d/projects/${testProject.key}/issues`);
    await waitForPageReady(page);
    await summary;
    await expect(page.getByText('This project has no GitHub repository, so there are no issues to show.')).toBeVisible();
    await expect(page.getByRole('link', { name: 'Manage repositories', exact: true })).toHaveAttribute(
      'href',
      `/d/projects/${testProject.key}/settings?tab=repositories`,
    );
    await expect(page.getByRole('button', { name: 'Sync now', exact: true })).toHaveCount(0);
  });

  test('at 1280px the title is not cut', async ({ page, request, testUser, testProject }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await withSyncedIssues(request, testUser.token, testProject.key, async () => {
      await page.goto(`/d/projects/${testProject.key}/issues`);
      await waitForPageReady(page);
      const title = page.getByRole('link', { name: 'Login returns 500 on expired token', exact: true });
      await expect(title).toBeInViewport({ ratio: 1 });
      // Not cut either way: the link ends inside its cell, and has no hidden overflow of its own.
      const cell = page.getByRole('cell').filter({ has: title });
      const t = (await title.boundingBox())!;
      const c = (await cell.boundingBox())!;
      expect(t.x + t.width).toBeLessThanOrEqual(c.x + c.width);
      expect(await title.evaluate((el) => el.scrollWidth <= el.clientWidth + 1)).toBe(true);
    });
  });

  test('the sidebar opens Issues', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    await waitForPageReady(page);
    await page.locator('nav.hidden.sm\\:block').getByRole('link', { name: 'Issues', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/issues$`));
    await expect(page.getByRole('heading', { name: 'Issues', exact: true })).toBeVisible();
  });

  test("a customer and a stranger cannot read the project's issues", async ({ request, testUser, testProject }) => {
    const suffix = randomUUID().slice(0, 8);
    const customer = await api.createUser(request, getAdminToken(), `e2e-cust-${suffix}@test.local`, `E2E Customer ${suffix}`);
    const stranger = await api.createUser(request, getAdminToken(), `e2e-stranger-${suffix}@test.local`, `E2E Stranger ${suffix}`);
    try {
      await api.addMember(request, testUser.token, testProject.key, customer.user.id, 'customer');
      await withSyncedIssues(request, testUser.token, testProject.key, async (repo) => {
        const path = `${BASE_URL}/api/v1/default/projects/${testProject.key}/issues`;
        for (const [label, email, password] of [
          ['customer', customer.user.email, customer.temporary_password],
          ['stranger', stranger.user.email, stranger.temporary_password],
        ]) {
          // Same sign-in as the testUser fixture: change the temporary password first.
          const temp = await api.login(request, email, password);
          await api.changePassword(request, temp.token, password, 'E2eTestPass123!');
          const { token } = await api.login(request, email, 'E2eTestPass123!');
          for (const route of ['', '/summary', '/filters', `/${repo.id}/1`]) {
            const res = await request.get(`${path}${route}`, { headers: { Authorization: `Bearer ${token}` } });
            expect(res.status(), `${label} GET issues${route}`).toBe(404);
          }
        }
      });
    } finally {
      await api.deactivateUser(request, getAdminToken(), customer.user.id).catch(() => {});
      await api.deactivateUser(request, getAdminToken(), stranger.user.id).catch(() => {});
    }
  });
});
