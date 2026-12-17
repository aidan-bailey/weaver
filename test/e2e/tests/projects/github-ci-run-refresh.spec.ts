import { test, expect, getAdminToken } from '../../lib/fixtures';
import type { Page } from '@playwright/test';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// The GitHub stub's ci-flip-* repositories serve one run, CI #900 (9000000901) on main: in progress, its job test-api
// running "Run tests", until 10 s after the repository's first Actions request, then failed in that step. The log's
// storage hop answers 8 s late, so one sync writes the failed run and its jobs well before the log. A run page that
// stopped polling when the run failed would keep "The log is still being fetched." until a reload.
const RUN_FLIP = 9000000901;

// Every other ci-* repository serves CI #812 (9000000001), failed with its jobs and log, which a first sync copies
// whole: its page is settled and stops polling. POST /__stub/ci-rerun/<repo> re-runs it as attempt 2, passed.
const RUN_RERUN = 9000000001;
const GITHUB_STUB_URL = process.env.GITHUB_STUB_URL || 'http://github-stub:8090';

async function waitForPageReady(page: Page) {
  await page.waitForLoadState('domcontentloaded');
  await expect(page.locator('nav.hidden.sm\\:block')).toBeVisible({ timeout: 15000 });
  const welcomeHeading = page.getByRole('heading', { name: 'Welcome' });
  if (await welcomeHeading.isVisible({ timeout: 1000 }).catch(() => false)) {
    await page.keyboard.press('Escape');
    await expect(welcomeHeading).not.toBeVisible({ timeout: 3000 });
  }
}

test.describe('GitHub CI run page', () => {
  test('a run seen running shows its failed step and log without a reload', async ({ page, request, testUser, testProject }) => {
    // Up to 25 s for the first copy (the first sync can start late), then the flip, an active-interval sync
    // (15 s by default) and the late log.
    test.setTimeout(180000);
    const admin = getAdminToken();
    const name = `ci-flip-${randomUUID().slice(0, 8)}`;
    const repo = await api.createNamespaceRepository(request, admin, 'default', {
      url: `weaver-e2e/${name}`,
      name,
      token: 'ghp_e2e_ci_repository_token',
    });
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      // The first sync copies the run while it runs, with its running job.
      await expect
        .poll(async () => {
          const { status, data } = await api.getCIRun(request, testUser.token, repo.id, RUN_FLIP);
          return status === 200 ? `${data.state} jobs_read=${data.jobs_read}` : `status ${status}`;
        }, { timeout: 25000, intervals: [500] })
        .toBe('running jobs_read=true');

      await page.goto(`/d/projects/${testProject.key}/ci/${repo.id}/${RUN_FLIP}`);
      await waitForPageReady(page);
      await expect(page.getByRole('heading', { level: 1, name: 'Flip the gate', exact: true })).toBeVisible();
      const job = page.getByRole('group').filter({ hasText: 'test-api' });
      await expect(job.getByRole('img', { name: 'Running', exact: true }).first()).toBeVisible();

      // No reload, no refocus: only the page's own polling brings the failure, then the log.
      await expect(job).toHaveAttribute('open', '', { timeout: 60000 });
      const step = job.getByRole('listitem').filter({ hasText: 'Run tests' });
      await expect(step.getByRole('img', { name: 'Failed', exact: true })).toBeVisible();
      await expect(job.getByRole('region', { name: 'Log excerpt', exact: true })).toContainText('--- FAIL: TestFlip', { timeout: 60000 });
      await expect(job.getByText('The log is still being fetched.', { exact: true })).toHaveCount(0);
    } finally {
      await api.deleteNamespaceRepository(request, admin, 'default', repo.id);
    }
  });

  test('a settled run that is run again shows the new attempt once its repository syncs, without a reload', async ({ page, request, testUser, testProject }) => {
    // Up to 30 s for the first copy, up to 60 s for the sync after the re-run, then the page's summary poll (30 s).
    test.setTimeout(180000);
    await api.withSyncedCI(request, getAdminToken(), testUser.token, testProject.key, async (repo) => {
      await page.goto(`/d/projects/${testProject.key}/ci/${repo.id}/${RUN_RERUN}`);
      await waitForPageReady(page);
      // The header's mark sits beside the run's label; the jobs' and steps' marks are below.
      const mark = page.getByText('CI #812', { exact: true }).locator('..').getByRole('img').first();
      await expect(mark).toHaveAccessibleName('Failed');
      await expect(page.getByText('Attempt', { exact: true })).toHaveCount(0);

      // GitHub re-runs it, and the repository syncs: the API's copy is attempt 2, passed, and its changed_at moved.
      const rerun = await request.post(`${GITHUB_STUB_URL}/__stub/ci-rerun/${repo.name}`);
      expect(rerun.ok()).toBe(true);
      await expect
        .poll(
          async () => {
            const sync = await request.post(`${BASE_URL}/api/v1/ci-runs/sync?project=default/${testProject.key}`, {
              headers: { Authorization: `Bearer ${testUser.token}` },
            });
            // A refused sync fails here with its answer, not as a poll that times out on the old state.
            expect(sync.ok(), `the sync answered ${sync.status()}: ${await sync.text()}`).toBe(true);
            const { status, data } = await api.getCIRun(request, testUser.token, repo.id, RUN_RERUN);
            return status === 200 ? data.state : `status ${status}`;
          },
          { timeout: 60000, intervals: [3000] },
        )
        .toBe('succeeded');

      // No reload, no refocus: the run's own poll has stopped, so only the page's summary poll can bring it.
      await expect(mark).toHaveAccessibleName('Succeeded', { timeout: 45000 });
      await expect(page.getByText('Attempt', { exact: true })).toBeVisible();
    });
  });
});
