import { expect, type APIRequestContext, type Page } from '@playwright/test';
import { randomUUID } from 'crypto';
import * as api from './api';
import { getAdminToken } from './fixtures';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

export async function waitForPageReady(page: Page) {
  await page.waitForLoadState('domcontentloaded');
  await expect(page.locator('nav.hidden.sm\\:block')).toBeVisible({ timeout: 15000 });
  const welcomeHeading = page.getByRole('heading', { name: 'Welcome' });
  if (await welcomeHeading.isVisible({ timeout: 1000 }).catch(() => false)) {
    await page.keyboard.press('Escape');
    await expect(welcomeHeading).not.toBeVisible({ timeout: 3000 });
  }
}

// Creates weaver-e2e/issues-<id> (the GitHub stub serves #1 open with label bug, assignee octo and
// comments First and Second; #2 closed with comment Late; #3 a pull request), assigns it to the
// project, and waits until the copy has caught up and #2's thread has been reconciled.
// With `many` it creates issues-many-<id> instead, which the stub fills with 60 open issues
// ("Bulk issue 1" to "Bulk issue 60") and no comments, so there is no thread to wait for.
// With `hostile` it creates issues-hostile-<id>: one open issue, #1, with no comments, whose
// title and label carry markup a page must show as text.
export async function withSyncedIssues(
  request: APIRequestContext,
  token: string,
  projectKey: string,
  run: (repo: { id: string; name: string }) => Promise<void>,
  opts: { many?: boolean; hostile?: boolean } = {},
): Promise<void> {
  const prefix = opts.hostile ? 'issues-hostile' : opts.many ? 'issues-many' : 'issues';
  const name = `${prefix}-${randomUUID().slice(0, 8)}`;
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
    if (!opts.many && !opts.hostile) {
      await expect
        .poll(
          async () => {
            const two = await (await get(`/${repo.id}/2`)).json();
            return (two.data?.comments ?? []).map((c: { body: string }) => c.body);
          },
          { timeout: 30000 },
        )
        .toEqual(['Late']);
    }
    await run({ id: repo.id, name });
  } finally {
    await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
  }
}
