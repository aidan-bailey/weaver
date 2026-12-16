import { test, expect, getAdminToken } from '../../lib/fixtures';
import type { Page } from '@playwright/test';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// The GitHub stub's Actions fixtures for a ci-* repository (see github-ci.spec.ts): CI #812 (run 9000000001) failed
// on main in job test-api's step "Run tests", with a title of HTML; CI #813 runs on feature/x; Docs #311 succeeded
// on main; CI #814 is a fork's pull request on a branch named main, succeeded, and never the gate's. withSyncedCI waits for the copy, so each test spends up to 30 s there before the page loads.
const RUN_FAILED = 9000000001;
const TITLE = 'Merge <b>bold</b> <script>window.__ci_xss=1</script>';

test.describe.configure({ timeout: 90000 });

async function waitForPageReady(page: Page) {
  await page.waitForLoadState('domcontentloaded');
  await expect(page.locator('nav.hidden.sm\\:block')).toBeVisible({ timeout: 15000 });
  const welcomeHeading = page.getByRole('heading', { name: 'Welcome' });
  if (await welcomeHeading.isVisible({ timeout: 1000 }).catch(() => false)) {
    await page.keyboard.press('Escape');
    await expect(welcomeHeading).not.toBeVisible({ timeout: 3000 });
  }
}

