import { test as base, expect } from '../../lib/fixtures';
import { getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import type { BrowserContext } from '@playwright/test';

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
  // A requiredMarker field: getByLabel would match the label text "Repository *".
  await dialog.getByRole('textbox', { name: 'Repository', exact: true }).fill(url);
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

  test('a system admin turns code intelligence on', async ({ page, request }) => {
    const adminToken = getAdminToken();
    const slug = uniqueSlug();
    await api.createNamespace(request, adminToken, slug, 'Code Intel NS');
    try {
      await api.createNamespaceRepository(request, adminToken, slug, { url: 'https://git.example.test/acme/intel' });

      // The system admin sees the switch (the E2E stack configures Serena) and the badge follows the save.
      const publicSettings = page.waitForResponse((r) => r.url().includes('/api/v1/settings/public'));
      await page.goto(`/${slug}/settings?tab=repositories`);
      await publicSettings;
      const row = page.getByRole('listitem').filter({ has: page.getByRole('link', { name: 'acme/intel' }) });
      await expect(row.getByRole('link', { name: 'acme/intel' })).toBeVisible();
      await expect(row.getByText('Code intelligence', { exact: true })).toHaveCount(0);

      await row.getByRole('button', { name: 'Edit', exact: true }).click();
      const dialog = page.getByRole('dialog');
      const toggle = dialog.getByRole('switch', { name: 'Code intelligence', exact: true });
      await expect(toggle).toHaveAttribute('aria-checked', 'false');
      await toggle.click();
      await expect(toggle).toHaveAttribute('aria-checked', 'true');
      await dialog.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 10000 });
      await expect(row.getByText('Code intelligence', { exact: true })).toBeVisible();

      await page.reload();
      await expect(row.getByText('Code intelligence', { exact: true })).toBeVisible();
      await row.getByRole('button', { name: 'Edit', exact: true }).click();
      await expect(page.getByRole('dialog').getByRole('switch', { name: 'Code intelligence', exact: true })).toHaveAttribute('aria-checked', 'true');
      await page.getByRole('dialog').getByRole('button', { name: 'Cancel', exact: true }).click();
    } finally {
      await api.deleteNamespace(request, adminToken, slug);
    }
  });

  test('a system admin turns the code graph on', async ({ page, request }) => {
    const adminToken = getAdminToken();
    const slug = uniqueSlug();
    await api.createNamespace(request, adminToken, slug, 'Code Graph NS');
    try {
      await api.createNamespaceRepository(request, adminToken, slug, { url: 'https://git.example.test/acme/mapped' });

      // The system admin sees the switch (the E2E stack keeps repository copies) and the badge follows the save.
      const publicSettings = page.waitForResponse((r) => r.url().includes('/api/v1/settings/public'));
      await page.goto(`/${slug}/settings?tab=repositories`);
      await publicSettings;
      const row = page.getByRole('listitem').filter({ has: page.getByRole('link', { name: 'acme/mapped' }) });
      await expect(row.getByRole('link', { name: 'acme/mapped' })).toBeVisible();
      await expect(row.getByText('Code graph', { exact: true })).toHaveCount(0);

      await row.getByRole('button', { name: 'Edit', exact: true }).click();
      const dialog = page.getByRole('dialog');
      const toggle = dialog.getByRole('switch', { name: 'Code graph', exact: true });
      await expect(toggle).toHaveAttribute('aria-checked', 'false');
      await toggle.click();
      await expect(toggle).toHaveAttribute('aria-checked', 'true');
      await dialog.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(dialog).not.toBeVisible({ timeout: 10000 });
      await expect(row.getByText('Code graph', { exact: true })).toBeVisible();

      await page.reload();
      await expect(row.getByText('Code graph', { exact: true })).toBeVisible();
      await row.getByRole('button', { name: 'Edit', exact: true }).click();
      await expect(page.getByRole('dialog').getByRole('switch', { name: 'Code graph', exact: true })).toHaveAttribute('aria-checked', 'true');
      await page.getByRole('dialog').getByRole('button', { name: 'Cancel', exact: true }).click();
    } finally {
      await api.deleteNamespace(request, adminToken, slug);
    }
  });

  test('a namespace admin is not offered code intelligence or a code graph and the API refuses both', async ({ request, browser, testUser }) => {
    const adminToken = getAdminToken();
    const slug = uniqueSlug();
    await api.createNamespace(request, adminToken, slug, 'Code Intel NS');
    let context: BrowserContext | undefined;
    try {
      const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
      context = await browser.newContext({
        storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: testUser.token }] }] },
      });
      const repo = await api.createNamespaceRepository(request, adminToken, slug, { url: 'https://git.example.test/acme/intel' });
      await api.addNamespaceMember(request, adminToken, slug, testUser.id, 'admin');

      // A namespace admin manages the catalog but is not offered the switches, and the API refuses them.
      const adminPage = await context.newPage();
      const adminSettings = adminPage.waitForResponse((r) => r.url().includes('/api/v1/settings/public'));
      await adminPage.goto(`/${slug}/settings?tab=repositories`);
      // Both features are on, so only the role can keep the switches away.
      const { data: features } = await (await adminSettings).json();
      expect(features.code_intelligence_available).toBe(true);
      expect(features.code_graph_available).toBe(true);
      const adminRow = adminPage.getByRole('listitem').filter({ has: adminPage.getByRole('link', { name: 'acme/intel' }) });
      await adminRow.getByRole('button', { name: 'Edit', exact: true }).click();
      const adminDialog = adminPage.getByRole('dialog');
      // The Name field shows once the modal is open: the absence below is checked against a rendered form.
      await expect(adminDialog.getByLabel('Name', { exact: true })).toBeVisible();
      await expect(adminDialog.getByRole('switch', { name: 'Code intelligence', exact: true })).toHaveCount(0);
      await expect(adminDialog.getByText('Code intelligence', { exact: true })).toHaveCount(0);
      await expect(adminDialog.getByRole('switch', { name: 'Code graph', exact: true })).toHaveCount(0);
      await expect(adminDialog.getByText('Code graph', { exact: true })).toHaveCount(0);

      const refused = await api.tryUpdateNamespaceRepository(request, testUser.token, slug, repo.id, { code_intelligence: true });
      expect(refused).toEqual({ status: 403, errorKey: 'code_intelligence_admin_only' });
      const graphRefused = await api.tryUpdateNamespaceRepository(request, testUser.token, slug, repo.id, { code_graph: true });
      expect(graphRefused).toEqual({ status: 403, errorKey: 'code_graph_admin_only' });
    } finally {
      await context?.close();
      await api.deleteNamespace(request, adminToken, slug);
    }
  });
});
