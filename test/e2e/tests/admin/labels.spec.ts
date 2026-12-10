import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

// Global labels are system state, and the page is the admin's.
const test = base.extend({
  storageState: async ({}, use) => {
    await use({
      cookies: [],
      origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: getAdminToken() }] }],
    } as any);
  },
});

async function listGlobalLabels(request: import('@playwright/test').APIRequestContext) {
  const res = await request.get(`${BASE_URL}/api/v1/admin/labels`, { headers: { Authorization: `Bearer ${getAdminToken()}` } });
  expect(res.ok()).toBe(true);
  return (await res.json()).data as { id: string; name: string; color: string; description: string }[];
}

test.describe('Global labels', () => {
  test('/admin/labels creates, rejects a duplicate in another case, recolours and deletes a global label', async ({ page, request }) => {
    const name = `e2e-global-${randomUUID().slice(0, 8)}`;
    try {
      await page.goto('/admin/labels');
      await expect(page.getByRole('heading', { name: 'Global labels', exact: true })).toBeVisible({ timeout: 10000 });

      // Create: name, a swatch and a description.
      await page.getByRole('button', { name: 'New label', exact: true }).click();
      const dialog = page.getByRole('dialog');
      await expect(dialog.getByRole('heading', { name: 'New label', exact: true })).toBeVisible();
      await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill(name);
      await dialog.getByRole('radio', { name: '#dc2626', exact: true }).click();
      await dialog.getByLabel('Description (optional)', { exact: true }).fill('Seen on every item');
      await dialog.getByRole('button', { name: 'Create', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 10000 });

      const row = page.getByRole('listitem').filter({ hasText: name });
      await expect(row).toBeVisible();
      await expect(row.getByText('Seen on every item')).toBeVisible();
      expect((await listGlobalLabels(request)).find((l) => l.name === name)?.color).toBe('#dc2626');

      // The same name in another case is taken.
      await page.getByRole('button', { name: 'New label', exact: true }).click();
      const dup = page.getByRole('dialog');
      await dup.getByRole('textbox', { name: 'Name', exact: true }).fill(name.toUpperCase());
      await dup.getByRole('button', { name: 'Create', exact: true }).click();
      await expect(dup.getByRole('alert')).toContainText('is already a global label', { timeout: 10000 });
      await dup.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(dup).not.toBeVisible();

      // Edit the colour.
      await row.getByRole('button', { name: 'Edit', exact: true }).click();
      const edit = page.getByRole('dialog');
      await expect(edit.getByRole('heading', { name: 'Edit label', exact: true })).toBeVisible();
      await edit.getByRole('radio', { name: '#2563eb', exact: true }).click();
      await edit.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(edit).not.toBeVisible({ timeout: 10000 });
      await expect.poll(async () => (await listGlobalLabels(request)).find((l) => l.name === name)?.color).toBe('#2563eb');

      // Delete through the confirmation.
      await row.getByRole('button', { name: 'Delete', exact: true }).click();
      const confirm = page.getByRole('dialog');
      await expect(confirm.getByRole('heading', { name: `Delete label “${name}”?`, exact: true })).toBeVisible();
      await confirm.getByRole('button', { name: 'Delete', exact: true }).click();
      await expect(confirm).not.toBeVisible({ timeout: 10000 });
      await expect(page.getByText(name)).toHaveCount(0);
      expect((await listGlobalLabels(request)).some((l) => l.name === name)).toBe(false);
    } finally {
      for (const l of await listGlobalLabels(request)) {
        if (l.name.toLowerCase() === name.toLowerCase()) await api.deleteLabel(request, getAdminToken(), l.id);
      }
    }
  });
});
