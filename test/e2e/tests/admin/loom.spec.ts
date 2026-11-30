import { randomUUID } from 'crypto';
import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { LOOM_AGENT_EMAIL, LOOM_WORKSPACE, ensureLoomAgent } from '../../lib/loom';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// The default namespace's catalog is an admin page, so this spec runs as the system admin.
const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: getAdminToken() }] }],
    };
    await use(state as any);
  },
});

test.describe('Loom integration (admin)', () => {
  test('the Loom card shows loom reachable and the agent user active', async ({ page, request }) => {
    await ensureLoomAgent(request, getAdminToken());
    await page.goto('/admin/integrations');
    const card = page.getByRole('region', { name: 'Loom', exact: true });
    await expect(card.getByText('Reachable', { exact: true })).toBeVisible({ timeout: 10000 });
    await expect(card.getByText(LOOM_AGENT_EMAIL)).toBeVisible();
    await expect(card.getByText('Active', { exact: true })).toBeVisible();
  });

  test('a repository is mapped to a loom workspace in the catalog', async ({ page, request }) => {
    const token = getAdminToken();
    const suffix = randomUUID().slice(0, 8);
    const repo = await api.createNamespaceRepository(request, token, 'default', {
      url: `https://git.example.test/e2e/loom-${suffix}`,
      name: `loom-repo-${suffix}`,
    });
    try {
      await page.goto('/admin/repositories');
      const row = page.getByRole('listitem').filter({ hasText: repo.name });
      await row.getByRole('button', { name: 'Edit', exact: true }).click();
      const dialog = page.getByRole('dialog');
      await dialog.getByLabel('Loom workspace', { exact: true }).selectOption(LOOM_WORKSPACE);
      await dialog.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 10000 });

      const repos = await api.listNamespaceRepositories(request, token, 'default');
      expect(repos.find((r) => r.id === repo.id)?.loom_workspace).toBe(LOOM_WORKSPACE);
    } finally {
      await api.deleteNamespaceRepository(request, token, 'default', repo.id);
    }
  });
});