const sidebar = (page: Page) => page.locator('nav.hidden.sm\\:block');
const gate = (page: Page) => page.getByRole('region', { name: 'Default branches', exact: true });
// The table's run rows: each has a link named like "CI #812"; the header row has none.
const runRows = (page: Page) => page.getByRole('row').filter({ has: page.getByRole('link', { name: /#\d+$/ }) });
const runRow = (page: Page, label: string) => page.getByRole('row').filter({ has: page.getByRole('link', { name: label, exact: true }) });
const isCIList = (r: import('@playwright/test').Response) => /\/api\/v1\/ci-runs(\?|$)/.test(r.url());

test.describe('GitHub CI page', () => {
  test('the sidebar opens CI below Pull requests', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    await waitForPageReady(page);
    const names = await sidebar(page).getByRole('link').evaluateAll((els) => els.map((el) => el.textContent?.trim() ?? ''));
    expect(names.indexOf('Pull requests')).toBeGreaterThan(0);
    expect(names.indexOf('CI')).toBe(names.indexOf('Pull requests') + 1);
    await sidebar(page).getByRole('link', { name: 'CI', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/ci$`));
    await expect(page.getByRole('heading', { name: 'CI', exact: true })).toBeVisible();

    // Project = All: CI is a page of its own there, linked and not greyed out as the project-only pages are.
    await sidebar(page).getByRole('link', { name: /^Projects\b/ }).click();
    await expect(page).toHaveURL(/\/d\/projects$/);
    const ci = sidebar(page).getByRole('link', { name: 'CI', exact: true });
    await expect(ci).toHaveAttribute('href', '/d/ci');
    await expect(ci).not.toHaveAttribute('aria-disabled', 'true');
    await expect(sidebar(page).getByRole('link', { name: 'Pull requests', exact: true })).toHaveAttribute('aria-disabled', 'true');
  });

  test('the gate and the list', async ({ page, request, testUser, testProject }) => {
    await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async (repo) => {
      const listed = page.waitForResponse(isCIList);
      await page.goto(`/d/projects/${testProject.key}/ci`);
      await waitForPageReady(page);
      await listed;

      const row = gate(page).locator(`[data-ci-gate-repo="${repo.id}"]`);
      await expect(row).toContainText(repo.name);
      await expect(row).toContainText('main');
      const failedCI = row.getByRole('link').filter({ hasText: 'CI' });
      await expect(failedCI.getByRole('img', { name: 'Failed', exact: true })).toBeVisible();
      await expect(failedCI).toContainText('test-api');
      const docs = row.getByRole('link').filter({ hasText: 'Docs' });
      await expect(docs.getByRole('img', { name: 'Succeeded', exact: true })).toBeVisible();
      await expect(row.getByRole('link')).toHaveCount(2); // not the run on feature/x, nor the fork's newer CI #814

      await expect(runRows(page)).toHaveCount(4);
      await expect(runRow(page, 'CI #813').getByRole('img', { name: 'Running', exact: true })).toBeVisible();
      await expect(runRow(page, 'CI #813')).toContainText('feature/x');
      await expect(runRow(page, 'Docs #311').getByRole('img', { name: 'Succeeded', exact: true })).toBeVisible();
      await expect(runRow(page, 'CI #812').getByRole('img', { name: 'Failed', exact: true })).toBeVisible();
      await expect(runRow(page, 'CI #814').getByRole('img', { name: 'Succeeded', exact: true })).toBeVisible();

      // Sync now asks the API; the router sends /ci-runs/sync to the sync handler, not to /{repoId}/{runId}.
      await expect(page.getByText(/^Synced /)).toBeVisible();
      const syncNow = page.getByRole('button', { name: 'Sync now', exact: true });
      await expect(syncNow).toBeEnabled();
      const asked = page.waitForResponse((r) => new URL(r.url()).pathname === '/api/v1/ci-runs/sync' && r.request().method() === 'POST');
      await syncNow.click();
      const answer = await asked;
      expect(answer.status()).toBe(202);
      expect(new URL(answer.url()).searchParams.get('project')).toBe(`default/${testProject.key}`);
    });
  });

  test('filters survive a reload', async ({ page, request, testUser, testProject }) => {
    await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async () => {
      await page.goto(`/d/projects/${testProject.key}/ci`);
      await waitForPageReady(page);
      await expect(runRows(page)).toHaveCount(4);

      const state = page.getByRole('combobox', { name: 'State', exact: true });
      await state.selectOption('failed');
      await expect(page).toHaveURL(/state=failed/);
      await expect(runRows(page)).toHaveCount(1);
      await expect(runRow(page, 'CI #812')).toBeVisible();

      const listed = page.waitForResponse(isCIList);
      await page.reload();
      await waitForPageReady(page);
      expect(new URL((await listed).url()).searchParams.get('state')).toBe('failed');
      await expect(state).toHaveValue('failed');
      await expect(runRows(page)).toHaveCount(1);
      await expect(runRow(page, 'CI #812')).toBeVisible();

      await page.getByRole('textbox', { name: 'Branch', exact: true }).fill('feature/x');
      await state.selectOption('');
      await expect(page).toHaveURL(/branch=feature%2Fx/);
      await expect(runRows(page)).toHaveCount(1);
      await expect(runRow(page, 'CI #813')).toBeVisible();
    });
  });

  test('the run page shows the failed step and its log', async ({ page, request, testUser, testProject }) => {
    await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async (repo) => {
      await page.goto(`/d/projects/${testProject.key}/ci?state=failed`);
      await waitForPageReady(page);
      await gate(page).locator(`[data-ci-gate-repo="${repo.id}"]`).getByRole('link').filter({ hasText: 'CI' }).click();
      await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/ci/${repo.id}/${RUN_FAILED}$`));
      await expect(page.getByRole('heading', { level: 1, name: TITLE, exact: true })).toBeVisible();
      await expect(page.getByText('CI #812', { exact: true })).toBeVisible();
      await expect(page.getByRole('link', { name: 'Open on GitHub', exact: true })).toHaveAttribute(
        'href',
        `https://github.com/weaver-e2e/${repo.name}/actions/runs/${RUN_FAILED}`,
      );

      // Each job is a <details> (role group); the failed one is open.
      const failedJob = page.getByRole('group').filter({ hasText: 'test-api' });
      const passedJob = page.getByRole('group').filter({ hasText: 'test-web' });
      await expect(failedJob).toHaveAttribute('open', '');
      await expect(passedJob).not.toHaveAttribute('open', '');
      const step = failedJob.getByRole('listitem').filter({ hasText: 'Run tests' });
      await expect(step.getByRole('img', { name: 'Failed', exact: true })).toBeVisible();
      await expect(step).toContainText('Failed');
      await expect(failedJob.getByRole('listitem').filter({ hasText: 'Set up job' }).getByRole('img', { name: 'Succeeded', exact: true })).toBeVisible();
      const log = failedJob.getByRole('region', { name: 'Log excerpt', exact: true });
      await expect(log).toContainText('--- FAIL: TestGate');
      await expect(log).not.toContainText('Set up job');

      await page.getByRole('link', { name: 'Back to CI', exact: true }).click();
      await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/ci\\?state=failed$`));
      await expect(page.getByRole('combobox', { name: 'State', exact: true })).toHaveValue('failed');
      await expect(runRows(page)).toHaveCount(1);
    });
  });

  test("CI text can't run script or draw HTML", async ({ page, request, testUser, testProject }) => {
    await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async (repo) => {
      const dialogs: string[] = [];
      page.on('dialog', (d) => { dialogs.push(d.message()); void d.dismiss(); });
      const probe = async () => ({
        xss: await page.evaluate(() => (window as unknown as { __ci_xss?: unknown }).__ci_xss),
        imgs: await page.locator('img[src="x"]').count(),
        bold: await page.locator('b', { hasText: 'bold' }).count(),
        scripts: await page.locator('script', { hasText: '__ci_xss' }).count(),
      });
      const clean = { xss: undefined, imgs: 0, bold: 0, scripts: 0 };

      await page.goto(`/d/projects/${testProject.key}/ci`);
      await waitForPageReady(page);
      await expect(runRow(page, 'CI #812').getByText(TITLE, { exact: true })).toBeVisible();
      await page.waitForTimeout(1000); // an injected image's onerror runs just after it is drawn
      expect(await probe()).toEqual(clean);

      await page.goto(`/d/projects/${testProject.key}/ci/${repo.id}/${RUN_FAILED}`);
      const log = page.getByRole('region', { name: 'Log excerpt', exact: true });
      await expect(log).toContainText('--- FAIL: TestGate');
      await page.waitForTimeout(1000);
      expect(await probe()).toEqual(clean);
      expect(dialogs).toEqual([]);
      await expect(page.getByRole('heading', { level: 1, name: TITLE, exact: true })).toBeVisible();
      await expect(log).toContainText('<img src=x onerror="window.__ci_xss=1">');
    });
  });

  test('under All and Global', async ({ page, request, testUser, testProject }) => {
    await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async (repo) => {
      const summary = await api.getCISummary(request, testUser.token, { project: `default/${testProject.key}` });
      const namespaceName = summary.data.repositories.find((r) => r.repository.id === repo.id)!.repository.namespace_name;

      // Global: every namespace, each repository with its namespace.
      await page.goto('/d/ci');
      await waitForPageReady(page);
      const row = runRows(page).filter({ hasText: repo.name }).filter({ has: page.getByRole('link', { name: 'CI #812', exact: true }) });
      await expect(row).toHaveCount(1);
      await expect(row).toContainText(namespaceName);
      await row.getByText(TITLE, { exact: true }).click(); // the row, not its link
      await expect(page).toHaveURL(new RegExp(`/d/ci/${repo.id}/${RUN_FAILED}$`));
      await expect(page.getByRole('heading', { level: 1, name: TITLE, exact: true })).toBeVisible();
      await page.getByRole('link', { name: 'Back to CI', exact: true }).click();
      await expect(page).toHaveURL(/\/d\/ci$/);

      // From the project to Project = All in its own namespace (the default one, whose All is /d) through the sidebar.
      await page.goto(`/d/projects/${testProject.key}/ci`);
      await waitForPageReady(page);
      await sidebar(page).getByRole('link', { name: /^Projects\b/ }).click();
      await expect(page).toHaveURL(/\/d\/projects$/);
      await sidebar(page).getByRole('link', { name: 'CI', exact: true }).click();
      await expect(page).toHaveURL(/\/d\/ci$/);
      await expect(runRows(page).filter({ hasText: repo.name })).toHaveCount(4);
    });
  });

  test('no GitHub repository', async ({ page, testProject }) => {
    const summary = page.waitForResponse((r) => /\/api\/v1\/ci-runs\/summary/.test(r.url()));
    await page.goto(`/d/projects/${testProject.key}/ci`);
    await waitForPageReady(page);
    await summary;
    await expect(page.getByText('No project here uses a GitHub repository, so there is no CI to show.')).toBeVisible();
    await expect(page.getByRole('link', { name: 'Manage repositories', exact: true })).toHaveAttribute(
      'href',
      `/d/projects/${testProject.key}/settings?tab=repositories`,
    );
    await expect(page.getByRole('button', { name: 'Sync now', exact: true })).toHaveCount(0);
    await expect(runRows(page)).toHaveCount(0);
  });

  test('an unknown run and a malformed address', async ({ page, request, testUser, testProject }) => {
    await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async (repo) => {
      const missing = page.waitForResponse((r) => new URL(r.url()).pathname === `/api/v1/ci-runs/${repo.id}/9000000999`);
      await page.goto(`/d/projects/${testProject.key}/ci/${repo.id}/9000000999`);
      expect((await missing).status()).toBe(404);
      await expect(page.getByText('CI run not found.')).toBeVisible();
      await expect(page.getByRole('link', { name: 'Back to CI', exact: true })).toHaveAttribute('href', `/d/projects/${testProject.key}/ci`);

      // A malformed address asks the API nothing.
      const asked: string[] = [];
      page.on('request', (r) => {
        const path = new URL(r.url()).pathname;
        if (path.startsWith('/api/v1/ci-runs/') && path !== '/api/v1/ci-runs/summary') asked.push(path);
      });
      for (const address of [`not-a-uuid/${RUN_FAILED}`, `${repo.id}/0`, `${repo.id}/abc`, `${repo.id}/99999999999999999999`]) {
        await page.goto(`/d/projects/${testProject.key}/ci/${address}`);
        await expect(page.getByText('CI run not found.'), address).toBeVisible();
      }
      await page.waitForTimeout(2000);
      expect(asked).toEqual([]);
    });
  });

  test('a customer has no CI entry', async ({ browser, request, testUser, testProject }) => {
    const suffix = randomUUID().slice(0, 8);
    const customer = await api.createUser(request, getAdminToken(), `e2e-ci-cust-${suffix}@test.local`, `E2E CI Customer ${suffix}`);
    try {
      await api.addMember(request, testUser.token, testProject.key, customer.user.id, 'customer');
      await api.createQueue(request, testUser.token, testProject.key, { name: 'Public Queue', queue_type: 'support', is_public: true });
      const temp = await api.login(request, customer.user.email, customer.temporary_password);
      await api.changePassword(request, temp.token, customer.temporary_password, 'E2eTestPass123!');
      const { token } = await api.login(request, customer.user.email, 'E2eTestPass123!');
      await api.setPreference(request, token, 'welcome_dismissed', true);
      const ctx = await browser.newContext({
        storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: token }] }] },
      });
      try {
        const page = await ctx.newPage();
        await page.goto(`/d/projects/${testProject.key}/support`);
        await page.waitForLoadState('domcontentloaded');
        await expect(sidebar(page).getByText('Support')).toBeVisible({ timeout: 15000 });
        await expect(sidebar(page).getByRole('link', { name: 'CI', exact: true })).toHaveCount(0);
      } finally {
        await ctx.close();
      }
    } finally {
      await api.deactivateUser(request, getAdminToken(), customer.user.id).catch(() => {});
    }
  });

  test('at 1280 px the title is not cut', async ({ page, request, testUser, testProject }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async () => {
      await page.goto(`/d/projects/${testProject.key}/ci`);
      await waitForPageReady(page);
      const title = runRow(page, 'CI #812').getByText(TITLE, { exact: true });
      await expect(title).toBeInViewport({ ratio: 1 });
      // Not cut either way: it ends inside its cell, and has no hidden overflow of its own (it wraps, up to 3 lines).
      const cell = runRow(page, 'CI #812').getByRole('cell').filter({ has: page.getByText(TITLE, { exact: true }) });
      const t = (await title.boundingBox())!;
      const c = (await cell.boundingBox())!;
      expect(t.x + t.width).toBeLessThanOrEqual(c.x + c.width);
      expect(await title.evaluate((el) => el.scrollWidth <= el.clientWidth + 1 && el.scrollHeight <= el.clientHeight + 1)).toBe(true);
      await expect(runRow(page, 'CI #812').getByRole('link', { name: 'CI #812', exact: true })).toBeInViewport({ ratio: 1 });
    });
  });
});
