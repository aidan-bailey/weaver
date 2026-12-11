import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// The default namespace has no settings page; its variables live on the admin's page.
const test = base.extend({
  storageState: async ({}, use) => {
    await use({
      cookies: [],
      origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: getAdminToken() }] }],
    } as any);
  },
});

test.describe('Agent environment (admin)', () => {
  test('/admin/agent-env adds, shows and deletes a variable of the default namespace', async ({ page, request }) => {
    const name = `ADMIN_E2E_${Date.now().toString(36).toUpperCase()}`;
    try {
      await page.goto('/admin/agent-env');
      await expect(page.getByRole('heading', { name: 'Agent environment', exact: true })).toBeVisible({ timeout: 10000 });
      await expect(page.getByRole('heading', { name: 'Variables of Default namespace', exact: true })).toBeVisible();
      // The sidebar lists the page while loom is on.
      await expect(page.getByRole('link', { name: 'Agent environment', exact: true })).toBeVisible();

      await page.getByRole('button', { name: 'Add variable', exact: true }).click();
      const dialog = page.getByRole('dialog');
      await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill(name);
      await dialog.getByRole('switch', { name: 'Secret', exact: true }).click();
      await dialog.getByLabel('Value', { exact: true }).fill('admin-value');
      await dialog.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 10000 });

      const row = page.getByRole('listitem').filter({ hasText: name });
      await expect(row).toContainText('admin-value');

      await row.getByRole('button', { name: 'Delete', exact: true }).click();
      const [deleted] = await Promise.all([
        page.waitForResponse((r) => r.url().includes(`/agent-env/${name}`) && r.request().method() === 'DELETE'),
        page.getByRole('dialog').getByRole('button', { name: 'Delete', exact: true }).click(),
      ]);
      expect(deleted.ok()).toBe(true);
      await expect(page.getByRole('listitem').filter({ hasText: name })).toHaveCount(0);
    } finally {
      await api.deleteAgentEnvVar(request, getAdminToken(), '/namespaces/default/agent-env', name);
    }
  });
});
