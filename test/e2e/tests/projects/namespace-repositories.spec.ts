import { test as base, expect } from '../../lib/fixtures';
import { getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

base.describe.configure({ mode: 'serial' });

const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      origins: [
        {
          origin: process.env.BASE_URL || 'http://localhost:5173',
          localStorage: [{ name: 'weaver_token', value: getAdminToken() }],
        },
      ],
    };
    await use(state as any);
  },
});

function uniqueSlug() {
  return `ns-repos-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 5)}`;
}

/** Adds a repository through the catalog's modal. */
async function addRepo(page: import('@playwright/test').Page, url: string) {
  await page.getByRole('button', { name: 'Add repository', exact: true }).click();
  const dialog = page.getByRole('dialog');
  // A requiredMarker field: getByLabel would match the label text "Repository URL *".
  await dialog.getByRole('textbox', { name: 'Repository URL', exact: true }).fill(url);
  await dialog.getByRole('button', { name: 'Save', exact: true }).click();
  return dialog;
}

test.describe('Repository catalog', () => {
  test.beforeEach(async ({ request }) => {
    await api.enableNamespaces(request, getAdminToken());
  });

  test('Namespace Settings → Repositories adds, rejects a duplicate, and deletes', async ({ page, request }) => {
    const adminToken = getAdminToken();
    const slug = uniqueSlug();
    await api.createNamespace(request, adminToken, slug, 'Repos NS');
    try {
      await page.goto(`/${slug}/settings`);
      await page.waitForLoadState('networkidle');
      await page.getByRole('button', { name: 'Repositories', exact: true }).click();
      await expect.poll(() => new URL(page.url()).searchParams.get('tab')).toBe('repositories');

      const dialog = await addRepo(page, 'git.example.test/acme/widgets.git');
      await expect(dialog).not.toBeVisible({ timeout: 10000 });
      // Normalized: https scheme, no .git, default name from the path.
      await expect(page.getByRole('link', { name: 'acme/widgets' })).toHaveAttribute('href', 'https://git.example.test/acme/widgets');
      await expect(page.getByText('No metadata')).toBeVisible();

      const dup = await addRepo(page, 'https://git.example.test/acme/widgets');
      await expect(dup.getByText('is already registered in this namespace')).toBeVisible({ timeout: 10000 });
      await dup.getByRole('button', { name: 'Cancel', exact: true }).click();

      await page.getByRole('button', { name: 'Delete repository', exact: true }).click();
      await page.getByRole('dialog').getByRole('button', { name: 'Delete', exact: true }).click();
      await expect(page.getByText('No repositories yet.')).toBeVisible({ timeout: 10000 });
    } finally {
      await api.deleteNamespace(request, adminToken, slug);
    }
  });

  test('System Settings → Repositories manages the default namespace catalog', async ({ page, request }) => {
    const url = `https://git.example.test/system/${Date.now().toString(36)}`;
    await page.goto('/admin/repositories');
    await page.waitForLoadState('networkidle');

    const dialog = await addRepo(page, url);
    await expect(dialog).not.toBeVisible({ timeout: 10000 });
    const name = new URL(url).pathname.slice(1);
    await expect(page.getByRole('link', { name })).toBeVisible();

    const repos = await (await request.get(`${process.env.BASE_URL || 'http://localhost:5173'}/api/v1/namespaces/default/repositories`, {
      headers: { Authorization: `Bearer ${getAdminToken()}` },
    })).json();
    const created = repos.data.find((r: { url: string }) => r.url === url);
    expect(created).toBeTruthy();
    await api.deleteNamespaceRepository(request, getAdminToken(), 'default', created.id);
  });
});
